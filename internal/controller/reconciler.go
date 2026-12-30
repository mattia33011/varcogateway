// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/driver"
	"github.com/mattia33011/varcogateway/internal/gateways"
	"github.com/mattia33011/varcogateway/internal/live"
	"github.com/mattia33011/varcogateway/internal/probe"
)

const (
	// resync is how often an API is looked at again without any change: what
	// holds it back may be something that is not watched.
	resync = 30 * time.Second
	// lostRace is how soon a write is repeated after another one got there first.
	lostRace = time.Second
	// notChecked is how soon an API is looked at again while the Gateways have
	// not been checked yet.
	notChecked = time.Second
)

// Gateways tells what is known about the configured Gateways, as
// gateways.Checker does.
type Gateways interface {
	Get(namespace, name string) (gateways.Gateway, bool)
	List() []gateways.Gateway
	Checked() bool
	Changed() <-chan struct{}
}

// Options is what the controller works with.
type Options struct {
	// Logger may be nil.
	Logger *slog.Logger
	// Namespace is that of Varco: of the Apis and of every generated resource.
	Namespace string
	// BackendNamespaces are those a backend may be in.
	BackendNamespaces []string
	Gateways          Gateways
	// Drivers are those compiled into the binary, by configured name.
	Drivers map[string]driver.Driver
	// Confirmations, when set, records the rounds of Run that end well.
	Confirmations *Confirmations
	// Probe sends the request without a key that a Protected API must refuse
	// before it is ready. Without one such an API only waits.
	Probe probe.Prober
	// Settle is how long the resources of a route must have been left alone
	// before an answer other than 401 counts against it, and before a change of
	// Keys counts as applied. Zero waits for nothing, as tests do.
	Settle time.Duration
	// Handover is how long a policy of one route, of a version before, stays beside
	// the common one that takes its place. Zero is not at all.
	Handover time.Duration
	// OrphanGrace is how long a Key whose Consumer does not exist is left before
	// the controller revokes it. Zero revokes none.
	OrphanGrace time.Duration
	// RequestRetention is how long a decided access request is kept, from the
	// time it was seen decided. Zero deletes none.
	RequestRetention time.Duration
	// Now tells the time, for the retention of requests and the expiry of Keys. Without it the clock is
	// used; tests set it.
	Now func() time.Time
	// Changes is shared by the controllers, which count the settling time from
	// it. Without one each controller counts alone.
	Changes *Changes
	// Certificates keeps what was found of the certificate of each HTTPS host.
	// Without one a record with the default interval is used.
	Certificates *CertificateChecks
	// Election is nil when there is one replica.
	Election *Election
	// Encryption is what is known of the services of Varco that the Gateways
	// call. A driver that needs one that is not there only waits.
	Encryption *Encryption
	// Live, when set, is told of every change of the resources of Varco.
	Live *live.Hub
}

func withLogger(o Options) Options {
	if o.Changes == nil {
		o.Changes = NewChanges()
	}
	if o.Certificates == nil {
		o.Certificates = NewCertificateChecks(0)
	}
	if o.Logger == nil {
		o.Logger = slog.New(slog.DiscardHandler)
	}
	return o
}

// Scheme returns the resources the controller reads and writes. The Namespaces
// are read to find where a Gateway lets routes and ListenerSets attach.
func Scheme() (*runtime.Scheme, error) {
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{v1alpha1.AddToScheme, gatewayv1.Install, corev1.AddToScheme, discoveryv1.AddToScheme} {
		if err := add(scheme); err != nil {
			return nil, fmt.Errorf("register resources: %w", err)
		}
	}
	return scheme, nil
}

type reconciler struct {
	// cluster must not read from a cache: a stale Api could bring back a route
	// that was just withdrawn.
	cluster client.Client
	options Options
}

// NewReconciler returns the reconciler of the Apis. The client must read from
// the API server, not from a cache. Only one reconciliation may run at a time:
// two could take the same address.
func NewReconciler(cluster client.Client, o Options) reconcile.Reconciler {
	return &reconciler{cluster: cluster, options: withLogger(o)}
}

