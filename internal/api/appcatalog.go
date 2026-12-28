package api

// The apps' catalogue (the optional part of the app protocol): the library's
// films or series as a poster grid.
//
//	GET  /api/app/catalog?kind=                           {genres, sorts, genreSorts?}
//	GET  /api/app/catalog/items?kind=&genre=&sort=&cursor= {items, cursor?}
//	POST /api/app/catalog/open {kind, ref}                {tmdbId} or {way, ref}
//
// The library knows no kinds, genres or sorts as such. What it has is sections
// and groups of filters, and both are read without knowing their words: the
// genres are the group whose choices are the genres the server's metadata
// names; the sorts are the sections that hold the kind (a new films' section,
// say). A filter works over the whole library only, so with a genre chosen no
// sort works (genreSorts is left out, a sort sent all the same is ignored) and
// the kind is picked out here, page after page. A film marked as a season
// (onepart.go) is told apart there too, in a genre's list only.

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"hash/fnv"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/antresol-app/antresol-addon-portal/internal/portal"
)

const (
	catalogPage = 30
	// catalogRequests and catalogBudget bound one call for items: past them
	// the page is short and the cursor goes on.
	catalogRequests = 5
	catalogBudget   = 20 * time.Second
	// catalogSoon is when a genre's list answers with what it has, rather than
	// wait for more verdicts.
	catalogSoon = 4 * time.Second
	maxSections = 12
	// maxSeen is how many titles a cursor remembers as already shown.
	maxSeen   = 300
	maxCursor = 4 << 10

	sectionsTTL  = time.Hour
	genresTTL    = 24 * time.Hour
	openedTTL    = time.Hour
	notOpenedTTL = 10 * time.Minute
	opensAtOnce  = 2

	cursorScope = "catalog"
)

type choice struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type catalogItem struct {
	Ref    string   `json:"ref"`
	Title  string   `json:"title"`
	Year   int      `json:"year,omitempty"`
	Poster string   `json:"poster,omitempty"`
	Badges []string `json:"badges,omitempty"`
}

type catalogOut struct {
	Items  []catalogItem `json:"items"`
	Cursor string        `json:"cursor,omitempty"`
}

// place is where a walk through the library's pages is: what the cursor seals.
type walkPlace struct {
	Query   string `json:"q"`           // the question it is of
	Section int64  `json:"s,omitempty"` // 0: a genre's
	Page    string `json:"p,omitempty"`
	At      int    `json:"at,omitempty"` // entries of the page already taken
	Seen    []byte `json:"seen,omitempty"`

	unknown int    // the entries passed whose verdict did not come (heads.go)
	odd     string // portal.List.Odd of the last page
}

// see remembers a title as shown.
func (p *walkPlace) see(mark uint32) {
	p.Seen = binary.BigEndian.AppendUint32(p.Seen, mark)
	p.Seen = p.Seen[max(0, len(p.Seen)-4*maxSeen):]
}

func kindParam(c *call, kind string) bool {
	if kind == "movie" || kind == "series" {
		return true
	}
	c.error(http.StatusBadRequest, "Неверный запрос")
	return false
}

// ofKind reports a title of the kind; a folder is none.
func ofKind(it portal.Item, kind string) bool {
	if kind == "series" {
		return it.Multi()
	}
	return it.Type == "stream" && !it.Issue()
}

// appCatalog: GET /api/app/catalog?kind=
func (a *API) appCatalog(c *call) {
	kind := c.r.URL.Query().Get("kind")
	if !kindParam(c, kind) {
		return
	}
	ctx := c.r.Context()
	root, err := c.lib.Root(ctx)
	if err != nil {
		c.fail(err)
		return
	}
	out := struct {
		Genres []choice `json:"genres"`
		Sorts  []choice `json:"sorts"`
	}{[]choice{}, []choice{}}
	sections, err := a.sectionsOf(ctx, c.lib, root, kind)
	if err != nil {
		c.fail(err)
		return
	}
	if len(sections) > 1 {
		for _, s := range sections {
			out.Sorts = append(out.Sorts, choice{sectionID(s.ID), capital(s.Title)})
		}
	}
	if g := a.genreGroup(ctx, root); g >= 0 {
		a.warm(c.lib)
		for _, o := range root.Filters[g].Options {
			id := genreID(o.Request)
			if !slices.ContainsFunc(out.Genres, func(x choice) bool { return x.ID == id }) {
				out.Genres = append(out.Genres, choice{id, capital(o.Title)})
			}
		}
	}
	c.json(out)
}

