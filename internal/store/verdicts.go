package store

import (
	"path/filepath"
	"time"
)

// maxVerdicts bounds the verdicts kept.
const maxVerdicts = 5000

// Named is an entry of a library, with its name: a number given to another
// title later is another entry.
type Named struct {
	Library string `json:"library"`
	FID     int64  `json:"fid"`
	Name    string `json:"name"`
	Year    int    `json:"year"`
}

type verdict struct {
	Film  bool      `json:"film"`
	Until time.Time `json:"until"`
}

type savedVerdict struct {
	Named
	verdict
}

// readVerdicts reads them; ones that do not read are found out again.
func (s *Store) readVerdicts() {
	var saved []savedVerdict
	s.verdicts = map[Named]verdict{}
	if read(filepath.Join(s.dir, "verdicts.json"), &saved) != nil {
		return
	}
	for _, v := range saved {
		if s.now().Before(v.Until) {
			s.verdicts[v.Named] = v.verdict
		}
	}
}

// Verdict is whether an entry was found to be a film; false: not known.
func (s *Store) Verdict(n Named) (film, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.verdicts[n]
	if !ok || !s.now().Before(v.Until) {
		return false, false
	}
	return v.Film, true
}

// Begun reports whether anything of the genres is kept.
func (s *Store) Begun() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.verdicts) > 0 || len(s.heads) > 0
}

// SetVerdict keeps one for ttl; SaveVerdicts writes it.
func (s *Store) SetVerdict(n Named, film bool, ttl time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.verdicts[n]; !ok && len(s.verdicts) >= maxVerdicts {
		clear(s.verdicts)
	}
	s.verdicts[n] = verdict{film, s.now().Add(ttl).UTC()}
	s.unsaved = true
}

// SaveVerdicts writes the verdicts when there are new ones.
func (s *Store) SaveVerdicts() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.unsaved {
		return nil
	}
	out := make([]savedVerdict, 0, len(s.verdicts))
	for n, v := range s.verdicts {
		if s.now().Before(v.Until) {
			out = append(out, savedVerdict{n, v})
		}
	}
	err := write(filepath.Join(s.dir, "verdicts.json"), out)
	s.unsaved = err != nil
	return err
}
