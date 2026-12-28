package api

// The genres read ahead. Which entries marked as seasons are films is asked of
// the library one by one, and it may take seconds over each, and a genre may
// hold few series among its films: the first visit would fill slowly. Once an
// app has asked for the genres, the beginning of every genre's list of films
// and of series is read in the background, one entry at a time, and again every
// day, and kept (heads.go). After a restart it goes on by itself, past what is
// fresh.

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/antresol-app/antresol-addon-portal/internal/portal"
)

const (
	// warmSaved is how many lists are read between two writes.
	warmSaved  = 5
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
	if a.cfg.Store.Begun() {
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
	if a.warmOff || a.warmStop != nil || a.client.Load() != lib {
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

// warmRound reads the beginning of every genre's list, the series' first: they
// are the rare ones. True: some went unanswered.
func (a *API) warmRound(ctx context.Context, lib *portal.Client) bool {
	ctx, cancel := context.WithTimeout(ctx, warmBudget)
	defer cancel()
	defer a.cfg.Store.SaveHeads()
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
	lists, kept, titles, failed, refused, unknown := 0, 0, 0, 0, 0, 0
	for _, kind := range []string{"series", "movie"} {
		for i, o := range genres {
			if ctx.Err() != nil {
				break
			}
			query := listQuery(lib, kind, genreID(o.Request), "")
			if a.freshHead(query) {
				kept++
				continue
			}
			n, un, err := a.readHead(ctx, lib, portal.Request(nil).With(o.Request), kind, query)
			unknown += un
			if err != nil {
				// this list only: the others may well be read
				if errors.Is(err, portal.ErrRefused) {
					refused++
				} else {
					failed++
				}
				log.Printf("portal: genres ahead: genre %d of %d, %s: not read: %v", i+1, len(genres), kind, err)
				continue
			}
			titles += n
			if lists++; lists%warmSaved == 0 {
				a.cfg.Store.SaveHeads()
			}
		}
	}
	log.Printf("portal: genres ahead: done in %s: %d lists read (%d titles), %d were fresh, not read: %d, refused: %d, entries unanswered: %d",
		time.Since(began).Round(time.Second), lists, titles, kept, failed, refused, unknown)
	return failed+unknown > 0 || ctx.Err() != nil
}

// unanswerable: the library did answer, and asking again brings the same.
func unanswerable(err error) bool {
	return errors.Is(err, portal.ErrRefused) || errors.Is(err, portal.ErrBadAnswer)
}
