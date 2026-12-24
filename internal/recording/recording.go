// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

// Package recording shows, for a few minutes and only when a person asks, the calls
// that an API receives. While somebody records, a resource on the Gateway makes it
// send Varco a copy of the calls to the routes of that API; the driver describes it.
// The copies are kept in memory and nowhere else: they are not logged, they do not
// enter the history or the database, and they are lost when Varco stops. See
// docs/adr/0005.
package recording

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/mattia33011/varcogateway/internal/driver"
	"github.com/mattia33011/varcogateway/internal/gateways"
)

const (
	// Length is how long a recording lasts, unless it is stopped before.
	Length = 15 * time.Minute
	// MaxCalls is how many calls of an API are kept: the last ones.
	MaxCalls = 200
	// maxActive and maxKept bound the memory: how many APIs are recorded at once, and
	// of how many the calls are kept.
	maxActive = 5
	maxKept   = 10

	// maxExport bounds one delivery of the Gateway, which sends at most 512 calls.
	maxExport = 64 << 20
	// late is how long the calls of a recording that ended may still arrive.
	late = 10 * time.Second
	// tidyEvery is how often recordings that ended are taken off the Gateways.
	tidyEvery = 5 * time.Second
	// writeWithin bounds the requests to the API server for one change.
	writeWithin = 10 * time.Second

	// markLabel marks the resources of this package. They are not among those the
	// controller manages, which it would delete.
	markLabel = "varcogateway.dev/recording"
)

// Why a recording cannot start.
var (
	ErrDisabled    = errors.New("recording is not enabled")
	ErrUnsupported = errors.New("the implementation of the Gateway cannot record calls")
	ErrForbidden   = errors.New("not allowed to write in the namespace of the Gateway")
	ErrTooMany     = errors.New("too many APIs are being recorded")
)

// RivalError says that a resource of others is in the way.
type RivalError struct{ Name string }

func (e *RivalError) Error() string {
	return "the access log of the Gateway is configured by " + e.Name
}

// API is what is recorded. The UID tells an API from a later one of the same name,
// which must not show the calls of the first.
type API struct {
	Name string
	UID  types.UID
	// Routes are the names its HTTPRoute can have.
	Routes []string
}

// Options configures a Recorder.
type Options struct {
	Logger *slog.Logger
	// Namespace is that of Varco.
	Namespace string
	// URL is where the Gateways reach Handler, without a path. Empty turns
	// everything off.
	URL string
	// Drivers are those of the binary, by configured name.
	Drivers map[string]driver.Driver
	// Gateways are the configured ones, whose leftovers are removed.
	Gateways func() []gateways.Gateway
	// Cluster writes the resources, with the permissions of Varco.
	Cluster client.Client
	// Changed is called when there is something new to show.
	Changed func()
	Now     func() time.Time
}

// Recorder records. A nil Recorder records nothing.
type Recorder struct {
	options Options
	// secret is in the path that the Gateways send to, so that nobody else can
	// make calls up.
	secret string
	// receiving bounds the memory: one delivery at a time.
	receiving chan struct{}
	// writing keeps the changes of the resources in order.
	writing sync.Mutex

	mu   sync.Mutex
	last int64
	byID map[types.UID]*recording
	// dirty holds the Gateways whose resource must be written again.
	dirty map[types.NamespacedName]gateways.Gateway
}

type recording struct {
	api     API
	gateway gateways.Gateway
	by      string
	started time.Time
	ends    time.Time
	calls   []Call
	total   int
}

// View is a recording as it is shown.
type View struct {
	Active  bool
	By      string
	Started time.Time
	Ends    time.Time
	// Total counts the calls that arrived, those no longer kept included.
	Total int
	// Calls are the last ones, the newest first.
	Calls []Call
}

