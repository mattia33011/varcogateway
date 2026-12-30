// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

// Package verifier answers the Gateways that cannot check a Key by themselves
// (docs/adr/0007-verificatore-per-envoy-gateway.md). The proxy asks it at every
// request to a Protected API, over HTTPS (docs/adr/0008), with the method, the host,
// the path and the Authorization header of the request. The path follows the name of the Gateway.
// The verifier chooses the API as the Gateway chose the route: among those of the
// host, the one with the longest path prefix. Were it wrong, the value it answers
// with would be that of another route, and open nothing.
//
//   - 200, with the header that opens the gate of the route: the Key is valid;
//   - 429: it is, and the API is over the limit that is counted for all the replicas;
//   - 401: it is not, or there is none;
//   - 503: it cannot say. The proxy refuses the request.
//
// It knows only the hashes that Varco wrote in the ConfigMaps of its namespace
// and watches them. It logs no request, and writes only the last day each Key was
// used (docs/adr/0009), which a Gateway that checks the Keys by itself tells it at
// /used/<route>: there it always answers 200. It does not need
// the panel: the APIs go on while the panel is down. If the API server cannot be
// reached it goes on with what it last read, as a Gateway does.
package verifier

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/informers"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/cache"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/counter"
	"github.com/mattia33011/varcogateway/internal/driver/agentgateway"
	"github.com/mattia33011/varcogateway/internal/driver/envoygateway"
	"github.com/mattia33011/varcogateway/internal/driver/keysmap"
	"github.com/mattia33011/varcogateway/internal/driver/sharedlimit"
)

// DefaultDrain is how long a verifier that is told to stop goes on answering:
// the time the proxies take to learn that it is going.
const DefaultDrain = 10 * time.Second

// What the cluster asks to know how the process is.
const (
	healthPath = "/healthz"
	readyPath  = "/readyz"
)

// CountingPath tells whether the store of the shared limits answers: 200 or 503, and
// 404 without a store. It is for Varco, which tells the panel.
const CountingPath = "/counting"

// Verifier holds the hashes of the Keys of every route.
type Verifier struct {
	mu     sync.RWMutex
	routes map[string]*record
	// hosts are the routes of each host of each Gateway, the longest path first.
	hosts map[hostKey][]*record
	// synced is set once every ConfigMap was read, and draining when it stops.
	synced, draining atomic.Bool
	// certificate is set before it serves, and nil when nobody serves.
	certificate *Certificate
	now         func() time.Time
	// uses keeps the days on which the Keys were used, nil for nobody.
	uses *Uses
	// counter counts the requests of the APIs with a limit, nil without a store.
	counter *counter.Counter
}

// record is what a ConfigMap says of a route. It does not change.
type record struct {
	hashes map[string]keysmap.Held
	at     hostKey
	// prefix has no trailing slash: it is empty for the whole host.
	prefix string
	pass   string
	// route is its name, and limit what is counted for all the replicas, nil if nothing is.
	route string
	limit *v1alpha1.RateLimit
}

type hostKey struct{ gateway, host string }

// New returns a Verifier that knows nothing yet, and says so.
func New() *Verifier {
	return &Verifier{routes: map[string]*record{}, hosts: map[hostKey][]*record{}, now: time.Now}
}

// Record makes it keep the last day each Key was used. It is called before it
// serves.
func (v *Verifier) Record(uses *Uses) { v.uses = uses }

// Count makes it count the requests in a store. It is called before it serves.
func (v *Verifier) Count(c *counter.Counter) { v.counter = c }

