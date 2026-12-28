// Package api is the addon's HTTP routes. The app reaches them through the
// server's proxy, /api/addons/portal/x/<path>, which the addon gets as
// /api/<path> with the profile in X-Antresol-User.
//
// The addon is for adults: a kid profile and a profile with an age limit (an
// admin's aside) are refused everything. /api/admin/… is for admins.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/antresol-app/antresol-addon-portal/internal/portal"
	"github.com/antresol-app/antresol-addon-portal/internal/store"
	"github.com/antresol-app/antresol-addon-portal/internal/stream"
	"github.com/antresol-app/antresol/addonkit"
)

const (
	// Base is the client path of the addon's routes.
	Base      = "/api/addons/portal/x/"
	mediaBase = Base + "media/"
)

// Titles is what the server's metadata says of films and series
// (tmdb.Client).
type Titles interface {
	// Want is what a film or series of the server is called.
	Want(ctx context.Context, kind string, tmdbID int) (portal.Want, error)
	// Search finds the films or series of a name, of one year when it is not
	// 0; false: there are more than were read.
	Search(ctx context.Context, kind, query string, year int) ([]portal.Candidate, bool, error)
	// Genres are the names of the genres of a kind, in lang.
	Genres(ctx context.Context, kind, lang string) ([]string, error)
}

// Config is what the routes work on.
type Config struct {
	Store  *store.Store
	Titles Titles
	Locale string
	// OfferWait is how long ways.offers waits for its lookup (0: 1.2 s, inside
	// the server's 1.5 s).
	OfferWait time.Duration
}

// API serves the routes.
type API struct {
	cfg    Config
	proxy  *stream.Proxy
	client atomic.Pointer[portal.Client] // nil: no link

	mu      sync.Mutex // guards the link's changes, matches, plays and offers
	matches map[string]match
	plays   map[string]played
	offers  map[offerKey]*offerLook
	// the apps' catalogue: what titles' entries were found to be, which
	// sections hold which kind, and the genres' names (they too under mu)
	opened   map[openKey]opened
	sections sectionShares
	genres   map[string]genreNames
	// the films marked as seasons (onepart.go, under mu)
	checks      map[checkKey]*check
	checking    int           // verdicts being reached
	checkSlots  chan struct{} // their requests to the library
	searchSlots chan struct{} // and to the metadata
	// a genre's list answers after soon with what it has, and takes at most
	// budget
	soon, budget time.Duration
	// the genres judged ahead (warm.go): warmStop ends the link's rounds, nil
	// when none are going on (under mu)
	warmOff  bool // tests
	warmSoon time.Duration
	warmStop context.CancelFunc
	warming  sync.WaitGroup
	// the kept beginnings being read anew (heads.go, under mu)
	refreshing map[string]bool

	openSlots  chan struct{} // the entries being looked up in the metadata
	offerSlots chan struct{} // the offers' lookups going on
	looking    sync.WaitGroup
}

// New is the API on what the store holds.
func New(cfg Config) *API {
	a := &API{cfg: cfg, matches: map[string]match{}, plays: map[string]played{},
		offers: map[offerKey]*offerLook{}, offerSlots: make(chan struct{}, lookupsAtOnce),
		opened: map[openKey]opened{}, genres: map[string]genreNames{}, openSlots: make(chan struct{}, opensAtOnce),
		checks: map[checkKey]*check{}, checkSlots: make(chan struct{}, checksAtOnce), searchSlots: make(chan struct{}, searchesAtOnce),
		soon: catalogSoon, budget: catalogBudget, warmSoon: warmSoon, refreshing: map[string]bool{}}
	a.proxy = stream.New(stream.Options{Base: mediaBase, Allow: a.hostPort, Secret: a.key})
	if raw := cfg.Store.Link(); raw != "" {
		if l, err := portal.ParseLink(raw); err == nil {
			a.client.Store(portal.NewClient(l, a.proxy.HTTP()))
		} else {
			log.Print("portal: the saved link does not read")
		}
	}
	return a
}

func (a *API) hostPort() string {
	if c := a.client.Load(); c != nil {
		return c.Link().HostPort()
	}
	return ""
}

