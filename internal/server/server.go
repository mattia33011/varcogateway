// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

// Package server assembles the HTTP server of Varco: the API, the web panel and
// the health endpoints, all on one origin.
package server

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/mattia33011/varcogateway/internal/history"
	"github.com/mattia33011/varcogateway/internal/httpapi"
	"github.com/mattia33011/varcogateway/internal/live"
	"github.com/mattia33011/varcogateway/internal/permissions"
	"github.com/mattia33011/varcogateway/internal/recording"
	"github.com/mattia33011/varcogateway/internal/updates"
)

const shutdownTimeout = 10 * time.Second

// Options configures the server.
type Options struct {
	Logger *slog.Logger
	// Web holds the built web panel.
	Web fs.FS
	// PublicURL is the only address of the panel: requests that change something
	// must come from there. When empty they are all refused.
	PublicURL string
	// Authenticate tells whose session an API request carries. When nil they are
	// all refused.
	Authenticate httpapi.Authenticator
	// Permissions checks what that person may do. When nil nothing is allowed.
	Permissions *permissions.Checker
	// History records every change made through the API. When nil they are all
	// refused.
	History *history.Store
	// Cluster, Namespace, BackendNamespaces, Gateways and Controller are what
	// the API works on: see httpapi.Options.
	Cluster           *history.Client
	Namespace         string
	BackendNamespaces []string
	Gateways          httpapi.Gateways
	Controller        httpapi.Controller
	// These are the settings of the same name of httpapi.Options.
	MaxPendingRequests int
	DefaultKeyLimit    int
	KeyMaxLifetimeDays int
	// Environments are those of the configuration, in order.
	Environments []string
	// Version is that of Varco.
	Version string
	// Updates knows of a newer version. Nil when nobody looks for one.
	Updates *updates.Checker
	Sender  httpapi.Sender
	Traffic httpapi.TrafficReader
	// Live tells the open panels what changes. The server closes it when it stops.
	Live *live.Hub
	// Recordings is nil when calls cannot be recorded.
	Recordings *recording.Keeper
	// Login serves everything below /auth. When nil there is nothing there.
	Login http.Handler
	// Locks are those of httpapi.Options.
	Locks httpapi.Locks
	// Ready tells when requests can be sent here; from then on it is not asked again.
	// When nil, as soon as the server listens.
	Ready func() bool
	// Drain is how long the server goes on answering, without being ready, before it
	// stops: with other replicas, until no request is sent here any more.
	Drain time.Duration
}

// Server is the HTTP server of Varco.
type Server struct {
	logger  *slog.Logger
	handler http.Handler
	live    *live.Hub
	ready   atomic.Bool
	drain   time.Duration
	// draining asks each client to leave with its answer.
	draining atomic.Bool
}

// New assembles a server.
func New(o Options) (*Server, error) {
	api, err := httpapi.NewHandler(httpapi.Options{
		Logger: o.Logger, Authenticate: o.Authenticate, Permissions: o.Permissions, History: o.History,
		Cluster: o.Cluster, Namespace: o.Namespace, BackendNamespaces: o.BackendNamespaces,
		Gateways: o.Gateways, Controller: o.Controller,
		MaxPendingRequests: o.MaxPendingRequests, DefaultKeyLimit: o.DefaultKeyLimit,
		KeyMaxLifetimeDays: o.KeyMaxLifetimeDays, Environments: o.Environments,
		Version: o.Version, Updates: o.Updates, Sender: o.Sender, Traffic: o.Traffic, Live: o.Live, Recordings: o.Recordings,
		Locks: o.Locks,
	})
	if err != nil {
		return nil, fmt.Errorf("build API handler: %w", err)
	}
	s := &Server{logger: o.Logger, live: o.Live, drain: o.Drain}
	var started atomic.Bool
	ready := func() bool {
		if s.ready.Load() && !started.Load() && (o.Ready == nil || o.Ready()) {
			started.Store(true)
		}
		return s.ready.Load() && started.Load()
	}
	login := o.Login
	if login == nil {
		login = http.NotFoundHandler()
	}

	mux := http.NewServeMux()
	mux.Handle("GET /healthz", health(func() bool { return true }))
	mux.Handle("GET /readyz", health(ready))
	mux.Handle("/healthz", onlyReads(http.NotFoundHandler()))
	mux.Handle("/readyz", onlyReads(http.NotFoundHandler()))
	mux.Handle("/api", api)
	mux.Handle("/api/", api)
	mux.Handle("/auth", login)
	mux.Handle("/auth/", login)
	mux.Handle("/", onlyReads(webPanel(o.Web)))

	// Around every route, so that none can be added without the check.
	s.handler = logRequests(o.Logger, recoverPanics(o.Logger, sameOrigin(o.Logger, originOf(o.PublicURL), mux)))
	return s, nil
}

// Handler returns the handler of every route.
func (s *Server) Handler() http.Handler { return s.handler }

// Serve accepts connections on ln until ctx is done, then waits for the requests
// in flight.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if s.draining.Load() {
				w.Header().Set("Connection", "close")
			}
			s.handler.ServeHTTP(w, r)
		}),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       2 * time.Minute,
		ErrorLog:          slog.NewLogLogger(s.logger.Handler(), slog.LevelWarn),
	}
	// A stream of changes never ends by itself, and would hold the shutdown up.
	srv.RegisterOnShutdown(s.live.Close)
	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(ln) }()
	s.ready.Store(true)
	s.logger.InfoContext(ctx, "listening", "address", ln.Addr().String())

	select {
	case err := <-failed:
		s.ready.Store(false)
		return fmt.Errorf("serve: %w", err)
	case <-ctx.Done():
	}

	s.ready.Store(false)
	s.draining.Store(true)
	s.logger.InfoContext(ctx, "shutting down")
	select {
	case err := <-failed:
		return fmt.Errorf("serve: %w", err)
	case <-time.After(s.drain):
	}
	stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(stop); err != nil {
		return fmt.Errorf("shut down: %w", err)
	}
	if err := <-failed; !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serve: %w", err)
	}
	return nil
}

// health answers the probes of the cluster. It is not part of the API contract.
func health(ok func() bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		status, body := http.StatusOK, "ok\n"
		if !ok() {
			status, body = http.StatusServiceUnavailable, "not ready\n"
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	})
}

// onlyReads refuses every method but GET and HEAD.
func onlyReads(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			httpapi.WriteProblem(w, httpapi.NewProblem(http.StatusMethodNotAllowed, httpapi.ProblemCodeNotFound,
				"This address only answers GET and HEAD."))
			return
		}
		next.ServeHTTP(w, r)
	})
}
