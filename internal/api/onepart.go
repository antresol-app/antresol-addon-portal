package api

// Films marked as seasons. The library marks many a film «multistream», as it
// does a series' season, and its list says neither how many episodes there are
// nor how long it is. An entry that names no season in its title and holds one
// episode is a film when the server's metadata has a film of its name and year
// and no series of them matches better; else it stays a series.
//
// A verdict asks the metadata (one search for a film of the entry's year, four
// for one a year off, three when there is none) and, when there is a film, the
// library for the entry itself.

import (
	"context"
	"slices"
	"time"

	"github.com/antresol-app/antresol-addon-portal/internal/portal"
)

const (
	verdictTTL = 24 * time.Hour
	// checksAtOnce leaves one of the library's three requests to the person.
	checksAtOnce = 2
	// checkAhead is how many entries of a list are judged before their turn.
	checkAhead = 8
)

type checkKey struct {
	lib *portal.Client
	fid int64
}

// check is the verdict on one entry. The rest is read once done is closed.
type check struct {
	done        chan struct{}
	film, known bool // known false: the metadata or the library did not answer
	until       time.Time
}

// wait is true once the verdict is there, false if ctx ends first.
func (k *check) wait(ctx context.Context) bool {
	select {
	case <-k.done:
		return true
	default:
	}
	select {
	case <-k.done:
		return true
	case <-ctx.Done():
		return false
	}
}

// check is the verdict on an entry: the one kept or being reached, else a new
// one. It goes on after the call that asked.
func (a *API) check(ctx context.Context, lib *portal.Client, it portal.Item) *check {
	key := checkKey{lib, it.FID}
	a.mu.Lock()
	defer a.mu.Unlock()
	if k := a.checks[key]; k != nil {
		select {
		case <-k.done:
			if time.Now().Before(k.until) {
				return k
			}
		default:
			return k
		}
	}
	if len(a.checks) >= maxKept {
		clear(a.checks)
	}
	k := &check{done: make(chan struct{})}
	a.checks[key] = k
	a.looking.Add(1)
	go func(ctx context.Context) {
		defer a.looking.Done()
		defer close(k.done)
		ctx, cancel := context.WithTimeout(ctx, lookupBudget)
		defer cancel()
		select {
		case a.checkSlots <- struct{}{}:
			k.film, k.known = a.judge(ctx, lib, it)
			<-a.checkSlots
		case <-ctx.Done():
		}
		ttl := verdictTTL
		if !k.known {
			ttl = missTTL
		}
		k.until = time.Now().Add(ttl)
	}(context.WithoutCancel(ctx))
	return k
}

func (a *API) judge(ctx context.Context, lib *portal.Client, it portal.Item) (film, known bool) {
	if portal.Key(it.Title) == "" || it.Year == 0 {
		return false, true
	}
	// how far the nearest film is: its own year, or one off
	off := -1
	for i, years := range [][]int{{it.Year}, {it.Year - 1, it.Year + 1}} {
		ids, _, err := a.dated(ctx, "movie", it, years...)
		if err != nil {
			return false, false
		}
		if len(ids) > 0 {
			off = i
			break
		}
	}
	if off < 0 {
		return false, true
	}
	f, err := lib.Flick(ctx, it.FID, false)
	if err != nil {
		return false, false
	}
	if !f.OnePart() {
		return false, true
	}
	// only a series of the entry's own year matches better than a film a year off
	if off > 0 {
		ids, all, err := a.dated(ctx, "series", it, it.Year)
		if err != nil {
			return false, false
		}
		if len(ids) > 0 || !all {
			return false, true
		}
	}
	return true, true
}

// isFilm waits for the verdict on a seasonless entry.
func (a *API) isFilm(ctx context.Context, lib *portal.Client, it portal.Item) (film, known bool) {
	k := a.check(ctx, lib, it)
	if !k.wait(ctx) {
		return false, false
	}
	return k.film, k.known
}

// films marks as films those of a search that are the wanted film though the
// library marks them as seasons; false: one could not be judged.
func (a *API) films(ctx context.Context, lib *portal.Client, items []portal.Item, w portal.Want) ([]portal.Item, bool) {
	out, sure, judged := slices.Clone(items), true, 0
	for i, it := range out {
		named := slices.ContainsFunc(w.Titles, func(t string) bool { return portal.Key(t) == portal.Key(it.Title) })
		if !named || !it.Seasonless() || it.Year < w.Year-1 || it.Year > w.Year+1 || judged >= maxVersions {
			continue
		}
		judged++
		film, known := a.isFilm(ctx, lib, it)
		sure = sure && known
		if film {
			out[i] = it.AsFilm()
		}
	}
	return out, sure
}

// opensAs reports whether an entry opens as the kind. One that may be a film
// does while that is not ruled out; sure false: not known which it is.
func (a *API) opensAs(ctx context.Context, lib *portal.Client, kind string, f portal.Flick) (ok, sure bool) {
	switch {
	case kind == "series":
		return f.Multi(), true
	case !f.Multi():
		return true, true
	case !f.OnePart():
		return false, true
	}
	film, known := a.isFilm(ctx, lib, f.Item)
	return film || !known, known
}
