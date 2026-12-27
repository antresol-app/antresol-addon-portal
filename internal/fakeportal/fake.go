// Package fakeportal is a made-up provider library for the tests and for
// trying the addon out: the same requests and answers, invented titles.
package fakeportal

import (
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// Key is the subscriber key it takes.
const Key = "fake0key1234"

// Fake is the library. Media, when set, is a folder with master.m3u8 and
// what it names (ffmpeg's HLS output), served as every title's stream; else
// the playlists are made up and do not play.
type Fake struct {
	Media string
	// PerPage is how many entries a page of a list holds (0: 12).
	PerPage int
	// New adds a section of new entries, films and series together.
	New bool
	// Parts adds comedies marked «multistream» that name no season and hold
	// one episode: two films and a series just begun.
	Parts bool
	// Slow is how long the request for one title takes, in nanoseconds.
	Slow atomic.Int64
	// Calls counts the requests of the API.
	Calls atomic.Int32
}

// Link is the link of a fake served at base.
func Link(base string) string { return "portal::[key:" + Key + "]" + base + "/api/v1/" }

type obj = map[string]any

type title struct {
	fid            int
	name           string
	year, duration int
	uhd, hdr       bool
	// seasons: episodes (0: a film)
	episodes int
	imdb     float64
	genre    string
}

const perPage = 12

// genres are the choices of the genre filter; the last two have no titles.
var genres = [][2]string{{"Драмы", "drama"}, {"Комедии", "comedy"}, {"Фантастика", "scifi"}, {"Биографии", "bio"}}

func films() []title {
	out := []title{
		{fid: 101, name: "Маяк на краю", year: 1999, duration: 112, imdb: 7.9, genre: "drama"},
		{fid: 102, name: "Маяк на краю 4K", year: 1999, duration: 112, uhd: true, imdb: 7.9, genre: "drama"},
		{fid: 103, name: "Тихая гавань", year: 2015, duration: 97, imdb: 6.4, genre: "drama"},
		{fid: 104, name: "Очень длинное название фильма, которое не помещается в одну строку на телефоне", year: 2021, duration: 131, hdr: true, genre: "comedy"},
	}
	for i := 1; i <= 30; i++ {
		out = append(out, title{fid: 200 + i, name: fmt.Sprintf("Пробный фильм %d", i), year: 1990 + i, duration: 90, imdb: 5.5,
			genre: genres[i%2][1]})
	}
	return out
}

func series() []title {
	return []title{
		{fid: 302, name: "Северный ветер. Сезон 2.", year: 2011, duration: 45, episodes: 3, imdb: 8.1, genre: "drama"},
		{fid: 301, name: "Северный ветер. Сезон 1.", year: 2010, duration: 45, episodes: 4, imdb: 8.1, genre: "drama"},
		{fid: 310, name: "Долгая зима. Сезон 1.", year: 2022, duration: 50, episodes: 2, genre: "comedy"},
	}
}

// parts have no length in the list, as the real one's seasons.
func (f *Fake) parts() []title {
	if !f.Parts {
		return nil
	}
	return []title{
		{fid: 401, name: "Клад за рифом", year: 2008, episodes: 1, genre: "comedy"},
		{fid: 402, name: "Барон из подвала", year: 1979, episodes: 1, genre: "comedy"},
		{fid: 403, name: "Вечер на крыше", year: 2020, episodes: 1, genre: "comedy"},
	}
}

// all is every title, the films first.
func (f *Fake) all() []title { return slices.Concat(films(), f.parts(), series()) }

func (f *Fake) find(fid int) (title, bool) {
	for _, t := range f.all() {
		if t.fid == fid {
			return t, true
		}
	}
	return title{}, false
}

func (f *Fake) item(base string, t title) obj {
	kind := "stream"
	if t.episodes > 0 {
		kind = "multistream"
	}
	o := obj{"type": kind, "title": t.name, "fid": t.fid, "year": t.year, "agelimit": 12,
		"img": base + "/posters/h/" + strconv.Itoa(t.fid) + ".jpg", "imglr": base + "/posters/l/" + strconv.Itoa(t.fid) + ".jpg",
		"fhd": true, "4k": t.uhd, "hdr": t.hdr, "request": obj{"cmd": "flick", "fid": t.fid},
		"description": "Выдуманное описание выдуманного названия: герои долго идут к морю и находят там то, чего не искали."}
	if t.duration > 0 {
		o["duration"] = t.duration
	}
	if t.imdb > 0 {
		o["rating_imdb"] = t.imdb
		// the real one writes the ratings as the description's first line
		o["description"] = fmt.Sprintf("Рейтинг: 7.0 IMDb: %.1f.\n%s", t.imdb, o["description"])
	}
	if t.episodes == 0 {
		o["url"] = streamURL(base, t.fid, 0)
	}
	return o
}

func streamURL(base string, fid, episode int) string {
	return fmt.Sprintf("%s/vod/%s/%d/%d/master.m3u8", base, Key, fid, episode)
}

func list(f *Fake, base string, all []title, body obj) obj {
	offset, _ := body["offset"].(float64)
	size := f.PerPage
	if size <= 0 {
		size = perPage
	}
	o := max(0, min(int(offset), len(all)))
	end := min(o+size, len(all))
	items := []any{}
	for _, t := range all[o:end] {
		items = append(items, f.item(base, t))
	}
	if end < len(all) {
		items = append(items, obj{"type": "next", "title": "next", "request": obj{"offset": end, "limit": 0}})
	}
	return obj{"type": "category", "items": items, "count": len(all)}
}

func (f *Fake) api(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	f.Calls.Add(1)
	var body obj
	b, _ := io.ReadAll(io.LimitReader(r.Body, 1<<16))
	if json.Unmarshal(b, &body) != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	base := "http://" + r.Host
	w.Header().Set("Content-Type", "application/json")
	send := func(v any) { json.NewEncoder(w).Encode(v) }
	if body["key"] != Key {
		send(obj{"type": "error", "description": "subscription required"})
		return
	}
	fid, _ := body["fid"].(float64)
	// as the real one: a filter is its own request over the whole library,
	// and inside a section it is not read
	if body["cmd"] == nil && body["filter"] == "on" {
		send(list(f, base, byGenre(byYears(f.all(), body["years"]), body["genre"]), body))
		return
	}
	switch body["cmd"] {
	case nil:
		sections := []any{
			obj{"type": "category", "title": "фильмы", "request": obj{"cmd": "flicks", "fid": 1, "offset": 0, "limit": 0}},
			obj{"type": "category", "title": "сериалы", "request": obj{"cmd": "flicks", "fid": 2, "offset": 0, "limit": 0}},
		}
		if f.New {
			sections = append([]any{obj{"type": "category", "title": "новинки", "request": obj{"cmd": "flicks", "fid": 3}}}, sections...)
		}
		choices := []any{}
		for _, g := range genres {
			choices = append(choices, obj{"title": g[0], "request": obj{"filter": "on", "genre": g[1]}})
		}
		send(obj{"type": "videoportal", "items": sections, "controls": obj{"search": obj{"request": obj{"cmd": "search", "query": "{USERINPUT}"}}, "filters": []any{
			obj{"type": "enum", "title": "Год", "items": []any{
				obj{"title": "2011-2021", "request": obj{"filter": "on", "years": "2011-2021"}},
				obj{"title": "1999", "request": obj{"filter": "on", "years": "1999"}},
			}},
			obj{"type": "enum", "title": "Жанр", "items": choices},
		}}})
	case "flicks":
		all := append(films(), f.parts()...)
		switch int(fid) {
		case 2:
			all = series()
		case 3:
			all = append(series()[:1], films()[:3]...)
		}
		send(list(f, base, all, body))
	case "search":
		q, _ := body["query"].(string)
		var found []title
		for _, t := range f.all() {
			if q != "" && strings.Contains(strings.ToLower(t.name), strings.ToLower(q)) {
				found = append(found, t)
			}
		}
		send(list(f, base, found, body))
	case "flick":
		time.Sleep(time.Duration(f.Slow.Load()))
		if fid >= 30000 { // an episode, asked by its own id
			t, ok := f.find(int(fid) / 100)
			if !ok {
				send(obj{"type": "error"})
				return
			}
			send(obj{"type": "stream", "title": "Серия", "fid": fid, "url": streamURL(base, t.fid, int(fid)%100)})
			return
		}
		t, ok := f.find(int(fid))
		if !ok {
			send(obj{"type": "error"})
			return
		}
		o := f.item(base, t)
		if t.episodes > 0 {
			items := []any{}
			for n := 1; n <= t.episodes; n++ {
				items = append(items, obj{"type": "stream", "title": fmt.Sprintf("Серия %d", n), "fid": t.fid*100 + n, "url": streamURL(base, t.fid, n)})
			}
			o["items"] = items
		}
		send(o)
	default:
		send(obj{"type": "error"})
	}
}

// byGenre keeps the titles of a genre.
func byGenre(all []title, v any) []title {
	genre, ok := v.(string)
	if !ok {
		return all
	}
	kept := all[:0:0]
	for _, t := range all {
		if t.genre == genre {
			kept = append(kept, t)
		}
	}
	return kept
}

// byYears keeps the titles of «1999» or «2011-2021».
func byYears(all []title, v any) []title {
	years, ok := v.(string)
	if !ok {
		return all
	}
	from, to, ranged := strings.Cut(years, "-")
	if !ranged {
		to = from
	}
	a, _ := strconv.Atoi(from)
	z, _ := strconv.Atoi(to)
	kept := all[:0:0]
	for _, t := range all {
		if t.year >= a && t.year <= z {
			kept = append(kept, t)
		}
	}
	return kept
}

const madeMaster = `#EXTM3U
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="audio0",NAME="Русский",LANGUAGE="ru",AUTOSELECT=YES,DEFAULT=YES,URI="a1.m3u8"
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="audio0",NAME="Английский",LANGUAGE="en",AUTOSELECT=NO,DEFAULT=NO,URI="a2.m3u8"
#EXT-X-STREAM-INF:BANDWIDTH=900000,RESOLUTION=854x480,AUDIO="audio0"
v480.m3u8
#EXT-X-STREAM-INF:BANDWIDTH=2400000,RESOLUTION=1280x720,AUDIO="audio0"
v720.m3u8
`

func (f *Fake) vod(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Path[strings.LastIndexByte(r.URL.Path, '/')+1:]
	if !strings.Contains(r.URL.Path, "/"+Key+"/") {
		http.NotFound(w, r)
		return
	}
	switch filepath.Ext(name) {
	case ".m3u8":
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
	case ".ts":
		w.Header().Set("Content-Type", "video/MP2T")
	}
	if f.Media != "" {
		http.ServeFile(w, r, filepath.Join(f.Media, filepath.Base(name)))
		return
	}
	switch {
	case name == "master.m3u8":
		io.WriteString(w, madeMaster)
	case strings.HasSuffix(name, ".m3u8"):
		io.WriteString(w, "#EXTM3U\n#EXT-X-TARGETDURATION:10\n#EXTINF:10,\nseg-1.ts\n#EXT-X-ENDLIST\n")
	default:
		io.WriteString(w, "not really video")
	}
}

// poster draws a plain 2:3 picture whose colour is the title's.
func poster(w http.ResponseWriter, r *http.Request) {
	n, _ := strconv.Atoi(strings.TrimSuffix(filepath.Base(r.URL.Path), ".jpg"))
	img := image.NewRGBA(image.Rect(0, 0, 200, 300))
	base := color.RGBA{uint8(40 + n*53%160), uint8(40 + n*97%140), uint8(60 + n*29%160), 255}
	for y := range 300 {
		for x := range 200 {
			c := base
			if y > 210 {
				c.R, c.G, c.B = c.R/2, c.G/2, c.B/2
			}
			img.SetRGBA(x, y, c)
		}
	}
	w.Header().Set("Content-Type", "image/jpeg")
	jpeg.Encode(w, img, nil)
}

// Handler serves the library.
func (f *Fake) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/", f.api)
	mux.HandleFunc("/vod/", f.vod)
	mux.HandleFunc("/posters/", poster)
	return mux
}
