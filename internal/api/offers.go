package api

// The hook ways.offers (docs/addons/contract.md in the core): what the library
// has of a title, before anyone presses Play. The answer comes within the
// server's 1.5 s with what there is; the lookup goes on after the call, one
// per question, and its result is kept. It reads the title and its master
// playlist (and, to tell MPEG-TS from MP4 for HEVC, a media playlist): no
// session is opened, no segment is read and nothing is written.

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/antresol-app/antresol-addon-portal/internal/portal"
	"github.com/antresol-app/antresol-addon-portal/internal/stream"
	"github.com/antresol-app/antresol/addonkit"
)

const (
	maxOffers = 5
	// maxVersions is how many entries of one title are read.
	maxVersions = 5
	// lookupsAtOnce: a subscription allows one or two streams, so the offers
	// ask it gently (each lookup reads one playlist at a time).
	lookupsAtOnce = 2
	lookupBudget  = 40 * time.Second
	offerWait     = 1200 * time.Millisecond

	offerTTL = 5 * time.Minute
	noneTTL  = time.Minute      // nothing found: the match itself is kept longer
	failTTL  = 30 * time.Second // the library did not answer
	maxLooks = 200
)

// offerKey is one question about a title of one library. uid is set only where
// the answer depends on who asks which episode (a series with none named).
type offerKey struct {
	lib             *portal.Client
	kind            string
	tmdbID          int
	season, episode int
	uid             string
}

// offerClass is one resolution class of a file: what a run capped at its height
// plays at its best.
type offerClass struct {
	height        int // 0: the playlist names none
	codec         string
	hdr, dv, ts   bool
	kbps          int
	uri, videoRng string
}

// offerFile is one film or episode entry as its playlist describes it.
type offerFile struct {
	ref     ref
	title   string       // portal.Key: what the remembered sound track is kept by
	classes []offerClass // best first
	audio   []stream.Audio
}

// offerLook is one lookup: what it has found so far.
type offerLook struct {
	done chan struct{} // closed when it ends

	mu      sync.Mutex
	files   []offerFile
	expires time.Time // zero while it goes on
}

func (l *offerLook) add(f offerFile) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.files = append(l.files, f)
}

// Offers answers ways.offers.
func (a *API) Offers(ctx context.Context, u *addonkit.User, body json.RawMessage) (any, error) {
	var in addonkit.OffersRequest
	if err := json.Unmarshal(body, &in); err != nil {
		return nil, err
	}
	lib := a.client.Load()
	if lib == nil || !allowed(u) || (in.Kind != "movie" && in.Kind != "series") || in.TMDBID <= 0 || in.Season < 0 || in.Episode < 0 {
		return nil, nil
	}
	key := offerKey{lib: lib, kind: in.Kind, tmdbID: int(in.TMDBID)}
	if in.Kind == "series" {
		key.season, key.episode = in.Season, in.Episode
		if key.season == 0 || key.episode == 0 {
			key.uid = uidOf(u)
		}
	}
	look := a.look(ctx, key)
	wait := a.cfg.OfferWait
	if wait <= 0 {
		wait = offerWait
	}
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case <-look.done:
	case <-t.C:
	case <-ctx.Done():
	}
	// before the files are read: a lookup that ends between the two is only
	// asked about once more
	more := true
	select {
	case <-look.done:
		more = false
	default:
	}
	look.mu.Lock()
	files := slices.Clone(look.files)
	look.mu.Unlock()
	out := addonkit.OffersAnswer{Offers: a.shape(uidOf(u), lib, u.MaxHeight, files), More: more}
	if len(out.Offers) == 0 && !more {
		return nil, nil
	}
	return out, nil
}

// look is the lookup of key: the one going on or kept, else a new one.
func (a *API) look(ctx context.Context, key offerKey) *offerLook {
	now := time.Now()
	a.mu.Lock()
	defer a.mu.Unlock()
	if l := a.offers[key]; l != nil {
		l.mu.Lock()
		stale := !l.expires.IsZero() && !now.Before(l.expires)
		l.mu.Unlock()
		if !stale {
			return l
		}
	}
	if len(a.offers) >= maxLooks {
		clear(a.offers)
	}
	l := &offerLook{done: make(chan struct{})}
	a.offers[key] = l
	a.looking.Add(1)
	go a.run(context.WithoutCancel(ctx), key, l)
	return l
}

// WaitOffers waits for the lookups going on (tests).
func (a *API) WaitOffers() { a.looking.Wait() }

