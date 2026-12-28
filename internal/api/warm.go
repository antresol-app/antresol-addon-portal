package api

// The genres judged ahead. Which entries marked as seasons are films is asked
// of the library one by one, and it may take seconds over each, so the first
// visit to a genre would fill slowly. Once an app has asked for the genres, the
// first pages of every genre are judged in the background, one entry at a time;
// the verdicts are kept, so the next days only what is new is asked.

import (
	"context"
	"time"

	"github.com/antresol-app/antresol-addon-portal/internal/portal"
)

const (
	// warmPages is how many of the library's pages of a genre are judged.
	warmPages  = 3
	warmEvery  = 24 * time.Hour
	warmRetry  = 10 * time.Minute
	warmBudget = time.Hour
)

func (a *API) warm(ctx context.Context, lib *portal.Client, genres []portal.FilterOption) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.warmPages == 0 || time.Since(a.warmed) < warmEvery || a.client.Load() != lib {
		return
	}
	a.warmed = time.Now()
	a.warming.Add(1)
	go func(ctx context.Context) {
		defer a.warming.Done()
		ctx, cancel := context.WithTimeout(ctx, warmBudget)
		defer cancel()
		// every genre's first page before any genre's second
		at := make([]string, len(genres))
		for n := range a.warmPages {
			for i, g := range genres {
				if n > 0 && at[i] == "" {
					continue
				}
				next, ok := a.warmPage(ctx, lib, portal.Request(nil).With(g.Request).Page(at[i]))
				if !ok {
					// not at once: a library that is down is left alone for a while
					a.mu.Lock()
					if a.client.Load() == lib {
						a.warmed = time.Now().Add(warmRetry - warmEvery)
					}
					a.mu.Unlock()
					return
				}
				at[i] = next
			}
		}
	}(context.WithoutCancel(ctx))
}

// warmPage judges one page and names the next; false: the link is gone, or the
// library does not answer.
func (a *API) warmPage(ctx context.Context, lib *portal.Client, req portal.Request) (string, bool) {
	if a.client.Load() != lib {
		return "", false
	}
	l, err := lib.CatalogPage(ctx, req)
	if err != nil {
		return "", false
	}
	for _, it := range l.Items {
		if !it.Seasonless() {
			continue
		}
		if a.client.Load() != lib || !a.check(ctx, lib, it).wait(ctx) {
			return "", false
		}
	}
	return l.Next, true
}
