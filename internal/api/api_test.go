package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/antresol-app/antresol-addon-portal/internal/fakeportal"
	"github.com/antresol-app/antresol-addon-portal/internal/portal"
	"github.com/antresol-app/antresol-addon-portal/internal/store"
)

const (
	admin       = `{"id":1,"uid":"aaaa","name":"A","isAdmin":true,"isKid":false,"lang":"ru"}`
	adult       = `{"id":2,"uid":"bbbb","name":"B","isAdmin":false,"isKid":false,"lang":"ru"}`
	englishUser = `{"id":3,"uid":"cccc","name":"C","isAdmin":false,"isKid":false,"lang":"en"}`
	kid         = `{"id":4,"uid":"dddd","name":"K","isAdmin":false,"isKid":true,"lang":"ru","maxRating":"12+"}`
	limited     = `{"id":5,"uid":"eeee","name":"L","isAdmin":false,"isKid":false,"lang":"ru","maxRating":"16+"}`
)

type titles map[string]portal.Want

func (t titles) Want(_ context.Context, kind string, id int) (portal.Want, error) {
	if w, ok := t[kind+":"+strconv.Itoa(id)]; ok {
		return w, nil
	}
	return portal.Want{}, io.EOF
}

var known = titles{
	"movie:1":  {Kind: "movie", Titles: []string{"Маяк на краю", "Lighthouse"}, Year: 1999},
	"movie:2":  {Kind: "movie", Titles: []string{"Маяк на краю"}, Year: 2010},
	"movie:3":  {Kind: "movie", Titles: []string{"Нет такого"}, Year: 1999},
	"series:4": {Kind: "series", Titles: []string{"Северный ветер"}, Year: 2010, Seasons: map[int]int{1: 2010, 2: 2011}},
}

// local is the addon's own path of a client one, as the server's proxy maps it.
func local(u string) string { return "/api/" + strings.TrimPrefix(u, Base) }

type world struct {
	t     *testing.T
	api   *API
	h     http.Handler
	fake  *fakeportal.Fake
	srv   *httptest.Server
	store *store.Store
	dir   string // the store's
}

func newWorld(t *testing.T) *world {
	t.Helper()
	return newWorldOver(t, func(h http.Handler) http.Handler { return h }, 0)
}

// newWorldOver is a world whose library is wrap of the fake's.
func newWorldOver(t *testing.T, wrap func(http.Handler) http.Handler, offerWait time.Duration) *world {
	t.Helper()
	t.Setenv("ANTRESOL_ADDON_USER_KEY", "")
	f := &fakeportal.Fake{}
	srv := httptest.NewServer(wrap(f.Handler()))
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	s, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := New(Config{Store: s, Titles: known, Locale: "ru", OfferWait: offerWait})
	a.warmPages = 0         // the tests of warm.go set it
	t.Cleanup(a.WaitOffers) // before the library goes
	return &world{t: t, api: a, h: a.Handler(), fake: f, srv: srv, store: s, dir: dir}
}

func (w *world) linked() *world {
	w.t.Helper()
	if code, body := w.do(admin, "PUT", "/api/admin/settings", `{"link":`+strconv.Quote(fakeportal.Link(w.srv.URL))+`}`); code != 200 {
		w.t.Fatal(code, body)
	}
	return w
}

// do asks as user; every answer is checked for the key and the library's
// address.
func (w *world) do(user, method, path, body string) (int, string) {
	w.t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if user != "" {
		r.Header.Set("X-Antresol-User", user)
	}
	rec := httptest.NewRecorder()
	w.h.ServeHTTP(rec, r)
	out := rec.Body.String()
	if strings.Contains(out, fakeportal.Key) {
		w.t.Errorf("%s %s: the answer holds the key: %s", method, path, out)
	}
	host := strings.TrimPrefix(w.srv.URL, "http://")
	if strings.Contains(out, host) && !strings.HasPrefix(path, "/api/admin/") {
		w.t.Errorf("%s %s: the answer holds the library's address: %s", method, path, out)
	}
	return rec.Code, out
}

func get[T any](w *world, user, path string) T {
	w.t.Helper()
	return ask[T](w, user, "GET", path, "")
}

func ask[T any](w *world, user, method, path, body string) T {
	w.t.Helper()
	code, out := w.do(user, method, path, body)
	var v T
	if code != 200 {
		w.t.Fatalf("%s %s: %d %s", method, path, code, out)
	}
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		w.t.Fatal(err, out)
	}
	return v
}

