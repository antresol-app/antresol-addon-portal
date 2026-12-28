package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/antresol-app/antresol-addon-portal/internal/portal"
)

// Search and Genres make known the server's metadata for the catalogue too.
func (t titles) Search(_ context.Context, kind, query string, year int) ([]portal.Candidate, bool, error) {
	var out []portal.Candidate
	for key, w := range t {
		k, id, _ := strings.Cut(key, ":")
		n, _ := strconv.Atoi(id)
		if k == kind && (year == 0 || year == w.Year) &&
			slices.ContainsFunc(w.Titles, func(x string) bool { return strings.Contains(portal.Key(x), portal.Key(query)) }) {
			out = append(out, portal.Candidate{ID: n, Titles: w.Titles, Year: w.Year})
		}
	}
	return out, true, nil
}

func (titles) Genres(_ context.Context, kind, lang string) ([]string, error) {
	switch {
	case lang != "ru-RU":
		return []string{"Drama", "Comedy", "Science Fiction", "Western"}, nil
	case kind == "series":
		return []string{"Боевик и Приключения", "драма", "комедия", "НФ и Фэнтези"}, nil
	}
	return []string{"боевик", "драма", "комедия", "фантастика"}, nil
}

// meta counts what the metadata is asked and can fail.
type meta struct {
	titles
	asked atomic.Int32
	down  atomic.Bool
}

func (m *meta) Want(ctx context.Context, kind string, id int) (portal.Want, error) {
	m.asked.Add(1)
	if m.down.Load() {
		return portal.Want{}, io.EOF
	}
	return m.titles.Want(ctx, kind, id)
}

func (m *meta) Search(ctx context.Context, kind, query string, year int) ([]portal.Candidate, bool, error) {
	m.asked.Add(1)
	if m.down.Load() {
		return nil, false, io.EOF
	}
	return m.titles.Search(ctx, kind, query, year)
}

func (m *meta) Genres(ctx context.Context, kind, lang string) ([]string, error) {
	m.asked.Add(1)
	if m.down.Load() {
		return nil, io.EOF
	}
	return m.titles.Genres(ctx, kind, lang)
}

// odd is a library that answers some requests its own way; nil: as the fake.
type odd func(body map[string]any) any

func oddWorld(t *testing.T, o odd) *world {
	t.Helper()
	return newWorldOver(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/" {
				raw, _ := io.ReadAll(r.Body)
				r.Body = io.NopCloser(bytes.NewReader(raw))
				var body map[string]any
				if json.Unmarshal(raw, &body) == nil {
					if a := o(body); a != nil {
						json.NewEncoder(w).Encode(a)
						return
					}
				}
			}
			next.ServeHTTP(w, r)
		})
	}, 0).linked()
}

// pagesOf answers the section fid with the given pages of entries.
func pagesOf(fid int, pages ...[]any) odd {
	return func(body map[string]any) any {
		if body["cmd"] != "flicks" || body["fid"] != float64(fid) {
			return nil
		}
		at, _ := body["offset"].(float64)
		n := int(at)
		if n >= len(pages) {
			return map[string]any{"type": "category", "items": []any{}}
		}
		items := slices.Clone(pages[n])
		if n+1 < len(pages) {
			items = append(items, map[string]any{"type": "next", "request": map[string]any{"offset": n + 1}})
		}
		return map[string]any{"type": "category", "items": items, "count": 40}
	}
}

func seasonEntry(fid int, title string, year int) any {
	return map[string]any{"type": "multistream", "fid": fid, "title": title, "year": year}
}

type grid struct {
	Items  []catalogItem `json:"items"`
	Cursor string        `json:"cursor"`
}

const itemsPath = "/api/app/catalog/items?kind="

func (w *world) items(kind, genre, order, cursor string) grid {
	w.t.Helper()
	q := url.Values{}
	for k, v := range map[string]string{"genre": genre, "sort": order, "cursor": cursor} {
		if v != "" {
			q.Set(k, v)
		}
	}
	return get[grid](w, adult, itemsPath+kind+"&"+q.Encode())
}

func refs(g grid) []string {
	out := []string{}
	for _, x := range g.Items {
		out = append(out, x.Ref)
	}
	return out
}

type shelves struct {
	Genres []choice `json:"genres"`
	Sorts  []choice `json:"sorts"`
}

