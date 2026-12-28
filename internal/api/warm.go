package api

// The genres judged ahead. Which entries marked as seasons are films is asked
// of the library one by one, and it may take seconds over each, so the first
// visit to a genre would fill slowly. Once an app has asked for the genres, the
// first pages of every genre are judged in the background, one entry at a time,
// and again every day; the verdicts are kept, so then only what is new is
// asked. After a restart it goes on by itself.

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/antresol-app/antresol-addon-portal/internal/portal"
)

const (
	// warmPages is how many of the library's pages of a genre are judged.
	warmPages  = 3
	warmEvery  = 24 * time.Hour
	warmBudget = time.Hour
	// what the library did not answer is asked for again: soon, once; then
	// after warmRetry, warmRetries times; then with the next day's round
	warmSoon    = 6 * time.Second
	warmRetry   = 10 * time.Minute
	warmRetries = 3
	// warmAfter leaves the first moments after a start to people.
	warmAfter = 30 * time.Second
)

// ResumeWarm goes on judging ahead after a restart, if it was ever begun.
func (a *API) ResumeWarm() {
	if a.cfg.Store.HasVerdicts() {
		time.AfterFunc(warmAfter, func() {
			if lib := a.client.Load(); lib != nil {
				a.warm(lib)
			}
		})
	}
}

// warm starts the rounds for a link, once.
func (a *API) warm(lib *portal.Client) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.warmPages == 0 || a.warmStop != nil || a.client.Load() != lib {
		return
	}
	ctx, stop := context.WithCancel(context.Background())
	a.warmStop = stop
	a.warming.Add(1)
	go func() {
		for retries := 0; ; {
			missed := a.warmRound(ctx, lib)
			if retries == 0 {
				a.warming.Done() // the first round is what tests wait for
			}
			pause := warmEvery
			if retries++; missed && retries%(warmRetries+1) != 0 {
				pause = warmRetry
			}
			select {
			case <-time.After(pause):
			case <-ctx.Done():
				return
			}
		}
	}()
}

// warmRound judges the first pages of every genre; true: some of them, or of
// their entries, went unanswered.
func (a *API) warmRound(ctx context.Context, lib *portal.Client) bool {
	ctx, cancel := context.WithTimeout(ctx, warmBudget)
	defer cancel()
	root, err := lib.Root(ctx)
	if err != nil {
		log.Print("portal: genres ahead: not begun: ", err)
		return true
	}
	g := a.genreGroup(ctx, root)
	if g < 0 {
		log.Print("portal: genres ahead: not begun: no genres are known")
		return true
	}
	genres := root.Filters[g].Options
	log.Printf("portal: genres ahead: %d genres", len(genres))
	began := time.Now()
	pages, entries, unread, unknown := 0, 0, 0, 0
	// every genre's first page before any genre's second
	at, over := make([]string, len(genres)), make([]bool, len(genres))
	for range a.warmPages {
		for i, o := range genres {
			if over[i] || ctx.Err() != nil {
				continue
			}
			l, err := a.warmPage(ctx, lib, portal.Request(nil).With(o.Request).Page(at[i]))
			if err != nil {
				// this genre only: the others may well answer
				over[i] = true
				if !unanswerable(err) {
					unread++
				}
				log.Printf("portal: genres ahead: genre %d of %d not read: %v", i+1, len(genres), err)
				continue
			}
			pages++
			for _, it := range l.Items {
				if it.Seasonless() && ctx.Err() == nil {
					entries++
					if _, known := a.isFilm(ctx, lib, it); !known {
						unknown++
					}
				}
			}
			over[i] = l.Next == "" || l.Next == at[i]
			at[i] = l.Next
		}
	}
	log.Printf("portal: genres ahead: done in %s: %d pages, %d entries, unanswered: %d genres, %d entries",
		time.Since(began).Round(time.Second), pages, entries, unread, unknown)
	return unread+unknown > 0 || ctx.Err() != nil
}

// warmPage is a page of the library, asked for twice when it does not answer.
func (a *API) warmPage(ctx context.Context, lib *portal.Client, req portal.Request) (portal.List, error) {
	l, err := lib.CatalogPage(ctx, req)
	if err == nil || unanswerable(err) {
		return l, err
	}
	select {
	case <-time.After(a.warmSoon):
	case <-ctx.Done():
		return l, ctx.Err()
	}
	return lib.CatalogPage(ctx, req)
}

// unanswerable: the library did answer, and asking again brings the same.
func unanswerable(err error) bool {
	return errors.Is(err, portal.ErrRefused) || errors.Is(err, portal.ErrBadAnswer)
}
