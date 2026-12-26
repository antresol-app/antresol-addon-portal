// Package tmdb asks the server, through its metadata pass-through, what a
// film or a series is called and when it came out.
package tmdb

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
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

func year(date string) int {
	if len(date) < 4 {
		return 0
	}
	n, _ := strconv.Atoi(date[:4])
	return n
}

// Want is the movie or series with a TMDB id, under its Russian name (the
// library's language) and its original one.
func (c Client) Want(ctx context.Context, kind string, id int) (portal.Want, error) {
	path := "/movie/"
	if kind == "series" {
		path = "/tv/"
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Base+path+strconv.Itoa(id)+"?language=ru-RU", nil)
	if err != nil {
		return portal.Want{}, ErrUnknown
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return portal.Want{}, ErrUnknown
	}
	defer resp.Body.Close()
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
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&t) != nil {
		return portal.Want{}, ErrUnknown
	}
	w := portal.Want{Kind: kind, Year: year(t.ReleaseDate)}
	titles := []string{t.Title, t.OriginalTitle}
	if kind == "series" {
		titles, w.Year = []string{t.Name, t.OriginalName}, year(t.FirstAirDate)
		w.Seasons = map[int]int{}
		for _, s := range t.Seasons {
			if s.Number > 0 {
				w.Seasons[s.Number] = year(s.Aired)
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
