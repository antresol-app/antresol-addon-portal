package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/antresol-app/antresol/addonkit"
)

// The playlists of the offers tests, by the film's (or season's) id and the
// episode's number: a plain 1080p entry, a 4K one in HDR, and a wide one that
// says nothing but its sizes.
const (
	plainMaster = `#EXTM3U
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="a",NAME="Дубляж",LANGUAGE="rus",DEFAULT=YES,URI="a1.m3u8"
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="a",NAME="Original",LANGUAGE="en",DEFAULT=NO,URI="a2.m3u8"
#EXT-X-STREAM-INF:BANDWIDTH=6500000,AVERAGE-BANDWIDTH=5000000,RESOLUTION=1920x800,CODECS="avc1.640028,mp4a.40.2",VIDEO-RANGE=SDR,AUDIO="a"
v1080.m3u8
#EXT-X-STREAM-INF:BANDWIDTH=2400000,RESOLUTION=1280x720,CODECS="avc1.64001f,mp4a.40.2",AUDIO="a"
v720.m3u8
`
	uhdMaster = `#EXTM3U
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="a",NAME="Русский",LANGUAGE="ru",DEFAULT=YES,URI="a1.m3u8"
#EXT-X-STREAM-INF:BANDWIDTH=18000000,RESOLUTION=3840x2160,CODECS="hvc1.2.4.L150.90,ec-3",VIDEO-RANGE=PQ,AUDIO="a"
v2160.m3u8
#EXT-X-STREAM-INF:BANDWIDTH=5000000,RESOLUTION=1920x1080,CODECS="avc1.640028,mp4a.40.2",AUDIO="a"
v1080.m3u8
`
)

// offersLibrary counts the playlists read and, with delay set, holds them.
type offersLibrary struct {
	mu     sync.Mutex
	read   map[string]int // "102/0/master.m3u8"
	delay  time.Duration
	master map[string]string // by "fid/episode"
}

func (o *offersLibrary) count(name string) int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.read[name]
}