func (w *world) shelves(kind string) shelves {
	w.t.Helper()
	return get[shelves](w, adult, "/api/app/catalog?kind="+kind)
}

func (w *world) genre(label string) string {
	w.t.Helper()
	s := w.shelves("movie")
	for _, g := range s.Genres {
		if g.Label == label {
			return g.ID
		}
	}
	w.t.Fatal("no genre", label, s.Genres)
	return ""
}

func labels(c []choice) string {
	var s []string
	for _, x := range c {
		s = append(s, x.Label)
	}
	return strings.Join(s, ",")
}

func TestCatalogIsOffered(t *testing.T) {
	w := newWorld(t).linked()
	for user, label := range map[string]string{adult: "Провайдер", englishUser: "Provider"} {
		a := get[struct {
			Catalog struct {
				Label string
				Kinds []string
			}
		}](w, user, "/api/app")
		if a.Catalog.Label != label || !slices.Equal(a.Catalog.Kinds, []string{"movie", "series"}) {
			t.Errorf("%+v", a.Catalog)
		}
	}
}

func TestCatalogGenresAndSorts(t *testing.T) {
	w := newWorld(t).linked()
	for _, kind := range []string{"movie", "series"} {
		s := w.shelves(kind)
		// the genre group, not the years; every choice of it
		if labels(s.Genres) != "Драмы,Комедии,Фантастика,Биографии" {
			t.Errorf("%s: genres %q", kind, labels(s.Genres))
		}
		// one section holds the kind: nothing to sort by
		if s.Sorts == nil || len(s.Sorts) != 0 {
			t.Errorf("%s: sorts %+v", kind, s.Sorts)
		}
	}
	if code, out := w.do(adult, "GET", "/api/app/catalog?kind=music", ""); code != 400 {
		t.Error(code, out)
	}
}

func TestCatalogSortsAreSections(t *testing.T) {
	w := newWorld(t)
	w.fake.New = true
	w.linked()
	movies, series := w.shelves("movie"), w.shelves("series")
	// the main section of the kind first, though the library lists the new one first
	if labels(movies.Sorts) != "Фильмы,Новинки" || labels(series.Sorts) != "Сериалы,Новинки" {
		t.Fatalf("%q %q", labels(movies.Sorts), labels(series.Sorts))
	}
	newest := movies.Sorts[1].ID
	if got := refs(w.items("movie", "", newest, "")); !slices.Equal(got, []string{"t:101", "t:102", "t:103"}) {
		t.Error(got)
	}
	if got := refs(w.items("series", "", newest, "")); !slices.Equal(got, []string{"t:302"}) {
		t.Error(got)
	}
	if got := w.items("movie", "", "", ""); got.Items[0].Ref != "t:101" || len(got.Items) != 30 {
		t.Error(refs(got))
	}
	// a filter runs over the whole library: no sort works with a genre, so
	// none is named for it and one sent all the same is ignored
	if _, out := w.do(adult, "GET", "/api/app/catalog?kind=movie", ""); strings.Contains(out, "genreSorts") {
		t.Error(out)
	}
	drama := w.genre("Драмы")
	plain := w.items("movie", drama, "", "")
	for _, order := range []string{newest, "c99", "rating"} {
		if got := w.items("movie", drama, order, ""); !slices.Equal(refs(got), refs(plain)) {
			t.Error(order, refs(got))
		}
	}
}

func TestCatalogItems(t *testing.T) {
	w := newWorld(t).linked()
	p := w.items("movie", "", "", "")
	if len(p.Items) != 30 || p.Cursor == "" {
		t.Fatalf("%d %q", len(p.Items), p.Cursor)
	}
	x := p.Items[1]
	if x.Ref != "t:102" || x.Title != "Маяк на краю" || x.Year != 1999 || !slices.Equal(x.Badges, []string{"4K"}) ||
		!strings.HasPrefix(x.Poster, "/api/addons/portal/x/img/") {
		t.Fatalf("%+v", x)
	}
	if code, body := w.do(adult, "GET", local(x.Poster), ""); code != 200 || !strings.HasPrefix(body, "\xff\xd8") {
		t.Fatal("poster", code)
	}
	// the cursor stops inside a library page and goes on from there to the end
	q := w.items("movie", "", "", p.Cursor)
	if !slices.Equal(refs(q), []string{"t:227", "t:228", "t:229", "t:230"}) || q.Cursor != "" {
		t.Fatalf("%v %q", refs(q), q.Cursor)
	}
	// seasons are one title, with its first season's year
	s := w.items("series", "", "", "")
	if !slices.Equal(refs(s), []string{"t:302", "t:310"}) || s.Cursor != "" || s.Items[0].Title != "Северный ветер" ||
		s.Items[0].Year != 2010 || s.Items[0].Badges != nil {
		t.Fatalf("%+v %q", s.Items, s.Cursor)
	}
}

