// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"
	"fmt"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	ctrloptions "sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
)

// The guard is the fast way to take a route away. A policy of others that opens
// a Protected API is judged in the round of the API, which reads the cluster,
// and the round waits for the one that runs before it: one API after another,
// each with the reads of a whole deploy. Measured on k3d, a round of 1 to 2
// seconds under load made a route answer requests without a Key for up to 800
// ms, where an idle one needs a few tens of milliseconds.
//
// The guard has a queue of its own and does one thing: when a resource that can
// prevail over what a driver generates appears or changes, it looks at every
// API that is not Public, from what the watches already hold (no request to
// the cluster to read), and deletes the route that serves the address of an API
// for which the driver reports a conflict. It writes nothing else and says
// nothing about the API: the round does that, finds the route gone and the
// conflict, and reports foreignPolicy as before. A route the guard takes away
// for a conflict that the round would not find (a cache that is a moment
// behind) is written again by the round.
//
// It cannot make the round wrong: the round decides again, from the cluster,
// before it writes a route. What it cannot close is the time a round that
// started before the policy existed takes to finish and write the route again;
// that round is followed by the one the event queued, which takes it away.

// GuardKey is the only request of the guard: every event asks for the same
// pass, so that a burst of events is one pass.
var GuardKey = types.NamespacedName{Name: "rivals"}

// cachedReads reads from the watches and writes to the cluster.
type cachedReads struct {
	client.Client
	reader client.Reader
}

func (c cachedReads) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	return c.reader.Get(ctx, key, obj, opts...)
}

func (c cachedReads) List(ctx context.Context, list client.ObjectList, opts ...client.ListOption) error {
	return c.reader.List(ctx, list, opts...)
}

type guard struct {
	r *reconciler
}

// NewGuard returns the reconciler of the guard. reader is where it reads the
// Apis, the routes and the resources of others from: the watches, so that a
// pass asks the cluster for nothing; cluster is where it deletes a route.
func NewGuard(reader client.Reader, cluster client.Client, o Options) reconcile.Reconciler {
	return &guard{r: &reconciler{cluster: cachedReads{Client: cluster, reader: reader}, options: withLogger(o)}}
}

// setUpGuard starts the guard on the kinds that can prevail. It does nothing
// when there are none.
func setUpGuard(manager ctrl.Manager, uncached client.Client, o Options, kinds []*unstructured.Unstructured) error {
	if len(kinds) == 0 {
		return nil
	}
	one := ctrl.NewControllerManagedBy(manager).Named("guard")
	every := handler.EnqueueRequestsFromMapFunc(func(context.Context, client.Object) []reconcile.Request {
		return []reconcile.Request{{NamespacedName: GuardKey}}
	})
	for i := range kinds {
		one = one.Watches(kinds[i], every)
	}
	if err := one.WithOptions(ctrloptions.Options{MaxConcurrentReconciles: 1}).
		Complete(NewGuard(manager.GetCache(), uncached, o)); err != nil {
		return fmt.Errorf("set up the guard: %w", err)
	}
	return nil
}

// Reconcile is one pass over the APIs.
func (g *guard) Reconcile(ctx context.Context, _ reconcile.Request) (reconcile.Result, error) {
	var apis v1alpha1.ApiList
	if err := g.r.cluster.List(ctx, &apis, client.InNamespace(g.r.options.Namespace)); err != nil {
		return reconcile.Result{}, err
	}
	var failed error
	for i := range apis.Items {
		api := &apis.Items[i]
		if e := api.Spec.Deployed; e == nil || e.Protection == v1alpha1.ProtectionPublic || !api.DeletionTimestamp.IsZero() {
			continue
		}
		if err := g.check(ctx, api); err != nil && failed == nil {
			failed = err
		}
	}
	return reconcile.Result{}, failed
}

// check takes away the routes of an API that a policy of others prevails over.
func (g *guard) check(ctx context.Context, api *v1alpha1.Api) error {
	want, refused := g.r.plan(api)
	if refused != nil {
		return nil // the round says why, and takes the route away if need be
	}
	for _, name := range routeNames(api.Name) {
		var route gatewayv1.HTTPRoute
		exists, err := g.r.find(ctx, name, &route)
		if err != nil {
			return err
		}
		if !exists || !ownsRoute(api, &route) || !route.DeletionTimestamp.IsZero() ||
			!claims(&route, want.listenerSet.Name, want.pathPrefix) {
			continue
		}
		want.route.Name = name
		reason, err := g.r.foreignPolicy(ctx, api, want)
		if err != nil || reason == nil {
			if err != nil {
				return err
			}
			continue
		}
		// The write goes to the cluster, for this route and no other of the name:
		// the version that was read may be a moment old.
		uid := route.UID
		if err := client.IgnoreNotFound(g.r.cluster.Delete(ctx, &route, client.Preconditions{UID: &uid})); err != nil {
			return fmt.Errorf("delete the HTTPRoute %s/%s: %w", route.Namespace, route.Name, err)
		}
		g.r.options.Logger.WarnContext(ctx, "route taken away by the guard: a policy of others prevails", "api", api.Name,
			"name", route.Name, "reason", reason.Code)
	}
	return nil
}
