package api

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/antresol-app/antresol-addon-portal/internal/portal"
)

type option struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

type filter struct {
	Title   string   `json:"title"`
	Options []option `json:"options"`
}

type category struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
}

// catalog: GET /api/catalog — the library's sections and filters.
func (a *API) catalog(c *call) {
	out := struct {
		Configured bool       `json:"configured"`
		Categories []category `json:"categories"`
		Filters    []filter   `json:"filters"`
	}{Configured: c.lib != nil, Categories: []category{}, Filters: []filter{}}
	if c.lib == nil {
		c.json(out)
		return
	}
	root, err := c.lib.Root(c.r.Context())
	if err != nil {
		c.fail(err)
		return
	}
	for _, x := range root.Categories {
		out.Categories = append(out.Categories, category{ID: x.ID, Title: capital(x.Title)})
	}
	for g, f := range root.Filters {
		group := filter{Title: f.Title}
		for o, x := range f.Options {
			group.Options = append(group.Options, option{ID: strconv.Itoa(g) + "." + strconv.Itoa(o), Title: capital(x.Title)})
		}
		out.Filters = append(out.Filters, group)
	}
	c.json(out)
}

// capital starts a name with a capital: the library writes «фильмы».
func capital(s string) string {
	r := []rune(s)
	if len(r) == 0 {
		return s
	}
	return strings.ToUpper(string(r[0])) + string(r[1:])
}

type card struct {
	FID    int64    `json:"fid,omitempty"`
	Type   string   `json:"type"` // movie | series | folder
	Title  string   `json:"title"`
	Year   int      `json:"year,omitempty"`
	Poster string   `json:"poster,omitempty"`
	Badges []string `json:"badges,omitempty"`
	// a series: how many seasons this answer holds, and what they share
	Seasons int    `json:"seasons,omitempty"`
	Series  string `json:"series,omitempty"`
	Ref     string `json:"ref,omitempty"` // a folder
}

const folderScope = "folder"

// picture is the client path of the first of the addresses that is one.
func (a *API) picture(addresses ...string) string {
	for _, x := range addresses {
		if ref := a.proxy.ImageRef(x); ref != "" {
			return Base + "img/" + ref
		}
	}
	return ""
}

func badges(it portal.Item) []string {
	out := portal.ParseTitle(it.Title).Badges
	if it.UHD && !slices.Contains(out, "4K") {
		out = append(out, "4K")
	}
	if it.HDR && !slices.Contains(out, "HDR") {
		out = append(out, "HDR")
	}
	return out
}

// cards are a page's items; the seasons of one series are one card, the
// first of them met.
func (a *API) cards(items []portal.Item) []card {
	out := []card{}
	at := map[string]int{}
	seen := map[string]map[int]bool{}
	for _, it := range items {
		p := portal.ParseTitle(it.Title)
		x := card{FID: it.FID, Title: p.Name, Year: it.Year, Poster: a.picture(it.Thumb, it.Img), Badges: badges(it), Type: "movie"}
		switch {
		case it.Multi():
			x.Type, x.Series, x.Badges = "series", portal.Key(it.Title), nil
			if seen[x.Series] == nil {
				seen[x.Series] = map[int]bool{}
			}
			seen[x.Series][portal.SeasonNumber(it)] = true
			if i, ok := at[x.Series]; ok {
				out[i].Seasons = len(seen[x.Series])
				continue
			}
			at[x.Series], x.Seasons = len(out), 1
		case it.Type == "category":
			req, err := json.Marshal(it.Request)
			if err != nil {
				continue
			}
			x = card{Type: "folder", Title: capital(it.Title), Poster: x.Poster, Ref: a.proxy.Seal(folderScope, string(req))}
		}
		out = append(out, x)
	}
	return out
}

type page struct {
	Items []card `json:"items"`
	Next  string `json:"next"`
	Total int    `json:"total,omitempty"`
}

// filtered is the request of the chosen filters («group.option»), nil for
// none. The provider takes filters only as a request of their own, over the
// whole library: inside a section it does not read them.
func filtered(root portal.Root, ids []string) portal.Request {
	var req portal.Request
	for _, id := range ids {
		g, o, _ := strings.Cut(id, ".")
		gi, err1 := strconv.Atoi(g)
		oi, err2 := strconv.Atoi(o)
		if err1 == nil && err2 == nil && gi >= 0 && gi < len(root.Filters) && oi >= 0 && oi < len(root.Filters[gi].Options) {
			req = req.With(root.Filters[gi].Options[oi].Request)
		}
	}
	return req
}

