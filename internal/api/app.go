package api

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/antresol-app/antresol-addon-portal/internal/portal"
)

// The app protocol: the iPhone, Android and TV apps reach the way «Провайдер»
// of a title as data, without knowing this addon.
//
//	GET    /api/app                   the way (404: no link)
//	POST   /api/app/step              one step of the choice ({title, rows, note, empty})
//	POST   /api/app/run               play: {play}, or {pick: true}
//	PUT    /api/app/progress          the position of a play's session (204)
//	DELETE /api/app/play/{session}    the player's close (204)
//	GET    /api/app/state             the ways' progress: none here
//
// A row's ref is opaque to the app: «f:<film>», «s:<season>» or
// «e:<season>:<episode>». The ref of an offer (offers.go) may end in
// «@<height>»: no quality above it is played. The catalogue (appcatalog.go)
// names an entry «t:<film or season>»: its step is the entry's title, and it
// comes with no tmdbId.

const (
	wayWatch      = "watch"
	progressEvery = 10
)

type appWay struct {
	ID       string   `json:"id"`
	Label    string   `json:"label"`
	Icon     string   `json:"icon"`
	Role     string   `json:"role"`
	Kinds    []string `json:"kinds"`
	Scope    string   `json:"scope"`
	Episodes bool     `json:"episodes"`
}

type appRow struct {
	Ref     string   `json:"ref"`
	Label   string   `json:"label"`
	Detail  string   `json:"detail,omitempty"`
	Badges  []string `json:"badges,omitempty"`
	Current bool     `json:"current"`
	Final   bool     `json:"final"`
}

type appStep struct {
	Title string   `json:"title"`
	Rows  []appRow `json:"rows"`
	Note  string   `json:"note,omitempty"`
	Empty string   `json:"empty,omitempty"`
}

type appCall struct {
	Way       string   `json:"way"`
	Kind      string   `json:"kind"`
	TMDBID    int      `json:"tmdbId"`
	Season    int      `json:"season"`
	Episode   int      `json:"episode"`
	Ref       string   `json:"ref"`
	StartSec  *float64 `json:"startSec"`
	MaxHeight int      `json:"maxHeight"`
	Quick     bool     `json:"quick"`
	Refresh   bool     `json:"refresh"`
	Quality   string   `json:"quality"`
}

// ref is a row's ref taken apart.
type ref struct {
	kind         byte // 'f', 's', 'e' or 't'
	fid, episode int64
	height       int // the tallest picture to play (0: any)
}

func parseRef(s string) (ref, bool) {
	s, cap, capped := strings.Cut(s, "@")
	height := 0
	if capped {
		n, err := strconv.Atoi(cap)
		if err != nil || n <= 0 || n > 4320 || strings.HasPrefix(s, "s:") || strings.HasPrefix(s, "t:") {
			return ref{}, false
		}
		height = n
	}
	p := strings.Split(s, ":")
	if len(p) < 2 || len(p[0]) != 1 {
		return ref{}, false
	}
	r := ref{kind: p[0][0], height: height}
	var err1, err2 error
	r.fid, err1 = strconv.ParseInt(p[1], 10, 64)
	want := 2
	if r.kind == 'e' {
		want = 3
		if len(p) == 3 {
			r.episode, err2 = strconv.ParseInt(p[2], 10, 64)
		}
	}
	ok := len(p) == want && err1 == nil && err2 == nil && r.fid > 0 && strings.ContainsRune("fset", rune(r.kind))
	return r, ok && (r.kind != 'e' || r.episode > 0)
}

func filmRef(fid int64) string  { return "f:" + strconv.FormatInt(fid, 10) }
func entryRef(fid int64) string { return "t:" + strconv.FormatInt(fid, 10) }
func episodeRef(fid, episode int64) string {
	return "e:" + strconv.FormatInt(fid, 10) + ":" + strconv.FormatInt(episode, 10)
}

