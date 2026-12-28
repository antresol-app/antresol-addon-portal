package api

import (
	"context"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/antresol-app/antresol-addon-portal/internal/portal"
)

func filmOf(year int, name string) portal.Want {
	return portal.Want{Kind: "movie", Titles: []string{name}, Year: year}
}

func showOf(year int, name string) portal.Want {
	return portal.Want{Kind: "series", Titles: []string{name}, Year: year, Seasons: map[int]int{1: year}}
}

// partTitles is known and what the metadata says of the one-part entries.
var partTitles = func() titles {
	out := maps.Clone(known)
	out["movie:11"] = filmOf(2008, "Клад за рифом")
	out["movie:12"] = filmOf(1980, "Барон из подвала") // a year off the library's
	out["series:13"] = showOf(2020, "Вечер на крыше")
	return out
}()

// partsWorld is a linked world whose library has the one-part entries.
func partsWorld(t *testing.T, wrap func(http.Handler) http.Handler) (*world, *meta) {
	t.Helper()
	if wrap == nil {
		wrap = func(h http.Handler) http.Handler { return h }
	}
	w := newWorldOver(t, wrap, 0)
	w.fake.Parts = true
	w.linked()
	m := &meta{titles: partTitles}
	w.api.cfg.Titles = m
	return w, m
}

// every is all a list's pages hold, the calls made one after another with the
// verdicts left to end in between when settle is set.
func (w *world) every(kind, genre string, settle bool) []string {
	w.t.Helper()
	got, cursor := []string{}, ""
	for range 50 {
		p := w.items(kind, genre, "", cursor)
		got = append(got, refs(p)...)
		if cursor = p.Cursor; cursor == "" {
			return got
		}
		if settle {
			w.api.WaitOffers()
		}
	}
	w.t.Fatal("no end", got)
	return nil
}

func times(refs []string, ref string) int {
	n := 0
	for _, r := range refs {
		if r == ref {
			n++
		}
	}
	return n
}

func TestOnePartVerdict(t *testing.T) {
	const name = "Клад за рифом" // the library's year of it: 2008
	for label, c := range map[string]struct {
		known titles
		film  bool
		// the searches of the metadata and the requests of the library
		asked, calls int
	}{
		"a film of its year":               {titles{"movie:1": filmOf(2008, name)}, true, 1, 1},
		"a film a year off":                {titles{"movie:1": filmOf(2009, name)}, true, 4, 1},
		"a series of its year is nearer":   {titles{"movie:1": filmOf(2009, name), "series:2": showOf(2008, name)}, false, 4, 1},
		"a series a year off is not":       {titles{"movie:1": filmOf(2009, name), "series:2": showOf(2007, name)}, true, 4, 1},
		"a series no nearer than the film": {titles{"movie:1": filmOf(2008, name), "series:2": showOf(2008, name)}, true, 1, 1},
		"a series only":                    {titles{"series:2": showOf(2008, name)}, false, 3, 0},
		"a film of another year":           {titles{"movie:1": filmOf(2011, name)}, false, 3, 0},
		"a film of another name":           {titles{"movie:1": filmOf(2008, name+" 2")}, false, 3, 0},
	} {
		w, m := partsWorld(t, nil)
		m.titles = c.known
		calls := w.fake.Calls.Load()
		item := portal.Item{Type: "multistream", FID: 401, Title: name, Year: 2008}
		film, sure := w.api.isFilm(context.Background(), w.api.client.Load(), item)
		if film != c.film || !sure {
			t.Errorf("%s: %v %v", label, film, sure)
		}
		if a, n := m.asked.Load(), w.fake.Calls.Load()-calls; int(a) != c.asked || int(n) != c.calls {
			t.Errorf("%s: %d searches, %d requests", label, a, n)
		}
	}
}