// list: GET /api/list?cat=|ref=|f=&page= — a page of a section, of a folder
// or of what the filters leave.
func (a *API) list(c *call) {
	q := c.r.URL.Query()
	root, err := c.lib.Root(c.r.Context())
	if err != nil {
		c.fail(err)
		return
	}
	req := filtered(root, q["f"])
	if ref := q.Get("ref"); req == nil && ref != "" {
		raw, ok := a.proxy.Unseal(folderScope, ref)
		if !ok || json.Unmarshal([]byte(raw), &req) != nil {
			c.fail(errNotFound)
			return
		}
	} else if req == nil {
		id, _ := strconv.ParseInt(q.Get("cat"), 10, 64)
		for _, x := range root.Categories {
			if x.ID == id {
				req = x.Request
			}
		}
		if req == nil {
			c.fail(errNotFound)
			return
		}
	}
	l, err := c.lib.List(c.r.Context(), req.Page(q.Get("page")))
	if err != nil {
		c.fail(err)
		return
	}
	c.json(page{Items: a.cards(l.Items), Next: l.Next, Total: l.Count})
}

// search: GET /api/search?q=&page=
func (a *API) search(c *call) {
	q := strings.TrimSpace(c.r.URL.Query().Get("q"))
	if q == "" || len(q) > 200 {
		c.json(page{Items: []card{}})
		return
	}
	l, err := c.lib.Search(c.r.Context(), q, c.r.URL.Query().Get("page"))
	if err != nil {
		c.fail(err)
		return
	}
	c.json(page{Items: a.cards(l.Items), Next: l.Next, Total: l.Count})
}

// image: GET /api/img/{ref}
func (a *API) image(c *call) { a.proxy.ServeImage(c.w, c.r, c.r.PathValue("ref")) }

// --- a title ---

type season struct {
	FID    int64 `json:"fid"`
	Number int   `json:"number"`
	Year   int   `json:"year,omitempty"`
}

type episode struct {
	FID        int64 `json:"fid"`
	Number     int   `json:"number"`
	PositionMs int64 `json:"positionMs,omitempty"`
	DurationMs int64 `json:"durationMs,omitempty"`
	Watched    bool  `json:"watched,omitempty"`
}

type position struct {
	PositionMs int64 `json:"positionMs"`
	DurationMs int64 `json:"durationMs"`
}

type resume struct {
	FID        int64 `json:"fid"`
	Episode    int64 `json:"episode"`
	Season     int   `json:"season"`
	Number     int   `json:"number"`
	PositionMs int64 `json:"positionMs"`
}

type titleOut struct {
	Type        string   `json:"type"`
	FID         int64    `json:"fid"`
	Title       string   `json:"title"`
	Year        int      `json:"year,omitempty"`
	Duration    int      `json:"duration,omitempty"`
	Age         int      `json:"age,omitempty"`
	IMDb        float64  `json:"imdb,omitempty"`
	Description string   `json:"description,omitempty"`
	Poster      string   `json:"poster,omitempty"`
	Badges      []string `json:"badges,omitempty"`
	// a film's place
	Position *position `json:"position,omitempty"`
	// a series: its seasons, the episodes of the one shown and where to go on
	Seasons  []season  `json:"seasons,omitempty"`
	Episodes []episode `json:"episodes,omitempty"`
	Resume   *resume   `json:"resume,omitempty"`
}

var (
	ratingsLine = regexp.MustCompile(`^\s*(?:\p{L}+\s*:\s*\d{1,2}(?:[.,]\d+)?[\s,.;|]*)+$`)
	digits      = regexp.MustCompile(`\d+`)
)

// description without its first line of ratings, which have their own place.
func description(s string) string {
	first, rest, _ := strings.Cut(s, "\n")
	if ratingsLine.MatchString(first) {
		s = rest
	}
	return strings.TrimSpace(s)
}

func episodeNumber(e portal.Item, i int) int {
	if n, err := strconv.Atoi(digits.FindString(e.Title)); err == nil && n > 0 {
		return n
	}
	return i + 1
}

// seasonsOf are the seasons of f's series: what a search of its name finds,
// and f itself.
func (a *API) seasonsOf(ctx context.Context, lib *portal.Client, f portal.Flick) []season {
	key := portal.Key(f.Title)
	out := []season{{FID: f.FID, Number: portal.SeasonNumber(f.Item), Year: f.Year}}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if l, err := lib.Search(ctx, portal.ParseTitle(f.Title).Name, ""); err == nil {
		for _, it := range l.Items {
			if it.Multi() && it.FID != f.FID && portal.Key(it.Title) == key {
				out = append(out, season{FID: it.FID, Number: portal.SeasonNumber(it), Year: it.Year})
			}
		}
	}
	slices.SortStableFunc(out, func(x, y season) int {
		if x.Number != y.Number {
			return x.Number - y.Number
		}
		return x.Year - y.Year
	})
	return out
}