// --- sorts: the library's sections ---

func sectionID(id int64) string { return "c" + strconv.FormatInt(id, 10) }

func sectionOf(root portal.Root, id int64) (portal.Category, bool) {
	i := slices.IndexFunc(root.Categories, func(x portal.Category) bool { return x.ID == id })
	if i < 0 {
		return portal.Category{}, false
	}
	return root.Categories[i], true
}

// share is what the first page of a section holds.
type share struct {
	id                    int64
	movies, series, items int
	count                 int // entries of the whole section
}

type sectionShares struct {
	lib    *portal.Client
	shares []share
	until  time.Time
}

// shares reads the first page of every section.
func (a *API) shares(ctx context.Context, lib *portal.Client, root portal.Root) ([]share, error) {
	a.mu.Lock()
	kept := a.sections
	a.mu.Unlock()
	if kept.lib == lib && time.Now().Before(kept.until) {
		return kept.shares, nil
	}
	cats := root.Categories[:min(len(root.Categories), maxSections)]
	out, errs := make([]share, len(cats)), make([]error, len(cats))
	var wg sync.WaitGroup
	for i, cat := range cats {
		wg.Go(func() {
			l, err := lib.CatalogPage(ctx, cat.Request.Page(""))
			if err != nil {
				errs[i] = err
				return
			}
			s := share{id: cat.ID, items: len(l.Items), count: max(l.Count, len(l.Items))}
			for _, it := range l.Items {
				switch {
				case ofKind(it, "movie"):
					s.movies++
				case ofKind(it, "series"):
					s.series++
				}
			}
			out[i] = s
		})
	}
	wg.Wait()
	failed, read := error(nil), 0
	for _, err := range errs {
		if err != nil {
			failed = err
		} else {
			read++
		}
	}
	switch {
	case failed == nil:
		a.mu.Lock()
		if a.client.Load() == lib {
			a.sections = sectionShares{lib, out, time.Now().Add(sectionsTTL)}
		}
		a.mu.Unlock()
	case read == 0:
		return nil, failed
	}
	return out, nil
}

// sectionsOf are the sections that hold titles of the kind (a fifth of their
// first page at least), the main one first: the biggest of those that are
// mostly of the kind. The others follow as the library has them.
func (a *API) sectionsOf(ctx context.Context, lib *portal.Client, root portal.Root, kind string) ([]portal.Category, error) {
	shares, err := a.shares(ctx, lib, root)
	if err != nil {
		return nil, err
	}
	var out []portal.Category
	main, mostly, size := 0, false, 0
	for _, s := range shares {
		n := s.movies
		if kind == "series" {
			n = s.series
		}
		cat, ok := sectionOf(root, s.id)
		if !ok || n == 0 || n*5 < s.items {
			continue
		}
		m, sz := n*2 >= s.items, s.count*n/s.items
		if len(out) == 0 || (m && !mostly) || (m == mostly && sz > size) {
			main, mostly, size = len(out), m, sz
		}
		out = append(out, cat)
	}
	if main > 0 {
		first := out[main]
		out = slices.Insert(slices.Delete(out, main, main+1), 0, first)
	}
	return out, nil
}

// --- genres ---

type genreNames struct {
	names []string
	until time.Time
}

// namedGenres are the genres of films and series in lang, as the server's
// metadata names them; none when it does not say.
func (a *API) namedGenres(ctx context.Context, lang string) []string {
	a.mu.Lock()
	kept := a.genres[lang]
	a.mu.Unlock()
	if time.Now().Before(kept.until) {
		return kept.names
	}
	var names []string
	for _, kind := range []string{"movie", "series"} {
		n, err := a.cfg.Titles.Genres(ctx, kind, lang)
		if err != nil {
			return nil
		}
		for _, x := range n {
			// «Боевик и Приключения» is two
			for _, part := range strings.Split(strings.ReplaceAll(x, " & ", " и "), " и ") {
				if k := portal.Key(part); k != "" {
					names = append(names, k)
				}
			}
		}
	}
	a.mu.Lock()
	a.genres[lang] = genreNames{names, time.Now().Add(genresTTL)}
	a.mu.Unlock()
	return names
}

