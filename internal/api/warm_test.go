package api

import (
	"bytes"
	"io"
	"net/http"
	"slices"
	"sync/atomic"
	"testing"
)

// The genres asked for: their entries are judged before anyone opens one, once.
func TestGenresAreJudgedAhead(t *testing.T) {
	w, m := partsWorld(t, nil)
	w.api.warmOff = false
	comedy := w.genre("Комедии")
	w.api.warming.Wait()
	w.api.WaitOffers()

	asked := m.asked.Load()
	if got := w.every("series", comedy, true); !slices.Equal(got, []string{"t:403", "t:310"}) {
		t.Fatal(got)
	}
	if n := m.asked.Load() - asked; n != 0 {
		t.Error("the metadata was asked again:", n)
	}
	calls := w.fake.Calls.Load()
	w.genre("Комедии")
	w.api.warming.Wait()
	if n := w.fake.Calls.Load() - calls; n != 0 {
		t.Error("the genres were judged twice, calls:", n)
	}
}

// One genre the library does not answer for does not end the round, and what
// was missed is counted.
func TestAheadGoesOnPastAFailure(t *testing.T) {
	var fails atomic.Int32
	w, m := partsWorld(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(raw))
			if fails.Load() > 0 && fails.Add(-1) >= 0 {
				rw.WriteHeader(http.StatusBadGateway)
				return
			}
			next.ServeHTTP(rw, r)
		})
	})
	w.api.warmSoon = 0
	lib := w.api.client.Load()
	if _, err := lib.Root(t.Context()); err != nil {
		t.Fatal(err)
	}
	fails.Store(1 << 20)
	if !w.api.warmRound(t.Context(), lib) {
		t.Error("a round with failures says nothing was missed")
	}
	w.linked() // past the failures kept
	lib = w.api.client.Load()
	if _, err := lib.Root(t.Context()); err == nil {
		t.Fatal("the library is up")
	}
	fails.Store(0)
	w.linked()
	lib = w.api.client.Load()
	if _, err := lib.Root(t.Context()); err != nil {
		t.Fatal(err)
	}
	lib.FailureKept = 0
	fails.Store(2) // the first genre's page, and the same asked again: read at the round's end
	if w.api.warmRound(t.Context(), lib) {
		t.Error("what the library stumbled at was not read again")
	}
	w.api.WaitOffers()
	if m.asked.Load() == 0 {
		t.Error("the round stopped at the first failure")
	}
}

// An entry the library refuses to tell of is not asked about at every visit.
func TestARefusedEntryIsRemembered(t *testing.T) {
	var asked atomic.Int32
	w, _ := partsWorld(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(raw))
			if bytes.Contains(raw, []byte(`"flick"`)) {
				asked.Add(1)
				rw.WriteHeader(http.StatusForbidden)
				return
			}
			next.ServeHTTP(rw, r)
		})
	})
	comedy := w.genre("Комедии")
	want := w.every("series", comedy, true)
	if !slices.Contains(want, "t:401") || asked.Load() == 0 {
		t.Fatal(want, asked.Load())
	}
	w.api.mu.Lock()
	clear(w.api.checks) // a restart
	w.api.mu.Unlock()
	n := asked.Load()
	w.every("series", comedy, true)
	if asked.Load() != n {
		t.Error("asked again:", asked.Load()-n)
	}
}

func TestANewLinkEndsTheRounds(t *testing.T) {
	w, _ := partsWorld(t, nil)
	w.api.warmOff = false
	w.genre("Комедии")
	w.api.warming.Wait()
	w.linked()
	w.api.mu.Lock()
	defer w.api.mu.Unlock()
	if w.api.warmStop != nil {
		t.Error("the old link's rounds go on")
	}
}
