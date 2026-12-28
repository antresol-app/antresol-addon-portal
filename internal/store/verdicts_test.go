package store

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestVerdictsOutliveARestart(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	film, show := Named{"a.test:80", 1, "клад", 2008}, Named{"a.test:80", 2, "вечер", 2020}
	s.SetVerdict(film, true, time.Hour)
	s.SetVerdict(show, false, time.Minute)
	if err := s.SaveVerdicts(); err != nil {
		t.Fatal(err)
	}
	if s, err = Open(dir); err != nil {
		t.Fatal(err)
	}
	if is, ok := s.Verdict(film); !ok || !is {
		t.Error("the film is forgotten")
	}
	if is, ok := s.Verdict(show); !ok || is {
		t.Error("the series is forgotten")
	}
	other := film
	other.Name = "другой"
	if _, ok := s.Verdict(other); ok {
		t.Error("another title under the same number has its verdict")
	}
	s.now = func() time.Time { return time.Now().Add(2 * time.Minute) }
	if _, ok := s.Verdict(show); ok {
		t.Error("kept past its time")
	}

	if err := os.WriteFile(filepath.Join(dir, "verdicts.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir); err != nil {
		t.Error("a broken file stops the addon:", err)
	}
}