func (o *offersLibrary) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.Split(r.URL.Path, "/") // /vod/key/fid/episode/name
		if len(p) != 6 || p[1] != "vod" {
			next.ServeHTTP(w, r)
			return
		}
		o.mu.Lock()
		o.read[strings.Join(p[3:], "/")]++
		delay, master := o.delay, o.master[p[3]+"/"+p[4]]
		o.mu.Unlock()
		if p[5] == "master.m3u8" {
			time.Sleep(delay)
			if master != "" {
				io.WriteString(w, master)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func offersWorld(t *testing.T, offerWait time.Duration) (*world, *offersLibrary) {
	t.Helper()
	lib := &offersLibrary{read: map[string]int{}, master: map[string]string{"101/0": plainMaster, "102/0": uhdMaster}}
	return newWorldOver(t, lib.wrap, offerWait).linked(), lib
}

// hook calls ways.offers as the server does; false: 204.
func (w *world) hook(user, body string) (addonkit.OffersAnswer, bool) {
	w.t.Helper()
	m := &addonkit.HookMux{}
	m.Handle("ways.offers", w.api.Offers)
	r := httptest.NewRequest("POST", "/hooks/ways.offers", strings.NewReader(body))
	r.Header.Set(addonkit.UserHeader, user)
	rec := httptest.NewRecorder()
	m.ServeHTTP(rec, r)
	out := rec.Body.String()
	if strings.Contains(out, "fake0key") || strings.Contains(out, strings.TrimPrefix(w.srv.URL, "http://")) {
		w.t.Errorf("the offers hold the key or the address: %s", out)
	}
	var a addonkit.OffersAnswer
	switch rec.Code {
	case http.StatusNoContent:
		return a, false
	case http.StatusOK:
		if err := json.Unmarshal(rec.Body.Bytes(), &a); err != nil {
			w.t.Fatal(err, out)
		}
		return a, true
	}
	w.t.Fatalf("ways.offers: %d %s", rec.Code, out)
	return a, false
}

// found asks until the lookup has ended.
func (w *world) found(user, body string) []addonkit.Offer {
	w.t.Helper()
	w.hook(user, body)
	w.api.WaitOffers()
	a, _ := w.hook(user, body)
	if a.More {
		w.t.Fatal("still looking")
	}
	return a.Offers
}

func (w *world) files() map[string]string {
	w.t.Helper()
	out := map[string]string{}
	names, err := filepath.Glob(filepath.Join(w.dir, "*"))
	if err != nil {
		w.t.Fatal(err)
	}
	for _, n := range names {
		b, err := os.ReadFile(n)
		if err != nil {
			w.t.Fatal(err)
		}
		out[filepath.Base(n)] = string(b)
	}
	return out
}

const film = `{"kind":"movie","tmdbId":1,"caps":{},"langs":["ru"]}`

func TestOffers_Film(t *testing.T) {
	w, lib := offersWorld(t, 0)
	before := w.files()
	got := w.found(adult, film)
	want := []addonkit.Offer{
		{Way: "watch", Ref: "f:102", Height: 2160, Codec: "hevc", HDR: true, TS: true, BitrateKbps: 18000, Voice: "Русский", VoiceLang: "ru", Start: "now"},
		// the 4K entry goes first, as among the title's versions: its 1080p
		// stands for the class, and the plain entry gives the 720p
		{Way: "watch", Ref: "f:102@1080", Height: 1080, Codec: "h264", BitrateKbps: 5000, Voice: "Русский", VoiceLang: "ru", Start: "now"},
		{Way: "watch", Ref: "f:101@720", Height: 720, Codec: "h264", BitrateKbps: 2400, Voice: "Дубляж", VoiceLang: "ru", Start: "now"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("offers:\n%+v", got)
	}
	// only playlists, each once: the media one only for the HEVC picture
	if lib.count("101/0/master.m3u8") != 1 || lib.count("102/0/master.m3u8") != 1 || lib.count("102/0/v2160.m3u8") != 1 ||
		lib.count("101/0/v1080.m3u8") != 0 || lib.count("101/0/seg-1.ts") != 0 {
		t.Errorf("read: %v", lib.read)
	}
	// asking changes nothing
	if after := w.files(); !mapsEqual(before, after) {
		t.Errorf("asking wrote: %v", after)
	}
	if n := len(w.api.plays); n != 0 {
		t.Errorf("%d sessions", n)
	}
}

func mapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// Each offer's way and ref go into x/app/run as they are, and the stream holds
// no picture above the offer's.
func TestOffers_Run(t *testing.T) {
	w, _ := offersWorld(t, 0)
	master := func(ref, extra string) (string, string) {
		t.Helper()
		out := ask[struct {
			Play struct{ URL, Ref string }
		}](w, adult, "POST", "/api/app/run", `{"way":"watch","kind":"movie","tmdbId":1,"ref":"`+ref+`"`+extra+`}`)
		code, body := w.do(adult, "GET", local(out.Play.URL), "")
		if code != 200 {
			t.Fatal(code, body)
		}
		return body, out.Play.Ref
	}
	for _, o := range w.found(adult, film) {
		body, again := master(o.Ref, "")
		if again != o.Ref {
			t.Errorf("%s: the ref that plays it again is %s", o.Ref, again)
		}
		has := func(h string) bool { return strings.Contains(body, "x"+h+",") }
		switch o.Ref {
		case "f:102":
			if !has("2160") || !has("1080") {
				t.Errorf("%s: %s", o.Ref, body)
			}
		case "f:102@1080":
			if has("2160") || !has("1080") {
				t.Errorf("%s: %s", o.Ref, body)
			}
		case "f:101@720":
			if strings.Contains(body, "x800,") || !has("720") {
				t.Errorf("%s: %s", o.Ref, body)
			}
		}
	}
	// the lower of the ref's and the player's limits
	if body, _ := master("f:102@1080", `,"maxHeight":2160`); strings.Contains(body, "x2160,") {
		t.Errorf("the ref's limit: %s", body)
	}
	if body, _ := master("f:102", `,"maxHeight":1080`); strings.Contains(body, "x2160,") {
		t.Errorf("the player's limit: %s", body)
	}
	for _, bad := range []string{"f:101@0", "f:101@x", "f:101@9999", "s:301@720"} {
		if code, _ := w.do(adult, "POST", "/api/app/run", `{"way":"watch","kind":"movie","tmdbId":1,"ref":"`+bad+`"}`); code != 400 {
			t.Errorf("%s: %d", bad, code)
		}
	}
}

func TestOffers_Nothing(t *testing.T) {
	w, lib := offersWorld(t, 0)
	for _, body := range []string{
		`{"kind":"movie","tmdbId":3}`,                         // not in the library
		`{"kind":"movie","tmdbId":2}`,                         // another year
		`{"kind":"series","tmdbId":4,"season":1,"episode":9}`, // no such episode
		`{"kind":"music","tmdbId":1}`,
	} {
		if got := w.found(adult, body); len(got) != 0 {
			t.Errorf("%s: %+v", body, got)
		}
		if _, ok := w.hook(adult, body); ok {
			t.Errorf("%s: want 204", body)
		}
	}
	for name, user := range map[string]string{"kid": kid, "age limit": limited, "nobody": ""} {
		if _, ok := w.hook(user, film); ok {
			t.Errorf("%s: offers", name)
		}
	}
	if len(lib.read) != 0 {
		t.Errorf("read: %v", lib.read)
	}
	if _, ok := newWorld(t).hook(adult, film); ok {
		t.Error("offers with no link")
	}
}

// A slow library: the answer comes with what there is and «more», the lookup
// goes on, and the next question is answered from what it kept. Questions asked
// meanwhile join it.
func TestOffers_Slow(t *testing.T) {
	w, lib := offersWorld(t, 100*time.Millisecond)
	lib.delay = 400 * time.Millisecond
	start := time.Now()
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if a, ok := w.hook(adult, film); !ok || !a.More || len(a.Offers) != 0 {
				t.Errorf("first: %+v %v", a, ok)
			}
		})
	}
	wg.Wait()
	if took := time.Since(start); took > 350*time.Millisecond {
		t.Errorf("took %v", took)
	}
	time.Sleep(400 * time.Millisecond) // one version is read, the other is not
	if a, _ := w.hook(adult, film); !a.More || len(a.Offers) == 0 {
		t.Errorf("part way: %+v", a)
	}
	w.api.WaitOffers()
	a, _ := w.hook(adult, film)
	if a.More || len(a.Offers) != 3 {
		t.Errorf("kept: %+v", a)
	}
	if lib.count("101/0/master.m3u8") != 1 || lib.count("102/0/master.m3u8") != 1 {
		t.Errorf("one lookup: %v", lib.read)
	}
}