// Reconcile brings the resources of one API and its status up to date.
func (r *reconciler) Reconcile(ctx context.Context, request reconcile.Request) (reconcile.Result, error) {
	if request.Namespace != r.options.Namespace {
		return reconcile.Result{}, nil
	}
	var api v1alpha1.Api
	if err := r.cluster.Get(ctx, request.NamespacedName, &api); err != nil {
		// A deleted Api leaves its resources to the garbage collector, which
		// follows their owners.
		return reconcile.Result{}, client.IgnoreNotFound(err)
	}

	var result outcome
	var err error
	exposing := false
	switch {
	case !api.DeletionTimestamp.IsZero():
		result, err = r.takeDown(ctx, &api, v1alpha1.ApiStateDeleting)
		// Without finalizers the Api is gone: there is no status left to write.
		if err == nil && len(api.Finalizers) == 0 {
			return reconcile.Result{}, nil
		}
	case api.Spec.Deployed == nil:
		result, err = r.takeDown(ctx, &api, v1alpha1.ApiStateWithdrawing)
	case !r.options.Gateways.Checked():
		return reconcile.Result{RequeueAfter: notChecked}, nil
	default:
		exposing = true
		result, err = r.expose(ctx, &api)
	}
	// What a failed round could not read says nothing about the Accesses.
	describing := exposing && (err == nil || apierrors.IsInvalid(err))

	raced := apierrors.IsConflict(err) || apierrors.IsAlreadyExists(err)
	switch {
	case apierrors.IsInvalid(err):
		r.options.Logger.WarnContext(ctx, "resource refused by the cluster", "api", api.Name, "error", err)
		result, err = failed(because(v1alpha1.ReasonInvalidResource, "",
			"The cluster refuses a resource generated for this API; the log of Varco says why.")), nil
	case err != nil:
		// The details stay in the log: they can carry addresses of the cluster.
		state := result.state
		result = waiting("Varco could not read or write the resources of this API; it tries again.")
		// What could not be read says nothing about the version that answers.
		if exposing {
			result.previous = api.Status.PreviousAddress.DeepCopy()
		}
		if state == v1alpha1.ApiStateWithdrawing || state == v1alpha1.ApiStateDeleting {
			result.state = state
		}
	}
	if raced {
		// Frequent: the implementation writes its verdicts on the same objects.
		r.options.Logger.DebugContext(ctx, "write repeated", "api", api.Name, "error", err)
		err = nil
	}
	access := api.Status.Access
	if describing {
		var accessErr error
		if access, accessErr = r.accessStatus(ctx, &api, result); accessErr != nil {
			access = api.Status.Access
			err = errors.Join(err, accessErr)
		}
	} else if !exposing {
		access = nil
	}
	seen := health{conditions: api.Status.Conditions, certificate: api.Status.Certificate}
	switch {
	case describing:
		seen = r.healthOf(ctx, &api)
	case !exposing:
		seen = health{}
	}
	if statusErr := r.report(ctx, &api, result, access, seen); apierrors.IsConflict(statusErr) {
		raced = true
	} else if statusErr != nil {
		err = errors.Join(err, fmt.Errorf("write the status of the API %s: %w", api.Name, statusErr))
	}
	switch {
	case err != nil:
		return reconcile.Result{}, err
	case raced:
		return reconcile.Result{RequeueAfter: lostRace}, nil
	}
	if result.after > 0 {
		return reconcile.Result{RequeueAfter: result.after}, nil
	}
	return reconcile.Result{RequeueAfter: resync}, nil
}

// report writes the status of the generation that was read. If the Api changed
// meanwhile the write is refused, and the next round tells the truth about it.
func (r *reconciler) report(ctx context.Context, api *v1alpha1.Api, result outcome, access []v1alpha1.AccessStatus, seen health) error {
	status := v1alpha1.ApiStatus{
		ObservedGeneration: api.Generation, State: result.state, Reason: result.reason, Access: access,
		PreviousAddress: result.previous, Conditions: seen.conditions, Certificate: seen.certificate,
		// Every round that reaches the status has looked at the request: a
		// route taken away is lifted by a request once, not by every round.
		ObservedDeployRequest: api.Annotations[v1alpha1.AnnotationDeployRequest],
	}
	if equality.Semantic.DeepEqual(api.Status, status) {
		return nil
	}
	before := api.Status.State
	api.Status = status
	if err := r.cluster.Status().Update(ctx, api); err != nil {
		return client.IgnoreNotFound(err)
	}
	if before != status.State {
		attributes := []any{"api", api.Name, "state", status.State}
		if status.Reason != nil {
			attributes = append(attributes, "reason", status.Reason.Code, "message", status.Reason.Message)
		}
		r.options.Logger.InfoContext(ctx, "api state changed", attributes...)
	}
	return nil
}

