package api

// Which film or series of the server's metadata an entry of the library is:
// the reverse of match.go, held to the same certainty. The name (as
// portal.Key reads it) must be the title's or its original one, the year
// within one, and match must find the entry again by the id, or the title's
// page would not have it.

import (
	"context"
	"slices"

	"github.com/antresol-app/antresol-addon-portal/internal/portal"
)

// maxNamesakes is how many series of one name are tried against a later
// season, whose year says nothing about the first one's.
const maxNamesakes = 4

// tmdbOf is the TMDB id of an entry, 0 when unsure; not known: the metadata did
// not answer. An error is the library's.
func (a *API) tmdbOf(ctx context.Context, lib *portal.Client, kind string, it portal.Item) (int, bool, error) {
	name, key := portal.ParseTitle(it.Title).Name, portal.Key(it.Title)
	if key == "" || it.Year == 0 {
		return 0, true, nil
	}
	named := func(found []portal.Candidate, fits func(year int) bool) []int {
		var ids []int
		for _, x := range found {
			if x.ID > 0 && x.Year > 0 && fits(x.Year) && !slices.Contains(ids, x.ID) &&
				slices.ContainsFunc(x.Titles, func(t string) bool { return portal.Key(t) == key }) {
				ids = append(ids, x.ID)
			}
		}
		return ids
	}
	var ids []int
	if kind == "series" && portal.SeasonNumber(it) > 1 {
		found, all, err := a.cfg.Titles.Search(ctx, kind, name, 0)
		if err != nil {
			return 0, false, nil
		}
		ids = named(found, func(year int) bool { return year <= it.Year+1 })
		if !all || len(ids) > maxNamesakes {
			return 0, true, nil
		}
	} else {
		// the entry's own year first: a title of it beats one a year off
		for _, years := range [][]int{{it.Year}, {it.Year - 1, it.Year + 1}} {
			var found []portal.Candidate
			for _, y := range years {
				some, all, err := a.cfg.Titles.Search(ctx, kind, name, y)
				if err != nil {
					return 0, false, nil
				}
				if !all {
					return 0, true, nil
				}
				found = append(found, some...)
			}
			if ids = named(found, func(year int) bool { return slices.Contains(years, year) }); len(ids) > 0 {
				break
			}
		}
		if len(ids) > 1 {
			return 0, true, nil
		}
	}
	sure := 0
	for _, id := range ids {
		items, known, err := a.lookUp(ctx, lib, kind, id)
		if err != nil {
			return 0, false, err
		}
		if !known {
			return 0, false, nil
		}
		if slices.ContainsFunc(items, func(x portal.Item) bool { return x.FID == it.FID }) {
			if sure != 0 {
				return 0, true, nil // two series would claim it
			}
			sure = id
		}
	}
	return sure, true, nil
}