var everyRoute = []struct{ method, path string }{
	{"GET", "/api/catalog"}, {"GET", "/api/list?cat=1"}, {"GET", "/api/search?q=a"}, {"GET", "/api/title?fid=101"},
	{"GET", "/api/match?kind=movie&tmdbId=1"}, {"POST", "/api/play"}, {"PUT", "/api/progress"}, {"GET", "/api/img/x"},
	{"GET", "/api/media/s/index.m3u8"}, {"DELETE", "/api/media/s"}, {"GET", "/api/app"}, {"POST", "/api/app/step"},
	{"POST", "/api/app/run"}, {"PUT", "/api/app/progress"}, {"DELETE", "/api/app/play/s"}, {"GET", "/api/app/state"},
	{"GET", "/api/app/catalog?kind=movie"}, {"GET", "/api/app/catalog/items?kind=movie"}, {"POST", "/api/app/catalog/open"},
}

var adminRoutes = []struct{ method, path string }{
	{"GET", "/api/admin/settings"}, {"PUT", "/api/admin/settings"}, {"DELETE", "/api/admin/settings"}, {"POST", "/api/admin/check"},
}

func TestWhoGetsNothing(t *testing.T) {
	w := newWorld(t).linked()
	before := w.fake.Calls.Load()
	for name, user := range map[string]string{"nobody": "", "kid": kid, "age limit": limited} {
		for _, r := range everyRoute {
			if code, _ := w.do(user, r.method, r.path, `{}`); code != 403 {
				t.Errorf("%s %s %s: %d", name, r.method, r.path, code)
			}
		}
		for _, r := range adminRoutes {
			if code, _ := w.do(user, r.method, r.path, `{}`); code != 403 {
				t.Errorf("%s %s %s: %d", name, r.method, r.path, code)
			}
		}
	}
	for _, r := range adminRoutes {
		if code, _ := w.do(adult, r.method, r.path, `{}`); code != 403 {
			t.Errorf("adult %s %s: %d", r.method, r.path, code)
		}
	}
	if w.fake.Calls.Load() != before {
		t.Error("a refused request reached the library")
	}
}

type settings struct {
	Link       string `json:"link"`
	State      string `json:"state"`
	Categories int    `json:"categories"`
}

func TestSettings(t *testing.T) {
	w := newWorld(t)
	if s := get[settings](w, admin, "/api/admin/settings"); s.State != "unset" || s.Link != "" {
		t.Fatalf("%+v", s)
	}
	if code, _ := w.do(admin, "PUT", "/api/admin/settings", `{"link":"http://example.test/SECRET"}`); code != 400 {
		t.Fatal(code)
	}
	if c := get[map[string]any](w, adult, "/api/catalog"); c["configured"] != false {
		t.Fatal(c)
	}
	if code, _ := w.do(adult, "GET", "/api/list?cat=1", ""); code != 404 {
		t.Fatal(code)
	}
	w.linked()
	s := get[settings](w, admin, "/api/admin/settings")
	if s.State != "ok" || s.Categories != 2 || !strings.HasPrefix(s.Link, "portal::[key:••••]http://127.0.0.1:") {
		t.Fatalf("%+v", s)
	}
	// a key the provider does not take is said so
	bad := strings.Replace(fakeportal.Link(w.srv.URL), fakeportal.Key, "wrongkey", 1)
	r := ask[settings](w, admin, "PUT", "/api/admin/settings", `{"link":`+strconv.Quote(bad)+`}`)
	if r.State != "refused" || strings.Contains(r.Link, "wrong") {
		t.Fatalf("%+v", r)
	}
	// no answer
	w.linked()
	w.srv.Close()
	if s := ask[settings](w, admin, "POST", "/api/admin/check", `{}`); s.State != "down" {
		t.Fatalf("%+v", s)
	}
	if code, _ := w.do(admin, "DELETE", "/api/admin/settings", `{}`); code != 200 {
		t.Fatal(code)
	}
	if w.store.Link() != "" {
		t.Fatal("kept")
	}
}

type cards struct {
	Items []card `json:"items"`
	Next  string `json:"next"`
	Total int    `json:"total"`
}

