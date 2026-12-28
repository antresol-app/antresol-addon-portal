package portal

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// The provider's answers. Every field is optional and of an uncertain type:
// a number may come as text, a flag as 0 or 1, and one odd field or item
// must never lose the rest.

const (
	typeStream = "stream"
	typeMulti  = "multistream"
	typeNext   = "next"
	typeFolder = "category"
	typeRoot   = "videoportal"
	typeError  = "error"
)

// Item is a film, a season or a folder.
type Item struct {
	Type  string
	FID   int64
	Title string
	// Img is the large poster, Thumb the small one.
	Img, Thumb  string
	Year        int
	Duration    int // minutes
	Age         int
	Description string
	RatingIMDb  float64
	FHD, UHD    bool
	HDR         bool
	// URL is a film's or an episode's master playlist. It holds the key.
	URL string
	// Request opens a folder.
	Request Request
}

// Multi reports a season: a list of episodes.
func (i Item) Multi() bool { return i.Type == typeMulti }

// Seasonless reports a season that names no number in its title: it may be a
// film that the library marks as one.
func (i Item) Seasonless() bool { return i.Multi() && ParseTitle(i.Title).Season == 0 }

// AsFilm is the entry marked as a film.
func (i Item) AsFilm() Item {
	i.Type = typeStream
	return i
}

// OnePart reports a flick that may be a film though marked as a season: no
// season number and one episode.
func (f Flick) OnePart() bool { return f.Seasonless() && len(f.Episodes) == 1 }

// Title is what a flick request answers: a film, or a season with its
// episodes.
type Flick struct {
	Item
	Episodes []Item
}

// Category is one of the library's sections.
type Category struct {
	ID      int64
	Title   string
	Request Request
}

// Filter is a group of choices that narrow a section.
type Filter struct {
	Title   string
	Options []FilterOption
}

// FilterOption adds its request's fields to a section's.
type FilterOption struct {
	Title   string
	Request Request
}

// Root is the library's front page.
type Root struct {
	Categories []Category
	Filters    []Filter
}

// List is one page of items.
type List struct {
	Items []Item
	Count int
	// Next is the cursor of the next page ("" on the last one).
	Next string
	// Odd says what was wrong with an answer taken for the end of the list.
	Odd string
}

// Request is what is sent to the library besides the key: flat fields.
type Request map[string]any

// cleanRequest keeps the flat fields of a request the library gave; the key
// is never among them.
func cleanRequest(v any) Request {
	m, _ := v.(map[string]any)
	out := Request{}
	for k, x := range m {
		if k == "key" || len(k) > 32 || len(out) >= 16 {
			continue
		}
		switch x := x.(type) {
		case string:
			if len(x) <= 200 {
				out[k] = x
			}
		case float64, bool:
			out[k] = x
		}
	}
	return out
}

// With is r with more's fields (a filter's), its command kept.
func (r Request) With(more Request) Request {
	out := Request{}
	for k, v := range r {
		out[k] = v
	}
	for k, v := range more {
		if k != "cmd" {
			out[k] = v
		}
	}
	return out
}

var cursorForm = regexp.MustCompile(`^(\d{1,9})(?:\.(\d{1,9}))?$`)

// Page is r at the cursor of a List ("" or rubbish: the first page).
func (r Request) Page(cursor string) Request {
	out := r.With(nil)
	m := cursorForm.FindStringSubmatch(cursor)
	if m == nil {
		return out
	}
	out["offset"], _ = strconv.Atoi(m[1])
	if m[2] != "" {
		out["limit"], _ = strconv.Atoi(m[2])
	}
	return out
}

// --- tolerant decoding ---

func num(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int:
		return float64(x)
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(strings.ReplaceAll(x, ",", ".")), 64)
		if err == nil {
			return f
		}
	}
	return 0
}

// whole is a number that is a sensible count or id.
func whole(v any) int64 {
	f := num(v)
	if f <= 0 || f > 1<<52 || math.IsNaN(f) {
		return 0
	}
	return int64(f)
}

func text(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	return ""
}

func flag(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case float64:
		return x != 0
	case string:
		return x == "1" || strings.EqualFold(x, "true")
	}
	return false
}

func itemOf(m map[string]any) Item {
	return Item{
		Type: text(m["type"]), FID: whole(m["fid"]), Title: strings.TrimSpace(text(m["title"])),
		Img: text(m["img"]), Thumb: text(m["imglr"]),
		Year: int(whole(m["year"])), Duration: int(whole(m["duration"])), Age: int(whole(m["agelimit"])),
		Description: text(m["description"]), RatingIMDb: num(m["rating_imdb"]),
		FHD: flag(m["fhd"]), UHD: flag(m["4k"]), HDR: flag(m["hdr"]),
		URL: text(m["url"]), Request: cleanRequest(m["request"]),
	}
}