// encode is a film's or an episode's ref as the app carries it.
func (r ref) encode() string {
	s := filmRef(r.fid)
	if r.kind == 'e' {
		s = episodeRef(r.fid, r.episode)
	}
	if r.height > 0 {
		s += "@" + strconv.Itoa(r.height)
	}
	return s
}

func (a *API) appInfo(c *call) {
	label := tr(c.lang, "Провайдер")
	c.json(map[string]any{"v": 1, "ways": []appWay{{ID: wayWatch, Label: label, Icon: "film", Role: "watch",
		Kinds: []string{"movie", "series"}, Scope: "any", Episodes: true}},
		"catalog": map[string]any{"label": label, "kinds": []string{"movie", "series"}}})
}

// readCall reads and checks a step or run; false: the answer is written.
func (a *API) readCall(c *call) (appCall, bool) {
	var in appCall
	if !c.body(&in) {
		return in, false
	}
	if in.Way != wayWatch {
		c.fail(errNotFound) // the way is gone: the app asks again what there is
		return in, false
	}
	// a ref says what is meant by itself
	if (in.Kind != "movie" && in.Kind != "series") || in.TMDBID < 0 || (in.TMDBID == 0 && in.Ref == "") || in.Season < 0 || in.Episode < 0 {
		c.error(http.StatusBadRequest, "Неверный запрос")
		return in, false
	}
	return in, true
}

// version is how a film's entry is told from its others.
func version(c *call, it portal.Item) string {
	if b := badges(it); len(b) > 0 {
		return strings.Join(b, " · ")
	}
	return tr(c.lang, "Обычная")
}

func minutes(c *call, n int) string {
	if n <= 0 {
		return ""
	}
	return strconv.Itoa(n) + " " + tr(c.lang, "мин")
}

// filmStep are a film's versions as rows.
func filmStep(c *call, items []portal.Item) appStep {
	step := appStep{Title: tr(c.lang, "Версия"), Rows: []appRow{}}
	for _, it := range items {
		row := appRow{Ref: filmRef(it.FID), Label: version(c, it), Detail: minutes(c, it.Duration), Final: true}
		if len(items) == 1 {
			row.Label, row.Badges = tr(c.lang, "Смотреть"), badges(it)
		}
		step.Rows = append(step.Rows, row)
	}
	return step
}

// seasonStep are a series' seasons as rows.
func seasonStep(c *call, seasons []season, last int64) appStep {
	step := appStep{Title: tr(c.lang, "Сезон"), Rows: []appRow{}}
	for _, s := range seasons {
		step.Rows = append(step.Rows, appRow{Ref: "s:" + strconv.FormatInt(s.FID, 10),
			Label: tr(c.lang, "Сезон") + " " + strconv.Itoa(s.Number), Current: s.FID == last})
	}
	return step
}

// entryStep is the step of a catalogue entry: a film's versions or a series'
// seasons. A series of one season has none to choose: false, and the step goes
// on to its episodes.
func (a *API) entryStep(c *call, kind string, fid int64) bool {
	ctx := c.r.Context()
	f, err := c.lib.Flick(ctx, fid, false)
	if err != nil {
		c.fail(err)
		return true
	}
	if ok, _ := a.opensAs(ctx, c.lib, kind, f); !ok {
		c.fail(errNotFound)
		return true
	}
	if kind == "series" {
		seasons := a.seasonsOf(ctx, c.lib, f)
		if len(seasons) < 2 {
			return false
		}
		last, _ := a.cfg.Store.Latest(c.uid, c.lib.Link().HostPort(), portal.Key(f.Title))
		c.json(seasonStep(c, seasons, last.FID))
		return true
	}
	// the film's other versions, when the library certainly has some
	l, err := c.lib.Search(ctx, portal.ParseTitle(f.Title).Name, "")
	if err != nil {
		c.fail(err)
		return true
	}
	want := portal.Want{Kind: kind, Titles: []string{f.Title}, Year: f.Year}
	found, _ := a.films(ctx, c.lib, l.Items, want)
	items := portal.Match(found, want)
	if !slices.ContainsFunc(items, func(it portal.Item) bool { return it.FID == fid }) {
		items = []portal.Item{f.Item}
	}
	c.json(filmStep(c, items))
	return true
}

