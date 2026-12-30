// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package recording

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/mattia33011/varcogateway/internal/driver"
	"github.com/mattia33011/varcogateway/internal/gateways"
)

const (
	// askEvery is how often the recorder is asked how it is, and silent how many times
	// in a row it does not answer before the Gateways are told to stop sending. With
	// stateWithin it makes three seconds at most.
	askEvery = time.Second
	silent   = 2
	// lookEvery is how often the resources on the Gateways are looked at while
	// something is recorded, and restEvery while nothing is.
	lookEvery = 2 * time.Second
	restEvery = 30 * time.Second
	// writeWithin bounds the requests to the API server for one change.
	writeWithin = 10 * time.Second
	// races is how many times a write that meets one of another replica is done again.
	races = 5
)

// Options configures a Keeper.
type Options struct {
	Logger *slog.Logger
	// Namespace is that of Varco.
	Namespace string
	// To is where the Gateways send the copies. Its Path is the recorder's to say.
	To driver.RecorderAddress
	// Recorder asks the recorder. Nil turns everything off.
	Recorder *Client
	// Drivers are those of the binary, by configured name.
	Drivers map[string]driver.Driver
	// Gateways are the configured ones.
	Gateways func() []gateways.Gateway
	// Cluster writes the resources, with the permissions of Varco.
	Cluster client.Client
	// Encrypted tells whether what encrypts the calls to the recorder is in place.
	Encrypted func(context.Context) (bool, error)
	// Changed is called when there is something new to show.
	Changed func()
}

// Keeper is the side of the panel. Every replica has one, and they do the same: none
// writes again a route that another took away, so that they agree on the end of a
// recording whoever sees first that it has to end. A nil Keeper records nothing.
type Keeper struct {
	options Options
	// writing keeps the changes of the resources by this replica in order.
	writing sync.Mutex
}

// New returns a keeper, nil when recording is off.
func New(o Options) *Keeper {
	if o.Recorder == nil || o.Cluster == nil {
		return nil
	}
	if o.Changed == nil {
		o.Changed = func() {}
	}
	if o.Gateways == nil {
		o.Gateways = func() []gateways.Gateway { return nil }
	}
	return &Keeper{options: o}
}

func keyOf(g gateways.Gateway) types.NamespacedName {
	return types.NamespacedName{Namespace: g.Namespace, Name: g.Name}
}

// Supported tells why the calls on a Gateway cannot be recorded, nil if they can.
func (k *Keeper) Supported(g gateways.Gateway) error {
	if !g.Capabilities.Recording {
		return ErrUnsupported
	}
	if k == nil {
		return ErrDisabled
	}
	if _, ok := k.options.Drivers[g.Driver].(driver.Recorder); !ok {
		return ErrUnsupported
	}
	return nil
}

// Start records an API from now on, and forgets what was recorded of it before. For one
// that is being recorded it starts again. What was recorded stays if it cannot start.
func (k *Keeper) Start(ctx context.Context, api API, g gateways.Gateway, by string) error {
	if err := k.Supported(g); err != nil {
		return err
	}
	k.writing.Lock()
	defer k.writing.Unlock()
	ctx, cancel := context.WithTimeout(ctx, writeWithin)
	defer cancel()

	if _, err := k.options.Recorder.state(ctx); err != nil {
		return err
	}
	switch ok, err := k.options.Encrypted(ctx); {
	case err != nil:
		return fmt.Errorf("look at what encrypts the copies: %w", err)
	case !ok:
		return ErrNotSecure
	}
	describer, _ := k.options.Drivers[g.Driver].(driver.Recorder)
	asked := Asked{Gateway: keyOf(g), By: by}
	until := time.Now().Add(Length)
	for _, route := range api.Routes {
		asked.Routes = append(asked.Routes, driver.RecordedRoute{Name: route, ListenerSet: api.ListenerSet, Until: until})
		asked.Copied = append(asked.Copied, describer.CopiedRoute(k.options.Namespace, route))
	}
	if err := k.rival(ctx, describer, k.recording(g, State{}, asked.Routes)); err != nil {
		return err
	}
	for _, r := range k.resources(describer, k.recording(g, State{}, nil)) {
		if r.Stays {
			asked.Idle = append(asked.Idle, r.Object.Object)
		}
	}
	if err := k.options.Recorder.start(ctx, api.UID, asked); err != nil {
		return err
	}
	err := k.write(ctx, g, true)
	if err == nil {
		if err = k.options.Recorder.confirm(ctx, api.UID); errors.Is(err, errNotKept) {
			err = ErrAway
		}
	}
	if err != nil {
		k.undo(ctx, api.UID, describer, g)
		return err
	}
	k.options.Changed()
	return nil
}