func TestOffers_Series(t *testing.T) {
	w, _ := offersWorld(t, 0)
	refs := func(body string) string {
		var out []string
		for _, o := range w.found(adult, body) {
			out = append(out, o.Ref)
		}
		return strings.Join(out, " ")
	}
	if got := refs(`{"kind":"series","tmdbId":4,"season":1,"episode":2}`); got != "e:301:30102 e:301:30102@480" {
		t.Fatal(got)
	}
	// no episode named: the first one until one was watched, then the next
	const whole = `{"kind":"series","tmdbId":4}`
	if got := refs(whole); got != "e:301:30101 e:301:30101@480" {
		t.Fatal(got)
	}
	code, body := w.do(adult, "PUT", "/api/progress", `{"fid":301,"episode":30102,"positionMs":99,"durationMs":100}`)
	if code != 204 {
		t.Fatal(code, body)
	}
	w.api.mu.Lock()
	clear(w.api.offers) // as after offerTTL
	w.api.mu.Unlock()
	if got := refs(whole); got != "e:301:30103 e:301:30103@480" {
		t.Fatal(got)
	}
}

// «Качество вне дома» is the offers' limit too, and the version last watched
// comes first among equals.
func TestOffers_Viewer(t *testing.T) {
	w, lib := offersWorld(t, 0)
	lib.master["101/0"] = uhdMaster
	remote := `{"id":2,"uid":"bbbb","name":"B","lang":"ru","maxHeight":1080}`
	got := w.found(remote, film)
	if len(got) != 1 || got[0].Ref != "f:102@1080" || got[0].Height != 1080 {
		t.Fatalf("remote: %+v", got)
	}
	if got := w.found(adult, film); got[0].Ref != "f:102" {
		t.Fatalf("at home: %+v", got)
	}
	if code, body := w.do(adult, "PUT", "/api/progress", `{"fid":101,"positionMs":1,"durationMs":100}`); code != 204 {
		t.Fatal(code, body)
	}
	if got := w.found(adult, film); got[0].Ref != "f:101" {
		t.Fatalf("last watched: %+v", got)
	}
}

// The playlist is believed over the library's HDR mark, which is a hint only
// when it says yes and the playlist says nothing.
func TestOffers_HDR(t *testing.T) {
	const silent = "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=900000,RESOLUTION=1920x1080\nv.m3u8\n"
	const sdr = "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=900000,RESOLUTION=1920x1080,VIDEO-RANGE=SDR\nv.m3u8\n"
	const p5 = "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=900000,RESOLUTION=3840x2160,CODECS=\"dvh1.05.06\",VIDEO-RANGE=PQ\nv.m3u8\n"
	const p8 = "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=900000,RESOLUTION=3840x2160,CODECS=\"hvc1.2.4.L150\",SUPPLEMENTAL-CODECS=\"dvh1.08.06/db1p\",VIDEO-RANGE=PQ\nv.m3u8\n"
	for _, c := range []struct {
		name, playlist string
		fid            string
		hdr, dv        bool
	}{
		// 104 is marked HDR by the library
		{"marked, not said", silent, "104", true, false},
		{"marked, said SDR", sdr, "104", false, false},
		{"not marked, not said", silent, "101", false, false},
		{"Dolby Vision 5", p5, "101", false, true},
		{"Dolby Vision 8", p8, "101", true, true},
	} {
		w, lib := offersWorld(t, 0)
		lib.master[c.fid+"/0"] = c.playlist
		id := "1"
		if c.fid == "104" {
			w.api.cfg.Titles = titles{"movie:1": {Kind: "movie", Year: 2021, Titles: []string{"Очень длинное название фильма, которое не помещается в одну строку на телефоне"}}}
		}
		got := w.found(adult, `{"kind":"movie","tmdbId":`+id+`}`)
		at := slices.IndexFunc(got, func(o addonkit.Offer) bool { return o.Ref == "f:"+c.fid })
		if at < 0 {
			at = slices.IndexFunc(got, func(o addonkit.Offer) bool { return strings.HasPrefix(o.Ref, "f:"+c.fid+"@") })
		}
		if at < 0 || got[at].HDR != c.hdr || got[at].DV != c.dv {
			t.Errorf("%s: %+v", c.name, got)
		}
	}
}
