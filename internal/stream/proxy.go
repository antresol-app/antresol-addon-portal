package stream

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/antresol-app/antresol-addon-portal/internal/portal"
)

const (
	rootName = "index.m3u8"

	// a session ends after sessionIdle without a request, and at sessionLife
	// in any case: the player then asks to play again
	sessionIdle = time.Hour
	sessionLife = 12 * time.Hour
	perProfile  = 2
	inAll       = 6
	// sessionRest: with inAll sessions, one without a request for this long
	// makes room for a new one (a player that was killed ends none). Longer
	// than a player's buffer lasts.
	sessionRest = 15 * time.Minute

	maxPlaylist = 8 << 20
	maxImage    = 8 << 20
	rootTTL     = 30 * time.Second
	// a picture's reference stays the same for imageLife and then works for
	// one more
	imageLife = 24 * time.Hour
	// a client that takes no bytes for this long is dropped
	writeTimeout = 60 * time.Second
	readIdle     = 30 * time.Second
)

var (
	// ErrBusy: the server already relays as many streams as it will.
	ErrBusy = errors.New("too many streams")
	// ErrSource: the stream could not be read.
	ErrSource = errors.New("the source does not answer")
	// ErrFormat: the stream is not one the addon plays.
	ErrFormat = errors.New("not a playlist")
)

// Options are what a Proxy works with.
type Options struct {
	Base   string        // the client path of the sessions, ending in "/"
	Allow  func() string // see NewHTTP
	Secret func() string // what no answer may hold: the key
}

// Proxy relays streams and pictures.
type Proxy struct {
	o    Options
	http *http.Client
	seal *sealer
	now  func() time.Time

	mu       sync.Mutex
	sessions map[string]*session
}

type session struct {
	id, uid       string
	url           string
	choice        Choice
	created, last time.Time
	inflight      int
	ctx           context.Context
	cancel        context.CancelFunc
	// root is the playlist the play was resolved with, served once in place
	// of a second fetch
	root *Playlist
}

// Playlist is a playlist that was read, and the address it was read from.
type Playlist struct {
	Body []byte
	base *url.URL
}

// New is a proxy.
func New(o Options) *Proxy {
	return &Proxy{o: o, http: NewHTTP(o.Allow), seal: newSealer(), now: time.Now, sessions: map[string]*session{}}
}

// Seal makes a reference to text that only Unseal of the same scope opens:
// clients can neither read nor make one.
func (p *Proxy) Seal(scope, text string) string { return p.seal.seal("x:"+scope, text) }

// Unseal opens a reference of Seal.
func (p *Proxy) Unseal(scope, ref string) (string, bool) { return p.seal.open("x:"+scope, ref) }

// HTTP is the guarded client, for the library's requests too.
func (p *Proxy) HTTP() *http.Client { return p.http }

func (s *session) gone(now time.Time) bool {
	return now.Sub(s.created) >= sessionLife || (s.inflight == 0 && now.Sub(s.last) >= sessionIdle)
}

func (p *Proxy) drop(s *session) { // p.mu held
	s.cancel()
	delete(p.sessions, s.id)
}

// Open starts a session of profile uid for the playlist at raw, keeping what
// c says; root (from Probe) saves the first fetch. The profile's oldest
// session goes when it has two; when all profiles together have inAll, the one
// silent longest goes if it has rested for sessionRest. The answer is the session and the client
// path of its playlist.
func (p *Proxy) Open(uid, raw string, c Choice, root *Playlist) (string, string, error) {
	now := p.now()
	p.mu.Lock()
	defer p.mu.Unlock()
	var mine []*session
	for _, s := range p.sessions {
		switch {
		case s.gone(now):
			p.drop(s)
		case s.uid == uid:
			mine = append(mine, s)
		}
	}
	for len(mine) >= perProfile {
		oldest := 0
		for i, s := range mine {
			if s.created.Before(mine[oldest].created) {
				oldest = i
			}
		}
		p.drop(mine[oldest])
		mine = append(mine[:oldest], mine[oldest+1:]...)
	}
	if len(p.sessions) >= inAll {
		var resting *session
		for _, s := range p.sessions {
			if s.inflight == 0 && now.Sub(s.last) >= sessionRest && (resting == nil || s.last.Before(resting.last)) {
				resting = s
			}
		}
		if resting == nil {
			return "", "", ErrBusy
		}
		p.drop(resting)
	}
	b := make([]byte, 16)
	rand.Read(b)
	ctx, cancel := context.WithCancel(context.Background())
	s := &session{id: base64.RawURLEncoding.EncodeToString(b), uid: uid, url: raw, choice: c,
		created: now, last: now, ctx: ctx, cancel: cancel, root: root}
	p.sessions[s.id] = s
	return s.id, p.o.Base + s.id + "/" + rootName, nil
}