// undo takes back a start, whatever of it was written and whether or not the person who
// asked is still there.
func (k *Keeper) undo(ctx context.Context, uid types.UID, describer driver.Recorder, g gateways.Gateway) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), writeWithin)
	defer cancel()
	_ = k.options.Recorder.abandon(ctx, uid)
	err := k.write(ctx, g, false)
	if errors.Is(err, ErrAway) {
		err = k.apply(ctx, describer, k.recording(g, State{}, nil))
	}
	if err != nil {
		k.options.Logger.WarnContext(ctx, "a recording that did not start was not taken off the Gateway", "gateway", keyOf(g).String(), "error", err)
	}
}

// Stop ends the recording of an API; what was recorded stays. The recorder keeps nothing
// more from now on, even if the Gateway goes on sending until its resource is written,
// which every replica tries until it succeeds.
func (k *Keeper) Stop(ctx context.Context, uid types.UID) {
	if k == nil {
		return
	}
	err := k.options.Recorder.end(ctx, uid, 0, "")
	if errors.Is(err, errNotKept) {
		return
	}
	// Without an answer nothing is known, and everything is taken off.
	_ = k.look(ctx, State{}, err != nil)
	k.options.Changed()
}

// View returns what was recorded of an API, if anything was.
func (k *Keeper) View(ctx context.Context, uid types.UID) (View, bool, error) {
	if k == nil {
		return View{}, false, nil
	}
	return k.options.Recorder.view(ctx, uid)
}

// Call returns one call of an API, while it is kept.
func (k *Keeper) Call(ctx context.Context, uid types.UID, id int64) (Call, bool, error) {
	if k == nil {
		return Call{}, false, nil
	}
	return k.options.Recorder.call(ctx, uid, id)
}

// Lost ends every recording at once: what encrypts the copies was missing. Those sent
// meanwhile may have travelled in clear.
func (k *Keeper) Lost(ctx context.Context) {
	if k == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, writeWithin)
	defer cancel()
	// The Gateways do not wait for the recorder, which may not answer.
	var both sync.WaitGroup
	both.Go(func() { _ = k.look(ctx, State{}, true) })
	both.Go(func() {
		if state, err := k.options.Recorder.state(ctx); err == nil {
			for _, r := range state.Recordings {
				k.finish(ctx, r, EndNotEncrypted)
			}
		}
	})
	both.Wait()
	k.options.Changed()
}

func (k *Keeper) finish(ctx context.Context, r Recorded, why End) {
	k.options.Logger.WarnContext(ctx, "a recording of calls ends before its time", "gateway", r.Gateway.String(), "why", string(why))
	if err := k.options.Recorder.end(ctx, r.UID, r.Number, why); err != nil && !errors.Is(err, errNotKept) {
		k.options.Logger.WarnContext(ctx, "the recorder was not told that a recording ended", "error", err)
	}
}

// Run looks after the recordings until ctx is done. The last replica to leave ends
// them; if none can, the recorder does after a while.
func (k *Keeper) Run(ctx context.Context) {
	if k == nil {
		return
	}
	var (
		before   State
		failures int
		looked   time.Time
		// dirty is something to write, and forgotten that everything was taken off
		// because the recorder does not answer.
		dirty, forgotten = true, false
	)
	ticker := time.NewTicker(askEvery)
	defer ticker.Stop()
	for ctx.Err() == nil {
		state, err := k.options.Recorder.state(ctx)
		switch {
		case ctx.Err() != nil:
		case err != nil:
			// Once: a replica that alone cannot reach it does not undo what others do.
			if failures++; failures >= silent && !forgotten {
				k.options.Logger.WarnContext(ctx, "the recorder does not answer: the Gateways are told to send it nothing", "error", err)
				forgotten = k.look(ctx, State{}, true) == nil
				k.options.Changed()
			}
		default:
			if failures >= silent {
				k.options.Logger.InfoContext(ctx, "the recorder answers")
			}
			if state.Instance != before.Instance || state.Version != before.Version {
				k.options.Changed()
				dirty = dirty || state.Instance != before.Instance || !same(before.Recordings, state.Recordings)
			}
			wait := restEvery
			if len(state.Recordings) > 0 {
				wait = lookEvery
			}
			before, failures, forgotten = state, 0, false
			if dirty || time.Since(looked) >= wait {
				err := k.look(ctx, state, false)
				dirty = err != nil
				looked = time.Now()
				if errors.Is(err, ErrAway) {
					failures++
				}
			}
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), writeWithin)
	defer cancel()
	if state, err := k.options.Recorder.leave(ctx); err == nil && state.Panels == 0 {
		for _, r := range state.Recordings {
			_ = k.options.Recorder.end(ctx, r.UID, r.Number, EndAlone)
		}
		_ = k.look(ctx, State{}, true)
	}
}