// find reads a resource of the namespace of Varco and tells whether it exists.
func (r *reconciler) find(ctx context.Context, name string, into client.Object) (bool, error) {
	err := r.cluster.Get(ctx, client.ObjectKey{Namespace: r.options.Namespace, Name: name}, into)
	switch {
	case apierrors.IsNotFound(err):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("read %T %s/%s: %w", into, r.options.Namespace, name, err)
	}
	return true, nil
}

// expose brings a deployed API up to date and gives back the hosts it left.
func (r *reconciler) expose(ctx context.Context, api *v1alpha1.Api) (outcome, error) {
	result, err := r.deploy(ctx, api)
	if err != nil {
		return result, err
	}
	// Also for a refused deploy: what it has from before is removed in order.
	if err := r.hold(ctx, api); err != nil {
		return result, err
	}
	// The version that still answers, if the deploy moved the API: looked after,
	// or removed once the new one is verified.
	if result, err = r.change(ctx, api, result); err != nil {
		return result, err
	}
	_, err = r.releaseHosts(ctx, api)
	return result, err
}

// deploy writes what the deployed exposure needs, in order, and tells how far
// the implementation of the Gateway got with it. The order keeps an API from
// answering without the protection it asks for. Nothing is written before the
// calls to Varco that it needs can be encrypted (see unencrypted). Then:
//
//  1. the ListenerSet of the host, accepted as it is now;
//  2. the reservation of the host, which refuses whatever has no policy of its
//     own, accepted as it is now: until then no route is written;
//  3. what the policy of the route cites, such as its Keys, and what is safe
//     before the route (driver.Resource.Early);
//  4. what the Protected APIs of the Gateway share, accepted as it is now if
//     this is one of them;
//  5. the route;
//  6. the policy of the route.
//
// A route that exists already, because only the protection or the backend
// changed, goes the other way when it is made more open or more closed: towards
// Protected the policy comes before the route, towards Public the route comes
// before the policy, and the second waits for the verdict of the first. A deploy
// that changes the address writes a new route beside the old one (see
// versions.go) and the steps above are those of the new one.
//
// It writes nothing unless everything can be written. A refused deploy that
// asks for protection takes away the route only if it does not enforce it.
func (r *reconciler) deploy(ctx context.Context, api *v1alpha1.Api) (outcome, error) {
	versions, err := r.versionsOf(ctx, api)
	if err != nil {
		return outcome{}, err
	}
	want, refused := r.plan(api)
	if refused != nil {
		// Anything but an explicit choice to be public is protected.
		if api.Spec.Deployed.Protection != v1alpha1.ProtectionPublic {
			return r.close(ctx, api, refused, versions.targetName())
		}
		return failed(refused), nil
	}
	want.route.Name = versions.targetName()

	// Before anything is written, and before a route taken away is looked at:
	// whatever says no to a route is judged by what is in the cluster now.
	if reason, err := r.foreignPolicy(ctx, api, want); err != nil || reason != nil {
		if err != nil {
			return outcome{}, err
		}
		return r.open(ctx, api, versions.targetName(), reason)
	}

	if o, held, err := r.kept(ctx, api, want.route.Name); err != nil || held {
		return o, err
	}

	if versions.unfinished {
		// A new deploy replaces the version in preparation, and leaves the one that
		// answers.
		pending, err := r.clear(ctx, api, want.route.Name)
		if err != nil {
			return outcome{}, err
		}
		if pending {
			w := waiting("Waiting for the unfinished version of this API to be removed.")
			w.after = again
			return w, nil
		}
	}
	var route gatewayv1.HTTPRoute
	routeExists, err := r.find(ctx, want.route.Name, &route)
	if err != nil {
		return outcome{}, err
	}
	if routeExists && !ownsRoute(api, &route) {
		return failed(notOwned("HTTPRoute", &route, v1alpha1.ReasonInvalidResource, "")), nil
	}
	var ls gatewayv1.ListenerSet
	lsExists, err := r.find(ctx, want.listenerSet.Name, &ls)
	if err != nil {
		return outcome{}, err
	}
	if lsExists && !ownsListenerSet(api, &ls) {
		return failed(notOwned(listenerSetKind, &ls, v1alpha1.ReasonHostInUse, fieldHost)), nil
	}
	if routeExists && !route.DeletionTimestamp.IsZero() || lsExists && !ls.DeletionTimestamp.IsZero() {
		return waiting("Waiting for a resource of this API to be deleted before creating it again."), nil
	}
	var existing *gatewayv1.HTTPRoute
	if routeExists {
		existing = &route
	}
	var existingSet *gatewayv1.ListenerSet
	if lsExists {
		existingSet = &ls
	}
	if refusal, err := r.preflight(ctx, api, want, existing, existingSet); err != nil || refusal != nil {
		if err != nil {
			return outcome{}, err
		}
		return failed(refusal), nil
	}
	generated, refusal, err := r.generate(ctx, api, want)
	if err != nil || refusal != nil {
		if err != nil {
			return outcome{}, err
		}
		return failed(refusal), nil
	}

	for _, group := range []struct {
		resources []driver.Resource
		kind      scope
	}{{generated.reservation, ofHost}, {generated.resources, ofRoute}} {
		if foreign, err := r.findForeign(ctx, api, group.resources, group.kind); err != nil || foreign != nil {
			if err != nil {
				return outcome{}, err
			}
			return *foreign, nil
		}
	}

	if w := r.unencrypted(want.driver.Capabilities()); w != nil {
		// What there is of a version before goes on, with the Keys of now: one that
		// was revoked must not wait.
		if routeExists {
			if _, err := r.refreshProtection(ctx, api, &route); err != nil {
				return outcome{}, err
			}
		}
		return *w, nil
	}

	if !routeExists {
		// A resource of this route that is being deleted still takes effect, and is
		// gone before the route is: it must not be there when the route is written,
		// or the route would meet the Gateway without the policy it asks for.
		pending, err := r.releaseLeftovers(ctx, api, want.route.Name)
		if err != nil {
			return outcome{}, err
		}
		if pending {
			w := waiting("Waiting for what was left of a previous version of this API to be deleted.")
			w.after = again
			return w, nil
		}
	}
	if err := r.hold(ctx, api); err != nil {
		return outcome{}, err
	}
	if err := r.applyListenerSet(ctx, api, &ls, lsExists, want.listenerSet); err != nil {
		return outcome{}, err
	}
	refusalOutcome, programmed := listenerSetVerdict(&ls, want.certificateSecret)
	if refusalOutcome != nil {
		return *refusalOutcome, nil
	}
	name := want.route.Name
	// No route before the reservation of the host is in effect.
	if o, err := r.applyAll(ctx, api, want.driver, want.driverHost, generated.reservation, ofHost, ls.Name); err != nil || o != nil {
		if err != nil {
			return outcome{}, err
		}
		return *o, nil
	}
	if o, err := r.applyEarly(ctx, api, generated.resources, name); err != nil || o != nil {
		if err != nil {
			return outcome{}, err
		}
		return *o, nil
	}
	cited, citing := ordered(generated.resources, generated.backend)
	if o, err := r.applyAll(ctx, api, want.driver, want.driverHost, cited, ofRoute, name); err != nil || o != nil {
		if err != nil {
			return outcome{}, err
		}
		return *o, nil
	}
	protected := protectionOf(*api.Spec.Deployed) == v1alpha1.ProtectionProtected
	// What the Protected APIs share is there with a Public one too, so that the
	// first Protected API changes nothing for it; but it does not depend on it.
	shared, err := r.applyAll(ctx, api, want.driver, want.driverHost, generated.common, ofGateway, gatewayOf(want.gateway))
	if err != nil {
		return outcome{}, err
	}
	if shared != nil && protected {
		return *shared, nil
	}
	// A route that was closed by a policy of its own keeps it until the common one
	// can do its work. One that was Public does not: that policy opens it.
	var replaces []driver.Resource
	if routeExists && protected && route.Annotations[ProtectionAnnotation] != string(v1alpha1.ProtectionPublic) {
		replaces = generated.common
	}
	var policies *outcome
	var result outcome
	switch {
	case routeExists && protected:
		// Towards Protected: the policy first, and the route only once it is in
		// effect, so that a route that grows or moves never meets a policy that
		// lets more through.
		o, err := r.applyAll(ctx, api, want.driver, want.driverHost, citing, ofRoute, name)
		if err != nil {
			return outcome{}, err
		}
		// A policy that is only partly valid still lets the route be judged: it
		// stays only if a request without a key is refused (see protect).
		partial := o != nil && o.state == v1alpha1.ApiStateError && o.reason.Code == v1alpha1.ReasonPolicyPartiallyValid
		if o != nil && !partial {
			return *o, nil
		}
		policies = o
		if err := r.applyRoute(ctx, api, &route, routeExists, want.route); err != nil {
			return outcome{}, err
		}
		result = routeVerdict(&route, ls.Name, want.controller)
	default:
		if err := r.applyRoute(ctx, api, &route, routeExists, want.route); err != nil {
			return outcome{}, err
		}
		result = routeVerdict(&route, ls.Name, want.controller)
		// Towards Public: the route first, and the policy only once the route
		// is in effect, so that the route that was closed is not opened with the
		// policy before it has what it is going to forward to.
		if routeExists && result.state != v1alpha1.ApiStateReady {
			if result.reason != nil && result.reason.Code == v1alpha1.ReasonReferenceGrantMissing {
				result.reason.ReferenceGrantYAML = r.grantManifest(want.backend)
			}
			return result, nil
		}
		// The grant may have gone since it was looked for.
		if result.reason != nil && result.reason.Code == v1alpha1.ReasonReferenceGrantMissing {
			result.reason.ReferenceGrantYAML = r.grantManifest(want.backend)
		}
		var err error
		if policies, err = r.applyAll(ctx, api, want.driver, want.driverHost, citing, ofRoute, name); err != nil {
			return outcome{}, err
		}
	}
	held, err := r.pruneGenerated(ctx, api, name, generated.resources, replaces)
	if err != nil {
		return outcome{}, err
	}
	result = worst(result, policies)
	gateway, _ := r.options.Gateways.Get(string(want.gateway.Namespace), want.gateway.Name)
	if result.state == v1alpha1.ApiStateReady && !programmed {
		return waiting("Waiting for the Gateway to program the ListenerSet of the host."), nil
	}
	moving := versions.previous >= 0
	if !protected && result.state == v1alpha1.ApiStateReady {
		// A Public API sends no request without a key to be looked at through, so
		// the certificate of its host is looked at once for the host.
		reason, pending := r.certificateFor(ctx, want, gateway)
		switch {
		case pending != nil:
			return *pending, nil
		case reason != nil:
			return r.badCertificate(reason), nil
		case want.secure:
			result.after = min(r.nextCertificateLook(want), resync)
		}
	}
	if !protected {
		if moving && result.state == v1alpha1.ApiStateReady {
			// Nothing can be asked of a public route but that it has been left alone
			// long enough: the old address goes only after that.
			made, err := r.madeFor(ctx, api, want.gateway, ls.Name, name)
			if err != nil {
				return outcome{}, err
			}
			result.settled = r.quiet(asObjects(&route, &ls, made))
			if !result.settled {
				result.after = again
			}
		}
		return result, nil
	}
	made, err := r.madeFor(ctx, api, want.gateway, ls.Name, name)
	if err != nil {
		return outcome{}, err
	}
	judged, err := r.protect(ctx, api, want, result, asObjects(&route, &ls, made))
	if err == nil && want.secure && judged.state == v1alpha1.ApiStateReady && judged.after == 0 {
		// Looked at again when what is known of the certificate runs out, at the
		// latest at the next resync: a certificate is checked every interval, and
		// not only every thirty seconds when the interval is longer, or never when
		// the round has nothing else to do.
		judged.after = min(r.nextCertificateLook(want), resync)
	}
	if held && judged.after == 0 {
		judged.after = resync
	}
	return judged, err
}