// goOn is the season a series goes on in: the one last watched, or the one
// after it when its last episode was watched to the end.
func (a *API) goOn(ctx context.Context, lib *portal.Client, last int64, lastEpisode int64, watched bool, seasons []season) (portal.Flick, bool) {
	i := slices.IndexFunc(seasons, func(s season) bool { return s.FID == last })
	if i < 0 {
		return portal.Flick{}, false
	}
	f, err := lib.Flick(ctx, last, false)
	if err != nil || !f.Multi() {
		return portal.Flick{}, false
	}
	if n := len(f.Episodes); watched && n > 0 && f.Episodes[n-1].FID == lastEpisode && i+1 < len(seasons) {
		if next, err := lib.Flick(ctx, seasons[i+1].FID, false); err == nil && next.Multi() {
			return next, true
		}
	}
	return f, true
}

// title: GET /api/title?fid=&follow=1 — a film, or a season with its series'
// other seasons; follow: the season the profile goes on in, the first one for
// a series not started.
func (a *API) title(c *call) {
	ctx := c.r.Context()
	fid, err := strconv.ParseInt(c.r.URL.Query().Get("fid"), 10, 64)
	if err != nil || fid <= 0 {
		c.error(http.StatusBadRequest, "Неверный запрос")
		return
	}
	f, err := c.lib.Flick(ctx, fid, false)
	if err != nil {
		c.fail(err)
		return
	}
	library := c.lib.Link().HostPort()
	var seasons []season
	last, watchedBefore := a.cfg.Store.Latest(c.uid, library, portal.Key(f.Title))
	film := !f.Multi()
	if f.OnePart() {
		film, _ = a.isFilm(ctx, c.lib, f.Item)
	}
	if !film {
		seasons = a.seasonsOf(ctx, c.lib, f)
		if c.r.URL.Query().Get("follow") == "1" {
			if watchedBefore {
				if next, ok := a.goOn(ctx, c.lib, last.FID, last.Episode, last.Watched(), seasons); ok {
					f = next
				}
			} else if seasons[0].FID != f.FID {
				// a series not started opens at its beginning, whichever
				// season the list showed
				if first, err := c.lib.Flick(ctx, seasons[0].FID, false); err == nil && first.Multi() {
					f = first
				}
			}
		}
	}
	out := titleOut{Type: "movie", FID: f.FID, Title: portal.ParseTitle(f.Title).Name, Year: f.Year, Duration: f.Duration,
		Age: f.Age, IMDb: f.RatingIMDb, Description: description(f.Description),
		Poster: a.picture(f.Img, f.Thumb), Badges: badges(f.Item)}
	if film {
		if e, ok := a.cfg.Store.Get(c.uid, library, f.FID, 0); ok && !e.Watched() {
			out.Position = &position{e.PositionMs, e.DurationMs}
		}
		c.json(out)
		return
	}
	out.Type, out.Badges, out.Seasons, out.Episodes = "series", nil, seasons, []episode{}
	for i, e := range f.Episodes {
		x := episode{FID: e.FID, Number: episodeNumber(e, i)}
		if p, ok := a.cfg.Store.Get(c.uid, library, f.FID, e.FID); ok {
			x.PositionMs, x.DurationMs, x.Watched = p.PositionMs, p.DurationMs, p.Watched()
		}
		out.Episodes = append(out.Episodes, x)
	}
	if watchedBefore {
		out.Resume = resumeIn(out, last.FID, last.Episode, last.Watched())
	}
	c.json(out)
}

// resumeIn is where the series goes on, when that is in the season shown.
func resumeIn(t titleOut, lastSeason, lastEpisode int64, watched bool) *resume {
	at := -1
	if t.FID == lastSeason {
		at = slices.IndexFunc(t.Episodes, func(e episode) bool { return e.FID == lastEpisode })
		if at >= 0 && watched {
			at++
		}
	} else {
		// the next season, after the last one's last episode
		i := slices.IndexFunc(t.Seasons, func(s season) bool { return s.FID == t.FID })
		if watched && i > 0 && t.Seasons[i-1].FID == lastSeason {
			at = 0
		}
	}
	if at < 0 || at >= len(t.Episodes) {
		return nil
	}
	e := t.Episodes[at]
	r := &resume{FID: t.FID, Episode: e.FID, Number: e.Number}
	if i := slices.IndexFunc(t.Seasons, func(s season) bool { return s.FID == t.FID }); i >= 0 {
		r.Season = t.Seasons[i].Number
	}
	if !e.Watched {
		r.PositionMs = e.PositionMs
	}
	return r
}