func (a *API) key() string {
	if c := a.client.Load(); c != nil {
		return c.Link().Key
	}
	return ""
}

// setLink saves a link (the zero one removes it) and starts over with it.
func (a *API) setLink(l portal.Link) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	raw := ""
	if l.URL != "" {
		raw = l.Raw()
	}
	if err := a.cfg.Store.SetLink(raw); err != nil {
		return err
	}
	if raw == "" {
		a.client.Store(nil)
	} else {
		a.client.Store(portal.NewClient(l, a.proxy.HTTP()))
	}
	a.proxy.CloseAll()
	clear(a.matches)
	clear(a.plays)
	clear(a.offers)
	clear(a.opened)
	clear(a.checks)
	a.sections = sectionShares{}
	if a.warmStop != nil {
		a.warmStop()
		a.warmStop = nil
	}
	return nil
}

// call is one request of an allowed profile.
type call struct {
	w    http.ResponseWriter
	r    *http.Request
	user *addonkit.User
	uid  string
	lang string
	// lib is the library asked (nil: none is set up)
	lib *portal.Client
}

func (a *API) lang(u *addonkit.User) string {
	if u != nil && u.Lang != "" {
		return u.Lang
	}
	return a.cfg.Locale
}

// allowed: the addon is for adults, and for profiles with no age limit (an
// admin's aside).
func allowed(u *addonkit.User) bool {
	return u != nil && !u.IsKid && (u.IsAdmin || u.MaxRating == "")
}

// uidOf is what a profile's places are kept under.
func uidOf(u *addonkit.User) string {
	if u.UID != "" {
		return u.UID
	}
	return "id:" + strconv.FormatInt(u.ID, 10)
}

// route runs fn for an allowed profile.
func (a *API) route(fn func(*call)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, ok := addonkit.UserFrom(r)
		if !ok || !allowed(u) {
			addonkit.WriteError(w, http.StatusForbidden, tr(a.lang(u), "Недоступно для этого профиля"))
			return
		}
		fn(&call{w: w, r: r, user: u, uid: uidOf(u), lang: a.lang(u), lib: a.client.Load()})
	}
}

// linked runs fn only when a library is set up.
func (a *API) linked(fn func(*call)) http.HandlerFunc {
	return a.route(func(c *call) {
		if c.lib == nil {
			c.error(http.StatusNotFound, "Ссылка провайдера не задана")
			return
		}
		fn(c)
	})
}

func (a *API) admin(fn func(*call)) http.HandlerFunc {
	return a.route(func(c *call) {
		if !c.user.IsAdmin {
			c.error(http.StatusForbidden, "Недостаточно прав")
			return
		}
		fn(c)
	})
}

func (c *call) json(v any) { addonkit.WriteJSON(c.w, http.StatusOK, v) }

func (c *call) none() { c.w.WriteHeader(http.StatusNoContent) }

func (c *call) error(code int, msg string) { addonkit.WriteError(c.w, code, tr(c.lang, msg)) }

var errNotFound = errors.New("not found")

// fail answers an error of the library or the proxy; its text is never sent.
func (c *call) fail(err error) {
	switch {
	case c.r.Context().Err() != nil:
	case errors.Is(err, errNotFound):
		c.error(http.StatusNotFound, "Не найдено")
	case errors.Is(err, portal.ErrRefused):
		c.error(http.StatusBadGateway, "Провайдер отклонил запрос")
	case errors.Is(err, portal.ErrNoAnswer), errors.Is(err, context.DeadlineExceeded):
		c.error(http.StatusBadGateway, "Провайдер не отвечает")
	case errors.Is(err, portal.ErrBadAnswer):
		c.error(http.StatusBadGateway, "Непонятный ответ провайдера")
	case errors.Is(err, stream.ErrBusy):
		c.error(http.StatusTooManyRequests, "Идёт слишком много просмотров")
	case errors.Is(err, stream.ErrSource), errors.Is(err, stream.ErrFormat):
		c.error(http.StatusBadGateway, "Видео не открывается")
	default:
		log.Printf("portal: %v", err)
		c.error(http.StatusInternalServerError, "Внутренняя ошибка")
	}
}