func TestOnePartNeedsOneEpisodeAndNoSeason(t *testing.T) {
	two := func(body map[string]any) any {
		if body["cmd"] != "flick" || body["fid"] != float64(401) {
			return nil
		}
		e := func(fid int) any {
			return map[string]any{"type": "stream", "fid": fid, "title": "Серия", "url": "http://x"}
		}
		return map[string]any{"type": "multistream", "fid": 401, "title": "Клад за рифом", "year": 2008, "items": []any{e(1), e(2)}}
	}
	w := oddWorld(t, two)
	w.api.cfg.Titles = partTitles
	item := portal.Item{Type: "multistream", FID: 401, Title: "Клад за рифом", Year: 2008}
	if film, sure := w.api.isFilm(context.Background(), w.api.client.Load(), item); film || !sure {
		t.Error("two episodes:", film, sure)
	}
	// a season the title names is one, whatever the metadata has
	w, m := partsWorld(t, nil)
	m.titles = titles{"movie:1": filmOf(2022, "Долгая зима")}
	if code, out := w.do(adult, "POST", "/api/app/catalog/open", `{"kind":"movie","ref":"t:310"}`); code != 404 {
		t.Error(code, out)
	}
	if got := w.every("movie", w.genre("Комедии"), false); slices.Contains(got, "t:310") {
		t.Error(got)
	}
}

func TestOnePartFilmsInAGenre(t *testing.T) {
	w, m := partsWorld(t, nil)
	comedy := w.genre("Комедии")
	films := w.items("movie", comedy, "", "")
	if got := refs(films); len(got) != 18 || !slices.Equal(got[16:], []string{"t:401", "t:402"}) || films.Cursor != "" {
		t.Fatal(got, films.Cursor)
	}
	if x := films.Items[16]; x.Title != "Клад за рифом" || x.Year != 2008 {
		t.Errorf("%+v", x)
	}
	if got := refs(w.items("series", comedy, "", "")); !slices.Equal(got, []string{"t:403", "t:310"}) {
		t.Fatal(got)
	}
	// without a genre nothing is judged
	if got := refs(w.items("series", "", "", "")); !slices.Equal(got, []string{"t:302", "t:310"}) {
		t.Fatal(got)
	}

	// the verdicts are kept, a day at least
	w.api.WaitOffers()
	asked, calls := m.asked.Load(), w.fake.Calls.Load()
	w.items("movie", comedy, "", "")
	w.items("series", comedy, "", "")
	if m.asked.Load() != asked || w.fake.Calls.Load() != calls {
		t.Error("not kept:", m.asked.Load()-asked, w.fake.Calls.Load()-calls)
	}
	if len(w.api.checks) != 3 {
		t.Error(len(w.api.checks))
	}
	for k, v := range w.api.checks {
		if time.Until(v.until) < 23*time.Hour {
			t.Error(k.fid, v.until)
		}
	}
	w.api.WaitOffers() // the page read ahead
	w.linked()
	if len(w.api.checks) != 0 {
		t.Error("kept across links")
	}
}

// Without the metadata an entry stays what its type says, and it is soon asked
// about again.
func TestOnePartWithoutMetadata(t *testing.T) {
	w, m := partsWorld(t, nil)
	comedy := w.genre("Комедии") // the genres' names are kept
	m.down.Store(true)
	if got := w.every("series", comedy, false); !slices.Equal(got, []string{"t:401", "t:402", "t:403", "t:310"}) {
		t.Fatal(got)
	}
	if got := w.every("movie", comedy, false); slices.Contains(got, "t:401") || len(got) != 16 {
		t.Fatal(got)
	}
	for _, v := range w.api.checks {
		if v.known || time.Until(v.until) > missTTL {
			t.Error(v.known, v.until)
		}
	}
	// opened as a film all the same: not known is not «a series»
	if got := w.open("movie", "t:401"); got != (openedAs{Way: "watch", Ref: "t:401"}) {
		t.Errorf("%+v", got)
	}
	if len(w.api.opened) != 0 {
		t.Error("a failure was kept")
	}
}

