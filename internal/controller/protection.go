// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/config"
	"github.com/mattia33011/varcogateway/internal/driver"
	"github.com/mattia33011/varcogateway/internal/gateways"
	"github.com/mattia33011/varcogateway/internal/probe"
)

// A Protected API is ready only once a request without a key, sent to the
// Gateway where the route is served, has been seen refused with 401. The
// statuses of the resources say what the implementation accepted, not what it
// does with a request, and anyone can write a policy that opens a route.
//
//   - 401: the protection is real. The API is ready.
//   - no answer: nothing is known, and the API waits. The route stays: what
//     protects it is in place, and a Gateway that does not answer answers nobody.
//   - 2xx or 3xx: the route lets a request without a key through. It is taken
//     away at once, and the API is in error (probeFailed).
//   - the status of a Gateway that cannot check a Key, for a driver that has
//     one: every request is refused, and the API waits. The route stays.
//   - anything else (404, 403, 5xx): the route may simply not be in effect yet,
//     as a Gateway takes a moment to apply what it accepted, so the API waits
//     while its resources are young. If it goes on, the route is not what it
//     should be, and it is taken away as above.
//
// Every round probes again, so an API that was ready loses it when the
// protection fails, and a route that was open is found at the next resync.
//
// A route taken away is not written again by the next round: that would open it
// for a few seconds at every resync. It stays away until the Api changes (a new
// generation) or the person asks for a deploy again: that sets a new value in
// the annotation deploy-request, and the status keeps the last one honoured
// (observedDeployRequest), so one request lifts the rule for one round and the
// probe judges the route again. Both are in the cluster, so a restart neither
// forgets a request nor honours it twice. The exception is a route taken away for a
// policy of others (foreignPolicy): the cause is named and read from the
// cluster at every round, before any route is written, so the route is written
// again when the policy is gone, and never while it is there.

const (
	// DefaultSettle is how long the resources of a route must have been left
	// alone before a request that is not refused is taken as proof against it,
	// and before a change of Keys is taken as applied.
	DefaultSettle = 10 * time.Second
	// DefaultHandover is how long a policy that a version before wrote for one route
	// stays beside the common one: longer than the pods of an update take.
	DefaultHandover = 2 * time.Minute
	// DefaultOrphanGrace is how long a Key whose Consumer does not exist is left
	// before it is revoked: time for a Consumer applied after its Key.
	DefaultOrphanGrace = 5 * time.Minute
	// again is how soon an API that waits for the Gateway to settle is looked at.
	again = 3 * time.Second
)

// targetAt says where a request without a key goes to reach an address, and
// whether there is one.
func targetAt(address *v1alpha1.Address, g gateways.Gateway) (probe.Target, bool) {
	if address == nil || g.ProbeAddress == "" || address.Host == "" {
		return probe.Target{}, false
	}
	host := string(address.Host)
	secure := slices.ContainsFunc(g.Hosts, func(h config.Host) bool {
		return h.Name == host && h.Protocol == config.ProtocolHTTPS
	})
	return probe.Target{
		Address: g.ProbeAddress, Port: g.ProbePort, TLS: secure, Host: host, PathPrefix: string(address.PathPrefix),
		RefusalBody: g.Capabilities.RefusalBody, ThrottleBody: g.Capabilities.ThrottleBody,
		UndecidedStatus: g.Capabilities.UndecidedStatus,
	}, true
}

// send sends the request without a key. Without a prober or an address nothing
// is sent, and nothing is known.
func (r *reconciler) send(ctx context.Context, api *v1alpha1.Api, g gateways.Gateway) probe.Result {
	return r.sendTo(ctx, api, api.Spec.Deployed.Address, g)
}