// worst returns the outcome that is furthest from ready, errors before waits.
func worst(result outcome, other *outcome) outcome {
	rank := func(o outcome) int {
		switch o.state {
		case v1alpha1.ApiStateError:
			return 2
		case v1alpha1.ApiStateWaiting:
			return 1
		}
		return 0
	}
	if other != nil && rank(*other) > rank(result) {
		return *other
	}
	return result
}

// generation is what the driver generates for an API.
type generation struct {
	reservation []driver.Resource
	common      []driver.Resource
	resources   []driver.Resource
	// backend is the generated resource the route reaches, nil for a Service.
	backend *driver.Reference
}

// generate asks the driver for the resources of a plan, with the Keys as they
// are now. A driver that cannot generate them refuses the API.
func (r *reconciler) generate(ctx context.Context, api *v1alpha1.Api, want *desired) (generation, *v1alpha1.Reason, error) {
	refuse := func(err error) *v1alpha1.Reason {
		// The log has the detail; it is Varco, not the operator, who got it wrong.
		r.options.Logger.WarnContext(ctx, "the driver generated nothing", "api", api.Name, "error", err)
		return because(v1alpha1.ReasonCapabilityUnsupported, fieldGateway,
			"This version of Varco cannot deploy this API through its driver.")
	}
	var keys []driver.Key
	if api.Spec.Deployed.Protection != v1alpha1.ProtectionPublic {
		var err error
		if keys, err = r.keysOf(ctx, api, api.Spec.Deployed.Address); err != nil {
			return generation{}, nil, err
		}
	}
	reservation, err := want.driver.Reservation(want.driverHost)
	if err != nil {
		return generation{}, refuse(err), nil
	}
	common, err := want.driver.Common(want.driverHost)
	if err != nil {
		return generation{}, refuse(err), nil
	}
	output, err := want.driver.Generate(want.driverAPI(api, keys))
	if err != nil {
		return generation{}, refuse(err), nil
	}
	made := generation{reservation: reservation, common: common, resources: output.Resources}
	if want.driver.Capabilities().RateLimitShared {
		rememberLimit(want.route, api.Spec.Deployed.RateLimit)
	}
	switch {
	case (output.BackendRef != nil) != (want.external != nil):
		return generation{}, refuse(errors.New("the driver and the API disagree on the backend")), nil
	case output.Gate != nil && !closes(output.Gate, api):
		return generation{}, refuse(errors.New("the gate of the route is not complete, or the API is Public")), nil
	case output.BackendRef == nil:
		want.shape(output)
		return made, nil, nil
	}
	// The route reaches what the driver names, and it has to be written with it:
	// a route to a resource that is not there is not a route to follow.
	ref := output.BackendRef
	if ref.Group == nil || ref.Kind == nil || ref.Namespace != nil && string(*ref.Namespace) != want.driverHost.Namespace {
		return generation{}, refuse(fmt.Errorf("the backend %q is not in the namespace of Varco", ref.Name)), nil
	}
	made.backend = &driver.Reference{
		GroupKind: schema.GroupKind{Group: string(*ref.Group), Kind: string(*ref.Kind)}, Name: string(ref.Name),
	}
	if !slices.ContainsFunc(made.resources, func(res driver.Resource) bool { return isReference(res, *made.backend) }) {
		return generation{}, refuse(fmt.Errorf("the backend %q is not among the resources", ref.Name)), nil
	}
	want.shape(output)
	return made, nil, nil
}

