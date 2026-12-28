package api

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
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