func TestOnePartFilmOpensAndPlays(t *testing.T) {
	w, _ := partsWorld(t, nil)
	if got := w.open("movie", "t:401"); got != (openedAs{TMDBID: 11}) {
		t.Fatalf("%+v", got)
	}
	if got := w.open("movie", "t:402"); got != (openedAs{TMDBID: 12}) {
		t.Fatalf("%+v", got)
	}
	if got := w.open("series", "t:403"); got != (openedAs{TMDBID: 13}) {
		t.Fatalf("%+v", got)
	}
	if code, out := w.do(adult, "POST", "/api/app/catalog/open", `{"kind":"movie","ref":"t:403"}`); code != 404 {
		t.Fatal(code, out)
	}
	// one shown among the series before its verdict still opens there
	if got := w.open("series", "t:401"); got != (openedAs{Way: "watch", Ref: "t:401"}) {
		t.Fatalf("%+v", got)
	}

	// the title's page has it, and so does an entry with no title
	for _, body := range []string{`{"way":"watch","kind":"movie","tmdbId":11}`, `{"way":"watch","kind":"movie","ref":"t:401"}`} {
		if s := w.step(body); !slices.Equal(rowRefs(s), []string{"f:401"}) || !s.Rows[0].Final {
			t.Fatalf("%s: %+v", body, s)
		}
	}
	m := get[struct {
		Found bool
		FID   int64
	}](w, adult, "/api/match?kind=movie&tmdbId=11")
	if !m.Found || m.FID != 401 {
		t.Fatalf("%+v", m)
	}
	offers := w.found(adult, `{"kind":"movie","tmdbId":11}`)
	if len(offers) == 0 || offers[0].Ref != "f:401" {
		t.Fatalf("%+v", offers)
	}

	// it plays its one episode, and the place is the film's
	type run struct{ Play playResult }
	r := ask[run](w, adult, "POST", "/api/app/run", `{"way":"watch","kind":"movie","tmdbId":11,"ref":"f:401"}`)
	if r.Play.Session == "" || r.Play.Ref != "f:401" {
		t.Fatalf("%+v", r)
	}
	if code, out := w.do(adult, "PUT", "/api/app/progress", `{"session":"`+r.Play.Session+`","way":"watch","positionMs":40000,"durationMs":100000}`); code != 204 {
		t.Fatal(code, out)
	}
	e, ok := w.store.Get("bbbb", w.api.hostPort(), 401, 0)
	if !ok || e.PositionMs != 40000 || e.Season != 0 || e.Number != 0 {
		t.Fatalf("%+v %v", e, ok)
	}
	if q := ask[run](w, adult, "POST", "/api/app/run", `{"way":"watch","kind":"movie","tmdbId":11,"quick":true}`); q.Play.Ref != "f:401" || q.Play.StartSec != 40 {
		t.Fatalf("%+v", q.Play)
	}

	// the web page
	title := get[titleAnswer](w, adult, "/api/title?fid=401&follow=1")
	if title.Type != "movie" || title.FID != 401 || len(title.Episodes) != 0 || len(title.Seasons) != 0 ||
		title.Position == nil || title.Position.PositionMs != 40000 {
		t.Fatalf("%+v", title)
	}
	if p := ask[playResult](w, adult, "POST", "/api/play", `{"fid":401}`); p.Session == "" {
		t.Fatal(p)
	}
	if code, out := w.do(adult, "PUT", "/api/progress", `{"fid":401,"positionMs":50000,"durationMs":100000}`); code != 204 {
		t.Fatal(code, out)
	}

	// a real series of one episode is one still, and needs its episode named
	title = get[titleAnswer](w, adult, "/api/title?fid=403")
	if title.Type != "series" || len(title.Episodes) != 1 {
		t.Fatalf("%+v", title)
	}
	if s := w.step(`{"way":"watch","kind":"series","tmdbId":13}`); !slices.Equal(rowRefs(s), []string{"e:403:40301"}) {
		t.Fatalf("%+v", s)
	}
}

// A slow library: a genre's list answers soon with what it has, and every entry
// comes once, on a later page if need be.
func TestOnePartSlowLibrary(t *testing.T) {
	var now, most atomic.Int32
	w, _ := partsWorld(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/" {
				raw, _ := io.ReadAll(r.Body)
				r.Body = io.NopCloser(strings.NewReader(string(raw)))
				if strings.Contains(string(raw), `"flick"`) {
					n := now.Add(1)
					defer now.Add(-1)
					for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
					}
				}
			}
			next.ServeHTTP(rw, r)
		})
	})
	comedy := w.genre("Комедии")
	w.fake.Slow.Store(int64(500 * time.Millisecond))
	w.api.soon = 100 * time.Millisecond

	start := time.Now()
	first := w.items("movie", comedy, "", "")
	if took := time.Since(start); took > 400*time.Millisecond {
		t.Error("first cards after", took)
	}
	if len(first.Items) != 16 || first.Cursor == "" {
		t.Fatal(refs(first), first.Cursor)
	}
	// with nothing else to show, the next one waits for the verdict
	next := w.items("movie", comedy, "", first.Cursor)
	if got := refs(next); len(got) == 0 || got[0] != "t:401" {
		t.Fatal(got)
	}
	w.api.WaitOffers()
	all := append(refs(first), w.every("movie", comedy, true)[16:]...)
	if len(all) != 18 || times(all, "t:401") != 1 || times(all, "t:402") != 1 {
		t.Fatal(all)
	}
	if m := most.Load(); m < 2 || m > checksAtOnce {
		t.Error("titles asked at a time:", m)
	}

	w.linked() // forgets the verdicts, not the fake's slowness
	if got := w.every("series", comedy, false); !slices.Equal(got, []string{"t:403", "t:310"}) {
		t.Fatal(got)
	}
}