// closes tells whether a gate is one: it has all it needs, and is on a route
// that is to be closed.
func closes(g *driver.Gate, api *v1alpha1.Api) bool {
	return protectionOf(*api.Spec.Deployed) == v1alpha1.ProtectionProtected &&
		g.Header != "" && g.Value != "" && g.Refusal.Name != "" && g.Refusal.Port != nil && strings.HasPrefix(g.RefusalPath, "/")
}

// close handles a deploy that asks for protection and was refused. The route
// of the API is taken away, and the API is said to be in error only once it is
// gone, unless the route enforces the protection already: then a problem that
// may be temporary does not take down an API that is still protected. Only the
// Keys it accepts are brought up to date, as nothing else may be trusted.
func (r *reconciler) close(ctx context.Context, api *v1alpha1.Api, refused *v1alpha1.Reason, name string) (outcome, error) {
	var route gatewayv1.HTTPRoute
	exists, err := r.find(ctx, name, &route)
	if err != nil {
		return outcome{}, err
	}
	if exists && ownsRoute(api, &route) {
		protected, err := r.refreshProtection(ctx, api, &route)
		if err != nil {
			return outcome{}, err
		}
		if protected {
			return failed(refused), nil
		}
	}
	gone, unproven, err := r.removeRoute(ctx, api, name)
	switch {
	case err != nil:
		return outcome{}, err
	case unproven != nil:
		return failed(unproven), nil
	case !gone:
		return waiting("Waiting for the public route of this API to be deleted."), nil
	}
	return failed(refused), nil
}