func TestBrowse(t *testing.T) {
	w := newWorld(t).linked()
	c := get[struct {
		Configured bool
		Categories []struct {
			ID    int64
			Title string
		}
		Filters []struct {
			Title   string
			Options []struct{ ID, Title string }
		}
	}](w, adult, "/api/catalog")
	if !c.Configured || len(c.Categories) != 2 || c.Categories[0].Title != "Фильмы" || len(c.Filters) != 2 || len(c.Filters[0].Options) != 2 {
		t.Fatalf("%+v", c)
	}
	p1 := get[cards](w, adult, "/api/list?cat=1")
	if len(p1.Items) != 12 || p1.Total != 34 || p1.Next == "" {
		t.Fatalf("%d %d %q", len(p1.Items), p1.Total, p1.Next)
	}
	first := p1.Items[1]
	if first.Title != "Маяк на краю" || first.Type != "movie" || first.Year != 1999 || len(first.Badges) != 1 || !strings.HasPrefix(first.Poster, "/api/addons/portal/x/img/") {
		t.Fatalf("%+v", first)
	}
	p2 := get[cards](w, adult, "/api/list?cat=1&page="+p1.Next)
	if p2.Items[0].FID == p1.Items[0].FID {
		t.Fatal("the same page again")
	}
	// filters are their own request, over the whole library
	f := get[cards](w, adult, "/api/list?f="+c.Filters[0].Options[1].ID)
	if len(f.Items) != 3 {
		t.Fatalf("by year: %+v", f)
	}
	s := get[cards](w, adult, "/api/list?cat=2")
	if len(s.Items) != 2 || s.Items[0].Type != "series" || s.Items[0].Title != "Северный ветер" || s.Items[0].Seasons != 2 || s.Items[0].Series == "" {
		t.Fatalf("seasons are one card: %+v", s.Items)
	}
	q := get[cards](w, adult, "/api/search?q=%D0%9C%D0%B0%D1%8F%D0%BA")
	if len(q.Items) != 2 {
		t.Fatalf("search: %+v", q)
	}
	if code, _ := w.do(adult, "GET", "/api/list?cat=99", ""); code != 404 {
		t.Fatal(code)
	}
}

func TestPosterIsFetchedForTheBrowser(t *testing.T) {
	w := newWorld(t).linked()
	p := get[cards](w, adult, "/api/list?cat=1")
	code, body := w.do(adult, "GET", local(p.Items[0].Poster), "")
	if code != 200 || !strings.HasPrefix(body, "\xff\xd8") {
		t.Fatalf("poster: %d", code)
	}
}

type titleAnswer struct {
	Type        string
	FID         int64
	Title       string
	Year        int
	Duration    int
	IMDb        float64
	Description string
	Seasons     []struct {
		FID    int64
		Number int
		Year   int
	}
	Episodes []struct {
		FID        int64
		Number     int
		PositionMs int64
		Watched    bool
	}
	Position *struct{ PositionMs, DurationMs int64 }
	Resume   *struct {
		FID, Episode int64
		Season       int
		Number       int
		PositionMs   int64
	}
}

func TestTitleAndProgress(t *testing.T) {
	w := newWorld(t).linked()
	m := get[titleAnswer](w, adult, "/api/title?fid=101")
	if m.Type != "movie" || m.Title != "Маяк на краю" || m.Duration != 112 || m.IMDb != 7.9 || strings.Contains(m.Description, "Рейтинг") || m.Position != nil {
		t.Fatalf("%+v", m)
	}
	if code, out := w.do(adult, "PUT", "/api/progress", `{"fid":101,"positionMs":60000,"durationMs":6720000}`); code != 204 {
		t.Fatal(code, out)
	}
	if m = get[titleAnswer](w, adult, "/api/title?fid=101"); m.Position == nil || m.Position.PositionMs != 60000 {
		t.Fatalf("%+v", m.Position)
	}
	if o := get[titleAnswer](w, englishUser, "/api/title?fid=101"); o.Position != nil {
		t.Fatal("another profile's place")
	}

	// not started: it opens at the first season, whichever the list showed
	if f := get[titleAnswer](w, adult, "/api/title?fid=302&follow=1"); f.FID != 301 || f.Resume != nil {
		t.Fatalf("%d %+v", f.FID, f.Resume)
	}
	s := get[titleAnswer](w, adult, "/api/title?fid=302")
	if s.Type != "series" || s.Title != "Северный ветер" || len(s.Seasons) != 2 || s.Seasons[0].FID != 301 || s.Seasons[1].Number != 2 || len(s.Episodes) != 3 || s.Resume != nil {
		t.Fatalf("%+v", s)
	}
	// the last episode of season 1 watched: the series goes on in season 2
	w.do(adult, "PUT", "/api/progress", `{"fid":301,"episode":30104,"positionMs":99000,"durationMs":100000}`)
	s = get[titleAnswer](w, adult, "/api/title?fid=301&follow=1")
	if s.FID != 302 || s.Resume == nil || s.Resume.Episode != 30201 || s.Resume.Season != 2 || s.Resume.PositionMs != 0 {
		t.Fatalf("%d %+v", s.FID, s.Resume)
	}
	// a place inside an episode
	w.do(adult, "PUT", "/api/progress", `{"fid":301,"episode":30102,"positionMs":30000,"durationMs":100000}`)
	s = get[titleAnswer](w, adult, "/api/title?fid=302&follow=1")
	if s.FID != 301 || s.Resume == nil || s.Resume.Episode != 30102 || s.Resume.PositionMs != 30000 || !s.Episodes[3].Watched {
		t.Fatalf("%+v", s.Resume)
	}
	// without follow the season asked for stays
	if s = get[titleAnswer](w, adult, "/api/title?fid=302"); s.FID != 302 {
		t.Fatal(s.FID)
	}
}

