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
	"github.com/antresol-app/antresol-addon-portal/internal/store"
)

const (
	verdictTTL = 24 * time.Hour
	// checksAtOnce leaves two of the library's six requests to the person.
	checksAtOnce = 4
	// searchesAtOnce is how many entries the metadata is asked about at a time.
	searchesAtOnce = 6
	// checkAhead is how many entries of a list are judged before their turn: a
	// page of the library.
	checkAhead = 30
	// How long a verdict outlives a restart. A film stays one, and so does what
	// has several episodes; an entry of one may only have begun, or the
	// metadata may learn of the film.
	filmKept, seriesKept = 30 * 24 * time.Hour, 3 * 24 * time.Hour
	// unclearKept is for an entry the library refuses to tell of: a series, as
	// its type says, rather than asked about at every visit.
	unclearKept = 3 * time.Hour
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
	entry := store.Named{Library: lib.Link().HostPort(), FID: it.FID, Name: portal.Key(it.Title), Year: it.Year}
	if film, ok := a.cfg.Store.Verdict(entry); ok {
		k.film, k.known, k.until = film, true, time.Now().Add(verdictTTL)
		close(k.done)
		return k
	}
	a.checking++
	a.looking.Add(1)
	go func(ctx context.Context) {
		defer a.looking.Done()
		ctx, cancel := context.WithTimeout(ctx, lookupBudget)
		defer cancel()
		film, keep := a.judge(ctx, lib, it)
		k.film, k.known = film, keep > 0
		ttl := min(keep, verdictTTL)
		if !k.known {
			ttl = missTTL
		}
		k.until = time.Now().Add(ttl)
		close(k.done)
		if k.known {
			a.cfg.Store.SetVerdict(entry, film, keep)
		}
		a.mu.Lock()
		a.checking--
		last := a.checking == 0
		a.mu.Unlock()
		if last {
			a.cfg.Store.SaveVerdicts() // one write for a page's worth
		}
	}(context.WithoutCancel(ctx))
	return k
}

// slot runs f once one of slots is free; false: ctx ended first.
func slot(ctx context.Context, slots chan struct{}, f func()) bool {
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
		f()
		return true
	case <-ctx.Done():
		return false
	}
}

// searched is dated in its turn at the metadata.
func (a *API) searched(ctx context.Context, kind string, it portal.Item, years ...int) (ids []int, all bool, err error) {
	if !slot(ctx, a.searchSlots, func() { ids, all, err = a.dated(ctx, kind, it, years...) }) {
		err = ctx.Err()
	}
	return ids, all, err
}

// judge is the verdict and how long it holds; 0: there is none, the metadata or
// the library did not answer.
func (a *API) judge(ctx context.Context, lib *portal.Client, it portal.Item) (film bool, keep time.Duration) {
	if portal.Key(it.Title) == "" || it.Year == 0 {
		return false, seriesKept
	}
	// how far the nearest film is: its own year, or one off
	off := -1
	for i, years := range [][]int{{it.Year}, {it.Year - 1, it.Year + 1}} {
		ids, _, err := a.searched(ctx, "movie", it, years...)
		if err != nil {
			return false, 0
		}
		if len(ids) > 0 {
			off = i
			break
		}
	}
	if off < 0 {
		return false, seriesKept
	}
	var f portal.Flick
	var err error
	if !slot(ctx, a.checkSlots, func() { f, err = lib.Flick(ctx, it.FID, false) }) {
		return false, 0
	}
	if unanswerable(err) {
		return false, unclearKept
	}
	if err != nil {
		return false, 0
	}
	if !f.OnePart() {
		return false, filmKept
	}
	// only a series of the entry's own year matches better than a film a year off
	if off > 0 {
		ids, all, err := a.searched(ctx, "series", it, it.Year)
		if err != nil {
			return false, 0
		}
		if len(ids) > 0 || !all {
			return false, seriesKept
		}
	}
	return true, filmKept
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