// same tells whether two answers of the recorder ask the same of the Gateways. The
// recorder answers anew at every call that it is sent.
func same(a, b []Recorded) bool {
	return slices.EqualFunc(a, b, func(a, b Recorded) bool {
		return a.UID == b.UID && a.Number == b.Number && a.Gateway == b.Gateway && a.Confirmed == b.Confirmed &&
			slices.EqualFunc(a.Routes, b.Routes, func(a, b driver.RecordedRoute) bool {
				return a.Name == b.Name && a.ListenerSet == b.ListenerSet && a.Until.Equal(b.Until)
			})
	})
}

// look brings the resources on every Gateway to what is recorded, and ends a confirmed
// recording that they do not serve. known is what was being recorded before the look.
// With all, nothing is recorded any more, whatever the recorder says. The error is of
// what could not be written; without the recorder, the other Gateways are not tried.
func (k *Keeper) look(ctx context.Context, known State, all bool) error {
	k.writing.Lock()
	defer k.writing.Unlock()
	var failed error
	for _, g := range k.options.Gateways() {
		if k.Supported(g) != nil {
			continue
		}
		if err := k.lookAt(ctx, g, known, all); err != nil {
			failed = errors.Join(failed, err)
			k.options.Logger.WarnContext(ctx, "the recording of calls on a Gateway was not looked after", "gateway", keyOf(g).String(), "error", err)
			if errors.Is(err, ErrAway) {
				break
			}
		}
	}
	return failed
}

func (k *Keeper) lookAt(ctx context.Context, g gateways.Gateway, known State, all bool) error {
	ctx, cancel := context.WithTimeout(ctx, writeWithin)
	defer cancel()
	describer, _ := k.options.Drivers[g.Driver].(driver.Recorder)
	if all {
		return k.apply(ctx, describer, k.recording(g, known, nil))
	}
	on := slices.DeleteFunc(slices.Clone(known.Recordings), func(r Recorded) bool { return r.Gateway != keyOf(g) || !r.Confirmed })
	if len(on) > 0 {
		ok, err := k.inPlace(ctx, describer, g, known, on)
		if err != nil {
			return err
		}
		if !ok {
			for _, r := range on {
				k.finish(ctx, r, EndNotInPlace)
			}
		}
	}
	return k.write(ctx, g, false)
}

// inPlace tells whether the resources of a Gateway are as Varco wrote them, for the
// recordings given, and nothing of others is in their way.
func (k *Keeper) inPlace(ctx context.Context, describer driver.Recorder, g gateways.Gateway, known State, on []Recorded) (bool, error) {
	var written []driver.RecordedRoute
	resources := k.resources(describer, k.recording(g, known, nil))
	for i := len(resources) - 1; i >= 0; i-- {
		live, err := k.read(ctx, resources[i].Object)
		if err != nil {
			return false, err
		}
		if live.GetName() == "" || live.GetLabels()[MarkLabel] != "true" {
			return false, nil
		}
		if i == len(resources)-1 {
			// As they were for the routes of then, which may not be those of now.
			written = routesOf(live)
			resources = k.resources(describer, k.recording(g, known, written))
		}
		if !covers(resources[i].Object.Object["spec"], live.Object["spec"]) {
			return false, nil
		}
	}
	for _, r := range on {
		for _, route := range r.Routes {
			if !names(written, route.Name) {
				return false, nil
			}
		}
	}
	err := k.rival(ctx, describer, k.recording(g, known, written))
	if _, ok := errors.AsType[*RivalError](err); ok {
		return false, nil
	}
	return err == nil, err
}

func names(routes []driver.RecordedRoute, name string) bool {
	return slices.ContainsFunc(routes, func(r driver.RecordedRoute) bool { return r.Name == name })
}

func (k *Keeper) recording(g gateways.Gateway, state State, routes []driver.RecordedRoute) driver.Recording {
	to := k.options.To
	to.Path = state.Path
	return driver.Recording{
		Gateway: driver.Gateway{Namespace: g.Namespace, Name: g.Name, ControllerName: g.ControllerName},
		Name:    ResourceName(k.options.Namespace, g.Name), LocalName: LocalName(keyOf(g)),
		Namespace: k.options.Namespace, Routes: routes, To: to,
	}
}