// Close ends uid's session (false: not theirs).
func (p *Proxy) Close(uid, sid string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.sessions[sid]
	if s == nil || s.uid != uid {
		return false
	}
	p.drop(s)
	return true
}

// CloseAll ends every session (the link changed).
func (p *Proxy) CloseAll() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, s := range p.sessions {
		p.drop(s)
	}
}

func (p *Proxy) fetch(ctx context.Context, raw string, hdr http.Header) (*http.Response, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
		return nil, ErrSource
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, ErrSource
	}
	for k, v := range hdr {
		req.Header[k] = v
	}
	req.Header.Set("User-Agent", portal.UserAgent)
	resp, err := p.http.Do(req)
	if err != nil {
		return nil, ErrSource // the error's text holds the address
	}
	return resp, nil
}

func isPlaylist(head []byte) bool {
	head = bytes.TrimPrefix(head, []byte("\xEF\xBB\xBF"))
	return bytes.HasPrefix(bytes.TrimLeft(head, " \t\r\n"), []byte("#EXTM3U"))
}

// Probe reads the playlist at raw, to see what it offers. The status is the
// source's when it answered with another one.
func (p *Proxy) Probe(ctx context.Context, raw string) (*Playlist, int, error) {
	ctx, cancel := context.WithTimeout(ctx, readIdle)
	defer cancel()
	resp, err := p.fetch(ctx, raw, nil)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, resp.StatusCode, ErrSource
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxPlaylist+1))
	if err != nil || len(b) > maxPlaylist {
		return nil, resp.StatusCode, ErrSource
	}
	if !isPlaylist(b) {
		return nil, resp.StatusCode, ErrFormat
	}
	return &Playlist{Body: b, base: resp.Request.URL}, resp.StatusCode, nil
}

// Media reads the media playlist a playlist names by uri.
func (p *Proxy) Media(ctx context.Context, of *Playlist, uri string) (*Playlist, error) {
	abs, ok := resolveURI(of.base, uri)
	if !ok {
		return nil, ErrSource
	}
	pl, _, err := p.Probe(ctx, abs)
	return pl, err
}

// Serve answers GET and HEAD <Base><sid>/<name> for profile uid.
func (p *Proxy) Serve(w http.ResponseWriter, r *http.Request, uid, sid, name string) {
	now := p.now()
	p.mu.Lock()
	s := p.sessions[sid]
	if s != nil && s.gone(now) {
		p.drop(s)
		s = nil
	}
	if s == nil {
		p.mu.Unlock()
		writeError(w, http.StatusGone, "the stream has ended")
		return
	}
	if s.uid != uid {
		p.mu.Unlock()
		writeError(w, http.StatusForbidden, "bad reference")
		return
	}
	raw, root := s.url, name == rootName
	if !root {
		var ok bool
		if raw, ok = p.seal.open(sid, name); !ok {
			p.mu.Unlock()
			writeError(w, http.StatusForbidden, "bad reference")
			return
		}
	}
	s.inflight++
	s.last = now
	var cached *Playlist
	if root && r.Method == http.MethodGet && s.root != nil && now.Sub(s.created) < rootTTL {
		cached, s.root = s.root, nil
	}
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		s.inflight--
		s.last = p.now()
		p.mu.Unlock()
	}()

	// the request ends with the session, or when the source stalls
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	defer context.AfterFunc(s.ctx, cancel)()

	if cached != nil {
		p.playlist(w, r, s, cached, root)
		return
	}
	hdr := http.Header{}
	if !root {
		if v := r.Header.Get("Range"); v != "" {
			hdr.Set("Range", v)
		}
	}
	idle := time.AfterFunc(readIdle, cancel)
	defer idle.Stop()
	resp, err := p.fetch(ctx, raw, hdr)
	if err != nil {
		if r.Context().Err() == nil {
			log.Printf("portal: stream: %v", err)
			writeError(w, http.StatusBadGateway, ErrSource.Error())
		}
		return
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK, http.StatusPartialContent:
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusGone:
		writeError(w, http.StatusGone, "the stream link has expired") // the player resolves it again
		return
	case http.StatusRequestedRangeNotSatisfiable:
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		return
	default:
		log.Printf("portal: stream: source status %d", resp.StatusCode)
		writeError(w, http.StatusBadGateway, ErrSource.Error())
		return
	}
	br := bufio.NewReaderSize(resp.Body, 32<<10)
	head, _ := br.Peek(3 * tsPacket) // enough to tell MPEG-TS
	if isPlaylist(head) {
		b, err := io.ReadAll(io.LimitReader(br, maxPlaylist+1))
		if err != nil || len(b) > maxPlaylist || resp.StatusCode != http.StatusOK {
			writeError(w, http.StatusBadGateway, ErrSource.Error())
			return
		}
		p.playlist(w, r, s, &Playlist{Body: b, base: resp.Request.URL}, root)
		return
	}
	if root {
		writeError(w, http.StatusBadGateway, ErrFormat.Error())
		return
	}
	body := io.Reader(br)
	if at, ok := rangeStart(resp.Header.Get("Content-Range")); ok && looksTS(head, at) {
		body = fixTS(br, at)
	}
	h := w.Header()
	h.Set("Content-Type", mediaType(resp.Header.Get("Content-Type")))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	if resp.ContentLength >= 0 && !resp.Uncompressed {
		h.Set("Content-Length", strconv.FormatInt(resp.ContentLength, 10))
	}
	for _, k := range []string{"Content-Range", "Accept-Ranges"} {
		if v := resp.Header.Get(k); v != "" && len(v) < 256 {
			h.Set(k, v)
		}
	}
	if resp.StatusCode == http.StatusPartialContent {
		h.Set("Accept-Ranges", "bytes")
	}
	w.WriteHeader(resp.StatusCode)
	if r.Method == http.MethodHead {
		return
	}
	rc := http.NewResponseController(w)
	defer rc.SetWriteDeadline(time.Time{})
	buf := make([]byte, 32<<10)
	for {
		idle.Reset(readIdle)
		n, err := body.Read(buf)
		idle.Stop() // a slow player is not a stalled source
		if n > 0 {
			rc.SetWriteDeadline(time.Now().Add(writeTimeout))
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			p.mu.Lock()
			s.last = p.now()
			p.mu.Unlock()
		}
		if err != nil {
			return
		}
	}
}