func TestCatalogGenreOfMixedKinds(t *testing.T) {
	w := newWorld(t).linked()
	comedy := w.genre("Комедии")
	m := w.items("movie", comedy, "", "")
	if len(m.Items) != 16 || m.Cursor != "" || m.Items[0].Ref != "t:104" || slices.Contains(refs(m), "t:310") {
		t.Fatalf("%v %q", refs(m), m.Cursor)
	}
	// the series comes after every film of the genre
	s := w.items("series", comedy, "", "")
	if !slices.Equal(refs(s), []string{"t:310"}) || s.Cursor != "" {
		t.Fatalf("%v %q", refs(s), s.Cursor)
	}
	if e := w.items("series", w.genre("Фантастика"), "", ""); e.Items == nil || len(e.Items) != 0 || e.Cursor != "" {
		t.Fatalf("%+v", e)
	}
}

func TestCatalogEmptyPagesGoOn(t *testing.T) {
	w := newWorld(t)
	w.fake.PerPage = 1
	w.linked()
	drama := w.genre("Драмы") // 18 films, then both seasons of one series
	cursor, calls := "", 0
	var got []string
	for {
		before := w.fake.Calls.Load()
		p := w.items("series", drama, "", cursor)
		calls++
		if n := w.fake.Calls.Load() - before; n > catalogRequests+1 { // and the page read ahead
			t.Fatal("requests in one call:", n)
		}
		if calls == 1 && (len(p.Items) != 0 || p.Cursor == "") {
			t.Fatalf("%+v", p)
		}
		got = append(got, refs(p)...)
		if cursor = p.Cursor; cursor == "" {
			break
		}
		if calls > 10 {
			t.Fatal("no end")
		}
	}
	if calls != 4 || !slices.Equal(got, []string{"t:302"}) {
		t.Fatal(calls, got)
	}
}

func TestCatalogSeriesShownOnce(t *testing.T) {
	// a season of one series on either side of a call's request limit, and
	// folders, which are no titles
	folder := map[string]any{"type": "category", "title": "Подборка", "request": map[string]any{"cmd": "flicks", "fid": 9}}
	w := oddWorld(t, pagesOf(2,
		[]any{folder, seasonEntry(401, "Река. Сезон 2.", 2002)}, []any{}, []any{folder}, []any{}, []any{},
		[]any{seasonEntry(402, "Река. Сезон 1.", 2001), seasonEntry(403, "Гора. Сезон 1.", 2005)}))
	a := w.items("series", "", "", "")
	if !slices.Equal(refs(a), []string{"t:401"}) || a.Cursor == "" {
		t.Fatalf("%v", refs(a))
	}
	b := w.items("series", "", "", a.Cursor)
	if !slices.Equal(refs(b), []string{"t:403"}) || b.Cursor != "" {
		t.Fatalf("%v %q", refs(b), b.Cursor)
	}
}

func TestCatalogBadQuestions(t *testing.T) {
	w := newWorld(t).linked()
	drama := w.genre("Драмы")
	p := w.items("movie", "", "", "")
	before := w.fake.Calls.Load()
	for _, path := range []string{
		"", "music", "movie&genre=g000000000000", "movie&genre=1.0", "movie&sort=c99", "movie&sort=1", "movie&sort=c01",
		"movie&cursor=12", "movie&cursor=!!!", "movie&cursor=" + strings.Repeat("A", 5000),
		"movie&cursor=" + p.Cursor[:len(p.Cursor)-2],
		// a cursor of another question
		"series&cursor=" + p.Cursor, "movie&genre=" + drama + "&cursor=" + p.Cursor, "movie&sort=c1&cursor=" + p.Cursor,
	} {
		if code, out := w.do(adult, "GET", itemsPath+path, ""); code != 400 {
			t.Errorf("%.60s: %d %s", path, code, out)
		}
	}
	if w.fake.Calls.Load() != before {
		t.Error("a bad question reached the library")
	}
}

