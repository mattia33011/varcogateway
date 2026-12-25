// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"

	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/driver"
	"github.com/mattia33011/varcogateway/internal/gateways"
)

// A deploy that changes the Gateway, the host or the path prefix of an API
// does not move its route. The new route and its resources are written beside
// the old ones, under the other of the two names an API can have (RouteName and
// SpareRouteName), and the old ones are removed only once the new version is
// verified: the statuses of every resource are good and, for a Protected API, a
// request without a key is refused. Nothing is remembered but what the
// cluster holds, so the versions are told apart by the routes themselves:
//
//   - the route at the address of spec.deployed is the new version, or the
//     only one if the address did not change: it is brought up to date as it is
//     and there is nothing else to look after;
//   - the other route of the API, if there is one, is the previous version. It
//     is frozen: nothing is written for it but the Keys it accepts, which follow
//     the Consumers as they do for the new one, and it is taken away, as a route
//     is anywhere, if a policy of others may open it;
//   - if neither route is at the address of spec.deployed, the previous version
//     is the one status.previousAddress names, else the older. The other one is
//     a preparation that never finished: it is removed, the route and then what
//     was generated for it, and the new version is written in its place as a
//     route that was never there.
//
// While there is a previous version the status says its address
// (previousAddress) and the API is not ready: it waits, or is in error if the
// preparation failed, and the previous address goes on answering without limit
// of time. A new deploy replaces the version being prepared and leaves the one
// that answers.

// routeNames are the two names the route of an API can have.
func routeNames(api string) [2]string { return [2]string{RouteName(api), SpareRouteName(api)} }

// versionSet is the routes an API has, by name.
type versionSet struct {
	names [2]string
	// routes are those that Varco created for the API, nil where there is none.
	routes [2]*gatewayv1.HTTPRoute
	// target is the index of the name the route of spec.deployed has, or is to
	// be written with.
	target int
	// previous is the index of the route of the version that still answers at
	// another address, -1 if there is none.
	previous int
	// unfinished tells that the route under the target name is a preparation
	// that never finished, for an address that is not the deployed one.
	unfinished bool
}

func (v versionSet) targetName() string { return v.names[v.target] }

// previousRoute returns the route of the previous version, nil if none.
func (v versionSet) previousRoute() *gatewayv1.HTTPRoute {
	if v.previous < 0 {
		return nil
	}
	return v.routes[v.previous]
}

// ownedRoutes returns the routes Varco created for an API, whatever their
// address.
func (r *reconciler) ownedRoutes(ctx context.Context, api *v1alpha1.Api) ([]*gatewayv1.HTTPRoute, error) {
	var found []*gatewayv1.HTTPRoute
	for _, name := range routeNames(api.Name) {
		var route gatewayv1.HTTPRoute
		exists, err := r.find(ctx, name, &route)
		if err != nil {
			return nil, err
		}
		if exists && ownsRoute(api, &route) {
			found = append(found, &route)
		}
	}
	return found, nil
}

// versionsOf tells which route of an API is which.
func (r *reconciler) versionsOf(ctx context.Context, api *v1alpha1.Api) (versionSet, error) {
	v := versionSet{names: routeNames(api.Name), previous: -1}
	for i, name := range v.names {
		var route gatewayv1.HTTPRoute
		exists, err := r.find(ctx, name, &route)
		if err != nil {
			return v, err
		}
		if exists && ownsRoute(api, &route) {
			v.routes[i] = &route
		}
	}
	live := func(i int) bool { return v.routes[i] != nil && v.routes[i].DeletionTimestamp.IsZero() }
	listenerSet, hasHost := listenerSetOf(api)
	prefix := ""
	if e := api.Spec.Deployed; e != nil && e.Address != nil {
		prefix = string(e.Address.PathPrefix)
	}
	atTarget := func(i int) bool {
		return hasHost && prefix != "" && live(i) && claims(v.routes[i], listenerSet, prefix)
	}

	switch {
	case atTarget(0):
		v.target = 0
	case atTarget(1):
		v.target = 1
	case live(0) && live(1):
		serving, err := r.servingOf(ctx, api, v)
		if err != nil {
			return v, err
		}
		v.target = 1 - serving
	case live(0):
		v.target = 1
	case live(1):
		v.target = 0
	case v.routes[0] != nil && v.routes[1] == nil:
		// The only one is going away: its name is not free yet, the other is.
		v.target = 1
	default:
		v.target = 0
	}
	v.unfinished = v.routes[v.target] != nil && !atTarget(v.target)
	// What answers at another address, even while it is being deleted.
	if other := 1 - v.target; v.routes[other] != nil && !atTarget(other) {
		v.previous = other
	}
	return v, nil
}

