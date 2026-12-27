// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"
	"fmt"
	"maps"
	"slices"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
)

// Finalizer holds a deleted Api until what exposes it has been removed in
// order. Without it the garbage collector would take the generated resources
// away in no particular order.
const Finalizer = "varcogateway.dev/exposure"

// hold puts the finalizer on an Api, before anything is generated for it.
func (r *reconciler) hold(ctx context.Context, api *v1alpha1.Api) error {
	before := api.DeepCopy()
	if !controllerutil.AddFinalizer(api, Finalizer) {
		return nil
	}
	return r.patchFinalizers(ctx, api, before)
}

// letGo takes the finalizer off an Api that nothing exposes any more.
func (r *reconciler) letGo(ctx context.Context, api *v1alpha1.Api) error {
	before := api.DeepCopy()
	if !controllerutil.RemoveFinalizer(api, Finalizer) {
		return nil
	}
	return r.patchFinalizers(ctx, api, before)
}

// patchFinalizers writes the finalizers of an Api only if it is still as read: a
// patch replaces the whole list, which others write too.
func (r *reconciler) patchFinalizers(ctx context.Context, api, before *v1alpha1.Api) error {
	patch := client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{})
	if err := r.cluster.Patch(ctx, api, patch); client.IgnoreNotFound(err) != nil {
		return fmt.Errorf("write the finalizers of the API %s: %w", api.Name, err)
	}
	return nil
}

// takeDown removes what exposes an API that must not answer, one step at a time
// and each only once the one before is done: the route, then the policies and
// Keys generated for it, then what is left on its host (the reservation and the
// ListenerSet), then the finalizer of the Api. Until the end the API is in the state
// given. Neither the configuration nor the Gateways are needed.
func (r *reconciler) takeDown(ctx context.Context, api *v1alpha1.Api, while v1alpha1.ApiState) (outcome, error) {
	present := outcome{state: while}
	gone, unproven, err := r.removeRoutes(ctx, api)
	if err != nil || !gone {
		present.reason = unproven
		return present, err
	}
	// Policies stay until the route is gone, even when the garbage collector has
	// already asked for their deletion: their finalizer holds them.
	if pending, err := r.removeGenerated(ctx, api, ""); err != nil || pending {
		return present, err
	}
	pending, err := r.releaseHosts(ctx, api)
	if err != nil || pending {
		return present, err
	}
	if err := r.letGo(ctx, api); err != nil {
		return present, err
	}
	if while == v1alpha1.ApiStateDeleting {
		return present, nil
	}
	// It was deployed if it had a state of something exposed, or was withdrawn already.
	if seen := api.Status.State; seen.Exposes() || seen == v1alpha1.ApiStateWithdrawn {
		return outcome{state: v1alpha1.ApiStateWithdrawn}, nil
	}
	return outcome{state: v1alpha1.ApiStateDraft}, nil
}

// removeRoutes deletes every route of an API, the version that answers and the
// one being prepared alike, and tells whether they are gone.
func (r *reconciler) removeRoutes(ctx context.Context, api *v1alpha1.Api) (bool, *v1alpha1.Reason, error) {
	all := true
	var unproven *v1alpha1.Reason
	for _, name := range routeNames(api.Name) {
		gone, why, err := r.removeRoute(ctx, api, name)
		if err != nil {
			return false, nil, err
		}
		all = all && gone
		if unproven == nil {
			unproven = why
		}
	}
	return all, unproven, nil
}