func TestCatalogLibraryFails(t *testing.T) {
	var broken atomic.Bool
	page := pagesOf(2, []any{seasonEntry(401, "Река. Сезон 1.", 2001)}, []any{})
	w := oddWorld(t, func(body map[string]any) any {
		if broken.Load() && body["offset"] == float64(1) {
			return map[string]any{"type": "error"}
		}
		return page(body)
	})
	broken.Store(true)
	// what was found is answered, and the cursor stays at the page that failed
	a := w.items("series", "", "", "")
	if !slices.Equal(refs(a), []string{"t:401"}) || a.Cursor == "" {
		t.Fatalf("%v %q", refs(a), a.Cursor)
	}
	// nothing to show: an error, not an empty page to ask again and again
	if code, out := w.do(adult, "GET", itemsPath+"series&cursor="+url.QueryEscape(a.Cursor), ""); code != 502 {
		t.Fatal(code, out)
	}
}

func TestCatalogPagesAreKeptAndJoined(t *testing.T) {
	var lists, now, most atomic.Int32
	w := oddWorld(t, func(body map[string]any) any {
		if body["cmd"] == nil && body["filter"] == nil {
			return nil
		}
		lists.Add(1)
		n := now.Add(1)
		for {
			m := most.Load()
			if n <= m || most.CompareAndSwap(m, n) {
				break
			}
		}
		time.Sleep(30 * time.Millisecond)
		now.Add(-1)
		return nil
	})
	together := func(paths ...string) {
		var wg sync.WaitGroup
		for _, p := range paths {
			wg.Go(func() {
				if code, out := w.do(adult, "GET", p, ""); code != 200 {
					t.Error(code, out)
				}
			})
		}
		wg.Wait()
	}
	movies := itemsPath + "movie"
	together(movies, movies, movies, movies)
	// the two sections' first pages (to tell what each holds), then the films' other two
	if n := lists.Load(); n != 4 {
		t.Fatal("equal calls are not joined:", n)
	}
	together(movies, itemsPath+"series")
	if n := lists.Load(); n != 4 {
		t.Fatal("pages are not kept:", n)
	}
	drama, comedy := w.genre("Драмы"), w.genre("Комедии")
	together(movies+"&genre="+drama, movies+"&genre="+comedy, movies+"&genre="+w.genre("Фантастика"), movies+"&genre="+w.genre("Биографии"))
	if m := most.Load(); m > 2 {
		t.Fatal("requests at a time:", m)
	}
}

func TestGenresNeedTheMetadata(t *testing.T) {
	w := newWorld(t).linked()
	m := &meta{titles: known}
	m.down.Store(true)
	w.api.cfg.Titles = m
	if s := w.shelves("movie"); s.Genres == nil || len(s.Genres) != 0 {
		t.Fatal(s.Genres)
	}
	m.down.Store(false) // not kept as «none»
	if s := w.shelves("movie"); len(s.Genres) != 4 {
		t.Fatal(s.Genres)
	}
	n := m.asked.Load()
	w.shelves("series")
	if m.asked.Load() != n {
		t.Error("genre names are not kept")
	}
}

func TestGenreGroup(t *testing.T) {
	group := func(names ...string) portal.Filter {
		f := portal.Filter{Title: "x"}
		for _, n := range names {
			f.Options = append(f.Options, portal.FilterOption{Title: n, Request: portal.Request{"v": n}})
		}
		return f
	}
	w := newWorld(t)
	years := group("2020", "2019", "1990-1999")
	for name, c := range map[string]struct {
		filters []portal.Filter
		want    int
	}{
		"none":                    {nil, -1},
		"years":                   {[]portal.Filter{years}, -1},
		"plurals":                 {[]portal.Filter{years, group("Боевики", "Комедии", "Спорт")}, 1},
		"english":                 {[]portal.Filter{group("Dramas", "Comedy")}, 0},
		"one genre is not enough": {[]portal.Filter{group("Комедии", "Концерты")}, -1},
		"mostly something else":   {[]portal.Filter{group("Драмы", "Комедии", "a", "b", "c", "d", "e")}, -1},
		"the fuller one":          {[]portal.Filter{group("Драмы", "Комедии"), group("Драмы", "Комедии", "Боевики")}, 1},
	} {
		if got := w.api.genreGroup(context.Background(), portal.Root{Filters: c.filters}); got != c.want {
			t.Errorf("%s: %d, want %d", name, got, c.want)
		}
	}
	for _, p := range [][2]string{{"комиксы", "комедия"}, {"детский", "детектив"}, {"история", "исторические"}, {"мир", "миры"}} {
		if alike(p[0], p[1]) {
			t.Error("alike:", p)
		}
	}
}

