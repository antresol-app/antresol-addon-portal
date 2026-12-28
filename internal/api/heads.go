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
	headWalks   = 5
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
	return ok && !h.Part && time.Since(h.At) < headFresh
}

// readHead collects the beginning of a genre's list and keeps it. It says how
// many titles it holds and how many entries went unanswered. When the library
// fails midway, a beginning kept before stays, else what there is is kept.
func (a *API) readHead(ctx context.Context, lib *portal.Client, req portal.Request, kind, query string) (titles, unknown int, err error) {
	at := walkPlace{Query: query}
	var items []portal.Item
	more := true
	for n := 0; n < headWalks && more && len(items) < headTitles; n++ {
		var got []portal.Item
		got, more, err = a.walkAhead(ctx, lib, req, kind, &at, catalogPage-len(items))
		if err != nil {
			break
		}
		items = append(items, got...)
	}
	if ctx.Err() != nil {
		return len(items), at.unknown, ctx.Err()
	}
	if err != nil {
		if _, _, kept := a.keptHead(query); kept || len(items) == 0 {
			return len(items), at.unknown, err
		}
	}
	h := store.Head{Part: err != nil || at.unknown > 0}
	for _, x := range items {
		h.Items = append(h.Items, store.HeadItem{Type: x.Type, FID: x.FID, Title: x.Title, Year: x.Year, Img: x.Img, Thumb: x.Thumb, UHD: x.UHD, HDR: x.HDR})
	}
	if more {
		raw, jerr := json.Marshal(at)
		if jerr != nil {
			return len(items), at.unknown, jerr
		}
		h.Rest = raw
	}
	a.mu.Lock()
	if a.client.Load() == lib {
		a.cfg.Store.SetHead(query, h)
	}
	a.mu.Unlock()
	return len(items), at.unknown, err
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