// sendTo sends it to an address of the Gateway.
func (r *reconciler) sendTo(ctx context.Context, api *v1alpha1.Api, address *v1alpha1.Address, g gateways.Gateway) probe.Result {
	target, ok := targetAt(address, g)
	if !ok || r.options.Probe == nil {
		return probe.Result{}
	}
	result := r.options.Probe.Probe(ctx, target)
	r.options.Logger.DebugContext(ctx, "request without a key", "api", api.Name,
		"outcome", result.Outcome.String(), "status", result.Status, "certificate", faultOf(result.Certificate))
	if target.TLS && address.Gateway != nil {
		host := hostOnGateway{
			namespace: string(address.Gateway.Namespace), gateway: address.Gateway.Name, host: string(address.Host),
		}
		if result.Outcome != probe.Unreachable {
			// The connection verified, or did not: what the other APIs of the host
			// would find out by themselves.
			r.options.Certificates.remember(host, result)
		} else {
			r.options.Certificates.unreached(host)
		}
	}
	return result
}

// Changes remembers when this process first saw each version of an object. The
// cluster does not say when an object last changed: the time in its managed
// fields is not refreshed by a write that leaves the same fields owned, such
// as taking the last entry out of a ConfigMap. So the moment a version is first
// seen, which is never earlier than the write, is what the settling time is
// counted from. After a restart every version is new, and settles again: a delay,
// never an early answer.
type Changes struct {
	mu   sync.Mutex
	seen map[types.UID]sighting
}

type sighting struct {
	version string
	at      time.Time
}

// NewChanges returns an empty record.
func NewChanges() *Changes { return &Changes{seen: map[types.UID]sighting{}} }

// since returns when the version of the object was first seen, now if it is.
func (c *Changes) since(o metav1.Object) time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	if known, ok := c.seen[o.GetUID()]; ok && known.version == o.GetResourceVersion() {
		return known.at
	}
	if len(c.seen) > 4096 {
		for uid, known := range c.seen {
			if now.Sub(known.at) > time.Hour {
				delete(c.seen, uid)
			}
		}
	}
	c.seen[o.GetUID()] = sighting{version: o.GetResourceVersion(), at: now}
	return now
}

// lastChange is the latest moment any of the objects was written, by anyone,
// as far as can be told: the implementation writing a status counts.
func (r *reconciler) lastChange(objects ...metav1.Object) time.Time {
	var latest time.Time
	later := func(t time.Time) {
		if t.After(latest) {
			latest = t
		}
	}
	for _, o := range objects {
		later(o.GetCreationTimestamp().Time)
		for _, field := range o.GetManagedFields() {
			if field.Time != nil {
				later(field.Time.Time)
			}
		}
		later(r.options.Changes.since(o))
	}
	return latest
}

// quiet tells whether the objects have been left alone long enough for the
// Gateway to have applied them.
func (r *reconciler) quiet(objects []metav1.Object) bool {
	return time.Since(r.lastChange(objects...)) >= r.options.Settle
}

// asObjects lists what a route is made of, to tell when it last changed.
func asObjects(route, listenerSet metav1.Object, generated []*unstructured.Unstructured) []metav1.Object {
	objects := []metav1.Object{route}
	if listenerSet != nil {
		objects = append(objects, listenerSet)
	}
	for _, o := range generated {
		objects = append(objects, o)
	}
	return objects
}

// madeFor returns what the drivers generated for the route of an API, for the
// ListenerSet it is on and for its Gateway, as it is now.
func (r *reconciler) madeFor(ctx context.Context, api *v1alpha1.Api, gateway v1alpha1.GatewayRef, listenerSet, route string) ([]*unstructured.Unstructured, error) {
	existing, err := r.listGenerated(ctx, r.generatedKinds())
	if err != nil {
		return nil, err
	}
	var mine []*unstructured.Unstructured
	for _, o := range existing {
		switch {
		case ownsGenerated(api, o, ofRoute):
			if routeOf(api, o) == route {
				mine = append(mine, o)
			}
		case listenerSet != "" && o.GetAnnotations()[ListenerSetAnnotation] == listenerSet && ownsGenerated(api, o, ofHost):
			mine = append(mine, o)
		case o.GetAnnotations()[GatewayAnnotation] == gatewayOf(gateway) && ownsGenerated(api, o, ofGateway):
			mine = append(mine, o)
		}
	}
	return mine, nil
}

