package store

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestStoreKeepsTheLinkPrivately(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if s.Link() != "" {
		t.Fatal("a link from nowhere")
	}
	if err := s.SetLink("portal::[key:k]http://example.test/"); err != nil {
		t.Fatal(err)
	}
	s, _ = Open(dir)
	if s.Link() != "portal::[key:k]http://example.test/" {
		t.Fatal(s.Link())
	}
	fi, err := os.Stat(filepath.Join(dir, "settings.json"))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatal(fi.Mode(), err)
	}
}

func TestProgress(t *testing.T) {
	dir := t.TempDir()
	s, _ := Open(dir)
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { at = at.Add(time.Second); return at }
	a := Entry{Library: "h:80", Title: "show", FID: 10, Episode: 1, Season: 1, Number: 1, PositionMs: 5_000, DurationMs: 100_000}
	b := a
	b.Episode, b.Number, b.PositionMs = 2, 2, 95_000
	for _, e := range []Entry{a, b} {
		if err := s.Save("u1", e); err != nil {
			t.Fatal(err)
		}
	}
	s, _ = Open(dir)
	got, ok := s.Get("u1", "h:80", 10, 1)
	if !ok || got.PositionMs != 5_000 || got.Watched() {
		t.Fatalf("%+v %v", got, ok)
	}
	if _, ok := s.Get("u2", "h:80", 10, 1); ok {
		t.Fatal("another profile's")
	}
	if _, ok := s.Get("u1", "other:80", 10, 1); ok {
		t.Fatal("another library's")
	}
	last, ok := s.Latest("u1", "h:80", "show")
	if !ok || last.Episode != 2 || !last.Watched() {
		t.Fatalf("%+v", last)
	}
	s.SetAudio("u1", "show", "English")
	if s.Audio("u1", "show") != "English" || s.Audio("u2", "show") != "" {
		t.Fatal("audio")
	}
}

func TestProgressIsBounded(t *testing.T) {
	s, _ := Open(t.TempDir())
	at := time.Unix(0, 0)
	s.now = func() time.Time { at = at.Add(time.Second); return at }
	for i := range maxEntries + 20 {
		s.Save("u", Entry{Library: "h", Title: strconv.Itoa(i), FID: int64(i + 1), PositionMs: 1})
	}
	if n := len(s.data.Profiles["u"].Entries); n != maxEntries {
		t.Fatal(n)
	}
	if _, ok := s.Get("u", "h", 1, 0); ok {
		t.Fatal("the oldest stayed")
	}
}