// resources are those of a recording, with the mark and the routes they are for.
func (k *Keeper) resources(describer driver.Recorder, r driver.Recording) []driver.RecordResource {
	resources := describer.Record(r)
	written := make([]driver.RecordedRoute, len(r.Routes))
	copy(written, r.Routes)
	for i := range written {
		written[i].Until = written[i].Until.UTC().Truncate(time.Second)
	}
	text, _ := json.Marshal(written)
	for _, one := range resources {
		one.Object.SetLabels(map[string]string{MarkLabel: "true"})
		one.Object.SetAnnotations(map[string]string{RoutesAnnotation: string(text)})
	}
	return resources
}

func routesOf(live *unstructured.Unstructured) []driver.RecordedRoute {
	var routes []driver.RecordedRoute
	_ = json.Unmarshal([]byte(live.GetAnnotations()[RoutesAnnotation]), &routes)
	return routes
}

// rival tells of a resource of others that is in the way.
func (k *Keeper) rival(ctx context.Context, describer driver.Recorder, r driver.Recording) error {
	resources := describer.Record(r)
	kind := resources[len(resources)-1].Object.GroupVersionKind()
	namespaces := []string{r.Gateway.Namespace}
	if r.Namespace != r.Gateway.Namespace {
		namespaces = append(namespaces, r.Namespace)
	}
	var others []*unstructured.Unstructured
	for _, namespace := range namespaces {
		list := &unstructured.UnstructuredList{}
		list.SetGroupVersionKind(kind)
		if err := k.options.Cluster.List(ctx, list, client.InNamespace(namespace)); err != nil {
			return refused("look for the policies of others", err)
		}
		for i := range list.Items {
			others = append(others, &list.Items[i])
		}
	}
	if name := describer.RecordRival(r, others); name != "" {
		return &RivalError{Name: name}
	}
	return nil
}

// tried does a change again while it meets one of another replica.
func tried(change func() error) error {
	var err error
	for range races {
		if err = change(); !apierrors.IsConflict(err) && !apierrors.IsAlreadyExists(err) && !apierrors.IsNotFound(err) {
			return err
		}
	}
	return err
}

// write brings the resources of a Gateway to what the recorder says is recorded on it.
// Only the replica that starts a recording adds routes: otherwise they are only taken
// away.
func (k *Keeper) write(ctx context.Context, g gateways.Gateway, starting bool) error {
	describer, _ := k.options.Drivers[g.Driver].(driver.Recorder)
	return tried(func() error {
		// The resources before the recorder: a route that is there and that the recorder
		// does not know is one that ended, not one that another replica just added.
		live, err := k.readAll(ctx, describer, k.recording(g, State{}, nil))
		if err != nil {
			return err
		}
		state, err := k.options.Recorder.state(ctx)
		if err != nil {
			return err
		}
		var routes []driver.RecordedRoute
		written := routesOf(live[len(live)-1])
		// Another replica is starting one: what it wrote so far is not a leftover.
		others := false
		for _, r := range state.Recordings {
			for _, route := range r.Routes {
				switch {
				case r.Gateway != keyOf(g):
				case starting || names(written, route.Name):
					routes = append(routes, route)
				default:
					others = true
				}
			}
		}
		if !starting && len(routes) > 0 && len(routes) == len(written) {
			// As it should be. If somebody changed anything else the next look ends the
			// recording: to put it back would hide that calls went elsewhere.
			return nil
		}
		slices.SortFunc(routes, func(a, b driver.RecordedRoute) int { return strings.Compare(a.Name, b.Name) })
		return k.applyOver(ctx, describer, k.recording(g, state, routes), live, starting, others)
	})
}

// apply writes the resources of a recording whatever is there.
func (k *Keeper) apply(ctx context.Context, describer driver.Recorder, r driver.Recording) error {
	return tried(func() error {
		live, err := k.readAll(ctx, describer, r)
		if err != nil {
			return err
		}
		return k.applyOver(ctx, describer, r, live, false, false)
	})
}

// readAll returns the resources of a recording as they are in the cluster.
func (k *Keeper) readAll(ctx context.Context, describer driver.Recorder, r driver.Recording) ([]*unstructured.Unstructured, error) {
	resources := describer.Record(r)
	all := make([]*unstructured.Unstructured, len(resources))
	for i, one := range resources {
		live, err := k.read(ctx, one.Object)
		if err != nil {
			return nil, err
		}
		all[i] = live
	}
	return all, nil
}