func TestMatch(t *testing.T) {
	w := newWorld(t).linked()
	for q, want := range map[string]int64{"movie&tmdbId=1": 102, "movie&tmdbId=2": 0, "movie&tmdbId=3": 0, "movie&tmdbId=999": 0, "series&tmdbId=4": 301} {
		m := get[struct {
			Found bool
			FID   int64
		}](w, adult, "/api/match?kind="+q)
		if m.FID != want || m.Found != (want != 0) {
			t.Errorf("%s: %+v, want %d", q, m, want)
		}
	}
	n := w.fake.Calls.Load()
	w.do(adult, "GET", "/api/match?kind=movie&tmdbId=1", "")
	if w.fake.Calls.Load() != n {
		t.Error("a match is not kept")
	}
}

type playResult struct {
	Mode, Kind, URL, Session, Ref string
	StartSec                      float64
	Audio                         []struct {
		Index       int
		Lang, Title string
		Default     bool
	}
	AudioIndex int
	Quality    struct {
		Options []string
		Current string
	}
}

func TestPlay(t *testing.T) {
	w := newWorld(t).linked()
	p := ask[playResult](w, adult, "POST", "/api/play", `{"fid":101,"startSec":12,"quality":""}`)
	if p.Mode != "stream" || p.Kind != "hls" || p.StartSec != 12 || len(p.Audio) != 2 || p.AudioIndex != 0 ||
		p.URL != "/api/addons/portal/x/media/"+p.Session+"/index.m3u8" {
		t.Fatalf("%+v", p)
	}
	if strings.Join(p.Quality.Options, " ") != "Авто 720p 480p" || p.Quality.Current != "Авто" {
		t.Fatalf("%+v", p.Quality)
	}
	media := local(p.URL)
	code, root := w.do(adult, "GET", media, "")
	if code != 200 || strings.Count(root, "TYPE=AUDIO") != 1 || strings.Count(root, "STREAM-INF") != 2 {
		t.Fatal(code, root)
	}
	if code, _ := w.do(englishUser, "GET", media, ""); code != 403 {
		t.Fatal("another profile plays it", code)
	}
	// another track and quality replace the session
	q := ask[playResult](w, adult, "POST", "/api/play", `{"fid":101,"quality":"720p","audioIndex":1,"replaceSession":"`+p.Session+`"}`)
	if q.AudioIndex != 1 || q.Quality.Current != "720p" {
		t.Fatalf("%+v", q)
	}
	if code, _ := w.do(adult, "GET", media, ""); code != 410 {
		t.Fatal("the old session lives", code)
	}
	_, root = w.do(adult, "GET", local(q.URL), "")
	if strings.Count(root, "STREAM-INF") != 1 || !strings.Contains(root, "Английский") || strings.Contains(root, `NAME="Русский"`) {
		t.Fatal(root)
	}
	// the track chosen is remembered
	if r := ask[playResult](w, adult, "POST", "/api/play", `{"fid":101}`); r.AudioIndex != 1 {
		t.Fatalf("%+v", r.AudioIndex)
	}
	// «Качество вне дома»
	cap := strings.Replace(adult, `"lang":"ru"`, `"lang":"ru","maxHeight":480`, 1)
	r := ask[playResult](w, cap, "POST", "/api/play", `{"fid":101}`)
	if _, root = w.do(cap, "GET", local(r.URL), ""); strings.Count(root, "STREAM-INF") != 1 || !strings.Contains(root, "854x480") {
		t.Fatal(root)
	}
	ep := ask[playResult](w, adult, "POST", "/api/play", `{"fid":301,"episode":30102}`)
	if ep.Session == "" {
		t.Fatal(ep)
	}
	for _, bad := range []string{`{"fid":301}`, `{"fid":301,"episode":1}`, `{"fid":999}`, `{}`} {
		if code, _ := w.do(adult, "POST", "/api/play", bad); code < 400 {
			t.Errorf("%s: %d", bad, code)
		}
	}
	if code, _ := w.do(adult, "DELETE", "/api/media/"+ep.Session, `{}`); code != 204 {
		t.Fatal(code)
	}
}