func (a *API) appStep(c *call) {
	in, ok := a.readCall(c)
	if !ok {
		return
	}
	ctx := c.r.Context()
	var fid int64
	if in.Ref != "" {
		r, ok := parseRef(in.Ref)
		if !ok || (r.kind != 's' && r.kind != 't') {
			c.error(http.StatusBadRequest, "Неверный запрос")
			return
		}
		if r.kind == 't' && a.entryStep(c, in.Kind, r.fid) {
			return
		}
		fid = r.fid
	}
	nothing := appStep{Title: tr(c.lang, "Провайдер"), Rows: []appRow{}, Empty: tr(c.lang, "У провайдера этого нет")}
	if fid == 0 {
		items, err := a.match(ctx, c.lib, in.Kind, in.TMDBID)
		if err != nil {
			c.fail(err)
			return
		}
		switch {
		case len(items) == 0:
			c.json(nothing)
			return
		case in.Kind == "movie":
			c.json(filmStep(c, items))
			return
		case in.Season > 0:
			i := slices.IndexFunc(items, func(it portal.Item) bool { return portal.SeasonNumber(it) == in.Season })
			if i < 0 {
				c.json(nothing)
				return
			}
			fid = items[i].FID
		case len(items) == 1:
			fid = items[0].FID
		default:
			last, _ := a.cfg.Store.Latest(c.uid, c.lib.Link().HostPort(), portal.Key(items[0].Title))
			seasons := []season{}
			for _, it := range items {
				seasons = append(seasons, season{FID: it.FID, Number: portal.SeasonNumber(it)})
			}
			c.json(seasonStep(c, seasons, last.FID))
			return
		}
	}
	f, err := c.lib.Flick(ctx, fid, false)
	if err != nil {
		c.fail(err)
		return
	}
	library := c.lib.Link().HostPort()
	last, _ := a.cfg.Store.Latest(c.uid, library, portal.Key(f.Title))
	step := appStep{Title: tr(c.lang, "Серия"), Rows: []appRow{}, Empty: tr(c.lang, "У провайдера этого нет")}
	for i, e := range f.Episodes {
		n := episodeNumber(e, i)
		if in.Episode > 0 && n != in.Episode {
			continue
		}
		row := appRow{Ref: episodeRef(f.FID, e.FID), Label: tr(c.lang, "Серия") + " " + strconv.Itoa(n), Final: true,
			Current: last.FID == f.FID && last.Episode == e.FID}
		if p, ok := a.cfg.Store.Get(c.uid, library, f.FID, e.FID); ok && p.Watched() {
			row.Detail = tr(c.lang, "Просмотрено")
		}
		step.Rows = append(step.Rows, row)
	}
	c.json(step)
}