// protect decides what a probe makes of an API that deploy found accepted, or
// partially valid: only a protected API has anything to prove.
func (r *reconciler) protect(ctx context.Context, api *v1alpha1.Api, want *desired, result outcome,
	made []metav1.Object) (outcome, error) {
	partial := result.state == v1alpha1.ApiStateError && result.reason != nil &&
		result.reason.Code == v1alpha1.ReasonPolicyPartiallyValid
	if result.state != v1alpha1.ApiStateReady && !partial {
		return result, nil
	}
	gateway, _ := r.options.Gateways.Get(string(api.Spec.Deployed.Address.Gateway.Namespace), api.Spec.Deployed.Address.Gateway.Name)
	seen := r.send(ctx, api, gateway)
	young := !r.quiet(made)
	judged, err := r.judge(ctx, api, want, result, partial, seen, young)
	if err != nil {
		return judged, err
	}
	// A certificate that fails is not a refusal, and does not make the route any
	// the less closed: the request was still refused or not, and that was judged.
	// It only says that the API cannot be called by whoever verifies it. Nothing
	// is taken away for it; an API that was taken away stays taken away.
	if seen.Certificate != nil && want.secure && (judged.state == v1alpha1.ApiStateReady || judged.state == v1alpha1.ApiStateWaiting) {
		return r.badCertificate(certificateProblem(want, seen.Certificate)), nil
	}
	return judged, nil
}

// judge tells what the answer to the request without a key makes of an API.
func (r *reconciler) judge(ctx context.Context, api *v1alpha1.Api, want *desired, result outcome, partial bool,
	seen probe.Result, young bool) (outcome, error) {
	switch {
	case seen.Outcome == probe.Refused && partial:
		// Only part of the policy is in effect, and the route is still closed.
		return result, nil
	case seen.Outcome == probe.Refused:
		result.settled = !young
		if young {
			result.after = again
		}
		return result, nil
	case seen.Outcome == probe.Undecided:
		// The Gateway refuses everybody, because what checks the Keys does not
		// answer. The route is closed as it is, so it stays, and works again by
		// itself.
		w := waiting(fmt.Sprintf("The Gateway cannot check the Keys: its verifier does not answer, so every request is "+
			"refused with %d, even with a valid Key. It is tried again. Look at the Pods of the verifier of Varco.", seen.Status))
		w.after = again
		return w, nil
	case partial:
		// The route stays only if a request without a key is still refused.
		return r.open(ctx, api, want.route.Name, result.reason)
	case seen.Outcome == probe.Answered:
		return r.open(ctx, api, want.route.Name, because(v1alpha1.ReasonProbeFailed, "",
			"A request without a key to %s%s was answered with %d instead of 401, so the route was taken away. "+
				"Find what lets requests through (a policy of others, for one), remove it, and retry the deploy.",
			want.host, want.pathPrefix, seen.Status))
	case seen.Outcome == probe.Throttled:
		// A rate limit answered before the protection did: nothing leaked, and
		// nothing is proved. The limit refills, and the API is judged again.
		w := waiting("The protection is in place, but a request without a key was refused by the rate limit " +
			"(429) before the Gateway could be seen refusing it: it is tried again.")
		w.after = again
		return w, nil
	case seen.Outcome == probe.Unexpected && seen.ForeignRefusal:
		// A 401 that the Gateway did not write: the route is open to a backend that
		// refuses by itself. It is not waited for: nothing a Gateway applies later
		// turns the answer of a backend into its own.
		return r.open(ctx, api, want.route.Name, because(v1alpha1.ReasonProbeFailed, "",
			"A request without a key to %s%s was answered with a 401 that is not the refusal of the Gateway, "+
				"so the route may be open and the backend may be answering by itself: the route was taken away. "+
				"Find what lets requests through (a policy of others, for one), remove it, and retry the deploy.",
			want.host, want.pathPrefix))
	case seen.Outcome == probe.Unexpected && !young:
		return r.open(ctx, api, want.route.Name, because(v1alpha1.ReasonProbeFailed, "",
			"A request without a key to %s%s was answered with %d instead of 401, so the route was taken away. "+
				"Find out why the Gateway does not refuse it, correct it, and retry the deploy.",
			want.host, want.pathPrefix, seen.Status))
	case seen.Outcome == probe.Unexpected:
		w := waiting("The protection is in place, but a request without a key was answered with a status other than 401 " +
			"and has not been seen refused yet: the Gateway may not have applied it.")
		w.after = again
		return w, nil
	}
	w := waiting("The protection is in place, but Varco could not send a request without a key to the Gateway, " +
		"so it has not been seen refused yet.")
	w.after = again
	return w, nil
}

