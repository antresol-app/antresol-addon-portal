// Package store keeps the addon's files in its data folder: the link
// (settings.json), where each profile stopped (progress.json), which entries
// were found to be films (verdicts.json) and how the genres' lists begin
// (heads.json). They are readable by the addon's user only.
package store

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

// maxEntries bounds one profile's places.
const maxEntries = 300

// Entry is where a profile is in a film or an episode.
type Entry struct {
	Library string `json:"library"` // the library's host: another one numbers its titles anew
	Title   string `json:"title"`   // what the seasons of a series share
	FID     int64  `json:"fid"`     // the film's or the season's
	Episode int64  `json:"episode,omitempty"`
	Season  int    `json:"season,omitempty"`
	Number  int    `json:"number,omitempty"`

	PositionMs int64     `json:"positionMs"`
	DurationMs int64     `json:"durationMs"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

// Watched is the core's rule: from 92 % of a known length.
func (e Entry) Watched() bool { return e.DurationMs > 0 && e.PositionMs*100 >= e.DurationMs*92 }

type profile struct {
	Entries map[string]Entry  `json:"entries"`
	Audio   map[string]string `json:"audio,omitempty"` // the sound track last chosen, by title
}

// Store is safe for use by many at once.
type Store struct {
	dir string
	now func() time.Time

	mu       sync.Mutex
	settings struct {
		Link string `json:"link"`
	}
	data struct {
		Profiles map[string]*profile `json:"profiles"`
	}
	verdicts map[Named]verdict
	unsaved  bool
	heads    map[string]Head
	newHeads bool
}

// Open reads the store in dir (empty when it has none yet).
func Open(dir string) (*Store, error) {
	s := &Store{dir: dir, now: time.Now}
	if err := read(filepath.Join(dir, "settings.json"), &s.settings); err != nil {
		return nil, err
	}
	// places that do not read are lost, not the addon
	if err := read(filepath.Join(dir, "progress.json"), &s.data); err != nil {
		s.data.Profiles = nil
	}
	if s.data.Profiles == nil {
		s.data.Profiles = map[string]*profile{}
	}
	s.readVerdicts()
	s.readHeads()
	return s, nil
}

func read(path string, v any) error {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return errors.New(filepath.Base(path) + " does not read")
	}
	return nil
}

// write replaces path as a whole.
func write(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".new-*") // mode 0600
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// Link is the saved link ("": none).
func (s *Store) Link() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settings.Link
}

// SetLink saves it ("" removes it).
func (s *Store) SetLink(link string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	old := s.settings.Link
	s.settings.Link = link
	err := write(filepath.Join(s.dir, "settings.json"), s.settings)
	if err != nil {
		s.settings.Link = old
	}
	return err
}

func place(library string, fid, episode int64) string {
	return library + "|" + strconv.FormatInt(fid, 10) + ":" + strconv.FormatInt(episode, 10)
}

// of is uid's profile (s.mu held).
func (s *Store) of(uid string) *profile {
	p := s.data.Profiles[uid]
	if p == nil {
		p = &profile{}
		s.data.Profiles[uid] = p
	}
	if p.Entries == nil {
		p.Entries = map[string]Entry{}
	}
	if p.Audio == nil {
		p.Audio = map[string]string{}
	}
	return p
}

// Save keeps uid's place; past the bound the oldest goes.
func (s *Store) Save(uid string, e Entry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.of(uid)
	e.UpdatedAt = s.now().UTC()
	p.Entries[place(e.Library, e.FID, e.Episode)] = e
	for len(p.Entries) > maxEntries {
		oldest, at := "", time.Time{}
		for k, x := range p.Entries {
			if oldest == "" || x.UpdatedAt.Before(at) {
				oldest, at = k, x.UpdatedAt
			}
		}
		delete(p.Entries, oldest)
	}
	return write(filepath.Join(s.dir, "progress.json"), s.data)
}

// Get is uid's place in a film (episode 0) or an episode.
func (s *Store) Get(uid, library string, fid, episode int64) (Entry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.data.Profiles[uid]
	if p == nil {
		return Entry{}, false
	}
	e, ok := p.Entries[place(library, fid, episode)]
	return e, ok
}

// Latest is uid's newest place among the entries of a title.
func (s *Store) Latest(uid, library, title string) (Entry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out Entry
	if p := s.data.Profiles[uid]; p != nil && title != "" {
		for _, e := range p.Entries {
			if e.Library == library && e.Title == title && e.UpdatedAt.After(out.UpdatedAt) {
				out = e
			}
		}
	}
	return out, out.FID != 0
}

// Audio is the sound track uid last chose for a title.
func (s *Store) Audio(uid, title string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p := s.data.Profiles[uid]; p != nil {
		return p.Audio[title]
	}
	return ""
}

// SetAudio remembers it.
func (s *Store) SetAudio(uid, title, name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.of(uid)
	if p.Audio[title] == name {
		return
	}
	if len(p.Audio) >= maxEntries {
		clear(p.Audio)
	}
	p.Audio[title] = name
	write(filepath.Join(s.dir, "progress.json"), s.data)
}
