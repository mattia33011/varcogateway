// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

// Package verifier answers the Gateways that cannot check a Key by themselves
// (docs/adr/0007-verificatore-per-envoy-gateway.md). The proxy asks it at every
// request to a Protected API, over HTTP: a GET, or whatever the method was, to the
// path of the route, with the Authorization header of the client.
//
//   - 200, with the header that opens the gate of the route: the Key is valid;
//   - 401: it is not, or there is none;
//   - 503: it cannot say. The proxy refuses the request.
//
// It knows only the hashes that Varco wrote in the ConfigMaps of its namespace,
// watches them, and neither writes anything nor logs a request. It does not need
// the panel: the APIs go on while the panel is down. If the API server cannot be
// reached it goes on with what it last read, as a Gateway does.
package verifier

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/informers"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/cache"

	"github.com/mattia33011/varcogateway/internal/driver/envoygateway"
	"github.com/mattia33011/varcogateway/internal/driver/keysmap"
)

// DefaultDrain is how long a verifier that is told to stop goes on answering:
// the time the proxies take to learn that it is going.
const DefaultDrain = 10 * time.Second

// Verifier holds the hashes of the Keys of every route.
type Verifier struct {
	mu     sync.RWMutex
	routes map[string]map[string]bool
	// synced is set once every ConfigMap was read, and draining when it stops.
	synced, draining atomic.Bool
}

// New returns a Verifier that knows nothing yet, and says so.
func New() *Verifier { return &Verifier{routes: map[string]map[string]bool{}} }

// set replaces the Keys of the route of a ConfigMap.
func (v *Verifier) set(m *corev1.ConfigMap) {
	route, ok := routeOf(m)
	if !ok {
		return
	}
	hashes := keysmap.Hashes(m.Data)
	v.mu.Lock()
	defer v.mu.Unlock()
	v.routes[route] = hashes
}

func (v *Verifier) forget(m *corev1.ConfigMap) {
	if route, ok := routeOf(m); ok {
		v.mu.Lock()
		defer v.mu.Unlock()
		delete(v.routes, route)
	}
}

// routeOf is the route of a ConfigMap: its name and its label have to agree, so
// that a ConfigMap with the name of another purpose is not read.
func routeOf(m *corev1.ConfigMap) (string, bool) {
	route, ok := keysmap.RouteOf(m.Name)
	return route, ok && m.Labels[keysmap.Label] == keysmap.Selector(m.Namespace, route)
}

// verdict is what is known of a Key.
type verdict int

const (
	unknown verdict = iota
	refused
	valid
)

func (v *Verifier) check(route string, authorization []string) verdict {
	v.mu.RLock()
	defer v.mu.RUnlock()
	hashes, ok := v.routes[route]
	if !ok {
		// Not read yet, or gone: the proxy knows of the route before this does.
		return unknown
	}
	if key, ok := bearer(authorization); ok && hashes[keysmap.Hash(key)] {
		return valid
	}
	return refused
}

// bearer returns the only Key of a request. Two headers, or two values in one,
// are none: which of them counts is not for the client to play with.
func bearer(authorization []string) (string, bool) {
	if len(authorization) != 1 {
		return "", false
	}
	scheme, key, ok := strings.Cut(authorization[0], " ")
	key = strings.Trim(key, " ")
	return key, ok && strings.EqualFold(scheme, "Bearer") && key != "" && !strings.ContainsAny(key, " ,\t")
}

// ServeHTTP answers the proxies, and the probes of the kubelet.
func (v *Verifier) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	switch r.URL.Path {
	case "/healthz":
		w.WriteHeader(http.StatusOK)
		return
	case "/readyz":
		if !v.synced.Load() || v.draining.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
		return
	}
	route, pass, ok := envoygateway.ParseCheckPath(r.URL.Path)
	if !ok || !v.synced.Load() {
		// A request that nobody checked, on its way to a backend it does not reach.
		w.WriteHeader(envoygateway.UndecidedStatus)
		return
	}
	switch v.check(route, r.Header.Values("Authorization")) {
	case valid:
		w.Header().Set(envoygateway.PassHeader, pass)
		w.WriteHeader(http.StatusOK)
	case refused:
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("WWW-Authenticate", "Bearer")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, envoygateway.RefusalBody+"\n")
	default:
		w.WriteHeader(envoygateway.UndecidedStatus)
	}
}

// Watch keeps the Keys up to date until ctx is done. It returns once they were
// all read, or ctx is done before.
func (v *Verifier) Watch(ctx context.Context, client kubernetes.Interface, namespace string) error {
	factory := informers.NewSharedInformerFactoryWithOptions(client, 0, informers.WithNamespace(namespace),
		informers.WithTweakListOptions(func(o *metav1.ListOptions) { o.LabelSelector = keysmap.Label }))
	informer := factory.Core().V1().ConfigMaps().Informer()
	registration, err := informer.AddEventHandler(cache.ResourceEventHandlerFuncs{
		AddFunc: func(o any) {
			if m, ok := o.(*corev1.ConfigMap); ok {
				v.set(m)
			}
		},
		UpdateFunc: func(_, o any) {
			if m, ok := o.(*corev1.ConfigMap); ok {
				v.set(m)
			}
		},
		DeleteFunc: func(o any) {
			if gone, ok := o.(cache.DeletedFinalStateUnknown); ok {
				o = gone.Obj
			}
			if m, ok := o.(*corev1.ConfigMap); ok {
				v.forget(m)
			}
		},
	})
	if err != nil {
		return fmt.Errorf("watch the Keys: %w", err)
	}
	factory.Start(ctx.Done())
	// The handler too: a ConfigMap that is in the store and not here is no use.
	if !cache.WaitForCacheSync(ctx.Done(), registration.HasSynced) {
		return ctx.Err()
	}
	v.synced.Store(true)
	return nil
}

// Serve answers on the listener until ctx is done, and then for the time drain
// more, so that no proxy finds nobody while it learns that this one is going.
func (v *Verifier) Serve(ctx context.Context, logger *slog.Logger, listener net.Listener, drain time.Duration) error {
	server := &http.Server{
		Handler: v, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second,
		// Longer than a proxy keeps a connection it does not use, so that it is
		// not this end that closes one that is about to be used.
		IdleTimeout: 2 * time.Hour,
		ErrorLog:    slog.NewLogLogger(logger.Handler(), slog.LevelDebug),
	}
	failed := make(chan error, 1)
	go func() { failed <- server.Serve(listener) }()
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	v.draining.Store(true)
	// Each answer from now on closes its connection.
	server.SetKeepAlivesEnabled(false)
	select {
	case err := <-failed:
		return err
	case <-time.After(drain):
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return nil
}