func object(raw json.RawMessage) (map[string]any, bool) {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil || m == nil {
		return nil, false
	}
	return m, true
}

// answer is the outer shape every response has.
type answer struct {
	Type     string          `json:"type"`
	Items    entries         `json:"items"`
	Count    any             `json:"count"`
	Controls json.RawMessage `json:"controls"`
}

// entries are a list's rows. A page past the last one may hold nothing in their
// place, and a list with gaps comes as an object of numbered rows.
type entries []json.RawMessage

func (e *entries) UnmarshalJSON(raw []byte) error {
	*e = nil
	switch kindOf(raw) {
	case "array":
		return json.Unmarshal(raw, (*[]json.RawMessage)(e))
	case "object":
		var m map[string]json.RawMessage
		if err := json.Unmarshal(raw, &m); err != nil {
			return err
		}
		at := make([]int, 0, len(m))
		for k := range m {
			n, err := strconv.Atoi(k)
			if err != nil {
				return errors.New("items is an object")
			}
			at = append(at, n)
		}
		slices.Sort(at)
		for _, n := range at {
			*e = append(*e, m[strconv.Itoa(n)])
		}
		return nil
	case "null", "false", "empty text":
		return nil
	}
	return errors.New("items is " + kindOf(raw))
}

// kindOf names what a JSON value is, and nothing of what it holds.
func kindOf(raw []byte) string {
	raw = bytes.TrimSpace(raw)
	switch {
	case len(raw) == 0:
		return "nothing"
	case raw[0] == '[':
		return "array"
	case raw[0] == '{':
		return "object"
	case string(raw) == `""`:
		return "empty text"
	case raw[0] == '"':
		return "text"
	case string(raw) == "null", string(raw) == "true", string(raw) == "false":
		return string(raw)
	case raw[0] == '-' || raw[0] >= '0' && raw[0] <= '9':
		return "number"
	}
	return "not JSON"
}

func listOf(a answer) List {
	l := List{Items: []Item{}, Count: int(whole(a.Count))}
	for _, raw := range a.Items {
		m, ok := object(raw)
		if !ok {
			continue
		}
		it := itemOf(m)
		switch {
		case it.Type == typeNext:
			offset, limit := whole(it.Request["offset"]), whole(it.Request["limit"])
			if offset > 0 {
				l.Next = strconv.FormatInt(offset, 10)
				if limit > 0 {
					l.Next += "." + strconv.FormatInt(limit, 10)
				}
			}
		case it.Title == "":
		case it.Type == typeFolder && len(it.Request) > 0:
			l.Items = append(l.Items, it)
		case (it.Type == typeStream || it.Type == typeMulti) && it.FID > 0:
			l.Items = append(l.Items, it)
		}
	}
	return l
}

func rootOf(a answer) Root {
	root := Root{Categories: []Category{}, Filters: []Filter{}}
	seen := map[int64]bool{}
	for _, raw := range a.Items {
		m, ok := object(raw)
		if !ok {
			continue
		}
		it := itemOf(m)
		id := whole(it.Request["fid"])
		if it.Type != typeFolder || it.Title == "" || id == 0 || seen[id] {
			continue
		}
		seen[id] = true
		root.Categories = append(root.Categories, Category{ID: id, Title: it.Title, Request: it.Request})
	}
	var controls struct {
		Filters []struct {
			Title any `json:"title"`
			Items []struct {
				Title   any `json:"title"`
				Request any `json:"request"`
			} `json:"items"`
		} `json:"filters"`
	}
	if json.Unmarshal(a.Controls, &controls) != nil {
		return root
	}
	for _, f := range controls.Filters {
		g := Filter{Title: text(f.Title)}
		for _, o := range f.Items {
			req := cleanRequest(o.Request)
			// a filter narrows a section: it never changes what is asked for
			delete(req, "cmd")
			delete(req, "fid")
			if t := text(o.Title); t != "" && len(req) > 0 {
				g.Options = append(g.Options, FilterOption{Title: t, Request: req})
			}
		}
		if g.Title != "" && len(g.Options) > 0 {
			root.Filters = append(root.Filters, g)
		}
	}
	return root
}

func flickOf(raw []byte) (Flick, bool) {
	m, ok := object(raw)
	if !ok {
		return Flick{}, false
	}
	f := Flick{Item: itemOf(m)}
	if f.Type != typeStream && f.Type != typeMulti {
		return Flick{}, false
	}
	if !f.Multi() {
		return f, f.URL != ""
	}
	items, _ := m["items"].([]any)
	for _, x := range items {
		e, ok := x.(map[string]any)
		if !ok {
			continue
		}
		if it := itemOf(e); it.FID > 0 && it.URL != "" {
			f.Episodes = append(f.Episodes, it)
		}
	}
	return f, true
}