// servingOf tells which of two routes at other addresses than the deployed one
// is the version that answers.
func (r *reconciler) servingOf(ctx context.Context, api *v1alpha1.Api, v versionSet) (int, error) {
	if previous := api.Status.PreviousAddress; previous != nil {
		for i := range v.routes {
			address, err := r.addressOf(ctx, v.routes[i])
			if err != nil {
				return 0, err
			}
			if sameAddress(address, *previous) {
				return i, nil
			}
		}
	}
	if older(v.routes[0], v.routes[1]) {
		return 0, nil
	}
	return 1, nil
}

// addressOf reads the address a route answers at: its host name and path
// prefix, and the Gateway of the ListenerSet it is attached to.
func (r *reconciler) addressOf(ctx context.Context, route *gatewayv1.HTTPRoute) (v1alpha1.Address, error) {
	var address v1alpha1.Address
	if len(route.Spec.Hostnames) > 0 {
		address.Host = v1alpha1.Hostname(route.Spec.Hostnames[0])
	}
	for _, rule := range route.Spec.Rules {
		for _, match := range rule.Matches {
			if match.Path != nil && match.Path.Value != nil && address.PathPrefix == "" {
				address.PathPrefix = v1alpha1.Path(*match.Path.Value)
			}
		}
	}
	for _, ref := range route.Spec.ParentRefs {
		if !refersTo(ref, route.Namespace, string(ref.Name)) {
			continue
		}
		var ls gatewayv1.ListenerSet
		switch exists, err := r.find(ctx, string(ref.Name), &ls); {
		case err != nil:
			return address, err
		case !exists:
		default:
			namespace := ls.Namespace
			if ls.Spec.ParentRef.Namespace != nil {
				namespace = string(*ls.Spec.ParentRef.Namespace)
			}
			address.Gateway = &v1alpha1.GatewayRef{Namespace: v1alpha1.NamespaceName(namespace), Name: string(ls.Spec.ParentRef.Name)}
		}
		break
	}
	return address, nil
}

// sameAddress compares addresses as the Gateway API matches them.
func sameAddress(a, b v1alpha1.Address) bool {
	sameGateway := a.Gateway == nil && b.Gateway == nil || a.Gateway != nil && b.Gateway != nil && *a.Gateway == *b.Gateway
	return sameGateway && a.Host == b.Host && samePrefix(string(a.PathPrefix), string(b.PathPrefix))
}

// prior is the version of an API that still answers while a new one is
// prepared.
type prior struct {
	route   *gatewayv1.HTTPRoute
	address v1alpha1.Address
}

// change looks after the previous version of an API, if its deploy moved it.
// Verified is the new version: its statuses are good and a Protected API refused
// a request without a key, after its resources were left alone long enough for
// the Gateway to apply them. Then, and only then, the previous route goes, then
// what was generated for it; the ListenerSet of its host goes with the others
// that nothing needs. Until then the previous version is looked after, and the
// API is not ready.
func (r *reconciler) change(ctx context.Context, api *v1alpha1.Api, result outcome) (outcome, error) {
	versions, err := r.versionsOf(ctx, api)
	if err != nil {
		return result, err
	}
	route := versions.previousRoute()
	if route == nil {
		// Nothing answers at a previous address, but what was generated for it may
		// not be gone yet: a resource whose deletion was left half way would
		// otherwise stay until the slot is used again, and would take effect on
		// the route that is written there.
		other := 1 - versions.target
		if versions.routes[other] != nil {
			return result, nil
		}
		pending, err := r.removeGenerated(ctx, api, versions.names[other])
		if err != nil {
			return result, err
		}
		if pending {
			if result.state == v1alpha1.ApiStateReady {
				result = waiting("Waiting for what was left of the previous address to be removed.")
			}
			result.after = again
		}
		return result, nil
	}
	address, err := r.addressOf(ctx, route)
	if err != nil {
		return result, err
	}
	previous := prior{route: route, address: address}

	if result.state == v1alpha1.ApiStateReady && result.settled {
		pending, err := r.retire(ctx, api, previous)
		if err != nil {
			return result, err
		}
		if !pending {
			return result, nil
		}
		w := waiting("Waiting for the previous address to be removed.")
		w.previous, w.after = &address, again
		return w, nil
	}

	if route.DeletionTimestamp.IsZero() {
		gone, err := r.holdPrevious(ctx, api, previous)
		if err != nil || gone {
			return result, err
		}
	}
	if result.state == v1alpha1.ApiStateReady {
		result = waiting("The new address is prepared; the previous one is removed once it has settled.")
		result.after = again
	}
	result.previous = &address
	return result, nil
}

