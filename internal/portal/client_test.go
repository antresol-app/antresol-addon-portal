package portal

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fake struct {
	*httptest.Server
	mu    sync.Mutex
	calls []map[string]any
}

// serve answers every POST with what answer gives for the decoded body.
func serve(t *testing.T, answer func(body map[string]any) (int, string)) (*fake, *Client) {
	t.Helper()
	f := &fake{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Errorf("body: %v", err)
		}
		f.mu.Lock()
		f.calls = append(f.calls, body)
		f.mu.Unlock()
		code, out := answer(body)
		w.WriteHeader(code)
		io.WriteString(w, out)
	}))
	t.Cleanup(f.Close)
	l, err := ParseLink("portal::[key:SECRETKEY]" + f.URL + "/api/v1/")
	if err != nil {
		t.Fatal(err)
	}
	return f, NewClient(l, f.Server.Client())
}

func (f *fake) count() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.calls) }

const rootJSON = `{"type":"videoportal","url":"http://elsewhere.test/","request":{"key":"SECRETKEY"},
"items":[{"type":"category","title":"Фильмы","request":{"cmd":"flicks","fid":1,"offset":0,"limit":0}},
 {"type":"category","title":"Сериалы","request":{"cmd":"flicks","fid":"2","offset":0,"limit":0,"vc":1}},
 {"type":"stream","title":"not a category"},
 {"type":"category","title":"no request"}, 7, null],
"controls":{"search":{"request":{"cmd":"search","query":"{USERINPUT}"}},
 "filters":[{"type":"enum","title":"Год","items":[{"title":"2020","request":{"filter":"on","years":"2020"}},
   {"title":"bad","request":{"key":"x","cmd":"y","deep":{"a":1}}}]},{"type":"enum","title":"Жанр","items":[]}]}}`

func TestRoot(t *testing.T) {
	f, c := serve(t, func(map[string]any) (int, string) { return 200, rootJSON })
	root, err := c.Root(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(root.Categories) != 2 || root.Categories[0].ID != 1 || root.Categories[1].ID != 2 || root.Categories[1].Title != "Сериалы" {
		t.Fatalf("categories: %+v", root.Categories)
	}
	if len(root.Filters) != 1 || root.Filters[0].Title != "Год" || len(root.Filters[0].Options) != 1 {
		t.Fatalf("filters: %+v", root.Filters)
	}
	if f.calls[0]["key"] != "SECRETKEY" || len(f.calls[0]) != 1 {
		t.Fatalf("body: %v", f.calls[0])
	}
	// cached
	if _, err := c.Root(context.Background()); err != nil || f.count() != 1 {
		t.Fatalf("not cached: %d %v", f.count(), err)
	}
}

func TestListTakesOddTypesAndNext(t *testing.T) {
	f, c := serve(t, func(map[string]any) (int, string) {
		return 200, `{"type":"category","count":"40","items":[
		{"type":"stream","title":"Один","fid":"11","year":"2001","duration":"90","agelimit":"16","rating_imdb":"7.5",
		 "4k":1,"hdr":"false","fhd":true,"img":"http://img.test/a.jpg","url":"http://v.test/a/master.m3u8","description":5},
		{"type":"multistream","title":"Два. Сезон 1.","fid":12,"year":null,"duration":{},"img":false},
		{"type":"stream","title":"no id"},
		{"type":"weird","title":"x","fid":13},
		"rubbish", {"fid":14},
		{"type":"next","title":"next","request":{"offset":2,"limit":20}}]}`
	})
	l, err := c.List(context.Background(), Request{"cmd": "flicks", "fid": 1, "offset": 0, "limit": 0})
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Items) != 2 || l.Count != 40 || l.Next != "2.20" {
		t.Fatalf("%d items, count %d, next %q", len(l.Items), l.Count, l.Next)
	}
	a := l.Items[0]
	if a.FID != 11 || a.Year != 2001 || a.Duration != 90 || a.Age != 16 || a.RatingIMDb != 7.5 || !a.UHD || a.HDR || !a.FHD || a.Description != "5" {
		t.Fatalf("%+v", a)
	}
	if b := l.Items[1]; !b.Multi() || b.Year != 0 || b.Duration != 0 || b.Img != "" {
		t.Fatalf("%+v", b)
	}
	// the next page: the same request with the cursor's offset and limit
	if _, err := c.List(context.Background(), Request{"cmd": "flicks", "fid": 1, "offset": 0, "limit": 0}.Page(l.Next)); err != nil {
		t.Fatal(err)
	}
	if f.calls[1]["offset"] != float64(2) || f.calls[1]["limit"] != float64(20) || f.calls[1]["cmd"] != "flicks" {
		t.Fatalf("%v", f.calls[1])
	}
}

