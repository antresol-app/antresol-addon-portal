package store

import (
	"encoding/json"
	"path/filepath"
	"time"
)

const (
	// headKept is how long a list's beginning is shown when it could not be
	// read anew.
	headKept = 3 * 24 * time.Hour
	maxHeads = 200
)

// Head is the beginning of a genre's list, as the library had it at At.
type Head struct {
	Items []HeadItem `json:"items"`
	// Rest is where the list goes on (none: it is all here).
	Rest json.RawMessage `json:"rest,omitempty"`
	At   time.Time       `json:"at"`
	// Part: something in it went unanswered, so it is to be read again soon.
	Part bool `json:"part,omitempty"`
	// Deep: it is short after all the pages one reading may take.
	Deep bool `json:"deep,omitempty"`
	// Whole is when it was last read from its first page to its end.
	Whole time.Time `json:"whole"`
}

// HeadItem is what a card of the grid is made of.
type HeadItem struct {
	Type  string `json:"type"`
	FID   int64  `json:"fid"`
	Title string `json:"title"`
	Year  int    `json:"year,omitempty"`
	Img   string `json:"img,omitempty"`
	Thumb string `json:"thumb,omitempty"`
	UHD   bool   `json:"uhd,omitempty"`
	HDR   bool   `json:"hdr,omitempty"`
}

// readHeads reads them; ones that do not read are read from the library again.
func (s *Store) readHeads() {
	s.heads = map[string]Head{}
	var saved map[string]Head
	if read(filepath.Join(s.dir, "heads.json"), &saved) != nil {
		return
	}
	for k, h := range saved {
		if s.now().Sub(h.At) < headKept {
			s.heads[k] = h
		}
	}
}

// Head is the kept beginning of a list; false: none, or too old a one.
func (s *Store) Head(key string) (Head, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	h, ok := s.heads[key]
	return h, ok && s.now().Sub(h.At) < headKept
}

// SetHead keeps the beginning of a list as of now; SaveHeads writes it.
func (s *Store) SetHead(key string, h Head) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.heads[key]; !ok && len(s.heads) >= maxHeads {
		clear(s.heads)
	}
	h.At = s.now().UTC()
	s.heads[key] = h
	s.newHeads = true
}

// SaveHeads writes them when there are new ones.
func (s *Store) SaveHeads() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.newHeads {
		return nil
	}
	for k, h := range s.heads {
		if s.now().Sub(h.At) >= headKept {
			delete(s.heads, k)
		}
	}
	err := write(filepath.Join(s.dir, "heads.json"), s.heads)
	s.newHeads = err != nil
	return err
}