// playlist answers with a playlist whose URIs come back to this session.
func (p *Proxy) playlist(w http.ResponseWriter, r *http.Request, s *session, pl *Playlist, root bool) {
	body := pl.Body
	if root {
		body = Filter(body, s.choice)
	}
	q := ""
	// a player that signs in with a media key (AirPlay) needs it on every URI
	if mk := r.URL.Query().Get("mk"); mk != "" {
		q = "?mk=" + url.QueryEscape(mk)
	}
	secret := ""
	if p.o.Secret != nil {
		secret = p.o.Secret()
	}
	out := rewrite(body, pl.base, secret, func(abs string) string {
		return p.o.Base + s.id + "/" + p.seal.seal(s.id, abs) + q
	})
	h := w.Header()
	h.Set("Content-Type", "application/vnd.apple.mpegurl")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Vary", "Accept-Encoding")
	if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") && len(out) > 1024 {
		var z bytes.Buffer
		zw, _ := gzip.NewWriterLevel(&z, gzip.BestSpeed)
		zw.Write(out)
		zw.Close()
		out = z.Bytes()
		h.Set("Content-Encoding", "gzip")
	}
	h.Set("Content-Length", strconv.Itoa(len(out)))
	w.Write(out)
}

// mediaType is what a relayed body is served as: media as it is said,
// anything else as bytes, never a page or a script of this origin.
func mediaType(ct string) string {
	mt, _, err := mime.ParseMediaType(ct)
	if err == nil && (strings.HasPrefix(mt, "video/") || strings.HasPrefix(mt, "audio/")) {
		return mt
	}
	return "application/octet-stream"
}

func writeError(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

// --- pictures ---

const imageScope = "img"

// ImageRef is the reference a picture is asked by ("": not a picture's
// address).
func (p *Proxy) ImageRef(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || len(raw) > 2048 {
		return ""
	}
	day := p.now().Unix()/int64(imageLife.Seconds()) + 2
	return p.seal.seal(imageScope, strconv.FormatInt(day, 10)+" "+raw)
}

// ServeImage fetches the picture of a reference: an https page may not load
// the library's http pictures itself.
func (p *Proxy) ServeImage(w http.ResponseWriter, r *http.Request, ref string) {
	text, ok := p.seal.open(imageScope, ref)
	day, raw, ok2 := strings.Cut(text, " ")
	until, err := strconv.ParseInt(day, 10, 64)
	if !ok || !ok2 || err != nil || p.now().Unix() >= until*int64(imageLife.Seconds()) {
		writeError(w, http.StatusNotFound, "no such picture")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), readIdle)
	defer cancel()
	resp, err := p.fetch(ctx, raw, nil)
	if err != nil {
		writeError(w, http.StatusBadGateway, ErrSource.Error())
		return
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxImage+1))
	if err != nil || resp.StatusCode != http.StatusOK || len(b) > maxImage {
		writeError(w, http.StatusBadGateway, ErrSource.Error())
		return
	}
	// the type is what the bytes are, and only a picture's
	kind := http.DetectContentType(b)
	switch kind {
	case "image/jpeg", "image/png", "image/webp", "image/gif":
	default:
		writeError(w, http.StatusBadGateway, ErrSource.Error())
		return
	}
	h := w.Header()
	h.Set("Content-Type", kind)
	h.Set("Content-Length", strconv.Itoa(len(b)))
	h.Set("Cache-Control", "private, max-age=86400")
	h.Set("X-Content-Type-Options", "nosniff")
	w.Write(b)
}