// open takes the route of an API away because it may answer without a key, and
// reports reason once it is gone. Until then the API only waits.
func (r *reconciler) open(ctx context.Context, api *v1alpha1.Api, name string, reason *v1alpha1.Reason) (outcome, error) {
	gone, unproven, err := r.removeRoute(ctx, api, name)
	switch {
	case err != nil:
		return outcome{}, err
	case unproven != nil:
		return failed(unproven), nil
	case !gone:
		w := waiting("Waiting for the route of this API to be deleted: it may answer without a key.")
		w.after = again
		return w, nil
	}
	r.options.Logger.WarnContext(ctx, "route taken away: it may answer without a key", "api", api.Name, "reason", reason.Code)
	return failed(reason), nil
}

// kept tells whether a round must leave a route that was taken away as it is:
// the status of this generation says it was, and nothing about the Api has
// changed since. Nothing is remembered but what the cluster holds.
func (r *reconciler) kept(ctx context.Context, api *v1alpha1.Api, name string) (outcome, bool, error) {
	s := api.Status
	if s.ObservedGeneration != api.Generation || s.State != v1alpha1.ApiStateError || s.Reason == nil {
		return outcome{}, false, nil
	}
	if api.Annotations[v1alpha1.AnnotationDeployRequest] != s.ObservedDeployRequest {
		// The person asked for a deploy that was not looked at yet: once.
		return outcome{}, false, nil
	}
	switch s.Reason.Code {
	case v1alpha1.ReasonProbeFailed:
	case v1alpha1.ReasonPolicyPartiallyValid:
		// Its route may stay, if a request without a key is still refused: that
		// is judged by the round that wrote it, with the route in place.
		var route gatewayv1.HTTPRoute
		exists, err := r.find(ctx, name, &route)
		if err != nil || exists {
			return outcome{}, false, err
		}
	default:
		return outcome{}, false, nil
	}
	gone, unproven, err := r.removeRoute(ctx, api, name)
	switch {
	case err != nil:
		return outcome{}, false, err
	case unproven != nil:
		return failed(unproven), true, nil
	case !gone:
		return waiting("Waiting for the route of this API to be deleted: it may answer without a key."), true, nil
	}
	return failed(s.Reason.DeepCopy()), true, nil
}

// locate finds the drivers that may have generated what an API has, and the
// host as they see it. The Gateway of the deployed exposure is used if it is
// still configured; if not, whichever driver recognises the resources.
func (r *reconciler) locate(api *v1alpha1.Api) ([]driver.Driver, driver.Host, gateways.Gateway, bool) {
	e := api.Spec.Deployed
	if e != nil && e.Address != nil && e.Address.Gateway != nil {
		if g, ok := r.options.Gateways.Get(string(e.Address.Gateway.Namespace), e.Address.Gateway.Name); ok {
			if d, ok := r.options.Drivers[g.Driver]; ok {
				listenerSet, _ := listenerSetOf(api)
				return []driver.Driver{d}, driverHost(r.options.Namespace, g, listenerSet), g, true
			}
		}
	}
	var candidates []driver.Driver
	for _, name := range slices.Sorted(maps.Keys(r.options.Drivers)) {
		candidates = append(candidates, r.options.Drivers[name])
	}
	return candidates, driver.Host{Namespace: r.options.Namespace}, gateways.Gateway{}, false
}