func (a *API) run(ctx context.Context, key offerKey, l *offerLook) {
	defer a.looking.Done()
	ctx, cancel := context.WithTimeout(ctx, lookupBudget)
	defer cancel()
	var err error
	select {
	case a.offerSlots <- struct{}{}:
		err = a.find(ctx, key, l)
		<-a.offerSlots
	case <-ctx.Done():
		err = ctx.Err()
	}
	l.mu.Lock()
	ttl := offerTTL
	switch {
	case len(l.files) > 0:
	case err != nil:
		ttl = failTTL
	default:
		ttl = noneTTL
	}
	l.expires = time.Now().Add(ttl)
	l.mu.Unlock()
	close(l.done)
}

// find reads the entries key asks about into l, one at a time.
func (a *API) find(ctx context.Context, key offerKey, l *offerLook) error {
	items, err := a.match(ctx, key.lib, key.kind, key.tmdbID)
	if err != nil || len(items) == 0 {
		return err
	}
	title := portal.Key(items[0].Title)
	var wanted []ref
	switch {
	case key.kind == "movie":
		for _, it := range items {
			wanted = append(wanted, ref{kind: 'f', fid: it.FID})
		}
	case key.uid == "":
		for _, it := range items {
			if portal.SeasonNumber(it) != key.season {
				continue
			}
			f, err := key.lib.Flick(ctx, it.FID, false)
			if err != nil {
				return err
			}
			for i, e := range f.Episodes {
				if episodeNumber(e, i) == key.episode {
					wanted = append(wanted, ref{kind: 'e', fid: f.FID, episode: e.FID})
					break
				}
			}
		}
	default:
		// no episode named: the one «Смотреть» goes on with, the first one for a
		// profile that has not watched the series
		in := appCall{Kind: key.kind, TMDBID: key.tmdbID}
		if _, seen := a.cfg.Store.Latest(key.uid, key.lib.Link().HostPort(), title); !seen {
			in.Season, in.Episode = max(key.season, 1), 1
		}
		r, ok, err := a.quickRef(ctx, key.lib, key.uid, in)
		if err != nil {
			return err
		}
		if ok {
			wanted = append(wanted, r)
		}
	}
	var failed error
	for _, r := range wanted[:min(len(wanted), maxVersions)] {
		f, err := a.readFile(ctx, key.lib, r)
		if err != nil {
			failed = err
			continue
		}
		f.title = title
		l.add(f)
	}
	return failed
}

// readFile reads what the master playlist of a film or an episode offers.
func (a *API) readFile(ctx context.Context, lib *portal.Client, r ref) (offerFile, error) {
	f, item, err := playable(ctx, lib, r.fid, r.episode, false)
	if err != nil {
		return offerFile{}, err
	}
	root, status, err := a.proxy.Probe(ctx, item.URL)
	// a kept link that no longer works is asked for again, as play does
	if err != nil && (status == 401 || status == 403 || status == 404 || status == 410) {
		if f, item, err = playable(ctx, lib, r.fid, r.episode, true); err != nil {
			return offerFile{}, err
		}
		root, _, err = a.proxy.Probe(ctx, item.URL)
	}
	if err != nil {
		return offerFile{}, err
	}
	info := stream.Inspect(root.Body)
	out := offerFile{ref: r, audio: info.Audio, classes: classes(info)}
	// the library's own HDR mark is believed when it says yes and the playlist
	// does not say (it says no for films that are HDR)
	hinted := f.HDR || item.HDR || slices.Contains(portal.ParseTitle(f.Title).Badges, "HDR")
	if top := &out.classes[0]; hinted && top.videoRng == "" && !top.dv && top.codec != "h264" {
		top.hdr = true
	}
	for i := range out.classes {
		c := &out.classes[i]
		switch {
		case len(info.Variants) == 0: // the playlist is the media one
			c.ts, _ = stream.Segments(root.Body)
		case c.codec == "hevc" && c.uri != "": // where MPEG-TS matters
			if media, err := a.proxy.Media(ctx, root, c.uri); err == nil {
				c.ts, _ = stream.Segments(media.Body)
			}
		}
	}
	return out, nil
}

// classOf is the server's resolution class of a height.
func classOf(height int) int {
	switch {
	case height <= 0:
		return 0
	case height >= 1700:
		return 2160
	case height >= 1260:
		return 1440
	case height >= 900:
		return 1080
	case height >= 600:
		return 720
	}
	return 480
}

// compatible orders the variants of one class: what most devices play first.
func compatible(v stream.Variant) int {
	switch {
	case v.DV && !v.HDR:
		return 3
	case v.Codec == "h264":
		return 0
	case v.Codec == "hevc" || v.Codec == "":
		return 1
	}
	return 2
}

