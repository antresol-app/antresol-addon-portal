package portal

import (
	"slices"
	"testing"
)

func film(fid int64, title string, year, dur int) Item {
	return Item{Type: "stream", FID: fid, Title: title, Year: year, Duration: dur}
}
func season(fid int64, title string, year int) Item {
	return Item{Type: "multistream", FID: fid, Title: title, Year: year}
}

func TestParseTitle(t *testing.T) {
	for in, want := range map[string]struct {
		name   string
		season int
		badges []string
	}{
		"Ночной поезд":                 {"Ночной поезд", 0, nil},
		"Ночной поезд 4K":              {"Ночной поезд", 0, []string{"4K"}},
		"Ночной поезд 2: Дорога [HDR]": {"Ночной поезд 2: Дорога", 0, []string{"HDR"}},
		"Поезд 4K [HDR]":               {"Поезд", 0, []string{"4K", "HDR"}},
		"Маяк. Сезон 1.":               {"Маяк", 1, nil},
		"Маяк. Сезон 12":               {"Маяк", 12, nil},
		"Маяк (Сезон 2) 4K":            {"Маяк", 2, []string{"4K"}},
		"Lighthouse. Season 3.":        {"Lighthouse", 3, nil},
		"4K":                           {"4K", 0, nil},
		"Сезон охоты":                  {"Сезон охоты", 0, nil},
	} {
		got := ParseTitle(in)
		if got.Name != want.name || got.Season != want.season || !slices.Equal(got.Badges, want.badges) {
			t.Errorf("%q: %+v, want %+v", in, got, want)
		}
	}
}

func TestIssue(t *testing.T) {
	for title, want := range map[string]bool{
		"Кстати (сезон 1, выпуск 99)": true,
		"Маяк (Сезон 2, серия 3)":     true,
		"Tower (season 1, episode 4)": true,
		"Маяк. Сезон 2.":              false,
		"Выпуск 99":                   false,
		"Последний выпуск (1999)":     false,
	} {
		if got := film(1, title, 2020, 0).Issue(); got != want {
			t.Errorf("%q: %v", title, got)
		}
	}
}

func TestKey(t *testing.T) {
	for _, p := range [][2]string{
		{"Ёжик в тумане!", "ежик   В тумане"},
		{"Маяк: Начало", "Маяк. Начало"},
		{"Rock'n'Roll — 2", "rock n roll 2"},
		{"Поезд 4K [HDR]", "поезд"},
		{"Маяк. Сезон 2.", "маяк"},
	} {
		if Key(p[0]) != Key(p[1]) {
			t.Errorf("%q %q: %q != %q", p[0], p[1], Key(p[0]), Key(p[1]))
		}
	}
	if Key("Маяк 2") == Key("Маяк") || Key("!!!") != "" {
		t.Error("too loose")
	}
}

func TestMatchFilm(t *testing.T) {
	w := Want{Kind: "movie", Titles: []string{"Маяк", "The Lighthouse"}, Year: 1999}
	for name, c := range map[string]struct {
		items []Item
		want  []int64
	}{
		"by title":            {[]Item{film(1, "Маяк", 1999, 100)}, []int64{1}},
		"by original, ±1":     {[]Item{film(2, "The Lighthouse", 2000, 100)}, []int64{2}},
		"year too far":        {[]Item{film(1, "Маяк", 2001, 100)}, nil},
		"no year":             {[]Item{film(1, "Маяк", 0, 100)}, nil},
		"another title":       {[]Item{film(1, "Маяк 2", 1999, 100)}, nil},
		"a season is no film": {[]Item{season(1, "Маяк. Сезон 1.", 1999)}, nil},
		"versions: 4K first, HDR last": {[]Item{
			film(1, "Маяк [HDR]", 1999, 100), film(2, "Маяк", 1999, 101), film(3, "Маяк 4K", 1999, 100)}, []int64{3, 2, 1}},
		"exact year beats ±1":            {[]Item{film(1, "Маяк", 2000, 100), film(2, "Маяк", 1999, 90)}, []int64{2}},
		"two films of one name and year": {[]Item{film(1, "Маяк", 1999, 100), film(2, "Маяк", 1999, 45)}, nil},
	} {
		got := ids(Match(c.items, w))
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
	if got := Match([]Item{film(1, "Маяк", 1999, 1)}, Want{Kind: "movie", Titles: []string{"Маяк"}}); got != nil {
		t.Error("matched without a wanted year")
	}
}

func TestMatchSeries(t *testing.T) {
	w := Want{Kind: "series", Titles: []string{"Маяк"}, Year: 2008, Seasons: map[int]int{1: 2008, 2: 2009, 3: 2010}}
	for name, c := range map[string]struct {
		items []Item
		want  []int64
	}{
		"seasons in order": {[]Item{season(3, "Маяк. Сезон 3.", 2010), season(1, "Маяк. Сезон 1.", 2008), season(2, "Маяк. Сезон 2.", 2009)}, []int64{1, 2, 3}},
		"first season of another year is another show": {[]Item{season(1, "Маяк. Сезон 1.", 2021), season(2, "Маяк. Сезон 2.", 2009)}, nil},
		"without the first season":                     {[]Item{season(2, "Маяк. Сезон 2.", 2009)}, []int64{2}},
		"a season the show has not":                    {[]Item{season(9, "Маяк. Сезон 9.", 2015)}, nil},
		"season years decide without the first":        {[]Item{season(2, "Маяк. Сезон 2.", 1980)}, nil},
		"no suffix is one season":                      {[]Item{season(4, "Маяк", 2008)}, []int64{4}},
		"a remake's later season is left out":          {[]Item{season(1, "Маяк. Сезон 1.", 2008), season(5, "Маяк. Сезон 2.", 2022)}, []int64{1}},
		"a film is no season":                          {[]Item{film(1, "Маяк", 2008, 90)}, nil},
		"no year at all, season present":               {[]Item{season(1, "Маяк. Сезон 1.", 0)}, []int64{1}},
	} {
		got := ids(Match(c.items, w))
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

func ids(items []Item) []int64 {
	var out []int64
	for _, i := range items {
		out = append(out, i.FID)
	}
	return out
}