// clear removes a preparation that never finished, the route and then what was
// generated for it, and tells whether anything is left. It never answered as
// the API: the previous version did.
func (r *reconciler) clear(ctx context.Context, api *v1alpha1.Api, name string) (bool, error) {
	gone, _, err := r.removeRoute(ctx, api, name)
	if err != nil || !gone {
		return true, err
	}
	return r.removeGenerated(ctx, api, name)
}

// retire removes the route of the previous version and then what was generated
// for it, one step at a time, and tells whether anything is left.
func (r *reconciler) retire(ctx context.Context, api *v1alpha1.Api, p prior) (bool, error) {
	gone, _, err := r.removeRoute(ctx, api, p.route.Name)
	if err != nil || !gone {
		return true, err
	}
	r.options.Logger.InfoContext(ctx, "previous address removed", "api", api.Name, "route", p.route.Name)
	return r.removeGenerated(ctx, api, p.route.Name)
}

// holdPrevious keeps the previous version as it is, except for what must follow
// the Consumers and for what a policy of others may open. It tells whether the
// route was taken away.
func (r *reconciler) holdPrevious(ctx context.Context, api *v1alpha1.Api, p prior) (bool, error) {
	candidates, host, _, configured := r.locateAt(&p.address)
	if !configured || len(candidates) != 1 {
		// Nothing can be said of a Gateway that is not configured any more.
		return false, nil
	}
	d := candidates[0]
	existing, err := r.listForConflicts(ctx, d, host.Gateway.Namespace)
	if err != nil {
		return false, err
	}
	protected := p.route.Annotations[ProtectionAnnotation] != string(v1alpha1.ProtectionPublic)
	if p.route.Annotations[ProtectionAnnotation] == "" {
		// Written before the annotation: it is protected if the Gateway says it enforces it.
		protected = d.Enforced(host, p.route.Name, existing)
	}
	if !protected {
		return false, nil
	}
	if !d.Enforced(host, p.route.Name, existing) {
		// It may answer without a key, as a policy of others or a change by hand
		// can leave it: it goes, like any route that is not known to refuse.
		gone, _, err := r.removeRoute(ctx, api, p.route.Name)
		r.options.Logger.WarnContext(ctx, "previous address taken away: it may answer without a key",
			"api", api.Name, "route", p.route.Name)
		return err == nil && gone, err
	}
	keys, err := r.keysOf(ctx, api, &p.address)
	if err != nil {
		return false, err
	}
	output, err := d.Generate(driver.API{
		Host: host, Name: api.Name, UID: string(api.UID), Route: p.route.Name, Labels: managed(nil), Protection: v1alpha1.ProtectionProtected, Keys: keys,
	})
	if err != nil {
		return false, nil //nolint:nilerr // the driver does not generate what is there: nothing is brought up to date
	}
	for _, res := range output.Resources {
		// Only what is there: a resource that was taken away stays away.
		if _, _, err := r.apply(ctx, api, res, ofRoute, "", p.route.Name, false); err != nil {
			return false, err
		}
	}
	return false, nil
}

// locateAt finds the driver and the host of an address of a configured Gateway.
func (r *reconciler) locateAt(address *v1alpha1.Address) ([]driver.Driver, driver.Host, gateways.Gateway, bool) {
	if address != nil && address.Gateway != nil && address.Host != "" {
		if g, ok := r.options.Gateways.Get(string(address.Gateway.Namespace), address.Gateway.Name); ok {
			if d, ok := r.options.Drivers[g.Driver]; ok {
				listenerSet := ListenerSetName(string(address.Gateway.Namespace), address.Gateway.Name, string(address.Host))
				return []driver.Driver{d}, driverHost(r.options.Namespace, g, listenerSet), g, true
			}
		}
	}
	return nil, driver.Host{Namespace: r.options.Namespace}, gateways.Gateway{}, false
}
