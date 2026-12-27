package api

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/antresol-app/antresol-addon-portal/internal/portal"
	"github.com/antresol-app/antresol-addon-portal/internal/store"
	"github.com/antresol-app/antresol-addon-portal/internal/stream"
)

const maxPlays = 500

// played is what a session plays, for the position the native apps send by
// session.
type played struct {
	uid          string
	fid, episode int64
}

type playRequest struct {
	FID        int64   `json:"fid"`
	Episode    int64   `json:"episode"` // 0: a film
	Quality    string  `json:"quality"`
	AudioIndex *int    `json:"audioIndex"`
	StartSec   float64 `json:"startSec"`
	// Caps are the player's; only maxHeight is read
	Caps struct {
		MaxHeight int `json:"maxHeight"`
	} `json:"caps"`
	ReplaceSession string `json:"replaceSession"`
	// Refresh: a re-play after a stale link, resolved past the caches
	Refresh bool `json:"refresh"`
}

type track struct {
	Index   int    `json:"index"`
	Codec   string `json:"codec"`
	Lang    string `json:"lang"`
	Title   string `json:"title"`
	Default bool   `json:"default"`
}

type quality struct {
	Options []string `json:"options"`
	Current string   `json:"current"`
}

// playAnswer has the shape the core's player takes (mode "stream").
type playAnswer struct {
	Mode       string   `json:"mode"`
	Kind       string   `json:"kind"`
	URL        string   `json:"url"`
	Session    string   `json:"session"`
	StartSec   float64  `json:"startSec"`
	DurationMs int64    `json:"durationMs"`
	Audio      []track  `json:"audio"`
	AudioIndex int      `json:"audioIndex"`
	Subtitles  []any    `json:"subtitles"`
	Quality    *quality `json:"quality"`
}

// playable is the film or the episode a play names.
func playable(ctx context.Context, lib *portal.Client, fid, episode int64, fresh bool) (portal.Flick, portal.Item, error) {
	f, err := lib.Flick(ctx, fid, fresh)
	if err != nil {
		return f, portal.Item{}, err
	}
	if !f.Multi() {
		if episode != 0 {
			return f, portal.Item{}, errNotFound
		}
		return f, f.Item, nil
	}
	// a film marked as a season plays its one part
	if episode == 0 && f.OnePart() {
		return f, f.Episodes[0], nil
	}
	i := slices.IndexFunc(f.Episodes, func(e portal.Item) bool { return e.FID == episode })
	if i < 0 {
		return f, portal.Item{}, errNotFound
	}
	return f, f.Episodes[i], nil
}

// trackOf is the sound track to play: the one asked for, else the one last
// chosen for the title, else the library's default.
func trackOf(tracks []stream.Audio, asked *int, remembered string) int {
	if len(tracks) == 0 {
		return -1
	}
	if asked != nil && *asked >= 0 && *asked < len(tracks) {
		return *asked
	}
	if i := slices.IndexFunc(tracks, func(t stream.Audio) bool { return t.Name == remembered }); remembered != "" && i >= 0 {
		return i
	}
	return max(slices.IndexFunc(tracks, func(t stream.Audio) bool { return t.Default }), 0)
}

// heightCap is the cap of «Авто»: the lower of the player's and the server's
// «Качество вне дома», where set.
func heightCap(player, remote int) int {
	switch {
	case player <= 0:
		return max(remote, 0)
	case remote <= 0:
		return player
	}
	return min(player, remote)
}

