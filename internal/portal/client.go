package portal

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// UserAgent is what the library and its streams are asked with.
const UserAgent = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

// What the library is asked: at most atOnce requests at a time, each bounded
// in time and size, and answers kept for a while (it is a person's
// subscription).
const (
	atOnce    = 6
	timeout   = 15 * time.Second
	maxAnswer = 8 << 20
	maxCached = 400

	rootTTL   = time.Hour
	listTTL   = 5 * time.Minute
	searchTTL = 30 * time.Minute
	flickTTL  = 10 * time.Minute
	// errorTTL keeps a failure, so that a library that is down is not hammered.
	errorTTL = 5 * time.Second

	// The pages of the apps' catalogue are walked one after another: they
	// are kept longer and take no more than listsAtOnce of the requests.
	catalogTTL  = 10 * time.Minute
	listsAtOnce = 2
)

// The failures of a request. None of them holds the address or the key.
var (
	ErrRefused   = errors.New("the library refused the request")
	ErrNoAnswer  = errors.New("the library does not answer")
	ErrBadAnswer = errors.New("the library's answer is not understood")
)

// Client asks one library (one link). It is safe for use by many at once.
type Client struct {
	link Link
	http *http.Client
	now  func() time.Time
	sem  chan struct{}
	// FailureKept is how long a failure is answered again without asking.
	FailureKept time.Duration

	lane chan struct{} // the catalogue's own bound, within sem's

	mu    sync.Mutex
	cache map[string]*call
}

// call is a request made once: those who ask for the same meanwhile and for
// ttl after share its answer.
type call struct {
	done    chan struct{}
	body    []byte
	err     error
	expires time.Time // zero while in flight
}

// NewClient asks the library of link through hc, which decides what may be
// dialled. Redirects are not followed: one would take the key elsewhere.
func NewClient(link Link, hc *http.Client) *Client {
	c := *hc
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Client{link: link, http: &c, now: time.Now, sem: make(chan struct{}, atOnce),
		FailureKept: errorTTL,
		lane:        make(chan struct{}, listsAtOnce), cache: map[string]*call{}}
}

// Link is the library's link.
func (c *Client) Link() Link { return c.link }

// ask sends req with the key and returns the answer's body, from the cache
// when the same was asked within ttl (fresh: asks anew). The request goes on
// when its first asker leaves, for the others who wait for it.
func (c *Client) ask(ctx context.Context, req Request, ttl time.Duration, fresh bool) ([]byte, error) {
	return c.askIn(ctx, nil, req, ttl, fresh)
}

// askIn is ask whose request, if it has to be made, waits in lane first.
func (c *Client) askIn(ctx context.Context, lane chan struct{}, req Request, ttl time.Duration, fresh bool) ([]byte, error) {
	raw, err := json.Marshal(req) // keys sorted: one spelling per request
	if err != nil {
		return nil, ErrBadAnswer
	}
	key := string(raw)
	c.mu.Lock()
	cl := c.cache[key]
	stale := cl != nil && !cl.expires.IsZero() && (fresh || !c.now().Before(cl.expires))
	if cl == nil || stale {
		c.prune()
		cl = &call{done: make(chan struct{})}
		c.cache[key] = cl
		go c.run(lane, req, cl, ttl)
	}
	c.mu.Unlock()
	select {
	case <-cl.done:
		return cl.body, cl.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// prune keeps the cache bounded (c.mu held): what has expired goes, and if
// that is not enough, everything that is not in flight.
func (c *Client) prune() {
	if len(c.cache) < maxCached {
		return
	}
	now := c.now()
	for _, all := range []bool{false, true} {
		for k, cl := range c.cache {
			if !cl.expires.IsZero() && (all || now.After(cl.expires)) {
				delete(c.cache, k)
			}
		}
		if len(c.cache) < maxCached/2 {
			return
		}
	}
}

func (c *Client) run(lane chan struct{}, req Request, cl *call, ttl time.Duration) {
	if lane != nil {
		// each one ahead is bounded by timeout, so this ends
		lane <- struct{}{}
		defer func() { <-lane }()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*timeout)
	defer cancel()
	select {
	case c.sem <- struct{}{}:
		cl.body, cl.err = c.send(ctx, req)
		<-c.sem
	case <-ctx.Done():
		cl.err = ErrNoAnswer
	}
	c.mu.Lock()
	if cl.err != nil {
		ttl = c.FailureKept
	}
	cl.expires = c.now().Add(ttl)
	c.mu.Unlock()
	close(cl.done)
}

func (c *Client) send(ctx context.Context, req Request) ([]byte, error) {
	body := map[string]any{}
	for k, v := range req {
		body[k] = v
	}
	body["key"] = c.link.Key
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, ErrBadAnswer
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, c.link.URL, bytes.NewReader(raw))
	if err != nil {
		return nil, ErrNoAnswer
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("User-Agent", UserAgent)
	resp, err := c.http.Do(r)
	if err != nil {
		return nil, ErrNoAnswer // the error's text holds the address
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return nil, ErrRefused
	case resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests:
		return nil, ErrNoAnswer
	case resp.StatusCode != http.StatusOK:
		return nil, bad("status " + strconv.Itoa(resp.StatusCode))
	}
	out, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer+1))
	if err != nil {
		return nil, ErrNoAnswer
	}
	if len(out) > maxAnswer {
		return nil, bad("too long")
	}
	var head struct {
		Type any `json:"type"`
	}
	if err := json.Unmarshal(out, &head); err != nil {
		return nil, unread(out, err)
	}
	// a refusal comes with status 200: {"type":"error", …}
	if head.Type == typeError {
		return nil, ErrRefused
	}
	return out, nil
}