// removeRoute deletes a route of an API and tells whether it is gone. A route
// that may be that of this API but cannot be proven to be is left alone, and
// the reason says so.
func (r *reconciler) removeRoute(ctx context.Context, api *v1alpha1.Api, name string) (bool, *v1alpha1.Reason, error) {
	var route gatewayv1.HTTPRoute
	exists, err := r.find(ctx, name, &route)
	if err != nil || !exists {
		return err == nil, nil, err
	}
	if !ownsRoute(api, &route) {
		// A route of others under the name says nothing about this API, unless
		// it looks like one of Varco that lost its owner, as after a deletion
		// that orphans: it may still answer.
		if !looksGenerated(&route) {
			return true, nil, nil
		}
		return false, because(v1alpha1.ReasonInvalidResource, "",
			"The HTTPRoute %s/%s looks like one of Varco but nothing proves it was created for this API, "+
				"and it may still answer: Varco leaves it as it is. Delete it to finish.",
			route.Namespace, route.Name), nil
	}
	if !route.DeletionTimestamp.IsZero() {
		return false, nil, nil
	}
	if err := r.delete(ctx, &route); err != nil {
		return false, nil, fmt.Errorf("delete the HTTPRoute %s/%s: %w", route.Namespace, route.Name, err)
	}
	r.options.Logger.InfoContext(ctx, "route deleted", "api", api.Name, "name", route.Name)
	exists, err = r.find(ctx, name, &route)
	return err == nil && !exists, nil, err
}

// removeGenerated deletes what a driver generated for a route of an API, or
// for every route if route is empty, in the order the driver declared: a
// resource only once nothing that cites it is left, so that a policy never
// points at Keys that are gone. It tells whether any of it is still there. The
// route is gone: nothing needs it.
func (r *reconciler) removeGenerated(ctx context.Context, api *v1alpha1.Api, route string) (bool, error) {
	existing, err := r.listGenerated(ctx, r.generatedKinds())
	if err != nil {
		return false, err
	}
	var owned []*unstructured.Unstructured
	for _, o := range existing {
		if ownsGenerated(api, o, ofRoute) && (route == "" || routeOf(api, o) == route) {
			owned = append(owned, o)
		}
	}
	for _, layer := range inDeletionOrder(owned) {
		pending := false
		for _, o := range layer {
			if err := r.deleteGenerated(ctx, api, o); err != nil {
				return false, err
			}
			gone, err := r.gone(ctx, o)
			if err != nil {
				return false, err
			}
			pending = pending || !gone
		}
		// What these cite is deleted once they are gone, not before.
		if pending {
			return true, nil
		}
	}
	return false, nil
}

// gone tells whether the object that was read is no longer in the cluster.
func (r *reconciler) gone(ctx context.Context, o *unstructured.Unstructured) (bool, error) {
	var now unstructured.Unstructured
	now.SetGroupVersionKind(o.GroupVersionKind())
	switch err := r.cluster.Get(ctx, client.ObjectKeyFromObject(o), &now); {
	case apierrors.IsNotFound(err):
		return true, nil
	case err != nil:
		return false, fmt.Errorf("read the %s %s/%s: %w", o.GetKind(), o.GetNamespace(), o.GetName(), err)
	}
	return now.GetUID() != o.GetUID(), nil
}

// delete removes the object that was read: not one that changed or took its
// place meanwhile.
func (r *reconciler) delete(ctx context.Context, o client.Object) error {
	uid, version := o.GetUID(), o.GetResourceVersion()
	return client.IgnoreNotFound(r.cluster.Delete(ctx, o,
		client.Preconditions{UID: &uid, ResourceVersion: &version}))
}