// alike reports two forms of one word or name («Комедии», «комедия»): equal,
// or apart in their last letters only.
func alike(a, b string) bool {
	if a == b {
		return true
	}
	x, y := []rune(a), []rune(b)
	short, long := min(len(x), len(y)), max(len(x), len(y))
	same := 0
	for same < short && x[same] == y[same] {
		same++
	}
	return same >= 4 && same >= short-1 && long-short <= 2
}

// genreGroup is the group of filters that is the genres, -1 when none
// certainly is: the one with most choices that are genres the metadata names,
// two at least and a third of the group.
func (a *API) genreGroup(ctx context.Context, root portal.Root) int {
	for _, lang := range []string{"ru-RU", "en-US"} {
		names := a.namedGenres(ctx, lang)
		best, most := -1, 1
		for g, f := range root.Filters {
			n := 0
			for _, o := range f.Options {
				k := portal.Key(o.Title)
				if slices.ContainsFunc(names, func(name string) bool { return alike(k, name) }) {
					n++
				}
			}
			if n > most && n*3 >= len(f.Options) {
				best, most = g, n
			}
		}
		if best >= 0 {
			return best
		}
	}
	return -1
}

// genreID names a filter by what it asks, so that it holds when the library
// reorders its choices.
func genreID(req portal.Request) string {
	raw, _ := json.Marshal(req)
	sum := sha256.Sum256(raw)
	return "g" + hex.EncodeToString(sum[:6])
}

func genreRequest(root portal.Root, id string) (portal.Request, bool) {
	for _, f := range root.Filters {
		for _, o := range f.Options {
			if genreID(o.Request) == id {
				return portal.Request(nil).With(o.Request), true
			}
		}
	}
	return nil, false
}

// --- items ---

func seriesMark(title string) uint32 {
	h := fnv.New32a()
	h.Write([]byte(portal.Key(title)))
	return h.Sum32()
}

func filmMark(fid int64) uint32 {
	h := fnv.New32a()
	h.Write(strconv.AppendInt(nil, fid, 10))
	return h.Sum32()
}

func markOf(kind string, it portal.Item) uint32 {
	if kind == "series" {
		return seriesMark(it.Title)
	}
	return filmMark(it.FID)
}

// entry is a title of the grid, as the web page's card has it but with the
// large poster.
func (a *API) entry(it portal.Item) catalogItem {
	x := a.cards([]portal.Item{it})[0]
	return catalogItem{Ref: entryRef(it.FID), Title: x.Title, Year: x.Year, Poster: a.picture(it.Img, it.Thumb), Badges: x.Badges}
}

// appCatalogItems: GET /api/app/catalog/items?kind=&genre=&sort=&cursor=
func (a *API) appCatalogItems(c *call) {
	q := c.r.URL.Query()
	kind, genre, order := q.Get("kind"), q.Get("genre"), q.Get("sort")
	if !kindParam(c, kind) {
		return
	}
	if genre != "" {
		order = "" // no sort works with a genre
	}
	bad := func() { c.error(http.StatusBadRequest, "Неверный запрос") }
	ctx, cancel := context.WithTimeout(c.r.Context(), a.budget)
	defer cancel()
	soon, stop := context.WithTimeout(ctx, a.soon)
	defer stop()
	root, err := c.lib.Root(ctx)
	if err != nil {
		c.fail(err)
		return
	}
	var req portal.Request
	if genre != "" {
		var ok bool
		if req, ok = genreRequest(root, genre); !ok {
			bad()
			return
		}
	}
	var asked int64 // the section of the sort
	if order != "" {
		id, err := strconv.ParseInt(strings.TrimPrefix(order, "c"), 10, 64)
		if _, ok := sectionOf(root, id); err != nil || !ok || sectionID(id) != order {
			bad()
			return
		}
		asked = id
	}
	at := walkPlace{Query: listQuery(c.lib, kind, genre, order)}
	if cursor := q.Get("cursor"); cursor != "" {
		query := at.Query
		raw, ok := "", len(cursor) <= maxCursor
		if ok {
			raw, ok = a.proxy.Unseal(cursorScope, cursor)
		}
		at = walkPlace{}
		if !ok || json.Unmarshal([]byte(raw), &at) != nil || at.Query != query || at.At < 0 || len(at.Seen)%4 != 0 {
			bad()
			return
		}
	} else if genre != "" {
		if items, rest, ok := a.keptHead(at.Query); ok {
			a.refreshHead(c.lib, req, kind, at.Query)
			a.answerItems(c, items, rest)
			return
		}
	} else {
		if at.Section = asked; asked == 0 {
			sections, err := a.sectionsOf(ctx, c.lib, root, kind)
			if err != nil {
				c.fail(err)
				return
			}
			if len(sections) == 0 {
				c.json(catalogOut{Items: []catalogItem{}})
				return
			}
			at.Section = sections[0].ID
		}
	}
	if genre == "" {
		section, ok := sectionOf(root, at.Section)
		if !ok {
			bad()
			return
		}
		req, soon = section.Request, nil
	}
	items, more, err := a.walk(ctx, walkHow{soon: soon, limit: catalogPage}, c.lib, req, kind, &at)
	if err != nil {
		c.fail(err)
		return
	}
	if !more {
		a.answerItems(c, items, nil)
		return
	}
	a.answerItems(c, items, &at)
}