func TestPageCursorRefusesRubbish(t *testing.T) {
	base := Request{"cmd": "flicks", "offset": 0, "limit": 0}
	for _, cur := range []string{"", "x", "-1", "1.x", "1.2.3", "99999999999999999999"} {
		if got := base.Page(cur); got["offset"] != 0 || got["limit"] != 0 {
			t.Errorf("%q: %v", cur, got)
		}
	}
}

func TestSearchSendsTheQuery(t *testing.T) {
	f, c := serve(t, func(map[string]any) (int, string) { return 200, `{"type":"category","items":[]}` })
	if _, err := c.Search(context.Background(), "маяк", ""); err != nil {
		t.Fatal(err)
	}
	if f.calls[0]["cmd"] != "search" || f.calls[0]["query"] != "маяк" {
		t.Fatalf("%v", f.calls[0])
	}
}

func TestFlick(t *testing.T) {
	_, c := serve(t, func(b map[string]any) (int, string) {
		if b["fid"] == float64(5) {
			return 200, `{"type":"multistream","title":"Шоу. Сезон 2.","fid":5,"year":2010,"items":[
			{"type":"stream","title":"Серия 1","fid":51,"url":"http://v.test/e1/master.m3u8"},
			{"type":"stream","title":"Серия 2","fid":52},{"type":"stream","title":"без номера","fid":53,"url":"http://v.test/e3/master.m3u8"}]}`
		}
		return 200, `{"type":"stream","title":"Кино","fid":6,"url":"http://v.test/m/master.m3u8","audio":[{"index":1}]}`
	})
	s, err := c.Flick(context.Background(), 5, false)
	if err != nil {
		t.Fatal(err)
	}
	if !s.Multi() || len(s.Episodes) != 2 || s.Episodes[0].FID != 51 || s.Episodes[0].URL == "" || s.Episodes[1].FID != 53 {
		t.Fatalf("%+v", s)
	}
	m, err := c.Flick(context.Background(), 6, false)
	if err != nil || m.Multi() || m.URL != "http://v.test/m/master.m3u8" {
		t.Fatalf("%+v %v", m, err)
	}
}

func TestErrors(t *testing.T) {
	for name, c := range map[string]struct {
		code int
		body string
		want error
	}{
		"refused key":   {200, `{"type":"error","description":"subscription required"}`, ErrRefused},
		"forbidden":     {403, ``, ErrRefused},
		"server error":  {500, `oops`, ErrNoAnswer},
		"not json":      {200, `<html>`, ErrBadAnswer},
		"other shape":   {200, `{"hello":1}`, ErrBadAnswer},
		"redirect":      {302, ``, ErrBadAnswer},
		"too large":     {200, `{"type":"videoportal","items":[` + strings.Repeat(" ", maxAnswer) + `]}`, ErrBadAnswer},
		"method failed": {405, ``, ErrBadAnswer},
	} {
		_, cl := serve(t, func(map[string]any) (int, string) { return c.code, c.body })
		_, err := cl.Root(context.Background())
		if !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
		if err != nil && strings.Contains(err.Error(), "SECRET") {
			t.Errorf("%s: the error holds the key: %v", name, err)
		}
	}
}

func TestNoAnswerHidesTheAddress(t *testing.T) {
	f, c := serve(t, func(map[string]any) (int, string) { return 200, rootJSON })
	f.Close()
	_, err := c.Root(context.Background())
	if !errors.Is(err, ErrNoAnswer) || strings.Contains(err.Error(), "127.0.0.1") {
		t.Fatalf("%v", err)
	}
}