// classes are a master playlist's resolution classes, best first; each is
// described by its most playable variant.
func classes(m stream.Master) []offerClass {
	var out []offerClass
	variants := slices.Clone(m.Variants)
	// variants with no picture size (sound alone) count only when none has one
	if len(m.Heights) > 0 {
		variants = slices.DeleteFunc(variants, func(v stream.Variant) bool { return v.Height == 0 })
	}
	slices.SortStableFunc(variants, func(a, b stream.Variant) int {
		return cmp.Or(cmp.Compare(classOf(b.Height), classOf(a.Height)), cmp.Compare(compatible(a), compatible(b)), cmp.Compare(b.Kbps, a.Kbps))
	})
	for _, v := range variants {
		if n := len(out); n > 0 && classOf(out[n-1].height) == classOf(v.Height) {
			out[n-1].height = max(out[n-1].height, v.Height) // the cap keeps all of the class
			continue
		}
		out = append(out, offerClass{height: v.Height, codec: v.Codec, hdr: v.HDR, dv: v.DV, kbps: v.Kbps, uri: v.URI, videoRng: v.Range})
	}
	if len(out) == 0 {
		out = []offerClass{{}}
	}
	return out
}

// langCode is the two-letter code of a sound track's LANGUAGE ("": not said).
func langCode(tag string) string {
	p, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(tag)), "-")
	if c, ok := threeLetters[p]; ok {
		return c
	}
	if len(p) != 2 || p[0] < 'a' || p[0] > 'z' || p[1] < 'a' || p[1] > 'z' {
		return ""
	}
	return p
}

var threeLetters = map[string]string{"rus": "ru", "eng": "en", "ukr": "uk", "bel": "be", "kaz": "kk", "deu": "de", "ger": "de",
	"fra": "fr", "fre": "fr", "spa": "es", "ita": "it", "pol": "pl", "jpn": "ja", "kor": "ko", "zho": "zh", "chi": "zh", "tur": "tr"}

func isOriginal(name string) bool {
	name = strings.ToLower(name)
	return strings.Contains(name, "original") || strings.Contains(name, "оригинал")
}

// shape is the offers of files for one profile: each class of each entry, the
// version last watched first among equals, at most maxOffers with one of every
// class.
func (a *API) shape(uid string, lib *portal.Client, maxHeight int, files []offerFile) []addonkit.Offer {
	if len(files) == 0 {
		return []addonkit.Offer{}
	}
	if last, ok := a.cfg.Store.Latest(uid, lib.Link().HostPort(), files[0].title); ok {
		slices.SortStableFunc(files, func(x, y offerFile) int {
			switch {
			case x.ref.fid == last.FID && y.ref.fid != last.FID:
				return -1
			case y.ref.fid == last.FID && x.ref.fid != last.FID:
				return 1
			}
			return 0
		})
	}
	var all []addonkit.Offer
	for _, f := range files {
		// the sound a run plays: the one last chosen, else the default
		var voice stream.Audio
		if i := trackOf(f.audio, nil, a.cfg.Store.Audio(uid, f.title)); i >= 0 {
			voice = f.audio[i]
		}
		// «Качество вне дома»: as play, nothing above it, or the lowest there is
		limit := 0
		if maxHeight > 0 {
			limit = max(maxHeight, f.classes[len(f.classes)-1].height)
		}
		for i, c := range f.classes {
			if limit > 0 && c.height > limit {
				continue
			}
			r := f.ref
			if i > 0 { // the best one plays as the entry does
				r.height = c.height
			}
			all = append(all, addonkit.Offer{Way: wayWatch, Ref: r.encode(), Height: c.height, Codec: c.codec, HDR: c.hdr, DV: c.dv,
				TS: c.ts, BitrateKbps: c.kbps, Voice: voice.Name, VoiceLang: langCode(voice.Lang), Original: isOriginal(voice.Name),
				Start: addonkit.OfferNow})
		}
	}
	return pickOffers(all)
}

// pickOffers keeps at most maxOffers: the first of every class, then others
// that differ in what a device or a viewer chooses by; best class first.
func pickOffers(all []addonkit.Offer) []addonkit.Offer {
	byClass := func(x, y addonkit.Offer) int { return cmp.Compare(classOf(y.Height), classOf(x.Height)) }
	slices.SortStableFunc(all, byClass)
	type kind struct {
		class   int
		codec   string
		hdr, dv bool
		lang    string
	}
	seen, classSeen := map[kind]bool{}, map[int]bool{}
	out := []addonkit.Offer{}
	for _, first := range []bool{true, false} {
		for _, o := range all {
			k := kind{classOf(o.Height), o.Codec, o.HDR, o.DV, o.VoiceLang}
			if len(out) >= maxOffers || seen[k] || (first && classSeen[k.class]) {
				continue
			}
			seen[k], classSeen[k.class] = true, true
			out = append(out, o)
		}
	}
	slices.SortStableFunc(out, byClass)
	return out
}
