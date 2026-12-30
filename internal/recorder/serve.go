// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package recorder

import (
	"context"
	"crypto/subtle"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	"k8s.io/apimachinery/pkg/types"

	"github.com/mattia33011/varcogateway/internal/recording"
)

const (
	// maxExport bounds one delivery of logs, which holds many calls with their bodies.
	maxExport = 64 << 20
	// maxAsked bounds a request of the panel.
	maxAsked = 1 << 20
	// receiveWithin is how long a delivery of logs may take.
	receiveWithin = 30 * time.Second
	// DefaultDrain is how long the recorder goes on after it is told to stop: until the
	// proxies know its successor.
	DefaultDrain = 10 * time.Second
)

// ServeHTTP takes what the Gateways send. Whoever knows no path is told nothing.
func (r *Recorder) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	switch {
	case req.Method != http.MethodPost:
		http.NotFound(w, req)
	case req.URL.Path == extProcPath:
		r.process(w, req)
	case subtle.ConstantTimeCompare([]byte(req.URL.Path), []byte(r.path())) == 1:
		r.logs(w, req)
	default:
		http.NotFound(w, req)
	}
}

func (r *Recorder) logs(w http.ResponseWriter, req *http.Request) {
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(receiveWithin))
	select {
	case r.receiving <- struct{}{}:
		defer func() { <-r.receiving }()
	case <-req.Context().Done():
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, req.Body, maxExport))
	if err != nil {
		http.Error(w, "cannot read the logs", http.StatusBadRequest)
		return
	}
	calls, err := decode(data)
	if err != nil {
		http.Error(w, "these are not logs", http.StatusBadRequest)
		return
	}
	r.keep(calls)
	w.Header().Set("Content-Type", "application/x-protobuf")
	w.WriteHeader(http.StatusOK)
}

// Panel answers the panel. Who asks is known already: only the panel has a certificate
// of the internal authority that is good for asking (Serve).
func (r *Recorder) Panel() http.Handler {
	mux := http.NewServeMux()
	answer := func(w http.ResponseWriter, value any, err error) {
		switch {
		case errors.Is(err, errNone):
			w.WriteHeader(http.StatusNotFound)
		case errors.Is(err, errTooMany):
			w.WriteHeader(http.StatusTooManyRequests)
		case value == nil:
			w.WriteHeader(http.StatusNoContent)
		default:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(value)
		}
	}
	uid := func(req *http.Request) types.UID { return types.UID(req.PathValue("uid")) }
	const one = recording.RecordingsPath + "{uid}"

	mux.HandleFunc("GET "+recording.StatePath, func(w http.ResponseWriter, _ *http.Request) { answer(w, r.state(), nil) })
	mux.HandleFunc("POST "+recording.StatePath+"/leave", func(w http.ResponseWriter, req *http.Request) {
		r.leave(req.Header.Get(recording.PanelHeader))
		answer(w, r.state(), nil)
	})
	mux.HandleFunc("PUT "+one, func(w http.ResponseWriter, req *http.Request) {
		var asked recording.Asked
		if err := json.NewDecoder(http.MaxBytesReader(w, req.Body, maxAsked)).Decode(&asked); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		answer(w, nil, r.start(uid(req), asked))
	})
	mux.HandleFunc("POST "+one+"/confirm", func(w http.ResponseWriter, req *http.Request) { answer(w, nil, r.confirm(uid(req))) })
	mux.HandleFunc("POST "+one+"/abandon", func(w http.ResponseWriter, req *http.Request) {
		r.abandon(uid(req))
		answer(w, nil, nil)
	})
	mux.HandleFunc("POST "+one+"/end", func(w http.ResponseWriter, req *http.Request) {
		number, _ := strconv.ParseInt(req.URL.Query().Get("number"), 10, 64)
		answer(w, nil, r.end(uid(req), number, recording.End(req.URL.Query().Get("why"))))
	})
	mux.HandleFunc("GET "+one, func(w http.ResponseWriter, req *http.Request) {
		view, err := r.view(uid(req))
		answer(w, view, err)
	})
	mux.HandleFunc("GET "+one+"/calls/{id}", func(w http.ResponseWriter, req *http.Request) {
		id, _ := strconv.ParseInt(req.PathValue("id"), 10, 64)
		call, err := r.call(uid(req), id)
		answer(w, call, err)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if panel := req.Header.Get(recording.PanelHeader); panel != "" && req.URL.Path != recording.StatePath+"/leave" {
			r.saw(panel)
		}
		mux.ServeHTTP(w, req)
	})
}

// Certificate is that of the recorder, with the authority of who may ask it.
type Certificate interface {
	Ready() bool
	TLS() *tls.Config
	// Callers is as TLS, and refuses who has no certificate of the authority for name.
	Callers(name string) *tls.Config
}

// Listeners are the ports of the recorder.
type Listeners struct {
	// Copies is the one the Gateways send to, and Panel the one the panel asks on. Both
	// are encrypted.
	Copies, Panel net.Listener
	// Health tells the cluster how the process is.
	Health net.Listener
}

// Serve answers on the listeners until ctx is done, and then for the time drain more.
func (r *Recorder) Serve(ctx context.Context, on Listeners, certificate Certificate, drain time.Duration) error {
	var draining atomic.Bool
	health := http.NewServeMux()
	health.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		// One that is stuck does not get here.
		_ = r.state()
		w.WriteHeader(http.StatusOK)
	})
	health.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		if draining.Load() || !certificate.Ready() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	errorLog := slog.NewLogLogger(r.options.Logger.Handler(), slog.LevelDebug)
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	protocols.SetHTTP2(true)
	copies := &http.Server{
		// No limit to a stream: a call can last long.
		Handler: r, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 2 * time.Hour, ErrorLog: errorLog,
		TLSConfig: certificate.TLS(), Protocols: protocols, HTTP2: &http.HTTP2Config{
			MaxConcurrentStreams: maxStreams,
			// A proxy that is gone without a word leaves its streams.
			SendPingTimeout: 30 * time.Second,
		},
	}
	panel := &http.Server{
		Handler: r.Panel(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second,
		IdleTimeout: 2 * time.Minute, ErrorLog: errorLog, TLSConfig: certificate.Callers(recording.PanelName),
	}
	plain := &http.Server{
		Handler: health, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, ErrorLog: errorLog,
	}
	failed := make(chan error, 3)
	go func() { failed <- copies.ServeTLS(on.Copies, "", "") }()
	go func() { failed <- panel.ServeTLS(on.Panel, "", "") }()
	go func() { failed <- plain.Serve(on.Health) }()
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	draining.Store(true)
	select {
	case err := <-failed:
		return err
	case <-time.After(drain):
	}
	var stopped error
	for _, server := range []*http.Server{copies, panel, plain} {
		// The copies of calls that go on are cut: nobody will read them.
		stopped = errors.Join(stopped, server.Close())
	}
	return stopped
}