func TestFewRequestsAtOnceAndOneForTheSame(t *testing.T) {
	var now, max atomic.Int32
	release := make(chan struct{})
	f, c := serve(t, func(map[string]any) (int, string) {
		n := now.Add(1)
		for {
			m := max.Load()
			if n <= m || max.CompareAndSwap(m, n) {
				break
			}
		}
		<-release
		now.Add(-1)
		return 200, `{"type":"category","items":[]}`
	})
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c.Search(context.Background(), []string{"a", "b", "c", "d", "e", "f"}[i%6], "")
		}()
	}
	time.Sleep(200 * time.Millisecond)
	close(release)
	wg.Wait()
	if max.Load() > atOnce {
		t.Errorf("%d requests at once", max.Load())
	}
	if f.count() != 6 {
		t.Errorf("%d requests for 6 searches", f.count())
	}
}

// A page with nothing in its list's place is an empty one, and numbered rows
// are a list; an answer that is no list says what is wrong, without its words.
func TestOddLists(t *testing.T) {
	const row = `{"type":"stream","title":"Слово","fid":11}`
	for body, want := range map[string]int{
		`{"type":"category","items":null}`:                               0,
		`{"type":"category"}`:                                            0,
		`{"type":"category","items":false}`:                              0,
		`{"type":"category","items":{}}`:                                 0,
		`{"type":"category","items":{"10":` + row + `,"2":` + row + `}}`: 2,
	} {
		_, c := serve(t, func(map[string]any) (int, string) { return 200, body })
		l, err := c.List(context.Background(), Request{"cmd": "flicks"})
		if err != nil || len(l.Items) != want || l.Next != "" {
			t.Errorf("%s: %v %v", body, l, err)
		}
	}
	for body, why := range map[string]string{
		`<b>Слово</b>{"type":"category"}`:     "not JSON of 36 bytes",
		`{"type":"category","items":"Слово"}`: "type text, items text, count missing",
		`{"слово":1}`:                         "type missing, items missing",
		`["Слово"]`:                           "array of",
	} {
		_, c := serve(t, func(map[string]any) (int, string) { return 200, body })
		_, err := c.List(context.Background(), Request{"cmd": "flicks"})
		if !errors.Is(err, ErrBadAnswer) || !strings.Contains(err.Error(), why) || strings.Contains(strings.ToLower(err.Error()), "слово") {
			t.Errorf("%s: %v", body, err)
		}
	}
	_, c := serve(t, func(map[string]any) (int, string) { return 404, "" })
	if _, err := c.List(context.Background(), Request{"cmd": "flicks"}); err == nil || !strings.Contains(err.Error(), "status 404") {
		t.Error(err)
	}
}

// A short closed answer that is no JSON ends a list after its first page; on
// the first page, or cut short, it is a failure. Where it breaks is said.
func TestAStubEndsAList(t *testing.T) {
	for _, c := range []struct {
		body   string
		offset int
		ends   bool
	}{
		{`{"type":"category","title":"Слово","count":,"items":[]}`, 30, true},
		{`{"type":"category","title":"Слово","count":,"items":[]}`, 0, false},
		{`{"type":"category","title":"Слово","items":[{"type":`, 30, false},
		{`<html>{}</html>`, 30, false},
		{`{"count":,"x":"` + strings.Repeat("а", maxStub) + `"}`, 30, false},
	} {
		_, cl := serve(t, func(map[string]any) (int, string) { return 200, c.body })
		for name, ask := range map[string]func(context.Context, Request) (List, error){"list": cl.List, "catalogue": cl.CatalogPage} {
			l, err := ask(context.Background(), Request{"cmd": "flicks"}.Page(strconv.Itoa(c.offset)))
			why := l.Odd
			if err != nil {
				why = err.Error()
			}
			if (err == nil) != c.ends || (err != nil && !errors.Is(err, ErrBadAnswer)) || len(l.Items) > 0 || l.Next != "" ||
				!strings.Contains(why, "does not read at ") || strings.Contains(why, "Слово") {
				t.Errorf("%s %+v: %+v %v", name, c, l, err)
			}
		}
	}
}
