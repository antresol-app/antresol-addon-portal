// Package tmdb asks the server, through its metadata pass-through, what a
// film or a series is called and when it came out, which ones a name finds and
// what the genres are called.
package tmdb

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/antresol-app/antresol-addon-portal/internal/portal"
)

// ErrUnknown: the server could not say what the title is.
var ErrUnknown = errors.New("the title is not known")

// Client reads TMDB at Base (the core's /metadata/tmdb) through HTTP.
type Client struct {
	Base string
	HTTP *http.Client
}

func yearOf(date string) int {
	if len(date) < 4 {
		return 0
	}
	n, _ := strconv.Atoi(date[:4])
	return n
}

// searchPages is how many pages of a search are read.
const searchPages = 3

// get reads the answer of path into v.
func (c Client) get(ctx context.Context, path string, v any) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Base+path, nil)
	if err != nil {
		return ErrUnknown
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return ErrUnknown
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(v) != nil {
		return ErrUnknown
	}
	return nil
}

// Search finds the movies or series of a name, under their Russian and
// original titles; year, when not 0, is the release's (a series: the first
// one's). False: there are more than were read.
func (c Client) Search(ctx context.Context, kind, query string, year int) ([]portal.Candidate, bool, error) {
	q := url.Values{"query": {query}, "language": {"ru-RU"}}
	path, yearKey := "/search/movie?", "primary_release_year"
	if kind == "series" {
		path, yearKey = "/search/tv?", "first_air_date_year"
	}
	if year > 0 {
		q.Set(yearKey, strconv.Itoa(year))
	}
	var out []portal.Candidate
	for page := 1; page <= searchPages; page++ {
		q.Set("page", strconv.Itoa(page))
		var found struct {
			Pages   int `json:"total_pages"`
			Results []struct {
				ID            int    `json:"id"`
				Title         string `json:"title"`
				OriginalTitle string `json:"original_title"`
				ReleaseDate   string `json:"release_date"`
				Name          string `json:"name"`
				OriginalName  string `json:"original_name"`
				FirstAirDate  string `json:"first_air_date"`
			} `json:"results"`
		}
		if err := c.get(ctx, path+q.Encode(), &found); err != nil {
			return nil, false, err
		}
		for _, r := range found.Results {
			x := portal.Candidate{ID: r.ID, Titles: []string{r.Title, r.OriginalTitle}, Year: yearOf(r.ReleaseDate)}
			if kind == "series" {
				x.Titles, x.Year = []string{r.Name, r.OriginalName}, yearOf(r.FirstAirDate)
			}
			out = append(out, x)
		}
		if page >= found.Pages {
			return out, true, nil
		}
	}
	return out, false, nil
}

// Genres are the names of the genres of movies or series in lang.
func (c Client) Genres(ctx context.Context, kind, lang string) ([]string, error) {
	path := "/genre/movie/list?"
	if kind == "series" {
		path = "/genre/tv/list?"
	}
	var list struct {
		Genres []struct {
			Name string `json:"name"`
		} `json:"genres"`
	}
	if err := c.get(ctx, path+url.Values{"language": {lang}}.Encode(), &list); err != nil {
		return nil, err
	}
	var out []string
	for _, g := range list.Genres {
		out = append(out, g.Name)
	}
	return out, nil
}

// Want is the movie or series with a TMDB id, under its Russian name (the
// library's language) and its original one.
func (c Client) Want(ctx context.Context, kind string, id int) (portal.Want, error) {
	path := "/movie/"
	if kind == "series" {
		path = "/tv/"
	}
	var t struct {
		Title         string `json:"title"`
		OriginalTitle string `json:"original_title"`
		ReleaseDate   string `json:"release_date"`
		Name          string `json:"name"`
		OriginalName  string `json:"original_name"`
		FirstAirDate  string `json:"first_air_date"`
		Seasons       []struct {
			Number int    `json:"season_number"`
			Aired  string `json:"air_date"`
		} `json:"seasons"`
	}
	if err := c.get(ctx, path+strconv.Itoa(id)+"?language=ru-RU", &t); err != nil {
		return portal.Want{}, err
	}
	w := portal.Want{Kind: kind, Year: yearOf(t.ReleaseDate)}
	titles := []string{t.Title, t.OriginalTitle}
	if kind == "series" {
		titles, w.Year = []string{t.Name, t.OriginalName}, yearOf(t.FirstAirDate)
		w.Seasons = map[int]int{}
		for _, s := range t.Seasons {
			if s.Number > 0 {
				w.Seasons[s.Number] = yearOf(s.Aired)
			}
		}
	}
	for _, x := range titles {
		if x != "" && !slices.Contains(w.Titles, x) {
			w.Titles = append(w.Titles, x)
		}
	}
	if len(w.Titles) == 0 {
		return portal.Want{}, ErrUnknown
	}
	return w, nil
}