// The budget runs out before a verdict: the series' list shows the entry as its
// type says, the films' list keeps its place for it.
func TestOnePartBudgetRunsOut(t *testing.T) {
	w, _ := partsWorld(t, nil)
	comedy := w.genre("Комедии")
	w.fake.Slow.Store(int64(500 * time.Millisecond))
	w.api.soon, w.api.budget = 20*time.Millisecond, 100*time.Millisecond

	series := w.items("series", comedy, "", "")
	if got := refs(series); !slices.Equal(got, []string{"t:401"}) || series.Cursor == "" {
		t.Fatal(got, series.Cursor)
	}
	films := w.items("movie", comedy, "", "")
	for range 3 { // the films before it, then nothing until the verdict is there
		if films.Cursor == "" || slices.Contains(refs(films), "t:401") {
			t.Fatal(refs(films), films.Cursor)
		}
		films = w.items("movie", comedy, "", films.Cursor)
		if len(films.Items) > 0 {
			break
		}
		w.api.WaitOffers()
	}
	if got := refs(films); len(got) == 0 || got[0] != "t:401" {
		t.Fatal(got)
	}
	w.api.WaitOffers()
	// the series' list goes on after the entry it showed: none twice, none lost
	rest := refs(series)
	for cursor, n := series.Cursor, 0; cursor != ""; n++ {
		if n > 10 {
			t.Fatal("no end", rest)
		}
		p := w.items("series", comedy, "", cursor)
		rest, cursor = append(rest, refs(p)...), p.Cursor
		w.api.WaitOffers()
	}
	if !slices.Equal(rest, []string{"t:401", "t:403", "t:310"}) {
		t.Fatal(rest)
	}
}

// After a restart the verdicts are there: nobody is asked again.
func TestOnePartVerdictsAreKept(t *testing.T) {
	w, m := partsWorld(t, nil)
	comedy := w.genre("Комедии")
	want := w.every("series", comedy, true)
	w.api.WaitOffers()

	w.api.mu.Lock()
	clear(w.api.checks)
	w.api.mu.Unlock()
	asked := m.asked.Load()
	if got := w.every("series", comedy, true); !slices.Equal(got, want) {
		t.Fatal(got, want)
	}
	if n := m.asked.Load() - asked; n != 0 {
		t.Error("the metadata was asked again:", n)
	}
}

// Slow metadata: a page's entries are judged side by side.
func TestOnePartSearchesSideBySide(t *testing.T) {
	w, m := partsWorld(t, nil)
	slow := &slowMeta{meta: m}
	w.api.cfg.Titles = slow
	items := make([]portal.Item, 12)
	for i := range items {
		items[i] = portal.Item{Type: "multistream", FID: int64(9000 + i), Title: "Nobody", Year: 1990}
	}
	w.api.checkNext(t.Context(), w.api.client.Load(), items)
	w.api.WaitOffers()
	if n := slow.most.Load(); n != searchesAtOnce {
		t.Error("asked at a time:", n)
	}
}

type slowMeta struct {
	*meta
	now, most atomic.Int32
}

func (m *slowMeta) Search(ctx context.Context, kind, query string, year int) ([]portal.Candidate, bool, error) {
	n := m.now.Add(1)
	defer m.now.Add(-1)
	for x := m.most.Load(); n > x && !m.most.CompareAndSwap(x, n); x = m.most.Load() {
	}
	time.Sleep(20 * time.Millisecond)
	return m.meta.Search(ctx, kind, query, year)
}