// releaseHosts deletes the ListenerSets this API owns that nothing needs any
// more, so that Varco does not go on holding a host, and the reservations made
// for them. One is needed while a route is attached to it, even one being
// deleted, or while the deployed exposure of an Api names its host, even one in
// error: giving the host back could let routes of others answer on its address.
// The ListenerSet goes first, so that nothing is left on the host that a
// missing reservation could expose; the reservation is deleted after it, and
// also when the ListenerSet is already gone. It tells whether a deletion is
// still going on.
func (r *reconciler) releaseHosts(ctx context.Context, api *v1alpha1.Api) (bool, error) {
	var sets gatewayv1.ListenerSetList
	if err := r.cluster.List(ctx, &sets, client.InNamespace(r.options.Namespace)); err != nil {
		return false, fmt.Errorf("list the ListenerSets: %w", err)
	}
	// The host of the API itself is needed: leaving it out spares further reads.
	current, _ := listenerSetOf(api)
	reservations, common, err := r.sharedOf(ctx, api)
	if err != nil {
		return false, err
	}
	candidates := map[string]*gatewayv1.ListenerSet{}
	for i := range sets.Items {
		ls := &sets.Items[i]
		if ls.Name != current && slices.ContainsFunc(ls.OwnerReferences, func(ref metav1.OwnerReference) bool { return ref.UID == api.UID }) {
			candidates[ls.Name] = ls
		}
	}
	for name := range reservations {
		if _, found := candidates[name]; !found && name != current {
			candidates[name] = nil
		}
	}
	if len(candidates) == 0 {
		return r.releaseGateways(ctx, api, common)
	}
	apis, err := r.apis(ctx)
	if err != nil {
		return false, err
	}
	var routes gatewayv1.HTTPRouteList
	if err := r.cluster.List(ctx, &routes, client.InNamespace(r.options.Namespace)); err != nil {
		return false, fmt.Errorf("list the routes: %w", err)
	}

	pending := false
	for _, name := range slices.Sorted(maps.Keys(candidates)) {
		named := slices.ContainsFunc(apis, func(a v1alpha1.Api) bool {
			other, ok := listenerSetOf(&a)
			return ok && other == name
		})
		attached := slices.ContainsFunc(routes.Items, func(route gatewayv1.HTTPRoute) bool {
			// The route that holds the host goes with it.
			return !holdsHost(&route) && slices.ContainsFunc(route.Spec.ParentRefs, func(ref gatewayv1.ParentReference) bool {
				return refersTo(ref, route.Namespace, name)
			})
		})
		if named || attached {
			continue
		}
		if ls := candidates[name]; ls != nil {
			if ls.DeletionTimestamp.IsZero() {
				if err := r.delete(ctx, ls); err != nil {
					return false, fmt.Errorf("delete the ListenerSet %s/%s: %w", ls.Namespace, ls.Name, err)
				}
				r.options.Logger.InfoContext(ctx, "listener set deleted", "api", api.Name, "name", ls.Name)
			}
			var left gatewayv1.ListenerSet
			exists, err := r.find(ctx, name, &left)
			if err != nil {
				return false, err
			}
			if exists {
				pending = true
				continue
			}
		}
		for _, o := range reservations[name] {
			if err := r.deleteGenerated(ctx, api, o); err != nil {
				return false, err
			}
			gone, err := r.gone(ctx, o)
			if err != nil {
				return false, err
			}
			pending = pending || !gone
		}
	}
	if pending {
		return true, nil
	}
	return r.releaseGateways(ctx, api, common)
}

// releaseGateways deletes what the Protected APIs of a Gateway share, once no host
// of Varco is left there and no deployed Api names the Gateway. common is what this
// Api owns of it. It tells whether a deletion is still going on.
func (r *reconciler) releaseGateways(ctx context.Context, api *v1alpha1.Api, common []*unstructured.Unstructured) (bool, error) {
	// The Gateway of the API itself is needed: leaving it out spares further reads.
	current := ""
	if _, deployed := listenerSetOf(api); deployed {
		current = gatewayOf(*api.Spec.Deployed.Address.Gateway)
	}
	common = slices.DeleteFunc(common, func(o *unstructured.Unstructured) bool {
		return o.GetAnnotations()[GatewayAnnotation] == current
	})
	if len(common) == 0 {
		return false, nil
	}
	needed := map[string]bool{}
	apis, err := r.apis(ctx)
	if err != nil {
		return false, err
	}
	for i := range apis {
		if _, deployed := listenerSetOf(&apis[i]); deployed {
			needed[gatewayOf(*apis[i].Spec.Deployed.Address.Gateway)] = true
		}
	}
	var sets gatewayv1.ListenerSetList
	if err := r.cluster.List(ctx, &sets, client.InNamespace(r.options.Namespace)); err != nil {
		return false, fmt.Errorf("list the ListenerSets: %w", err)
	}
	for _, ls := range sets.Items {
		if ls.Labels[ManagedByLabel] != ManagedBy {
			continue
		}
		namespace := ls.Namespace
		if ls.Spec.ParentRef.Namespace != nil {
			namespace = string(*ls.Spec.ParentRef.Namespace)
		}
		needed[namespace+"/"+string(ls.Spec.ParentRef.Name)] = true
	}
	pending := false
	for _, o := range common {
		if needed[o.GetAnnotations()[GatewayAnnotation]] {
			continue
		}
		if err := r.deleteGenerated(ctx, api, o); err != nil {
			return false, err
		}
		gone, err := r.gone(ctx, o)
		if err != nil {
			return false, err
		}
		pending = pending || !gone
	}
	return pending, nil
}

