// The «Provider Library» addon (contract 1, docs/addons/contract.md in the
// core): the video library an IPTV provider sells beside its channels,
// reached by a portal:: link. The server starts this program with its
// settings in ANTRESOL_* variables; it serves HTTP on the Unix socket
// ANTRESOL_ADDON_SOCKET and must answer GET /health within 15 s. The app
// reaches /api/… through the server's proxy (/api/addons/portal/x/…).
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/antresol-app/antresol-addon-portal/internal/api"
	"github.com/antresol-app/antresol-addon-portal/internal/store"
	"github.com/antresol-app/antresol-addon-portal/internal/tmdb"
	"github.com/antresol-app/antresol/addonkit"
)

// stopWithin bounds a stop: the server kills the addon 10 s after SIGTERM.
const stopWithin = 5 * time.Second

func main() {
	env, err := addonkit.FromEnv()
	if err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	if err := serve(ctx, env); err != nil {
		log.Fatal(err)
	}
}

// serve runs the addon until ctx ends.
func serve(ctx context.Context, env addonkit.Env) error {
	// the data folder holds the link: for this user only
	if err := os.MkdirAll(env.DataDir, 0o700); err != nil {
		return fmt.Errorf("data dir: %w", err)
	}
	st, err := store.Open(env.DataDir)
	if err != nil {
		return fmt.Errorf("data: %w", err)
	}
	core := addonkit.NewClient(env)
	a := api.New(api.Config{Store: st, Locale: env.Locale,
		Titles: tmdb.Client{Base: core.MetadataBase("tmdb"), HTTP: core.MetadataHTTP()}})

	a.ResumeWarm()

	os.Remove(env.Socket) // a stale socket of an earlier run
	ln, err := net.Listen("unix", env.Socket)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	ready := &addonkit.Ready{}
	ready.Set()
	hooks := &addonkit.HookMux{}
	hooks.Handle("ways.offers", a.Offers)
	srv := &http.Server{Handler: handler(ready, a.Handler(), hooks), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		shut, cancel := context.WithTimeout(context.Background(), stopWithin)
		defer cancel()
		if srv.Shutdown(shut) != nil {
			srv.Close()
		}
	}()
	log.Printf("%s: serving on %s", env.ID, env.Socket)
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serve: %w", err)
	}
	return nil
}

// handler is what the addon serves on its socket.
func handler(ready *addonkit.Ready, routes, hooks http.Handler) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", ready.Health)
	mux.Handle("/api/", routes)
	mux.Handle("POST /hooks/", hooks)
	return mux
}
