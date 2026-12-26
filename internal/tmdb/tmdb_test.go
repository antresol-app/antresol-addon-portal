package tmdb

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestWant(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("language") != "ru-RU" {
			t.Errorf("language %q", r.URL.RawQuery)
		}
		switch r.URL.Path {
		case "/movie/1":
			io.WriteString(w, `{"title":"Маяк","original_title":"The Lighthouse","release_date":"1999-03-31"}`)
		case "/tv/2":
			io.WriteString(w, `{"name":"Ветер","original_name":"Ветер","first_air_date":"2008-01-20",
			"seasons":[{"season_number":0,"air_date":"2009-01-01"},{"season_number":1,"air_date":"2008-01-20"},{"season_number":2,"air_date":null}]}`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	c := Client{Base: srv.URL, HTTP: srv.Client()}
	m, err := c.Want(context.Background(), "movie", 1)
	if err != nil || m.Year != 1999 || !slices.Equal(m.Titles, []string{"Маяк", "The Lighthouse"}) || m.Kind != "movie" {
		t.Fatalf("%+v %v", m, err)
	}
	s, err := c.Want(context.Background(), "series", 2)
	if err != nil || s.Year != 2008 || len(s.Titles) != 1 || len(s.Seasons) != 2 || s.Seasons[1] != 2008 || s.Seasons[2] != 0 {
		t.Fatalf("%+v %v", s, err)
	}
	if _, err := c.Want(context.Background(), "movie", 3); err == nil {
		t.Fatal("404 is no title")
	}
}
