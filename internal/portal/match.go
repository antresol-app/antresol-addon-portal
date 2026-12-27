package portal

import (
	"cmp"
	"slices"
)

// Want is a film or a series the server knows, to be found in the library.
type Want struct {
	Kind   string   // movie | series
	Titles []string // the title and the original one
	Year   int      // a series: the first season's
	// Seasons are a series' season numbers and the year each aired.
	Seasons map[int]int
}

// Candidate is a film or a series the server's metadata finds by a name.
type Candidate struct {
	ID     int
	Titles []string // the title and the original one
	Year   int      // a series: the first season's
}

// sameLength is how far two entries of one name and year may differ in
// length and still be versions of one film.
const sameLength = 15

func near(a, b, by int) bool { return a-b <= by && b-a <= by }

// Match is the items that are certainly the wanted title, best first: a
// film's versions, or a series' seasons in order. Nothing when unsure.
func Match(items []Item, w Want) []Item {
	keys := map[string]bool{}
	for _, t := range w.Titles {
		if k := Key(t); k != "" {
			keys[k] = true
		}
	}
	var named []Item
	for _, it := range items {
		if it.FID > 0 && keys[Key(it.Title)] {
			named = append(named, it)
		}
	}
	if w.Kind == "movie" {
		return matchFilm(named, w)
	}
	return matchSeries(named, w)
}

func matchFilm(named []Item, w Want) []Item {
	if w.Year == 0 {
		return nil
	}
	best, out := 2, []Item(nil)
	for _, it := range named {
		if it.Type != typeStream || it.Year == 0 || !near(it.Year, w.Year, 1) {
			continue
		}
		d := max(it.Year-w.Year, w.Year-it.Year)
		if d < best {
			best, out = d, nil
		}
		if d == best {
			out = append(out, it)
		}
	}
	for _, a := range out {
		for _, b := range out {
			if a.Duration > 0 && b.Duration > 0 && !near(a.Duration, b.Duration, sameLength) {
				return nil // two different films share the name and the year
			}
		}
	}
	// plain before HDR (which a plain screen shows washed out), then the sharper
	rank := func(i Item) int {
		p := ParseTitle(i.Title)
		r := 0
		if i.HDR || slices.Contains(p.Badges, "HDR") {
			r += 4
		}
		if !i.UHD && !slices.Contains(p.Badges, "4K") {
			r += 2
		}
		if !i.FHD {
			r++
		}
		return r
	}
	slices.SortStableFunc(out, func(a, b Item) int { return cmp.Compare(rank(a), rank(b)) })
	return out
}

// SeasonNumber is the season an entry holds; one that names none is the
// only, first season.
func SeasonNumber(i Item) int {
	return max(ParseTitle(i.Title).Season, 1)
}

func matchSeries(named []Item, w Want) []Item {
	var seasons []Item
	for _, it := range named {
		if it.Multi() {
			seasons = append(seasons, it)
		}
	}
	// the first season's year tells a series from another of its name
	var first, firstDated bool
	for _, it := range seasons {
		if SeasonNumber(it) == 1 && it.Year > 0 && w.Year > 0 {
			firstDated = true
			first = first || near(it.Year, w.Year, 1)
		}
	}
	if firstDated && !first {
		return nil
	}
	var out []Item
	for _, it := range seasons {
		n := SeasonNumber(it)
		aired, known := w.Seasons[n]
		if len(w.Seasons) == 0 {
			// the server has no seasons to check against: only the first
			known = n == 1
			aired = w.Year
		}
		switch {
		case !known:
		case n == 1 && firstDated && !near(it.Year, w.Year, 1):
		case it.Year > 0 && aired > 0 && !near(it.Year, aired, seasonSlack(firstDated)):
		default:
			out = append(out, it)
		}
	}
	slices.SortStableFunc(out, func(a, b Item) int { return cmp.Compare(SeasonNumber(a), SeasonNumber(b)) })
	return out
}

// seasonSlack is how far a season's year may be off: further once the first
// season has proved which series this is.
func seasonSlack(proved bool) int {
	if proved {
		return 2
	}
	return 1
}