// applyOver writes the resources of a recording, or takes them away when it has no
// routes. live is how they were before the change was decided. Only a start makes those that
// a recording needs, and while others start one those are left to them.
func (k *Keeper) applyOver(ctx context.Context, describer driver.Recorder, r driver.Recording, live []*unstructured.Unstructured, starting, others bool) error {
	resources := k.resources(describer, r)
	idle := len(r.Routes) == 0
	for i := len(resources) - 1; idle && i >= 0; i-- {
		if resources[i].Stays || others && i < len(resources)-1 {
			continue
		}
		if err := k.remove(ctx, live[i]); err != nil {
			return err
		}
	}
	for i, one := range resources {
		if idle && !one.Stays || !idle && !starting && i < len(resources)-1 {
			continue
		}
		if idle && live[i].GetName() == "" {
			// Not before the copies can be encrypted: the Gateway would find no
			// authority to trust, and would leave it out of the listeners.
			if ok, err := k.options.Encrypted(ctx); err != nil || !ok {
				return err
			}
		}
		if err := k.put(ctx, one.Object, live[i]); err != nil {
			return err
		}
	}
	return nil
}

// read returns a resource as it is in the cluster, without a name if there is none.
func (k *Keeper) read(ctx context.Context, wanted *unstructured.Unstructured) (*unstructured.Unstructured, error) {
	live := &unstructured.Unstructured{}
	live.SetGroupVersionKind(wanted.GroupVersionKind())
	err := k.options.Cluster.Get(ctx, client.ObjectKeyFromObject(wanted), live)
	return live, refused("read what makes the Gateway send the calls", client.IgnoreNotFound(err))
}

// put writes a resource over the one that was read.
func (k *Keeper) put(ctx context.Context, wanted, live *unstructured.Unstructured) error {
	const what = "write what makes the Gateway send the calls"
	if live.GetName() == "" {
		if wanted.GetNamespace() == k.options.Namespace {
			// It goes with the recorder, if recording is turned off.
			var service corev1.Service
			if err := k.options.Cluster.Get(ctx, client.ObjectKey{Namespace: k.options.Namespace, Name: k.options.To.Service}, &service); err != nil {
				return refused("read the Service of the recorder", err)
			}
			wanted.SetOwnerReferences([]metav1.OwnerReference{{APIVersion: "v1", Kind: "Service", Name: service.Name, UID: service.UID}})
		}
		return refused(what, k.options.Cluster.Create(ctx, wanted))
	}
	if live.GetLabels()[MarkLabel] != "true" {
		return &RivalError{Name: live.GetNamespace() + "/" + live.GetName()}
	}
	annotation := wanted.GetAnnotations()[RoutesAnnotation]
	if covers(wanted.Object["spec"], live.Object["spec"]) && live.GetAnnotations()[RoutesAnnotation] == annotation {
		return nil
	}
	live = live.DeepCopy()
	live.Object["spec"] = wanted.Object["spec"]
	annotations := live.GetAnnotations()
	if annotations == nil {
		annotations = map[string]string{}
	}
	annotations[RoutesAnnotation] = annotation
	live.SetAnnotations(annotations)
	return refused(what, k.options.Cluster.Update(ctx, live))
}

// remove takes away the resource that was read, if it is of this package.
func (k *Keeper) remove(ctx context.Context, live *unstructured.Unstructured) error {
	if live.GetName() == "" || live.GetLabels()[MarkLabel] != "true" {
		return nil
	}
	uid, version := live.GetUID(), live.GetResourceVersion()
	return refused("remove what makes the Gateway send the calls", client.IgnoreNotFound(
		k.options.Cluster.Delete(ctx, live, client.Preconditions{UID: &uid, ResourceVersion: &version})))
}

// covers tells whether everything that is wanted is there. What the server adds by
// itself does not count.
func covers(wanted, live any) bool {
	switch w := wanted.(type) {
	case map[string]any:
		l, ok := live.(map[string]any)
		if !ok {
			return false
		}
		for name, value := range w {
			if !covers(value, l[name]) {
				return false
			}
		}
		return true
	case []any:
		l, _ := live.([]any)
		if len(l) != len(w) {
			return false
		}
		for i := range w {
			if !covers(w[i], l[i]) {
				return false
			}
		}
		return true
	default:
		return equality.Semantic.DeepEqual(wanted, live)
	}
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