// New returns a recorder, nil when recording is off.
func New(o Options) *Recorder {
	if o.URL == "" || o.Cluster == nil {
		return nil
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Changed == nil {
		o.Changed = func() {}
	}
	if o.Gateways == nil {
		o.Gateways = func() []gateways.Gateway { return nil }
	}
	return &Recorder{
		options: o, secret: rand.Text(), receiving: make(chan struct{}, 1),
		byID: map[types.UID]*recording{}, dirty: map[types.NamespacedName]gateways.Gateway{},
	}
}

func keyOf(g gateways.Gateway) types.NamespacedName {
	return types.NamespacedName{Namespace: g.Namespace, Name: g.Name}
}

func (r *recording) active(now time.Time) bool { return now.Before(r.ends) }

// Supported tells why the calls on a Gateway cannot be recorded, nil if they can.
func (r *Recorder) Supported(g gateways.Gateway) error {
	if !g.Capabilities.Recording {
		return ErrUnsupported
	}
	if r == nil {
		return ErrDisabled
	}
	if _, ok := r.options.Drivers[g.Driver].(driver.Recorder); !ok {
		return ErrUnsupported
	}
	return nil
}

// Start records an API from now on, and forgets what was recorded of it before. For
// one that is being recorded it starts again.
func (r *Recorder) Start(ctx context.Context, api API, g gateways.Gateway, by string) error {
	if err := r.Supported(g); err != nil {
		return err
	}
	r.writing.Lock()
	defer r.writing.Unlock()

	now := r.options.Now()
	next := &recording{api: api, gateway: g, by: by, started: now, ends: now.Add(Length)}
	r.mu.Lock()
	before, had := r.byID[api.UID]
	active := 0
	for uid, other := range r.byID {
		if uid != api.UID && other.active(now) {
			active++
		}
	}
	if active >= maxActive {
		r.mu.Unlock()
		return ErrTooMany
	}
	r.byID[api.UID] = next
	r.mu.Unlock()

	if err := r.write(ctx, g); err != nil {
		r.mu.Lock()
		delete(r.byID, api.UID)
		if had {
			r.byID[api.UID] = before
		}
		// It may have been written all the same.
		r.dirty[keyOf(g)] = g
		r.mu.Unlock()
		return err
	}
	r.mu.Lock()
	if had && keyOf(before.gateway) != keyOf(g) {
		r.dirty[keyOf(before.gateway)] = before.gateway
	}
	r.forget(now)
	r.mu.Unlock()
	r.options.Changed()
	return nil
}

// Stop ends the recording of an API; what was recorded stays. Nothing more of the
// API is kept from now on, even if the Gateway goes on sending until its resource
// is written, which is tried again until it succeeds.
func (r *Recorder) Stop(ctx context.Context, uid types.UID) {
	if r == nil {
		return
	}
	r.mu.Lock()
	found, ok := r.byID[uid]
	now := r.options.Now()
	if !ok || !found.active(now) {
		r.mu.Unlock()
		return
	}
	found.ends = now
	r.dirty[keyOf(found.gateway)] = found.gateway
	r.mu.Unlock()
	r.tidy(ctx)
	r.options.Changed()
}

// View returns what was recorded of an API, if anything was.
func (r *Recorder) View(uid types.UID) (View, bool) {
	if r == nil {
		return View{}, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	found, ok := r.byID[uid]
	if !ok {
		return View{}, false
	}
	calls := slices.Clone(found.calls)
	slices.SortStableFunc(calls, func(a, b Call) int {
		return cmp.Or(b.Time.Compare(a.Time), cmp.Compare(b.ID, a.ID))
	})
	return View{
		Active: found.active(r.options.Now()), By: found.by, Started: found.started, Ends: found.ends,
		Total: found.total, Calls: calls,
	}, true
}

// Call returns one call of an API, while it is kept.
func (r *Recorder) Call(uid types.UID, id int64) (Call, bool) {
	view, _ := r.View(uid)
	i := slices.IndexFunc(view.Calls, func(c Call) bool { return c.ID == id })
	if i < 0 {
		return Call{}, false
	}
	return view.Calls[i], true
}

// forget drops the oldest recordings that ended, beyond those that are kept. The
// lock is held.
func (r *Recorder) forget(now time.Time) {
	ended := slices.Collect(maps.Values(r.byID))
	ended = slices.DeleteFunc(ended, func(x *recording) bool { return x.active(now) })
	slices.SortFunc(ended, func(a, b *recording) int { return a.ends.Compare(b.ends) })
	for _, x := range ended[:min(len(ended), max(0, len(r.byID)-maxKept))] {
		delete(r.byID, x.api.UID)
	}
}

// Run removes what a Varco that stopped may have left on the Gateways, then takes
// off the recordings that end, until ctx is done; then it takes off all of them.
func (r *Recorder) Run(ctx context.Context) {
	if r == nil {
		return
	}
	r.mu.Lock()
	for _, g := range r.options.Gateways() {
		if r.Supported(g) == nil {
			r.dirty[keyOf(g)] = g
		}
	}
	r.mu.Unlock()
	ticker := time.NewTicker(tidyEvery)
	defer ticker.Stop()
	for {
		r.tidy(ctx)
		select {
		case <-ctx.Done():
			r.mu.Lock()
			now := r.options.Now()
			for _, x := range r.byID {
				if x.active(now) {
					x.ends = now
					r.dirty[keyOf(x.gateway)] = x.gateway
				}
			}
			r.mu.Unlock()
			r.tidy(context.WithoutCancel(ctx))
			return
		case <-ticker.C:
			r.expire()
		}
	}
}

// expire marks the Gateways of the recordings that have just ended by themselves.
func (r *Recorder) expire() {
	now, ended := r.options.Now(), false
	r.mu.Lock()
	for _, x := range r.byID {
		if !x.active(now) && x.ends.After(now.Add(-2*tidyEvery)) {
			r.dirty[keyOf(x.gateway)] = x.gateway
			ended = true
		}
	}
	r.mu.Unlock()
	if ended {
		r.options.Changed()
	}
}

// tidy writes the resources that must change. One that cannot be written is tried
// again at the next round: until then the Gateway sends nothing after the end that
// the resource itself holds.
func (r *Recorder) tidy(ctx context.Context) {
	r.writing.Lock()
	defer r.writing.Unlock()
	r.mu.Lock()
	pending := r.dirty
	r.dirty = map[types.NamespacedName]gateways.Gateway{}
	r.mu.Unlock()
	for key, g := range pending {
		if err := r.write(ctx, g); err != nil {
			r.options.Logger.WarnContext(ctx, "the recording of calls was not taken off the Gateway", "gateway", key.String(), "error", err)
			r.mu.Lock()
			r.dirty[key] = g
			r.mu.Unlock()
		}
	}
}

// write makes the resource of a Gateway say what is recorded now, or removes it.
func (r *Recorder) write(ctx context.Context, g gateways.Gateway) error {
	describer, ok := r.options.Drivers[g.Driver].(driver.Recorder)
	if !ok {
		return ErrUnsupported
	}
	ctx, cancel := context.WithTimeout(ctx, writeWithin)
	defer cancel()

	wanted := driver.Recording{
		Gateway:   driver.Gateway{Namespace: g.Namespace, Name: g.Name, ControllerName: g.ControllerName},
		Name:      ResourceName(r.options.Namespace, g.Name),
		Namespace: r.options.Namespace,
		URL:       strings.TrimSuffix(r.options.URL, "/") + r.path(),
	}
	now := r.options.Now()
	r.mu.Lock()
	for _, x := range r.byID {
		if keyOf(x.gateway) == keyOf(g) && x.active(now) {
			for _, route := range x.api.Routes {
				wanted.Routes = append(wanted.Routes, driver.RecordedRoute{Name: route, Until: x.ends})
			}
		}
	}
	r.mu.Unlock()
	slices.SortFunc(wanted.Routes, func(a, b driver.RecordedRoute) int { return strings.Compare(a.Name, b.Name) })
	object := describer.Record(wanted)
	object.SetLabels(map[string]string{markLabel: "true"})

	found := &unstructured.Unstructured{}
	found.SetGroupVersionKind(object.GroupVersionKind())
	err := r.options.Cluster.Get(ctx, client.ObjectKeyFromObject(object), found)
	exists := err == nil
	if err != nil && !apierrors.IsNotFound(err) {
		return refused("read the recording", err)
	}
	if exists && found.GetLabels()[markLabel] != "true" {
		if len(wanted.Routes) == 0 {
			return nil
		}
		return &RivalError{Name: found.GetNamespace() + "/" + found.GetName()}
	}
	if len(wanted.Routes) == 0 {
		if !exists {
			return nil
		}
		uid := found.GetUID()
		return refused("remove the recording", client.IgnoreNotFound(
			r.options.Cluster.Delete(ctx, found, client.Preconditions{UID: &uid})))
	}
	existing := &unstructured.UnstructuredList{}
	existing.SetGroupVersionKind(object.GroupVersionKind())
	if err := r.options.Cluster.List(ctx, existing, client.InNamespace(g.Namespace)); err != nil {
		return refused("look for other access logs", err)
	}
	others := make([]*unstructured.Unstructured, len(existing.Items))
	for i := range existing.Items {
		others[i] = &existing.Items[i]
	}
	if name := describer.RecordRival(wanted, others); name != "" {
		return &RivalError{Name: name}
	}
	if !exists {
		return refused("write the recording", r.options.Cluster.Create(ctx, object))
	}
	if equality.Semantic.DeepEqual(found.Object["spec"], object.Object["spec"]) {
		return nil
	}
	found.Object["spec"] = object.Object["spec"]
	return refused("write the recording", r.options.Cluster.Update(ctx, found))
}

func refused(what string, err error) error {
	switch {
	case err == nil:
		return nil
	case apierrors.IsForbidden(err):
		return fmt.Errorf("%s: %w: %w", what, ErrForbidden, err)
	default:
		return fmt.Errorf("%s: %w", what, err)
	}
}

// ResourceName is the name of the resource on a Gateway. The chart gives Varco
// permissions on this name alone (rbac.yaml).
func ResourceName(namespace, gateway string) string {
	return "varco-recording-" + namespace + "-" + gateway
}

func (r *Recorder) path() string { return "/" + r.secret + "/v1/logs" }

// ServeHTTP takes what the Gateways send. Whoever does not know the path is told
// nothing.
func (r *Recorder) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodPost || subtle.ConstantTimeCompare([]byte(req.URL.Path), []byte(r.path())) != 1 {
		http.NotFound(w, req)
		return
	}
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
	if r.keep(calls) {
		r.options.Changed()
	}
	w.Header().Set("Content-Type", "application/x-protobuf")
	w.WriteHeader(http.StatusOK)
}

// keep adds the calls to the recordings they are of, and tells whether any was.
func (r *Recorder) keep(calls []Call) bool {
	now, kept := r.options.Now(), false
	r.mu.Lock()
	defer r.mu.Unlock()
	byRoute := map[string]*recording{}
	for _, x := range r.byID {
		if now.Before(x.ends.Add(late)) {
			for _, route := range x.api.Routes {
				// An API made again with the same name has the same routes.
				if other, ok := byRoute[route]; !ok || other.started.Before(x.started) {
					byRoute[route] = x
				}
			}
		}
	}
	for _, call := range calls {
		x := byRoute[call.route]
		if x == nil || !call.Time.Before(x.ends) {
			continue
		}
		r.last++
		call.ID = r.last
		x.total++
		x.calls = append(x.calls, call)
		if extra := len(x.calls) - MaxCalls; extra > 0 {
			x.calls = slices.Delete(x.calls, 0, extra)
		}
		kept = true
	}
	return kept
}