// refreshProtection tells whether the route of an API refuses requests without a
// valid Key as it is, and if so brings the Keys it accepts up to date. It
// writes nothing that is not there yet.
func (r *reconciler) refreshProtection(ctx context.Context, api *v1alpha1.Api, route *gatewayv1.HTTPRoute) (bool, error) {
	candidates, host, _, _ := r.locate(api)
	for _, d := range candidates {
		existing, err := r.listForConflicts(ctx, d, host.Gateway.Namespace)
		if err != nil {
			return false, err
		}
		if !d.Enforced(host, route, existing) {
			continue
		}
		keys, err := r.keysOf(ctx, api, api.Spec.Deployed.Address)
		if err != nil {
			return false, err
		}
		address, err := r.addressOf(ctx, route)
		if err != nil {
			return false, err
		}
		output, err := d.Generate(protectedAt(api, host, route, address, keys))
		if err != nil {
			return true, nil //nolint:nilerr // the route enforces what it did; nothing is brought up to date
		}
		for _, res := range output.Resources {
			if _, _, err := r.apply(ctx, api, res, ofRoute, route.Name, false); err != nil {
				return false, err
			}
		}
		return true, nil
	}
	return false, nil
}

// protectedAt is what a driver is given for a Protected route that is there, to
// generate again what follows the Consumers.
func protectedAt(api *v1alpha1.Api, host driver.Host, route *gatewayv1.HTTPRoute, address v1alpha1.Address, keys []driver.Key) driver.API {
	return driver.API{
		Host: host, Name: api.Name, UID: string(api.UID), Route: route.Name, Labels: managed(nil),
		RateLimit: limitOf(route),
		Hostname:  string(address.Host), PathPrefix: string(address.PathPrefix),
		Protection: v1alpha1.ProtectionProtected, Keys: keys,
	}
}