// set replaces what is known of the route of a ConfigMap.
func (v *Verifier) set(m *corev1.ConfigMap) {
	route, ok := routeOf(m)
	if !ok {
		return
	}
	now := &record{route: route, hashes: keysmap.Hashes(m.Data)}
	// One written before 0.6.0 has no place: only its own policy asks about it.
	place, placed := keysmap.PlaceOf(m.Data)
	if placed {
		now.at = hostKey{place.Gateway, strings.ToLower(place.Host)}
		now.prefix, now.pass = strings.TrimSuffix(place.PathPrefix, "/"), place.Pass
		now.limit = place.Limit
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.drop(route)
	v.routes[route] = now
	if placed {
		list := append(slices.Clone(v.hosts[now.at]), now)
		slices.SortStableFunc(list, func(a, b *record) int { return len(b.prefix) - len(a.prefix) })
		v.hosts[now.at] = list
	}
}

func (v *Verifier) forget(m *corev1.ConfigMap) {
	if route, ok := routeOf(m); ok {
		v.mu.Lock()
		defer v.mu.Unlock()
		v.drop(route)
	}
}

// drop takes a route out. The caller holds the lock.
func (v *Verifier) drop(route string) {
	old, ok := v.routes[route]
	if !ok {
		return
	}
	delete(v.routes, route)
	list := slices.DeleteFunc(slices.Clone(v.hosts[old.at]), func(r *record) bool { return r == old })
	if len(list) == 0 {
		delete(v.hosts, old.at)
	} else {
		v.hosts[old.at] = list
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

// check judges a request to a route that is known by name.
func (v *Verifier) check(route string, authorization []string) (verdict, string) {
	v.mu.RLock()
	defer v.mu.RUnlock()
	known, ok := v.routes[route]
	if !ok {
		// Not read yet, or gone: the proxy knows of the route before this does.
		return unknown, ""
	}
	return known.judge(authorization, v.now())
}

// judge refuses a Key from the moment it expires, whether or not Varco is there to
// take it away. It returns the name of one that is valid.
func (r *record) judge(authorization []string, now time.Time) (verdict, string) {
	key, ok := bearer(authorization)
	if !ok {
		return refused, ""
	}
	held, known := r.hashes[keysmap.Hash(key)]
	if !known || held.Passed(now) {
		return refused, ""
	}
	return valid, held.Name
}

// ask judges a request by its address, and returns what opens its route. While an
// API takes the address of one that goes there may be two routes for a moment: a
// Key opens only one it is of.
func (v *Verifier) ask(gateway, host, path string, authorization []string) (answer verdict, key string, of *record) {
	v.mu.RLock()
	defer v.mu.RUnlock()
	result, prefix, now := unknown, "", v.now()
	for _, r := range v.hosts[hostKey{gateway, hostname(host)}] {
		if result != unknown && r.prefix != prefix {
			break
		}
		if !under(path, r.prefix) {
			continue
		}
		result, key = r.judge(authorization, now)
		if prefix = r.prefix; result == valid {
			return valid, key, r
		}
	}
	return result, "", nil
}

// used tells whether a name is that of a Key a route accepts now: a Gateway that
// checks the Keys by itself says which it let in, and could be somebody else.
func (v *Verifier) used(route, name string) bool {
	v.mu.RLock()
	defer v.mu.RUnlock()
	known, ok := v.routes[route]
	if !ok || name == "" {
		return false
	}
	now := v.now()
	for _, held := range known.hashes {
		if held.Name == name {
			return !held.Passed(now)
		}
	}
	return false
}

// under tells whether a path is under a prefix as the Gateway API matches it: by
// whole elements, as they are written.
func under(path, prefix string) bool {
	rest, ok := strings.CutPrefix(path, prefix)
	return ok && (rest == "" || rest[0] == '/')
}

// hostname is the name in a Host header. The proxy ignores its case and the port.
func hostname(host string) string {
	if i := strings.LastIndexByte(host, ':'); i >= 0 {
		host = host[:i]
	}
	return strings.ToLower(host)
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
	case healthPath:
		w.WriteHeader(http.StatusOK)
		return
	case readyPath:
		if !v.synced.Load() || v.draining.Load() || v.certificate != nil && !v.certificate.Ready() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
		return
	case CountingPath:
		switch {
		case v.counter == nil:
			w.WriteHeader(http.StatusNotFound)
		case v.counter.Answers(r.Context()):
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		return
	}
	if route, limit, ok := sharedlimit.Parse(r.URL.Path); ok {
		// It passes unless it is over: that nobody can count is no reason to refuse.
		if name := r.Header.Get(agentgateway.KeyHeader); v.used(route, name) {
			v.uses.Saw(name)
		}
		if !v.over(w, r, route, limit) {
			w.WriteHeader(http.StatusOK)
		}
		return
	}
	if route, ok := agentgateway.ParseUsePath(r.URL.Path); ok {
		// Always yes: this Gateway has checked the Key, and asks for nothing.
		if name := r.Header.Get(agentgateway.KeyHeader); v.used(route, name) {
			v.uses.Saw(name)
		}
		w.WriteHeader(http.StatusOK)
		return
	}
	if !v.synced.Load() {
		w.WriteHeader(envoygateway.UndecidedStatus)
		return
	}
	// What is not a question is a request that nobody checked, on its way to a
	// backend it does not reach: it is unknown.
	answer, pass, key := unknown, "", ""
	authorization := r.Header.Values("Authorization")
	if gateway, path, ok := envoygateway.ParseAskPath(r.RequestURI); ok {
		var of *record
		if answer, key, of = v.ask(gateway, r.Host, path, authorization); of != nil {
			pass = of.pass
			// Only what has a valid Key is counted.
			if of.limit != nil && v.over(w, r, of.route, *of.limit) {
				v.uses.Saw(key)
				return
			}
		}
	} else if route, value, ok := envoygateway.ParseCheckPath(r.URL.Path); ok {
		answer, key = v.check(route, authorization)
		pass = value
	}
	switch answer {
	case valid:
		v.uses.Saw(key)
		w.Header().Set(envoygateway.PassHeader, pass)
		// The Key has done its work: neither the backend nor a copy of the call for
		// the recorder has any use for it.
		w.Header().Set("X-Envoy-Auth-Headers-To-Remove", "authorization")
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

// over counts a request, and refuses it if it is over the limit.
func (v *Verifier) over(w http.ResponseWriter, r *http.Request, route string, l v1alpha1.RateLimit) bool {
	over, wait := v.counter.Take(r.Context(), route, counter.Limit{Requests: int64(l.Requests), Per: sharedlimit.Per(l)})
	if !over {
		return false
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Retry-After", strconv.FormatInt(int64((wait+time.Second-1)/time.Second), 10))
	w.WriteHeader(http.StatusTooManyRequests)
	_, _ = io.WriteString(w, sharedlimit.Body+"\n")
	return true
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

// Listeners are the ports of the verifier.
type Listeners struct {
	// Encrypted is the one the Gateways ask on.
	Encrypted net.Listener
	// Plain tells the cluster how the process is, and answers the policies that
	// 0.6.0-rc.1 made for each route, until Varco has replaced them.
	Plain net.Listener
}

// Serve answers on the listeners until ctx is done, and then for the time drain
// more, so that no proxy finds nobody while it learns that this one is going.
func (v *Verifier) Serve(ctx context.Context, logger *slog.Logger, on Listeners, certificate *Certificate, drain time.Duration) error {
	v.certificate = certificate
	serving := map[*http.Server]net.Listener{
		v.server(logger, v):                           tls.NewListener(on.Encrypted, certificate.TLS()),
		v.server(logger, http.HandlerFunc(v.plainly)): on.Plain,
	}
	failed := make(chan error, len(serving))
	for server, listener := range serving {
		go func() { failed <- server.Serve(listener) }()
	}
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	v.draining.Store(true)
	// Each answer from now on closes its connection.
	for server := range serving {
		server.SetKeepAlivesEnabled(false)
	}
	select {
	case err := <-failed:
		return err
	case <-time.After(drain):
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	var stopped error
	for server := range serving {
		if err := server.Shutdown(ctx); err != nil && !errors.Is(err, context.DeadlineExceeded) {
			stopped = errors.Join(stopped, err)
		}
	}
	return stopped
}

func (v *Verifier) server(logger *slog.Logger, handler http.Handler) *http.Server {
	return &http.Server{
		Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second,
		// Longer than a proxy keeps a connection it does not use, so that it is
		// not this end that closes one that is about to be used.
		IdleTimeout: 2 * time.Hour,
		ErrorLog:    slog.NewLogLogger(logger.Handler(), slog.LevelDebug),
	}
}

// plainly answers on the port that is not encrypted: nothing of this version
// sends a Key there, and none that comes is looked at but for a policy of a route.
func (v *Verifier) plainly(w http.ResponseWriter, r *http.Request) {
	if _, _, ok := envoygateway.ParseCheckPath(r.URL.Path); !ok && !slices.Contains([]string{healthPath, readyPath, CountingPath}, r.URL.Path) {
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(envoygateway.UndecidedStatus)
		return
	}
	v.ServeHTTP(w, r)
}
