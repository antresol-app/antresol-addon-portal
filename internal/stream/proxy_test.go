package stream

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

const key = "SECRETKEY"

// upstream is the provider's stream host.
type upstream struct {
	*httptest.Server
	paths []string
}

func newUpstream(t *testing.T, extra func(w http.ResponseWriter, r *http.Request) bool) *upstream {
	u := &upstream{}
	u.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.paths = append(u.paths, r.URL.Path)
		if extra != nil && extra(w, r) {
			return
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/master.m3u8"):
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			io.WriteString(w, "#EXTM3U\n# made by "+key+"\n#EXT-X-SESSION-DATA:DATA-ID=\"k\",VALUE=\""+key+"\"\n"+
				`#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="a",NAME="ru",DEFAULT=YES,URI="`+u.URL+"/vod/"+key+`/a1.m3u8"`+"\n"+
				`#EXT-X-STREAM-INF:BANDWIDTH=1,RESOLUTION=1280x720,AUDIO="a"`+"\nv.m3u8\n")
		case strings.HasSuffix(r.URL.Path, "/v.m3u8"), strings.HasSuffix(r.URL.Path, "/a1.m3u8"):
			io.WriteString(w, "#EXTM3U\n#EXT-X-TARGETDURATION:10\n#EXT-X-KEY:METHOD=AES-128,URI=\"/vod/"+key+"/k.bin\"\n"+
				"#EXT-X-MAP:URI=\"init.mp4\",BYTERANGE=\"10@0\"\n#EXTINF:10,\nseg-1.ts\n#EXTINF:10,\n"+u.URL+"/vod/"+key+"/seg-2.ts\n#EXTINF:1,\nfile:///etc/passwd\n#EXT-X-ENDLIST\n")
		case strings.HasSuffix(r.URL.Path, ".ts"):
			w.Header().Set("Content-Type", "video/MP2T")
			http.ServeContent(w, r, "", time.Time{}, strings.NewReader("0123456789"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(u.Close)
	return u
}

func (u *upstream) master() string { return u.URL + "/vod/" + key + "/master.m3u8" }

func proxyFor(u *upstream) *Proxy {
	host := strings.TrimPrefix(u.URL, "http://")
	return New(Options{Base: "/api/addons/portal/x/media/", Allow: func() string { return host }, Secret: func() string { return key }})
}

func get(p *Proxy, uid, path string, hdr ...string) *httptest.ResponseRecorder {
	u, _ := url.Parse(path)
	rest := strings.TrimPrefix(u.Path, "/api/addons/portal/x/media/")
	sid, name, _ := strings.Cut(rest, "/")
	r := httptest.NewRequest(http.MethodGet, path, nil)
	for i := 0; i+1 < len(hdr); i += 2 {
		r.Header.Set(hdr[i], hdr[i+1])
	}
	w := httptest.NewRecorder()
	p.Serve(w, r, uid, sid, name)
	return w
}

var uris = regexp.MustCompile(`(?:URI="|(?m:^))(/api/[^"\n]+)`)

func links(body string) []string {
	var out []string
	for _, m := range uris.FindAllStringSubmatch(body, -1) {
		out = append(out, m[1])
	}
	return out
}

func clean(t *testing.T, u *upstream, what, s string) {
	t.Helper()
	if strings.Contains(s, key) || strings.Contains(s, strings.TrimPrefix(u.URL, "http://")) {
		t.Errorf("%s leaks the key or the address:\n%s", what, s)
	}
}

func TestProxyRewritesEveryURI(t *testing.T) {
	u := newUpstream(t, nil)
	p := proxyFor(u)
	sid, root, err := p.Open("u1", u.master(), Choice{Audio: -1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if root != "/api/addons/portal/x/media/"+sid+"/index.m3u8" {
		t.Fatalf("root %q", root)
	}
	w := get(p, "u1", root)
	if w.Code != 200 || w.Header().Get("Content-Type") != "application/vnd.apple.mpegurl" {
		t.Fatal(w.Code, w.Body)
	}
	clean(t, u, "master", w.Body.String())
	m := links(w.Body.String())
	if len(m) != 2 {
		t.Fatalf("master links %v", m)
	}
	media := get(p, "u1", m[1])
	clean(t, u, "media", media.Body.String())
	segs := links(media.Body.String())
	if len(segs) != 4 { // key, map, two segments
		t.Fatalf("media links %v\n%s", segs, media.Body)
	}
	if strings.Contains(media.Body.String(), "file:") {
		t.Error("keeps a file: URI")
	}
	s := get(p, "u1", segs[2], "Range", "bytes=2-4")
	if s.Code != 206 || s.Body.String() != "234" || s.Header().Get("Content-Range") != "bytes 2-4/10" || s.Header().Get("Content-Type") != "video/mp2t" {
		t.Fatal(s.Code, s.Body, s.Header())
	}
	if s := get(p, "u1", segs[3]); s.Code != 200 || s.Body.String() != "0123456789" {
		t.Fatal(s.Code, s.Body)
	}
}

func TestProxyCarriesTheMediaKey(t *testing.T) {
	u := newUpstream(t, nil)
	p := proxyFor(u)
	_, root, _ := p.Open("u1", u.master(), Choice{Audio: -1}, nil)
	for _, l := range links(get(p, "u1", root+"?mk=abc").Body.String()) {
		if !strings.HasSuffix(l, "?mk=abc") {
			t.Errorf("%q", l)
		}
	}
}

func TestProxyRefs(t *testing.T) {
	u := newUpstream(t, nil)
	p := proxyFor(u)
	now := time.Now()
	p.now = func() time.Time { return now }
	sid, root, _ := p.Open("u1", u.master(), Choice{Audio: -1}, nil)
	link := links(get(p, "u1", root).Body.String())[1]
	other, _, _ := p.Open("u2", u.master(), Choice{Audio: -1}, nil)

	blob := link[strings.LastIndexByte(link, '/')+1:]
	flip := blob[:len(blob)-4] + map[bool]string{true: "AAAA", false: "BBBB"}[!strings.HasSuffix(blob, "AAAA")]
	base := "/api/addons/portal/x/media/"
	for name, c := range map[string]struct {
		uid, path string
		want      int
	}{
		"forged":                {"u1", base + sid + "/" + flip, 403},
		"rubbish":               {"u1", base + sid + "/nonsense", 403},
		"another session's ref": {"u2", base + other + "/" + blob, 403},
		"another profile":       {"u2", link, 403},
		"unknown session":       {"u1", base + "nosuch/" + blob, 410},
		"a plain URL":           {"u1", base + sid + "/" + url.PathEscape("http://example.test/x"), 403},
	} {
		if w := get(p, c.uid, c.path); w.Code != c.want {
			t.Errorf("%s: %d %s, want %d", name, w.Code, w.Body, c.want)
		}
	}
	if w := get(p, "u1", link); w.Code != 200 {
		t.Fatal(w.Code)
	}
	now = now.Add(sessionIdle + time.Minute)
	if w := get(p, "u1", link); w.Code != 410 {
		t.Errorf("an idle session: %d", w.Code)
	}
}

func TestProxySessionsAreFew(t *testing.T) {
	u := newUpstream(t, nil)
	p := proxyFor(u)
	_, first, _ := p.Open("u1", u.master(), Choice{}, nil)
	p.Open("u1", u.master(), Choice{}, nil)
	p.Open("u1", u.master(), Choice{}, nil)
	if w := get(p, "u1", first); w.Code != 410 {
		t.Errorf("a third session keeps the first: %d", w.Code)
	}
	for _, uid := range []string{"a", "b", "c", "d"} {
		p.Open(uid, u.master(), Choice{}, nil)
	}
	if _, _, err := p.Open("e", u.master(), Choice{}, nil); err != ErrBusy {
		t.Errorf("over the total: %v", err)
	}
	p.CloseAll()
	if _, _, err := p.Open("e", u.master(), Choice{}, nil); err != nil {
		t.Errorf("after CloseAll: %v", err)
	}
}

// Sessions of players that were killed do not keep other profiles out for an
// hour; one that plays is never dropped for another.
func TestProxyRestingSessionMakesRoom(t *testing.T) {
	u := newUpstream(t, nil)
	p := proxyFor(u)
	now := time.Now()
	p.now = func() time.Time { return now }
	roots := map[string]string{}
	for _, name := range []string{"a1", "a2", "b1", "b2", "c1", "c2"} {
		_, roots[name], _ = p.Open(name[:1], u.master(), Choice{}, nil)
	}
	open := func(uid string) error {
		_, _, err := p.Open(uid, u.master(), Choice{}, nil)
		return err
	}
	now = now.Add(sessionRest - time.Minute)
	if err := open("d"); err != ErrBusy {
		t.Fatalf("before a session has rested: %v", err)
	}
	// all but b1 play on; b1 is the one silent longest
	for name, root := range roots {
		if name != "b1" {
			get(p, name[:1], root)
		}
	}
	now = now.Add(2 * time.Minute)
	if err := open("d"); err != nil {
		t.Fatalf("with a resting session: %v", err)
	}
	for name, root := range roots {
		if w := get(p, name[:1], root); (w.Code == 410) != (name == "b1") {
			t.Errorf("%s: %d", name, w.Code)
		}
	}
	// a request that still runs keeps its session, however long it takes
	p.mu.Lock()
	for _, s := range p.sessions {
		s.inflight++
	}
	p.mu.Unlock()
	now = now.Add(sessionRest * 2)
	if err := open("e"); err != ErrBusy {
		t.Errorf("dropped a session that plays: %v", err)
	}
}

func TestProxyRefusesTheHomeNetwork(t *testing.T) {
	inside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("the home network was reached")
		io.WriteString(w, "secret")
	}))
	defer inside.Close()
	u := newUpstream(t, func(w http.ResponseWriter, r *http.Request) bool {
		switch {
		case strings.HasSuffix(r.URL.Path, "/redirect.m3u8"):
			http.Redirect(w, r, inside.URL+"/admin", http.StatusFound)
		case strings.HasSuffix(r.URL.Path, "/list.m3u8"):
			io.WriteString(w, "#EXTM3U\n#EXTINF:1,\n"+inside.URL+"/seg.ts\n#EXTINF:1,\nhttp://169.254.169.254/latest/x.ts\n")
		default:
			return false
		}
		return true
	})
	p := proxyFor(u)
	_, root, _ := p.Open("u1", u.URL+"/redirect.m3u8", Choice{}, nil)
	if w := get(p, "u1", root); w.Code != 502 {
		t.Errorf("redirect: %d %s", w.Code, w.Body)
	}
	if _, _, err := p.Probe(context.Background(), inside.URL+"/x.m3u8"); err == nil {
		t.Error("probe reached inside")
	}
	_, root, _ = p.Open("u1", u.URL+"/list.m3u8", Choice{}, nil)
	for _, l := range links(get(p, "u1", root).Body.String()) {
		if w := get(p, "u1", l); w.Code != 502 {
			t.Errorf("%s: %d", l, w.Code)
		} else {
			clean(t, u, "error", w.Body.String())
		}
	}
}

func TestProxyUpstreamErrors(t *testing.T) {
	code := 403
	u := newUpstream(t, func(w http.ResponseWriter, r *http.Request) bool { w.WriteHeader(code); return true })
	p := proxyFor(u)
	_, root, _ := p.Open("u1", u.master(), Choice{}, nil)
	for c, want := range map[int]int{403: 410, 404: 410, 410: 410, 500: 502, 418: 502} {
		code = c
		w := get(p, "u1", root)
		if w.Code != want {
			t.Errorf("upstream %d: %d, want %d", c, w.Code, want)
		}
		clean(t, u, "error", w.Body.String())
	}
}

func TestImageRefs(t *testing.T) {
	png := "\x89PNG\r\n\x1a\n" + strings.Repeat("x", 40)
	u := newUpstream(t, func(w http.ResponseWriter, r *http.Request) bool {
		switch r.URL.Path {
		case "/p.png":
			io.WriteString(w, png)
		case "/p.html":
			io.WriteString(w, "<html>")
		default:
			return false
		}
		return true
	})
	p := proxyFor(u)
	now := time.Now()
	p.now = func() time.Time { return now }
	ref := p.ImageRef(u.URL + "/p.png")
	if ref == "" || ref != p.ImageRef(u.URL+"/p.png") || strings.Contains(ref, "p.png") {
		t.Fatalf("ref %q", ref)
	}
	img := func(ref string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		p.ServeImage(w, httptest.NewRequest("GET", "/", nil), ref)
		return w
	}
	if w := img(ref); w.Code != 200 || w.Header().Get("Content-Type") != "image/png" || w.Body.String() != png {
		t.Fatal(w.Code, w.Header())
	}
	if w := img(p.ImageRef(u.URL + "/p.html")); w.Code != 502 {
		t.Errorf("not a picture: %d", w.Code)
	}
	if w := img(ref[:len(ref)-2] + "zz"); w.Code != 404 {
		t.Errorf("forged: %d", w.Code)
	}
	now = now.Add(3 * imageLife)
	if w := img(ref); w.Code != 404 {
		t.Errorf("expired: %d", w.Code)
	}
	for _, bad := range []string{"", "file:///etc/passwd", "javascript:x"} {
		if p.ImageRef(bad) != "" {
			t.Errorf("%q got a ref", bad)
		}
	}
}