// gatewayOf names a Gateway as GatewayAnnotation does.
func gatewayOf(ref v1alpha1.GatewayRef) string { return string(ref.Namespace) + "/" + ref.Name }

// preflight returns why nothing may be written for an API although its deploy is
// acceptable in itself: the address or the host belong to someone else, or the
// backend cannot be reached. The existing resources are those of this API, nil
// if they are not there.
func (r *reconciler) preflight(ctx context.Context, api *v1alpha1.Api, want *desired,
	mine *gatewayv1.HTTPRoute, ls *gatewayv1.ListenerSet) (*v1alpha1.Reason, error) {
	if taken, err := r.addressTaken(ctx, api, want, mine); err != nil || taken != nil {
		return taken, err
	}
	// A host outside the cluster is in no namespace, so nothing is granted.
	if want.external == nil {
		if missing, err := r.missingGrant(ctx, want.backend); err != nil || missing != nil {
			return missing, err
		}
	}
	// A host Varco already holds is not looked at again: whoever claims it
	// later gets no traffic, and must not be able to take the APIs down.
	if ls == nil {
		return r.hostServed(ctx, want)
	}
	if mine != nil && claims(mine, ls.Name, want.pathPrefix) {
		return nil, nil
	}
	return r.ahead(ctx, api, want, ls)
}