type openedAs struct {
	TMDBID int    `json:"tmdbId"`
	Way    string `json:"way"`
	Ref    string `json:"ref"`
}

func (w *world) open(kind, ref string) openedAs {
	w.t.Helper()
	return ask[openedAs](w, adult, "POST", "/api/app/catalog/open", `{"kind":"`+kind+`","ref":"`+ref+`"}`)
}

func (w *world) step(body string) appStep {
	w.t.Helper()
	return ask[appStep](w, adult, "POST", "/api/app/step", body)
}

func rowRefs(s appStep) []string {
	out := []string{}
	for _, r := range s.Rows {
		out = append(out, r.Ref)
	}
	return out
}

func TestOpenFindsTheTitle(t *testing.T) {
	w := newWorld(t).linked()
	for _, c := range []struct {
		kind, ref string
		id        int
		again     []string // the rows of the title's step by that id
	}{
		{"movie", "t:101", 1, []string{"f:102", "f:101"}},
		{"movie", "t:102", 1, []string{"f:102", "f:101"}},
		{"series", "t:301", 4, []string{"s:301", "s:302"}},
		{"series", "t:302", 4, []string{"s:301", "s:302"}}, // a later season
	} {
		got := w.open(c.kind, c.ref)
		if got != (openedAs{TMDBID: c.id}) {
			t.Errorf("%s: %+v, want %d", c.ref, got, c.id)
			continue
		}
		// the reverse: the title page's own match finds this entry
		s := w.step(`{"way":"watch","kind":"` + c.kind + `","tmdbId":` + strconv.Itoa(got.TMDBID) + `}`)
		if !slices.Equal(rowRefs(s), c.again) {
			t.Errorf("%s: the title has %v", c.ref, rowRefs(s))
		}
	}
}

func TestOpenWithoutATitle(t *testing.T) {
	w := newWorld(t).linked()
	film := w.open("movie", "t:103")
	if film != (openedAs{Way: "watch", Ref: "t:103"}) {
		t.Fatalf("%+v", film)
	}
	// the step sheet takes the ref, with no tmdbId, and its row plays
	s := w.step(`{"way":"watch","kind":"movie","ref":"t:103"}`)
	if len(s.Rows) != 1 || s.Rows[0].Ref != "f:103" || !s.Rows[0].Final {
		t.Fatalf("%+v", s)
	}
	p := ask[struct{ Play playResult }](w, adult, "POST", "/api/app/run", `{"way":"watch","kind":"movie","ref":"f:103"}`)
	if p.Play.Session == "" {
		t.Fatal(p)
	}
	// a film's versions
	if s = w.step(`{"way":"watch","kind":"movie","ref":"t:102"}`); !slices.Equal(rowRefs(s), []string{"f:102", "f:101"}) {
		t.Fatalf("%+v", s)
	}
	// a series of one season goes to its episodes, of more to its seasons
	if s = w.step(`{"way":"watch","kind":"series","ref":"t:310"}`); !slices.Equal(rowRefs(s), []string{"e:310:31001", "e:310:31002"}) {
		t.Fatalf("%+v", s)
	}
	if s = w.step(`{"way":"watch","kind":"series","ref":"t:302"}`); !slices.Equal(rowRefs(s), []string{"s:301", "s:302"}) {
		t.Fatalf("%+v", s)
	}
	if s = w.step(`{"way":"watch","kind":"series","ref":"s:302"}`); len(s.Rows) != 3 {
		t.Fatalf("%+v", s)
	}
	for body, want := range map[string]int{
		`{"way":"watch","kind":"movie","ref":"t:302"}`:   404,
		`{"way":"watch","kind":"movie","ref":"t:101@7"}`: 400,
		`{"way":"watch","kind":"movie"}`:                 400,
	} {
		if code, out := w.do(adult, "POST", "/api/app/step", body); code != want {
			t.Error(body, code, out)
		}
	}
	for _, body := range []string{`{"way":"watch","kind":"movie","ref":"t:101"}`, `{"way":"watch","kind":"movie","quick":true}`} {
		if code, out := w.do(adult, "POST", "/api/app/run", body); code != 400 {
			t.Error(body, code, out)
		}
	}
	for body, want := range map[string]int{
		`{"kind":"movie","ref":"f:101"}`: 400, `{"kind":"movie","ref":"t:x"}`: 400, `{"kind":"movie","ref":""}`: 400,
		`{"kind":"tv","ref":"t:101"}`: 400, `{"kind":"series","ref":"t:101"}`: 404, `{"kind":"movie","ref":"t:999"}`: 502, `nonsense`: 400,
	} {
		if code, out := w.do(adult, "POST", "/api/app/catalog/open", body); code != want {
			t.Error(body, code, out)
		}
	}
}