// quickRef is what «Смотреть» goes on with: the film's one version or the one
// last watched; a series' named or next episode. Not ok: the person picks.
func (a *API) quickRef(ctx context.Context, lib *portal.Client, uid string, in appCall) (ref, bool, error) {
	items, err := a.match(ctx, lib, in.Kind, in.TMDBID)
	if err != nil || len(items) == 0 {
		return ref{}, false, err
	}
	library := lib.Link().HostPort()
	last, seen := a.cfg.Store.Latest(uid, library, portal.Key(items[0].Title))
	if in.Kind == "movie" {
		if seen && slices.ContainsFunc(items, func(it portal.Item) bool { return it.FID == last.FID }) {
			return ref{kind: 'f', fid: last.FID}, true, nil
		}
		return ref{kind: 'f', fid: items[0].FID}, len(items) == 1, nil
	}
	season, number := in.Season, in.Episode
	explicit := season > 0 && number > 0
	if !explicit {
		if !seen {
			return ref{}, false, nil
		}
		season, number = last.Season, last.Number
	}
	i := slices.IndexFunc(items, func(it portal.Item) bool { return portal.SeasonNumber(it) == season })
	if i < 0 {
		return ref{}, false, nil
	}
	f, err := lib.Flick(ctx, items[i].FID, false)
	if err != nil {
		return ref{}, false, err
	}
	at := -1
	for j, e := range f.Episodes {
		if episodeNumber(e, j) == number {
			at = j
			break
		}
	}
	if at < 0 {
		return ref{}, false, nil
	}
	if !explicit && last.Watched() {
		switch {
		case at+1 < len(f.Episodes):
			at++
		case i+1 < len(items):
			if f, err = lib.Flick(ctx, items[i+1].FID, false); err != nil || len(f.Episodes) == 0 {
				return ref{}, false, err
			}
			at = 0
		}
	}
	return ref{kind: 'e', fid: f.FID, episode: f.Episodes[at].FID}, true, nil
}

func (a *API) appRun(c *call) {
	in, ok := a.readCall(c)
	if !ok {
		return
	}
	var r ref
	switch {
	case in.Ref != "":
		if r, ok = parseRef(in.Ref); !ok || r.kind == 's' || r.kind == 't' {
			c.error(http.StatusBadRequest, "Неверный запрос")
			return
		}
	case in.Quick:
		quick, found, err := a.quickRef(c.r.Context(), c.lib, c.uid, in)
		if err != nil {
			c.fail(err)
			return
		}
		if !found {
			c.json(map[string]bool{"pick": true})
			return
		}
		r = quick
	default:
		c.error(http.StatusBadRequest, "Неверный запрос")
		return
	}
	req := playRequest{FID: r.fid, Episode: r.episode, Quality: in.Quality, Refresh: in.Refresh}
	req.Caps.MaxHeight = heightCap(in.MaxHeight, r.height)
	if in.StartSec != nil {
		req.StartSec = max(*in.StartSec, 0)
	} else if e, ok := a.cfg.Store.Get(c.uid, c.lib.Link().HostPort(), r.fid, r.episode); ok && !e.Watched() {
		req.StartSec = float64(e.PositionMs) / 1000
	}
	out, err := a.play(c, req, false)
	if err != nil {
		c.fail(err)
		return
	}
	c.json(map[string]any{"play": struct {
		playAnswer
		Progress map[string]any `json:"progress"`
		Ref      string         `json:"ref"`
	}{out, map[string]any{"path": "x/app/progress", "every": progressEvery}, r.encode()}})
}

// appProgress: the position of a session's play. A session the addon no
// longer knows (it restarted) has nowhere to go: the answer is 204 all the
// same.
func (a *API) appProgress(c *call) {
	var in struct {
		Session    string `json:"session"`
		Way        string `json:"way"`
		PositionMs int64  `json:"positionMs"`
		DurationMs int64  `json:"durationMs"`
		Finished   bool   `json:"finished"`
	}
	if !c.body(&in) {
		return
	}
	if in.Way != wayWatch {
		c.fail(errNotFound)
		return
	}
	a.mu.Lock()
	p, ok := a.plays[in.Session]
	a.mu.Unlock()
	if ok && p.uid == c.uid {
		if in.Finished {
			if in.DurationMs <= 0 {
				in.DurationMs = max(in.PositionMs, 1)
			}
			in.PositionMs = in.DurationMs
		}
		if err := a.save(c, p.fid, p.episode, in.PositionMs, in.DurationMs); err != nil {
			c.fail(err)
			return
		}
	}
	c.none()
}

func (a *API) appState(c *call) { c.json(map[string]any{"ways": map[string]any{}}) }