func notOwned(kind string, o client.Object, code v1alpha1.ReasonCode, field string) *v1alpha1.Reason {
	return because(code, field,
		"The %s %s/%s exists and Varco did not create it for this API: Varco leaves it as it is.",
		kind, o.GetNamespace(), o.GetName())
}

// addressTaken returns a reason if another route holds the host and path prefix
// wanted: one that is there while the route of this API is not yet, or one the
// Gateway prefers to it. Without this an older route moved onto an address would
// take the traffic of whoever holds it.
func (r *reconciler) addressTaken(ctx context.Context, api *v1alpha1.Api, want *desired, mine *gatewayv1.HTTPRoute) (*v1alpha1.Reason, error) {
	var routes gatewayv1.HTTPRouteList
	if err := r.cluster.List(ctx, &routes, client.InNamespace(r.options.Namespace)); err != nil {
		return nil, fmt.Errorf("list the routes: %w", err)
	}
	holding := mine != nil && claims(mine, want.listenerSet.Name, want.pathPrefix)
	for i := range routes.Items {
		other := &routes.Items[i]
		// The routes of this API are never in its way: the previous version holds
		// another address, and the new one is the route itself.
		if other.Name == RouteName(api.Name) || other.Name == SpareRouteName(api.Name) || !claims(other, want.listenerSet.Name, want.pathPrefix) {
			continue
		}
		if !holding || older(other, mine) {
			return because(v1alpha1.ReasonAddressConflict, "address.pathPrefix",
				"The HTTPRoute %s/%s already holds %s%s on this Gateway.",
				other.Namespace, other.Name, want.host, want.pathPrefix), nil
		}
	}
	return nil, nil
}

// applyListenerSet creates the ListenerSet, or puts back what differs, and
// leaves in ls what the server holds.
func (r *reconciler) applyListenerSet(ctx context.Context, api *v1alpha1.Api,
	ls *gatewayv1.ListenerSet, exists bool, want *gatewayv1.ListenerSet) error {
	if !exists {
		*ls = *want.DeepCopy()
		revertListenerSet(api, ls, want)
		if err := r.cluster.Create(ctx, ls); err != nil {
			return fmt.Errorf("create the ListenerSet %s/%s: %w", ls.Namespace, ls.Name, err)
		}
		r.options.Logger.InfoContext(ctx, "listener set created", "api", api.Name, "name", ls.Name)
		return nil
	}
	if !revertListenerSet(api, ls, want) {
		return nil
	}
	// The resource version read makes the write fail if it changed meanwhile.
	if err := r.cluster.Update(ctx, ls); err != nil {
		return fmt.Errorf("update the ListenerSet %s/%s: %w", ls.Namespace, ls.Name, err)
	}
	r.options.Logger.InfoContext(ctx, "listener set updated", "api", api.Name, "name", ls.Name)
	return nil
}

func (r *reconciler) applyRoute(ctx context.Context, api *v1alpha1.Api,
	route *gatewayv1.HTTPRoute, exists bool, want *gatewayv1.HTTPRoute) error {
	if !exists {
		*route = *want.DeepCopy()
		revertRoute(api, route, want)
		if err := r.cluster.Create(ctx, route); err != nil {
			return fmt.Errorf("create the HTTPRoute %s/%s: %w", route.Namespace, route.Name, err)
		}
		r.options.Logger.InfoContext(ctx, "route created", "api", api.Name, "name", route.Name)
		return nil
	}
	if !revertRoute(api, route, want) {
		return nil
	}
	if err := r.cluster.Update(ctx, route); err != nil {
		return fmt.Errorf("update the HTTPRoute %s/%s: %w", route.Namespace, route.Name, err)
	}
	r.options.Logger.InfoContext(ctx, "route updated", "api", api.Name, "name", route.Name)
	return nil
}

func looksGenerated(route *gatewayv1.HTTPRoute) bool {
	return route.Labels[ManagedByLabel] == ManagedBy ||
		slices.ContainsFunc(route.Spec.ParentRefs, func(ref gatewayv1.ParentReference) bool {
			return strings.HasPrefix(string(ref.Name), namePrefix) && refersTo(ref, route.Namespace, string(ref.Name))
		})
}
