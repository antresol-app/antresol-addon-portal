package store

import (
	"testing"
	"time"
)

func TestHeadsOutliveARestart(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	s.SetHead("a", Head{Items: []HeadItem{{Type: "stream", FID: 1, Title: "A"}}, Rest: []byte(`{"p":"2"}`)})
	if err := s.SaveHeads(); err != nil {
		t.Fatal(err)
	}
	if s, err = Open(dir); err != nil {
		t.Fatal(err)
	}
	if h, ok := s.Head("a"); !ok || len(h.Items) != 1 || string(h.Rest) != `{"p":"2"}` || !s.Begun() {
		t.Fatal(h, ok)
	}
	s.now = func() time.Time { return time.Now().Add(headKept + time.Minute) }
	if _, ok := s.Head("a"); ok {
		t.Error("one too old is shown")
	}
}
