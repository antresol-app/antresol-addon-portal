package api

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/antresol-app/antresol-addon-portal/internal/portal"
)

const (
	matchTTL = 30 * time.Minute
	missTTL  = time.Minute // the server could not say what the title is
	maxKept  = 1000
)

type match struct {
	items []portal.Item
	known bool // the server said what the title is
	until time.Time
}

// match is the library's entries that certainly are the server's title: a
// film's versions or a series' seasons; none when unsure.
func (a *API) match(ctx context.Context, lib *portal.Client, kind string, tmdbID int) ([]portal.Item, error) {
	items, _, err := a.lookUp(ctx, lib, kind, tmdbID)
	return items, err
}

// lookUp is match, and whether the server could say what the title is: if not,
// no entries says nothing about the library.
func (a *API) lookUp(ctx context.Context, lib *portal.Client, kind string, tmdbID int) ([]portal.Item, bool, error) {
	key := kind + ":" + strconv.Itoa(tmdbID)
	a.mu.Lock()
	m, ok := a.matches[key]
	a.mu.Unlock()
	if ok && time.Now().Before(m.until) {
		return m.items, m.known, nil
	}
	ttl := matchTTL
	var found []portal.Item
	want, err := a.cfg.Titles.Want(ctx, kind, tmdbID)
	if err != nil {
		ttl = missTTL
	} else {
		var asked []string
		// the library's language first, the original name when that finds nothing
		for _, title := range want.Titles {
			q := portal.ParseTitle(title).Name
			if slices.Contains(asked, portal.Key(q)) || portal.Key(q) == "" {
				continue
			}
			asked = append(asked, portal.Key(q))
			l, err := lib.Search(ctx, q, "")
			if err != nil {
				return nil, false, err
			}
			items, sure := l.Items, true
			if kind == "movie" {
				items, sure = a.films(ctx, lib, items, want)
			}
			if !sure {
				ttl = missTTL // a film marked as a season may be missing
			}
			if found = portal.Match(items, want); len(found) > 0 {
				break
			}
		}
	}
	if ctx.Err() != nil {
		return nil, false, ctx.Err()
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.matches) >= maxKept {
		clear(a.matches)
	}
	if a.client.Load() == lib {
		a.matches[key] = match{found, err == nil, time.Now().Add(ttl)}
	}
	return found, err == nil, nil
}

// matchRoute: GET /api/match?kind=movie|series&tmdbId= — whether the library
// has the title.
func (a *API) matchRoute(c *call) {
	out := struct {
		Found bool  `json:"found"`
		FID   int64 `json:"fid,omitempty"`
	}{}
	kind := c.r.URL.Query().Get("kind")
	id, err := strconv.Atoi(c.r.URL.Query().Get("tmdbId"))
	if (kind != "movie" && kind != "series") || err != nil || id <= 0 {
		c.error(http.StatusBadRequest, "Неверный запрос")
		return
	}
	if c.lib != nil {
		items, err := a.match(c.r.Context(), c.lib, kind, id)
		if err != nil {
			c.fail(err)
			return
		}
		if len(items) > 0 {
			out.Found, out.FID = true, items[0].FID
		}
	}
	c.json(out)
}