// answerItems answers a page of the grid; rest is where it goes on, nil at the
// end.
func (a *API) answerItems(c *call, items []portal.Item, rest *walkPlace) {
	out := catalogOut{Items: make([]catalogItem, len(items))}
	for i, it := range items {
		out.Items[i] = a.entry(it)
	}
	if rest != nil {
		raw, err := json.Marshal(rest)
		if err != nil {
			c.fail(err)
			return
		}
		out.Cursor = a.proxy.Seal(cursorScope, string(raw))
	}
	c.json(out)
}

// walkHow is how a walk goes.
type walkHow struct {
	soon  context.Context // see walk; nil: nothing is judged
	limit int             // the most titles it takes
	quiet bool            // nobody waits: one entry is judged at a time
}

// walk collects the titles of the kind from at on, leaving at where it
// stopped; false: the library has no more. It fails only with nothing to show
// and nothing passed.
//
// soon, set for a genre's list, has films marked as seasons judged: once there
// is something to show, the page ends before an entry whose verdict is not
// there when soon ends, and the next call takes it up. With nothing to show the
// verdict is waited for until ctx ends; then a series' list shows the entry, as
// its type says, and a films' list leaves it to the next call.
func (a *API) walk(ctx context.Context, how walkHow, lib *portal.Client, req portal.Request, kind string, at *walkPlace) ([]portal.Item, bool, error) {
	soon, out := how.soon, []portal.Item{}
	seen := map[uint32]bool{}
	for i := 0; i+4 <= len(at.Seen); i += 4 {
		seen[binary.BigEndian.Uint32(at.Seen[i:])] = true
	}
	// this answer's series: their place and the earliest season met
	shown := map[uint32]int{}
	first := map[uint32]int{}
	judged := false
	for asked := 0; asked < catalogRequests; asked++ {
		l, err := lib.CatalogPage(ctx, req.Page(at.Page))
		if err != nil {
			if len(out) > 0 || (asked > 0 && ctx.Err() != nil) {
				return out, true, nil
			}
			return nil, false, err
		}
		at.odd = l.Odd
		if soon != nil && !how.quiet && l.Next != "" && l.Next != at.Page {
			a.readAhead(ctx, lib, req.Page(l.Next))
		}
		for ; at.At < len(l.Items); at.At++ {
			it := l.Items[at.At]
			if soon != nil && it.Seasonless() {
				judged = true
				if !how.quiet {
					a.checkNext(ctx, lib, l.Items[at.At:])
				}
				k, wait := a.check(ctx, lib, it), ctx
				if len(out) > 0 {
					wait = soon
				}
				switch {
				case !k.wait(wait):
					if len(out) > 0 || kind == "movie" {
						return out, true, nil
					}
				case k.film:
					it = it.AsFilm()
				case !k.known:
					at.unknown++
				}
			}
			if !ofKind(it, kind) {
				continue
			}
			mark := markOf(kind, it)
			if kind == "series" {
				n := portal.SeasonNumber(it)
				if i, ok := shown[mark]; ok {
					if n < first[mark] && it.Year > 0 {
						out[i].Year, first[mark] = it.Year, n
					}
					continue
				}
			}
			if seen[mark] {
				continue // a film too: the pages move when the library adds one
			}
			if len(out) >= how.limit {
				return out, true, nil
			}
			if kind == "series" {
				shown[mark], first[mark] = len(out), portal.SeasonNumber(it)
			}
			seen[mark] = true
			at.see(mark)
			out = append(out, it)
		}
		// a library that names the same page again is at its end
		if l.Next == "" || l.Next == at.Page {
			return out, false, nil
		}
		at.Page, at.At = l.Next, 0
		if len(out) >= how.limit || (judged && len(out) > 0 && soon.Err() != nil) {
			break
		}
	}
	return out, true, nil
}