func TestOpenTakesOnlyASureTitle(t *testing.T) {
	film := func(year int, names ...string) portal.Want {
		return portal.Want{Kind: "movie", Titles: names, Year: year}
	}
	show := func(year, second int, names ...string) portal.Want {
		return portal.Want{Kind: "series", Titles: names, Year: year, Seasons: map[int]int{1: year, 2: second}}
	}
	for name, c := range map[string]struct {
		kind, ref string
		known     titles
		want      int
	}{
		"a year off":              {"movie", "t:103", titles{"movie:7": film(2016, "Тихая гавань")}, 7},
		"two years off":           {"movie", "t:103", titles{"movie:7": film(2017, "Тихая гавань")}, 0},
		"the original title":      {"movie", "t:103", titles{"movie:7": film(2015, "Quiet Harbour", "Тихая гавань")}, 7},
		"a longer name":           {"movie", "t:103", titles{"movie:7": film(2015, "Тихая гавань 2")}, 0},
		"two of a name and year":  {"movie", "t:103", titles{"movie:7": film(2015, "Тихая гавань"), "movie:8": film(2015, "Тихая гавань")}, 0},
		"one each side":           {"movie", "t:103", titles{"movie:7": film(2014, "Тихая гавань"), "movie:8": film(2016, "Тихая гавань")}, 0},
		"its own year first":      {"movie", "t:103", titles{"movie:7": film(2015, "Тихая гавань"), "movie:8": film(2016, "Тихая гавань")}, 7},
		"a series is no film":     {"movie", "t:103", titles{"series:7": show(2015, 2016, "Тихая гавань")}, 0},
		"the later season's show": {"series", "t:302", titles{"series:7": show(1990, 1991, "Северный ветер"), "series:8": show(2010, 2011, "Северный ветер")}, 8},
		"two shows alike":         {"series", "t:302", titles{"series:7": show(2010, 2011, "Северный ветер"), "series:8": show(2010, 2011, "Северный ветер")}, 0},
	} {
		w := newWorld(t).linked()
		w.api.cfg.Titles = c.known
		got := w.open(c.kind, c.ref)
		want := openedAs{TMDBID: c.want}
		if c.want == 0 {
			want = openedAs{Way: "watch", Ref: c.ref}
		}
		if got != want {
			t.Errorf("%s: %+v, want %+v", name, got, want)
		}
	}
}

func TestOpenIsKept(t *testing.T) {
	w := newWorld(t).linked()
	m := &meta{titles: known}
	w.api.cfg.Titles = m
	for _, ref := range []string{"t:101", "t:103"} { // found, and not
		first := w.open("movie", ref)
		asked, calls := m.asked.Load(), w.fake.Calls.Load()
		if w.open("movie", ref) != first || m.asked.Load() != asked || w.fake.Calls.Load() != calls {
			t.Error("not kept:", ref)
		}
	}
	var hit, miss time.Time
	for k, o := range w.api.opened {
		if k.fid == 101 {
			hit = o.until
		} else {
			miss = o.until
		}
	}
	if !miss.Before(hit) {
		t.Error("a miss is kept as long as a hit")
	}
	// the metadata not answering is no miss
	m.down.Store(true)
	if got := w.open("movie", "t:104"); got.Way != "watch" {
		t.Fatalf("%+v", got)
	}
	m.down.Store(false)
	n := m.asked.Load()
	if w.open("movie", "t:104"); m.asked.Load() == n {
		t.Error("a failure was kept")
	}
	// another link forgets
	w.linked()
	if len(w.api.opened) != 0 {
		t.Error("kept across links")
	}
}