func (c *Client) answer(ctx context.Context, req Request, ttl time.Duration) (answer, error) {
	return parse(c.ask(ctx, req, ttl, false))
}

// maxStub bounds an answer that may be a page past the end of a list.
const maxStub = 512

// stub is an answer that is short, closed and no JSON: a list may answer so for
// a page past its last one.
type stub struct{ error }

func (s stub) Unwrap() error { return s.error }

// unread is the error of an answer that is no JSON: where it breaks, and the
// one character there.
func unread(out []byte, err error) error {
	why := kindOf(out) + " of " + strconv.Itoa(len(out)) + " bytes, does not read"
	var syntax *json.SyntaxError
	if !errors.As(err, &syntax) {
		return bad(why)
	}
	e := bad(why + " at " + strconv.FormatInt(syntax.Offset, 10) + ": " + syntax.Error())
	text := bytes.TrimSpace(out)
	if len(text) <= maxStub && kindOf(text) == "object" && text[len(text)-1] == '}' {
		return stub{e}
	}
	return e
}

// page is the list in the answer to req; past the first page a stub is its end.
func page(req Request, a answer, err error) (List, error) {
	var s stub
	if errors.As(err, &s) && num(req["offset"]) > 0 {
		return List{Items: []Item{}, Odd: s.Error()}, nil
	}
	if err != nil {
		return List{}, err
	}
	return listOf(a), nil
}

// bad is ErrBadAnswer with what is wrong with it: never a word of the answer.
func bad(why string) error { return fmt.Errorf("%w (%s)", ErrBadAnswer, why) }

// shape says which of a list's fields an answer has, and of what kind.
func shape(raw []byte) string {
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return kindOf(raw)
	}
	var out []string
	for _, k := range []string{"type", "items", "count", "controls"} {
		kind := "missing"
		if v, ok := m[k]; ok {
			kind = kindOf(v)
		}
		out = append(out, k+" "+kind)
	}
	return strings.Join(out, ", ")
}

// parse is the outer shape of what ask returns.
func parse(raw []byte, err error) (answer, error) {
	if err != nil {
		return answer{}, err
	}
	var a answer
	if err := json.Unmarshal(raw, &a); err != nil {
		return answer{}, bad(shape(raw))
	}
	// an answer of another shape altogether; one that is a list may be empty
	if a.Items == nil && a.Type == "" {
		return answer{}, bad(shape(raw))
	}
	return a, nil
}

// Root is the library's sections and filters.
func (c *Client) Root(ctx context.Context) (Root, error) {
	a, err := c.answer(ctx, Request{}, rootTTL)
	if err != nil {
		return Root{}, err
	}
	if a.Type != typeRoot {
		return Root{}, ErrBadAnswer
	}
	return rootOf(a), nil
}

// Check asks the front page anew, for the settings page.
func (c *Client) Check(ctx context.Context) (Root, error) {
	c.mu.Lock()
	if cl := c.cache["{}"]; cl != nil && !cl.expires.IsZero() {
		delete(c.cache, "{}")
	}
	c.mu.Unlock()
	return c.Root(ctx)
}

// List is the page a request names.
func (c *Client) List(ctx context.Context, req Request) (List, error) {
	a, err := c.answer(ctx, req, listTTL)
	return page(req, a, err)
}

// CatalogPage is List for the apps' catalogue.
func (c *Client) CatalogPage(ctx context.Context, req Request) (List, error) {
	a, err := parse(c.askIn(ctx, c.lane, req, catalogTTL, false))
	return page(req, a, err)
}

// Search is the titles that the library finds for query.
func (c *Client) Search(ctx context.Context, query, cursor string) (List, error) {
	a, err := c.answer(ctx, Request{"cmd": "search", "query": query}.Page(cursor), searchTTL)
	if err != nil {
		return List{}, err
	}
	return listOf(a), nil
}

// Flick is one film or season; fresh asks past the cache (a stream that no
// longer plays).
func (c *Client) Flick(ctx context.Context, fid int64, fresh bool) (Flick, error) {
	raw, err := c.ask(ctx, Request{"cmd": "flick", "fid": fid}, flickTTL, fresh)
	if err != nil {
		return Flick{}, err
	}
	f, ok := flickOf(raw)
	if !ok {
		return Flick{}, ErrBadAnswer
	}
	f.FID = fid
	return f, nil
}
