package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/antresol-app/antresol-addon-portal/internal/fakeportal"
	"github.com/antresol-app/antresol-addon-portal/internal/store"
)

// aheadWorld is a library whose genres were read ahead, then started over: only
// what is on disk is known.
func aheadWorld(t *testing.T, wrap func(http.Handler) http.Handler) *world {
	t.Helper()
	w, _ := partsWorld(t, wrap)
	w.fake.PerPage = 4
	if w.api.warmRound(t.Context(), w.api.client.Load()) {
		t.Fatal("something was missed")
	}
	st, err := store.Open(w.dir)
	if err != nil {
		t.Fatal(err)
	}
	w.api.cfg.Store = st
	return w.linked()
}

// A genre read ahead opens with no request for its list, and holds and goes on
// with the same titles as one read at the visit.
func TestAGenreOpensWithWhatIsKept(t *testing.T) {
	live, _ := partsWorld(t, nil)
	live.fake.PerPage = 4
	w := aheadWorld(t, nil)
	for _, genre := range []string{"Комедии", "Драмы", "Фантастика"} {
		for _, kind := range []string{"series", "movie"} {
			id := live.genre(genre)
			want := live.every(kind, id, true)
			w.genre(genre)
			calls := w.fake.Calls.Load()
			first := w.items(kind, id, "", "")
			if n := w.fake.Calls.Load() - calls; n != 0 {
				t.Error(genre, kind, "asked the library:", n)
			}
			if len(want) > 0 && (len(first.Items) < min(len(want), headTitles) || first.Items[0].Poster == "") {
				t.Error(genre, kind, first.Items)
			}
			if got := w.every(kind, id, true); !slices.Equal(got, want) {
				t.Errorf("%s %s: %v, want %v", genre, kind, got, want)
			}
		}
	}
}

// One kept for more than headFresh is shown and read anew behind the answer; a
// library that is down leaves it as it was.
func TestAKeptGenreIsReadAnew(t *testing.T) {
	var down atomic.Bool
	w := aheadWorld(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			if down.Load() {
				rw.WriteHeader(http.StatusBadGateway)
				return
			}
			next.ServeHTTP(rw, r)
		})
	})
	w.api.warmSoon = 0
	id := w.genre("Комедии")
	query := listQuery(w.api.client.Load(), "series", id, "")
	old := store.Head{Items: []store.HeadItem{{Type: "multistream", FID: 999, Title: "Старое"}}, Part: true}
	w.api.cfg.Store.SetHead(query, old)

	down.Store(true)
	for range 2 {
		if got := refs(w.items("series", id, "", "")); !slices.Equal(got, []string{"t:999"}) {
			t.Fatal(got)
		}
		w.api.WaitOffers()
	}
	down.Store(false)
	w.linked() // past the failure kept
	w.genre("Комедии")
	w.items("series", id, "", "")
	w.api.WaitOffers()
	if got := refs(w.items("series", id, "", "")); !slices.Equal(got, []string{"t:403", "t:310"}) {
		t.Fatal(got)
	}
	calls := w.fake.Calls.Load()
	w.api.WaitOffers()
	w.items("series", id, "", "")
	w.api.WaitOffers()
	if n := w.fake.Calls.Load() - calls; n != 0 {
		t.Error("a fresh one was read again:", n)
	}
}

// A round goes past the lists read lately.
func TestARoundSkipsWhatIsFresh(t *testing.T) {
	w := aheadWorld(t, nil)
	lib := w.api.client.Load()
	if _, err := lib.Root(t.Context()); err != nil {
		t.Fatal(err)
	}
	calls := w.fake.Calls.Load()
	if w.api.warmRound(t.Context(), lib) {
		t.Error("something was missed")
	}
	if n := w.fake.Calls.Load() - calls; n != 0 {
		t.Error("asked again:", n)
	}
	b, err := os.ReadFile(filepath.Join(w.dir, "heads.json"))
	if err != nil || strings.Contains(string(b), fakeportal.Key) {
		t.Error("the key is in the file, or there is none:", err)
	}
}

// A genre whose series lie far apart is read until there are enough of them,
// and later goes on from where it stopped; the first pages are read anew.
func TestARareGenreIsReadDeep(t *testing.T) {
	var calls, fresh atomic.Int32
	w := oddWorld(t, func(body map[string]any) any {
		if body["filter"] != "on" {
			return nil
		}
		calls.Add(1)
		offset, _ := body["offset"].(float64)
		n := int(offset)
		items := []any{map[string]any{"type": "stream", "title": "Фильм " + strconv.Itoa(n), "fid": 5000 + n, "year": 2000}}
		if n%10 == 9 {
			items = append(items, seasonEntry(7000+n, "Редкий "+strconv.Itoa(n)+". Сезон 1.", 2001))
		}
		if n == 2 && fresh.Load() > 0 {
			items = append(items, seasonEntry(8000, "Новый. Сезон 1.", 2026))
		}
		items = append(items, map[string]any{"type": "next", "title": "next", "request": map[string]any{"offset": n + 1}})
		if n == 400 {
			return json.RawMessage(`{"type":"category","items":[]}`)
		}
		return map[string]any{"type": "category", "items": items}
	})
	w.api.warmSoon = 0
	lib := w.api.client.Load()
	root, err := lib.Root(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	id := w.genre("Комедии")
	req, _ := genreRequest(root, id)
	query := listQuery(lib, "series", id, "")
	read := func() ([]string, int) {
		t.Helper()
		w.linked() // no page is kept
		lib := w.api.client.Load()
		calls.Store(0)
		if _, err := w.api.readHead(t.Context(), lib, req, "series", query); err != nil {
			t.Fatal(err)
		}
		items, _, _ := w.api.keptHead(query)
		var names []string
		for _, it := range items {
			names = append(names, it.Title)
		}
		return names, int(calls.Load())
	}

	// kept by an older version: short, and not to be read again for an hour
	w.api.cfg.Store.SetHead(query, store.Head{Items: []store.HeadItem{{Type: "multistream", FID: 7009, Title: "Редкий 9. Сезон 1."}}, Rest: []byte(`{"q":` + strconv.Quote(query) + `,"p":"25"}`)})
	if w.api.freshHead(query) {
		t.Error("a short beginning is taken for whole")
	}
	first, n := read()
	// a page's rest is taken whole, so up to a page's walk more
	if len(first) < headTitles || n < 10*headTitles || !w.api.freshHead(query) {
		t.Fatal(len(first), n)
	}
	fresh.Store(1)
	second, n := read()
	if n > headWalks*catalogRequests {
		t.Error("read from the start again, requests:", n)
	}
	if want := append([]string{"Новый. Сезон 1."}, first...); !slices.Equal(second, want) {
		t.Errorf("%v, want %v", second, want)
	}
	// and the list goes on after them with no title twice
	w.genre("Комедии")
	got := w.every("series", id, true)
	seen := map[string]bool{}
	for _, r := range got {
		if seen[r] {
			t.Error("twice:", r)
		}
		seen[r] = true
	}
	if len(got) != 41 { // 40 in 400 pages and the new one
		t.Error(len(got), got)
	}
}