// body reads a JSON request; false: the answer is written.
func (c *call) body(v any) bool {
	if json.NewDecoder(io.LimitReader(c.r.Body, 16<<10)).Decode(v) != nil {
		c.error(http.StatusBadRequest, "Неверный запрос")
		return false
	}
	return true
}

// --- settings ---

type settingsOut struct {
	Link       string `json:"link"`
	State      string `json:"state"` // unset | ok | refused | down | error
	Categories int    `json:"categories"`
}

// settings asks the library whether it takes the link (fresh: anew).
func (a *API) settings(ctx context.Context, fresh bool) settingsOut {
	lib := a.client.Load()
	if lib == nil {
		return settingsOut{State: "unset"}
	}
	ask := lib.Root
	if fresh {
		ask = lib.Check
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out := settingsOut{Link: lib.Link().Masked(), State: "ok"}
	root, err := ask(ctx)
	switch {
	case errors.Is(err, portal.ErrRefused):
		out.State = "refused"
	case errors.Is(err, portal.ErrNoAnswer), errors.Is(err, context.DeadlineExceeded):
		out.State = "down"
	case err != nil:
		out.State = "error"
	}
	out.Categories = len(root.Categories)
	return out
}

func (a *API) getSettings(c *call) { c.json(a.settings(c.r.Context(), false)) }

func (a *API) checkSettings(c *call) { c.json(a.settings(c.r.Context(), true)) }

func (a *API) putSettings(c *call) {
	var in struct {
		Link string `json:"link"`
	}
	if !c.body(&in) {
		return
	}
	l, err := portal.ParseLink(in.Link)
	if err != nil {
		c.error(http.StatusBadRequest, "Это не ссылка вида portal::[key:…]http://…")
		return
	}
	if err := a.setLink(l); err != nil {
		c.fail(err)
		return
	}
	c.json(a.settings(c.r.Context(), true))
}

func (a *API) deleteSettings(c *call) {
	if err := a.setLink(portal.Link{}); err != nil {
		c.fail(err)
		return
	}
	c.json(a.settings(c.r.Context(), false))
}

// Handler is the routes under /api/.
func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/admin/settings", a.admin(a.getSettings))
	mux.HandleFunc("PUT /api/admin/settings", a.admin(a.putSettings))
	mux.HandleFunc("DELETE /api/admin/settings", a.admin(a.deleteSettings))
	mux.HandleFunc("POST /api/admin/check", a.admin(a.checkSettings))

	mux.HandleFunc("GET /api/catalog", a.route(a.catalog))
	mux.HandleFunc("GET /api/list", a.linked(a.list))
	mux.HandleFunc("GET /api/search", a.linked(a.search))
	mux.HandleFunc("GET /api/title", a.linked(a.title))
	mux.HandleFunc("GET /api/match", a.route(a.matchRoute))
	mux.HandleFunc("GET /api/img/{ref}", a.linked(a.image))

	mux.HandleFunc("POST /api/play", a.linked(a.playRoute))
	// GET answers HEAD too (AVPlayer asks HEAD first)
	mux.HandleFunc("GET /api/media/{sid}/{name}", a.linked(a.media))
	mux.HandleFunc("DELETE /api/media/{sid}", a.linked(a.closeRoute))
	mux.HandleFunc("PUT /api/progress", a.linked(a.progress))

	// the native apps (app.go)
	mux.HandleFunc("GET /api/app", a.linked(a.appInfo))
	mux.HandleFunc("POST /api/app/step", a.linked(a.appStep))
	mux.HandleFunc("POST /api/app/run", a.linked(a.appRun))
	mux.HandleFunc("PUT /api/app/progress", a.linked(a.appProgress))
	mux.HandleFunc("DELETE /api/app/play/{session}", a.linked(a.closeRoute))
	mux.HandleFunc("GET /api/app/state", a.linked(a.appState))
	mux.HandleFunc("GET /api/app/catalog", a.linked(a.appCatalog))
	mux.HandleFunc("GET /api/app/catalog/items", a.linked(a.appCatalogItems))
	mux.HandleFunc("POST /api/app/catalog/open", a.linked(a.appCatalogOpen))
	return mux
}