// sharedOf returns what drivers generated for the ListenerSets of a host this API
// owns, by ListenerSet, and for its Gateways.
func (r *reconciler) sharedOf(ctx context.Context, api *v1alpha1.Api) (reservations map[string][]*unstructured.Unstructured,
	common []*unstructured.Unstructured, err error) {
	existing, err := r.listGenerated(ctx, r.generatedKinds())
	if err != nil {
		return nil, nil, err
	}
	reservations = map[string][]*unstructured.Unstructured{}
	for _, o := range existing {
		if !slices.ContainsFunc(o.GetOwnerReferences(), func(ref metav1.OwnerReference) bool { return ref.UID == api.UID }) {
			continue
		}
		if name := o.GetAnnotations()[ListenerSetAnnotation]; name != "" && ownsGenerated(api, o, ofHost) {
			reservations[name] = append(reservations[name], o)
		} else if o.GetAnnotations()[GatewayAnnotation] != "" && ownsGenerated(api, o, ofGateway) {
			common = append(common, o)
		}
	}
	return reservations, common, nil
}

func (r *reconciler) apis(ctx context.Context) ([]v1alpha1.Api, error) {
	var list v1alpha1.ApiList
	if err := r.cluster.List(ctx, &list, client.InNamespace(r.options.Namespace)); err != nil {
		return nil, fmt.Errorf("list the APIs: %w", err)
	}
	return list.Items, nil
}

// listenerSetOf returns the name of the ListenerSet of the host an Api is
// deployed on, if it is deployed on one and not being deleted.
func listenerSetOf(api *v1alpha1.Api) (string, bool) {
	e := api.Spec.Deployed
	if !api.DeletionTimestamp.IsZero() || e == nil || e.Address == nil || e.Address.Gateway == nil || e.Address.Host == "" {
		return "", false
	}
	return ListenerSetName(string(e.Address.Gateway.Namespace), e.Address.Gateway.Name, string(e.Address.Host)), true
}

// ahead returns a reason if another API is about to take the address before
// this one: neither has a route there yet, and the other became an owner of the
// ListenerSet of the host first. The order of the owners is kept by the cluster,
// so a restart does not change who comes first. An API in error steps aside.
func (r *reconciler) ahead(ctx context.Context, api *v1alpha1.Api, want *desired,
	ls *gatewayv1.ListenerSet) (*v1alpha1.Reason, error) {
	apis, err := r.apis(ctx)
	if err != nil {
		return nil, err
	}
	for _, ref := range ls.OwnerReferences {
		if ref.UID == api.UID {
			break
		}
		i := slices.IndexFunc(apis, func(a v1alpha1.Api) bool { return a.UID == ref.UID })
		if i < 0 {
			continue
		}
		other := &apis[i]
		name, ok := listenerSetOf(other)
		if !ok || name != ls.Name || !samePrefix(string(other.Spec.Deployed.Address.PathPrefix), want.pathPrefix) {
			continue
		}
		if other.Status.ObservedGeneration == other.Generation && other.Status.State == v1alpha1.ApiStateError {
			continue
		}
		// With a route of its own it is there already; without one, it is about to
		// be, unless a route of others sits under its name.
		var first gatewayv1.HTTPRoute
		exists, err := r.find(ctx, RouteName(other.Name), &first)
		if err != nil {
			return nil, err
		}
		if exists && !ownsRoute(other, &first) {
			if owned, err := r.ownedRoutes(ctx, other); err != nil || len(owned) == 0 {
				if err != nil {
					return nil, err
				}
				continue
			}
		}
		return because(v1alpha1.ReasonAddressConflict, "address.pathPrefix",
			"The API %s was deployed first on %s%s on this Gateway.", other.Name, want.host, want.pathPrefix), nil
	}
	return nil, nil
}
