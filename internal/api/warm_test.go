package api

import (
	"slices"
	"testing"
)

// The genres asked for: their entries are judged before anyone opens one, once.
func TestGenresAreJudgedAhead(t *testing.T) {
	w, m := partsWorld(t, nil)
	w.api.warmPages = warmPages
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