// play opens a session of the stream in names. oneTrack: only the chosen
// sound track is left (the web player has its own menu); else all stay, for
// the player to choose among.
func (a *API) play(c *call, in playRequest, oneTrack bool) (playAnswer, error) {
	ctx := c.r.Context()
	if in.FID <= 0 || in.Episode < 0 {
		return playAnswer{}, errNotFound
	}
	f, item, err := playable(ctx, c.lib, in.FID, in.Episode, in.Refresh)
	if err != nil {
		return playAnswer{}, err
	}
	root, status, err := a.proxy.Probe(ctx, item.URL)
	// a kept link that no longer works is asked for again
	if err != nil && !in.Refresh && (status == 401 || status == 403 || status == 404 || status == 410) {
		if f, item, err = playable(ctx, c.lib, in.FID, in.Episode, true); err != nil {
			return playAnswer{}, err
		}
		root, _, err = a.proxy.Probe(ctx, item.URL)
	}
	if err != nil {
		return playAnswer{}, err
	}
	info := stream.Inspect(root.Body)
	key := portal.Key(f.Title)
	chosen := trackOf(info.Audio, in.AudioIndex, a.cfg.Store.Audio(c.uid, key))
	if in.AudioIndex != nil && chosen == *in.AudioIndex && len(info.Audio) > 1 {
		a.cfg.Store.SetAudio(c.uid, key, info.Audio[chosen].Name)
	}
	asked, _ := strconv.Atoi(strings.TrimSuffix(in.Quality, "p"))
	choice := stream.Choice{Height: asked, Cap: heightCap(in.Caps.MaxHeight, c.user.MaxHeight), Audio: chosen}
	if !oneTrack {
		choice.Audio = -1
	}
	if in.ReplaceSession != "" {
		a.proxy.Close(c.uid, in.ReplaceSession)
	}
	sid, url, err := a.proxy.Open(c.uid, item.URL, choice, root)
	if err != nil {
		return playAnswer{}, err
	}
	a.mu.Lock()
	if len(a.plays) >= maxPlays {
		clear(a.plays)
	}
	a.plays[sid] = played{c.uid, in.FID, in.Episode}
	a.mu.Unlock()

	out := playAnswer{Mode: "stream", Kind: "hls", URL: url, Session: sid, StartSec: max(in.StartSec, 0),
		Audio: []track{}, AudioIndex: chosen, Subtitles: []any{}, Quality: &quality{Options: []string{}}}
	for i, t := range info.Audio {
		out.Audio = append(out.Audio, track{Index: i, Lang: t.Lang, Title: t.Name, Default: i == chosen})
	}
	if len(info.Heights) > 1 {
		auto := tr(c.lang, "Авто")
		out.Quality.Current, out.Quality.Options = auto, []string{auto}
		for _, h := range info.Heights {
			out.Quality.Options = append(out.Quality.Options, strconv.Itoa(h)+"p")
			if h == asked {
				out.Quality.Current = strconv.Itoa(h) + "p"
			}
		}
	}
	return out, nil
}

// playRoute: POST /api/play
func (a *API) playRoute(c *call) {
	var in playRequest
	if !c.body(&in) {
		return
	}
	out, err := a.play(c, in, true)
	if err != nil {
		c.fail(err)
		return
	}
	c.json(out)
}

// media: GET /api/media/{sid}/{name} — the proxy.
func (a *API) media(c *call) {
	a.proxy.Serve(c.w, c.r, c.uid, c.r.PathValue("sid"), c.r.PathValue("name"))
}

// closeRoute: DELETE /api/media/{sid} and /api/app/play/{session}
func (a *API) closeRoute(c *call) {
	sid := c.r.PathValue("sid")
	if sid == "" {
		sid = c.r.PathValue("session")
	}
	if !a.proxy.Close(c.uid, sid) {
		c.fail(errNotFound)
		return
	}
	c.none()
}

// save keeps the profile's place in a film or an episode.
func (a *API) save(c *call, fid, episode, positionMs, durationMs int64) error {
	if fid <= 0 || episode < 0 || positionMs < 0 || durationMs < 0 {
		return errNotFound
	}
	library := c.lib.Link().HostPort()
	e, known := a.cfg.Store.Get(c.uid, library, fid, episode)
	if !known {
		e = store.Entry{Library: library, FID: fid, Episode: episode}
		f, err := c.lib.Flick(c.r.Context(), fid, false)
		if err != nil {
			return err
		}
		e.Title = portal.Key(f.Title)
		if f.Multi() && !(episode == 0 && f.OnePart()) {
			i := slices.IndexFunc(f.Episodes, func(x portal.Item) bool { return x.FID == episode })
			if i < 0 {
				return errNotFound
			}
			e.Season, e.Number = portal.SeasonNumber(f.Item), episodeNumber(f.Episodes[i], i)
		} else if episode != 0 {
			return errNotFound
		}
	}
	e.PositionMs, e.DurationMs = positionMs, durationMs
	return a.cfg.Store.Save(c.uid, e)
}

// progress: PUT /api/progress
func (a *API) progress(c *call) {
	var in struct {
		FID        int64 `json:"fid"`
		Episode    int64 `json:"episode"`
		PositionMs int64 `json:"positionMs"`
		DurationMs int64 `json:"durationMs"`
	}
	if !c.body(&in) {
		return
	}
	if in.FID <= 0 || in.PositionMs < 0 || in.DurationMs < 0 {
		c.error(http.StatusBadRequest, "Неверный запрос")
		return
	}
	if err := a.save(c, in.FID, in.Episode, in.PositionMs, in.DurationMs); err != nil {
		c.fail(err)
		return
	}
	c.none()
}
