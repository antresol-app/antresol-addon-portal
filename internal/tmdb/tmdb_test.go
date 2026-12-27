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

func TestSearchAndGenres(t *testing.T) {
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path+"?"+r.URL.RawQuery)
		switch {
		case r.URL.Path == "/search/movie":
			io.WriteString(w, `{"total_pages":1,"results":[{"id":1,"title":"Маяк","original_title":"The Lighthouse","release_date":"1999-03-31"}]}`)
		case r.URL.Path == "/search/tv":
			io.WriteString(w, `{"total_pages":9,"results":[{"id":2,"name":"Ветер","original_name":"Wind","first_air_date":""}]}`)
		case r.URL.Path == "/genre/tv/list":
			io.WriteString(w, `{"genres":[{"id":18,"name":"драма"}]}`)
		default:
			w.WriteHeader(502)
		}
	}))
	defer srv.Close()
	c := Client{Base: srv.URL, HTTP: srv.Client()}
	ctx := context.Background()
	m, all, err := c.Search(ctx, "movie", "Маяк & Co", 1999)
	if err != nil || !all || len(m) != 1 || m[0].ID != 1 || m[0].Year != 1999 || !slices.Equal(m[0].Titles, []string{"Маяк", "The Lighthouse"}) {
		t.Fatalf("%+v %v %v", m, all, err)
	}
	if want := "/search/movie?language=ru-RU&page=1&primary_release_year=1999&query=%D0%9C%D0%B0%D1%8F%D0%BA+%26+Co"; asked[0] != want {
		t.Error(asked[0])
	}
	// more pages than are read is said
	s, all, err := c.Search(ctx, "series", "Ветер", 0)
	if err != nil || all || len(s) != searchPages || s[0].Year != 0 || !slices.Equal(s[0].Titles, []string{"Ветер", "Wind"}) {
		t.Fatalf("%+v %v %v", s, all, err)
	}
	if g, err := c.Genres(ctx, "series", "ru-RU"); err != nil || !slices.Equal(g, []string{"драма"}) {
		t.Fatal(g, err)
	}
	if _, err := c.Genres(ctx, "movie", "ru-RU"); err == nil {
		t.Fatal("502 is no list")
	}
}