// readAhead has the library's next page read, and judged, while this one is
// walked: a genre may hold few titles of the kind a page. The library's client
// keeps the page for the walk.
func (a *API) readAhead(ctx context.Context, lib *portal.Client, req portal.Request) {
	a.looking.Add(1)
	go func(ctx context.Context) {
		defer a.looking.Done()
		ctx, cancel := context.WithTimeout(ctx, lookupBudget)
		defer cancel()
		if l, err := lib.CatalogPage(ctx, req); err == nil && a.client.Load() == lib {
			a.checkNext(ctx, lib, l.Items)
		}
	}(context.WithoutCancel(ctx))
}

// checkNext starts the verdicts on the first entries ahead that need one.
func (a *API) checkNext(ctx context.Context, lib *portal.Client, items []portal.Item) {
	n := 0
	for _, it := range items {
		if it.Seasonless() {
			a.check(ctx, lib, it)
			if n++; n == checkAhead {
				return
			}
		}
	}
}

// --- open ---

type openKey struct {
	lib  *portal.Client
	kind string
	fid  int64
}

type opened struct {
	id    int // 0: no title certainly is this entry
	until time.Time
}

// appCatalogOpen: POST /api/app/catalog/open {kind, ref} — the server's title
// of an entry, when it certainly is one; else the step of the way «Провайдер».
func (a *API) appCatalogOpen(c *call) {
	var in struct {
		Kind string `json:"kind"`
		Ref  string `json:"ref"`
	}
	if !c.body(&in) || !kindParam(c, in.Kind) {
		return
	}
	r, ok := parseRef(in.Ref)
	if !ok || r.kind != 't' {
		c.error(http.StatusBadRequest, "Неверный запрос")
		return
	}
	id, err := a.titleOf(c.r.Context(), openKey{c.lib, in.Kind, r.fid})
	if err != nil {
		c.fail(err)
		return
	}
	if id > 0 {
		c.json(map[string]int{"tmdbId": id})
		return
	}
	c.json(map[string]string{"way": wayWatch, "ref": entryRef(r.fid)})
}

// titleOf is the TMDB id of an entry, 0 when none is certain. It fails when
// the library does.
func (a *API) titleOf(ctx context.Context, key openKey) (int, error) {
	a.mu.Lock()
	o, ok := a.opened[key]
	a.mu.Unlock()
	if ok && time.Now().Before(o.until) {
		return o.id, nil
	}
	select {
	case a.openSlots <- struct{}{}:
		defer func() { <-a.openSlots }()
	case <-ctx.Done():
		return 0, ctx.Err()
	}
	f, err := key.lib.Flick(ctx, key.fid, false)
	if err != nil {
		return 0, err
	}
	ok, sure := a.opensAs(ctx, key.lib, key.kind, f)
	if !ok {
		return 0, errNotFound
	}
	if !sure {
		return 0, ctx.Err() // as below: nothing to keep
	}
	id, known, err := a.tmdbOf(ctx, key.lib, key.kind, f.Item)
	if err != nil {
		return 0, err
	}
	if !known {
		return 0, ctx.Err() // the metadata did not answer: nothing to keep
	}
	ttl := openedTTL
	if id == 0 {
		ttl = notOpenedTTL
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.opened) >= maxKept {
		clear(a.opened)
	}
	if a.client.Load() == key.lib {
		a.opened[key] = opened{id, time.Now().Add(ttl)}
	}
	return id, nil
}