type step struct {
	Title, Empty string
	Rows         []struct {
		Ref, Label, Detail string
		Current, Final     bool
	}
}

func TestAppWays(t *testing.T) {
	w := newWorld(t)
	if code, _ := w.do(adult, "GET", "/api/app", ""); code != 404 {
		t.Fatal("offered without a link", code)
	}
	w.linked()
	info := get[struct {
		V    int
		Ways []struct {
			ID, Label, Role string
			Kinds           []string
			Episodes        bool
		}
	}](w, adult, "/api/app")
	if info.V != 1 || len(info.Ways) != 1 || info.Ways[0].ID != "watch" || info.Ways[0].Label != "Провайдер" {
		t.Fatalf("%+v", info)
	}
	film := ask[step](w, adult, "POST", "/api/app/step", `{"way":"watch","kind":"movie","tmdbId":1}`)
	if len(film.Rows) != 2 || !film.Rows[0].Final || film.Rows[0].Label != "4K" || film.Rows[1].Label != "Обычная" {
		t.Fatalf("%+v", film)
	}
	none := ask[step](w, adult, "POST", "/api/app/step", `{"way":"watch","kind":"movie","tmdbId":3}`)
	if len(none.Rows) != 0 || none.Empty == "" {
		t.Fatalf("%+v", none)
	}
	seasons := ask[step](w, adult, "POST", "/api/app/step", `{"way":"watch","kind":"series","tmdbId":4}`)
	if len(seasons.Rows) != 2 || seasons.Rows[0].Label != "Сезон 1" || seasons.Rows[0].Final {
		t.Fatalf("%+v", seasons)
	}
	eps := ask[step](w, adult, "POST", "/api/app/step", `{"way":"watch","kind":"series","tmdbId":4,"ref":"`+seasons.Rows[1].Ref+`"}`)
	if len(eps.Rows) != 3 || !eps.Rows[0].Final {
		t.Fatalf("%+v", eps)
	}
	one := ask[step](w, adult, "POST", "/api/app/step", `{"way":"watch","kind":"series","tmdbId":4,"season":1,"episode":2}`)
	if len(one.Rows) != 1 || one.Rows[0].Label != "Серия 2" {
		t.Fatalf("%+v", one)
	}
	pick := ask[map[string]any](w, adult, "POST", "/api/app/run", `{"way":"watch","kind":"series","tmdbId":4,"quick":true}`)
	if pick["pick"] != true {
		t.Fatal(pick)
	}
	type run struct {
		Play struct {
			playResult
			Progress struct {
				Path  string
				Every int
			}
		}
	}
	r := ask[run](w, adult, "POST", "/api/app/run", `{"way":"watch","kind":"series","tmdbId":4,"ref":"`+one.Rows[0].Ref+`"}`)
	if r.Play.Progress.Path != "x/app/progress" || r.Play.Ref != one.Rows[0].Ref || r.Play.Session == "" {
		t.Fatalf("%+v", r)
	}
	// a native player chooses its own track: all of them stay
	if _, root := w.do(adult, "GET", local(r.Play.URL), ""); strings.Count(root, "TYPE=AUDIO") != 2 {
		t.Fatal(root)
	}
	if code, out := w.do(adult, "PUT", "/api/app/progress", `{"session":"`+r.Play.Session+`","way":"watch","positionMs":40000,"durationMs":100000}`); code != 204 {
		t.Fatal(code, out)
	}
	quick := ask[run](w, adult, "POST", "/api/app/run", `{"way":"watch","kind":"series","tmdbId":4,"quick":true}`)
	if quick.Play.Ref != one.Rows[0].Ref || quick.Play.StartSec != 40 {
		t.Fatalf("%+v", quick.Play.playResult)
	}
	// finished: the next episode
	w.do(adult, "PUT", "/api/app/progress", `{"session":"`+quick.Play.Session+`","way":"watch","positionMs":40000,"durationMs":100000,"finished":true}`)
	next := ask[run](w, adult, "POST", "/api/app/run", `{"way":"watch","kind":"series","tmdbId":4,"quick":true}`)
	if next.Play.Ref == one.Rows[0].Ref || next.Play.StartSec != 0 {
		t.Fatalf("%+v", next.Play.playResult)
	}
	if code, _ := w.do(adult, "DELETE", "/api/app/play/"+next.Play.Session, `{}`); code != 204 {
		t.Fatal(code)
	}
	if code, _ := w.do(adult, "GET", "/api/app/state", ""); code != 200 {
		t.Fatal(code)
	}
}
