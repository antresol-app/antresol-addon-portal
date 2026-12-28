package api

// The beginnings of the genres' lists. A genre is one list of films and series
// together, and may hold a series a page: collecting the first rows of a kind
// takes many requests, one after another. So they are collected ahead (warm.go)
// and kept on disk; a genre opens with what is kept, and goes on from there.
// One shown when it is older than headFresh is read anew behind the answer.

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/antresol-app/antresol-addon-portal/internal/portal"
	"github.com/antresol-app/antresol-addon-portal/internal/store"
)

const (
	// headTitles are enough for the rows a television shows at first; a page of
	// the library more is taken whole, up to catalogPage.
	headTitles = 18
	// headWalks bounds the requests for one list: catalogRequests each.
	headWalks = 5
	// headDeep is the same for a beginning that is short after those.
	headDeep    = 40
	headWhole   = 7 * 24 * time.Hour
	headFresh   = time.Hour
	headRefresh = 5 * time.Minute
)

// listQuery names a list: what its cursors are of, and its kept beginning.
func listQuery(lib *portal.Client, kind, genre, order string) string {
	return strings.Join([]string{lib.Link().HostPort(), kind, genre, order}, "|")
}

// keptHead is the kept beginning of a list and where it goes on (nil: nowhere).
func (a *API) keptHead(query string) ([]portal.Item, *walkPlace, bool) {
	h, ok := a.cfg.Store.Head(query)
	if !ok {
		return nil, nil, false
	}
	var rest *walkPlace
	if len(h.Rest) > 0 && (json.Unmarshal(h.Rest, &rest) != nil || rest == nil || rest.Query != query) {
		return nil, nil, false
	}
	items := make([]portal.Item, len(h.Items))
	for i, x := range h.Items {
		items[i] = portal.Item{Type: x.Type, FID: x.FID, Title: x.Title, Year: x.Year, Img: x.Img, Thumb: x.Thumb, UHD: x.UHD, HDR: x.HDR}
	}
	return items, rest, true
}

// freshHead reports a kept beginning that need not be read again yet.
func (a *API) freshHead(query string) bool {
	h, ok := a.cfg.Store.Head(query)
	short := len(h.Items) < headTitles && len(h.Rest) > 0 && !h.Deep
	return ok && !h.Part && !short && time.Since(h.At) < headFresh
}

// headRead is how the reading of a beginning went.
type headRead struct {
	titles  int
	unknown int    // the entries that went unanswered
	odd     string // the answer taken for the list's end (portal.List.Odd)
}

// readHead collects the beginning of a genre's list and keeps it. The first
// pages are read anew; what an earlier reading found past them stays, and a
// beginning still short goes on from where that one stopped: rare titles may
// lie over a hundred pages apart. The whole is read anew every headWhole. When
// the library fails midway what there is is kept, unless there was more before.
func (a *API) readHead(ctx context.Context, lib *portal.Client, req portal.Request, kind, query string) (headRead, error) {
	at := walkPlace{Query: query}
	var items []portal.Item
	var err error
	more := true
	read := func(walks int) {
		for n := 0; n < walks && more && err == nil && len(items) < headTitles; n++ {
			var got []portal.Item
			got, more, err = a.walkAhead(ctx, lib, req, kind, &at, catalogPage-len(items))
			items = append(items, got...)
		}
	}
	read(headWalks)
	whole := time.Now()
	old, _ := a.cfg.Store.Head(query)
	before, rest, kept := a.keptHead(query)
	if kept && more && len(items) < headTitles && time.Since(old.Whole) < headWhole {
		whole = old.Whole
		more = rest != nil
		items, at = joined(kind, items, at, before, rest)
	}
	deep := len(items) < headTitles && more && err == nil
	if deep {
		read(headDeep)
	}
	out := headRead{len(items), at.unknown, at.odd}
	if ctx.Err() != nil && len(items) <= len(before) {
		return out, ctx.Err()
	}
	if err != nil && (len(items) == 0 || len(items) < len(before)) {
		return out, err
	}
	h := store.Head{Part: err != nil || at.unknown > 0, Whole: whole, Deep: deep && err == nil}
	for _, x := range items {
		h.Items = append(h.Items, store.HeadItem{Type: x.Type, FID: x.FID, Title: x.Title, Year: x.Year, Img: x.Img, Thumb: x.Thumb, UHD: x.UHD, HDR: x.HDR})
	}
	if more {
		raw, jerr := json.Marshal(at)
		if jerr != nil {
			return out, jerr
		}
		h.Rest = raw
	}
	a.mu.Lock()
	if a.client.Load() == lib {
		a.cfg.Store.SetHead(query, h)
	}
	a.mu.Unlock()
	return out, err
}

// joined is the pages read anew followed by what was found past them before,
// and the place where that reading stopped.
func joined(kind string, items []portal.Item, at walkPlace, before []portal.Item, rest *walkPlace) ([]portal.Item, walkPlace) {
	have := map[uint32]bool{}
	for _, it := range items {
		have[markOf(kind, it)] = true
	}
	for _, it := range before {
		if m := markOf(kind, it); !have[m] {
			have[m] = true
			items = append(items, it)
		}
	}
	if rest == nil {
		return items, at
	}
	end := *rest
	end.unknown, end.odd, end.Seen = at.unknown, at.odd, nil
	for _, it := range items {
		end.see(markOf(kind, it))
	}
	return items, end
}

// walkAhead is a walk that takes its time, and asks again once when the library
// does not answer; at stays where it was until then.
func (a *API) walkAhead(ctx context.Context, lib *portal.Client, req portal.Request, kind string, at *walkPlace, limit int) ([]portal.Item, bool, error) {
	how := walkHow{soon: ctx, limit: limit, quiet: true}
	items, more, err := a.walk(ctx, how, lib, req, kind, at)
	if err == nil || errors.Is(err, portal.ErrRefused) {
		return items, more, err
	}
	select {
	case <-time.After(a.warmSoon):
	case <-ctx.Done():
		return nil, true, ctx.Err()
	}
	return a.walk(ctx, how, lib, req, kind, at)
}

// refreshHead reads a shown beginning anew behind the answer, one at a time for
// a list.
func (a *API) refreshHead(lib *portal.Client, req portal.Request, kind, query string) {
	if a.freshHead(query) {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.refreshing[query] {
		return
	}
	a.refreshing[query] = true
	a.looking.Add(1)
	go func() {
		defer a.looking.Done()
		ctx, cancel := context.WithTimeout(context.Background(), headRefresh)
		defer cancel()
		a.readHead(ctx, lib, req, kind, query)
		a.cfg.Store.SaveHeads()
		a.mu.Lock()
		delete(a.refreshing, query)
		a.mu.Unlock()
	}()
}
