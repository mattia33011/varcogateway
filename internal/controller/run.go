// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/go-logr/logr"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/util/workqueue"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/config"
	ctrloptions "sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	"sigs.k8s.io/controller-runtime/pkg/source"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
)

const (
	// DefaultRetry is how soon a controller that could not run is started again.
	DefaultRetry = 10 * time.Second
	// requestTimeout bounds every read and write of a reconciliation.
	requestTimeout = 10 * time.Second
	// syncTimeout bounds the wait for the watches at startup.
	syncTimeout = time.Minute
)

// Run keeps the controller running until ctx is done. A cluster that cannot be
// reached, lacks the definitions or refuses to be watched only delays it: it is
// started again, and the rest of Varco is not concerned. With an election, it
// returns ErrLeaseLost when this replica led and lost the Lease: the process must
// end.
func Run(ctx context.Context, cluster *rest.Config, o Options, retry time.Duration) error {
	if o.Logger == nil {
		o.Logger = slog.New(slog.DiscardHandler)
	}
	if retry <= 0 {
		retry = DefaultRetry
	}
	for ctx.Err() == nil {
		err := runOnce(ctx, cluster, o)
		if ctx.Err() != nil {
			return nil
		}
		if o.Election.isLost() {
			return ErrLeaseLost
		}
		o.Logger.WarnContext(ctx, "controller stopped, starting it again", "after", retry.String(), "error", err)
		select {
		case <-ctx.Done():
		case <-time.After(retry):
		}
	}
	return nil
}

// runOnce builds a manager and runs it. Its watches are those of the panel too, and
// run in every replica; the controllers only in the one that leads.
func runOnce(ctx context.Context, cluster *rest.Config, o Options) error {
	scheme, err := Scheme()
	if err != nil {
		return err
	}
	options := ctrl.Options{
		Scheme: scheme,
		Logger: logr.FromSlogHandler(o.Logger.Handler()),
		// Only the namespace of Varco is watched, and the resources of others
		// that can prevail over what a driver generates, wherever a Gateway is.
		Cache: cache.Options{
			DefaultNamespaces: map[string]cache.Config{o.Namespace: {}},
			ByObject:          rivalCaches(o, serving(cluster, rivalKinds(o))),
		},
		// Nothing listens: Varco has a server of its own.
		Metrics: metricsserver.Options{BindAddress: "0"},
		// The manager is built again after a failure, with the same names.
		Controller: config.Controller{SkipNameValidation: new(true), CacheSyncTimeout: syncTimeout},
	}
	direct := rest.CopyConfig(cluster)
	direct.Timeout = requestTimeout
	// A round reads the cluster without a cache, and the default of 5 requests a
	// second makes it wait: it must not, when a policy of others has to take a
	// route away.
	direct.QPS, direct.Burst = 100, 200
	if err := o.Election.begin(cluster, o.Namespace, &options, direct); err != nil {
		return err
	}
	manager, err := ctrl.NewManager(rest.CopyConfig(cluster), options)
	if err != nil {
		return fmt.Errorf("create the manager: %w", err)
	}
	uncached, err := client.New(direct, client.Options{Scheme: scheme})
	if err != nil {
		return fmt.Errorf("create the client of the cluster: %w", err)
	}

	owners := handler.EnqueueRequestsFromMapFunc(owningAPIs)
	first := newRevokedFirst(manager.GetCache(), (&reconciler{options: o}).now)
	builder := ctrl.NewControllerManagedBy(manager).
		Named("api").
		For(&v1alpha1.Api{}).
		Watches(&gatewayv1.HTTPRoute{}, owners).
		Watches(&gatewayv1.ListenerSet{}, owners).
		// A Key or a Consumer changes who may call the APIs of an Access.
		Watches(&v1alpha1.Key{}, handler.EnqueueRequestsFromMapFunc(protectedAPIs(manager.GetCache()))).
		Watches(&v1alpha1.Consumer{}, handler.EnqueueRequestsFromMapFunc(protectedAPIs(manager.GetCache()))).
		// What takes something away from who calls passes in front of the rest.
		Watches(&v1alpha1.Key{}, first.keys()).
		Watches(&v1alpha1.Consumer{}, first.consumers()).
		Watches(&v1alpha1.Api{}, first.accesses()).
		WatchesRawSource(everyAPI(uncached, o, o.Gateways.Changed))
	if o.Encryption != nil {
		builder = builder.WatchesRawSource(everyAPI(uncached, o, o.Encryption.Changed))
	}
	// What the drivers generate is watched where the cluster serves it. A
	// cluster without the definitions of a driver still runs the others, and
	// the periodic round looks at what is not watched.
	for _, kind := range driverKinds(o) {
		if kind == routeGVK {
			continue // watched already
		}
		if _, err := manager.GetRESTMapper().RESTMapping(kind.GroupKind(), kind.Version); err != nil {
			o.Logger.InfoContext(ctx, "kind not watched: the cluster does not serve it", "kind", kind.String())
			continue
		}
		watched := &unstructured.Unstructured{}
		watched.SetGroupVersionKind(kind)
		if slices.Contains(rivalKinds(o), kind) {
			// A resource of others that appears or changes can open a route: every
			// API that is deployed is looked at at once, so that the window in
			// which it answers is as short as Varco can make it.
			builder = builder.Watches(watched, handler.EnqueueRequestsFromMapFunc(rivalChanged(manager.GetCache())))
			continue
		}
		builder = builder.Watches(watched, owners)
	}
	err = builder.
		// One at a time, or two APIs could take the same address.
		WithOptions(ctrloptions.Options{MaxConcurrentReconciles: 1}).
		Complete(first.once(o.Confirmations.observing(NewReconciler(uncached, o), o.Live)))
	if err != nil {
		return fmt.Errorf("set up the controller: %w", err)
	}
	if err := tellChanges(ctx, manager.GetCache(), o.Live); err != nil {
		return err
	}
	if err := setUpGuard(manager, uncached, o, watchableRivals(manager, o)); err != nil {
		return err
	}
	if err := setUpEncryption(manager, uncached, o); err != nil {
		return err
	}
	if err := setUpAccess(manager, uncached, o); err != nil {
		return err
	}
	if err := setUpRequests(manager, uncached, o); err != nil {
		return err
	}
	return manager.Start(ctx)
}

// driverKinds are the kinds the drivers of the configured Gateways generate.
func driverKinds(o Options) []schema.GroupVersionKind {
	r := &reconciler{options: o}
	return r.generatedKinds()
}

// rivalKinds are the kinds of resources of others that can prevail over what
// the drivers generate.
func rivalKinds(o Options) []schema.GroupVersionKind {
	var kinds []schema.GroupVersionKind
	for _, d := range o.Drivers {
		for _, kind := range d.Rivals() {
			if !slices.Contains(kinds, kind) {
				kinds = append(kinds, kind)
			}
		}
	}
	return kinds
}

// watchableRivals are the kinds of resources of others that the cluster serves.
func watchableRivals(manager ctrl.Manager, o Options) []*unstructured.Unstructured {
	var kinds []*unstructured.Unstructured
	for _, kind := range rivalKinds(o) {
		if _, err := manager.GetRESTMapper().RESTMapping(kind.GroupKind(), kind.Version); err != nil {
			continue
		}
		watched := &unstructured.Unstructured{}
		watched.SetGroupVersionKind(kind)
		kinds = append(kinds, watched)
	}
	return kinds
}

// rivalCaches makes the cache read the rivals in the namespace of every
// Gateway too, as the controller does when it looks for conflicts.
func rivalCaches(o Options, kinds []schema.GroupVersionKind) map[client.Object]cache.ByObject {
	namespaces := map[string]cache.Config{o.Namespace: {}}
	for _, g := range o.Gateways.List() {
		namespaces[g.Namespace] = cache.Config{}
	}
	byObject := map[client.Object]cache.ByObject{}
	for _, kind := range kinds {
		watched := &unstructured.Unstructured{}
		watched.SetGroupVersionKind(kind)
		byObject[watched] = cache.ByObject{Namespaces: namespaces}
	}
	return byObject
}

// serving keeps the kinds the cluster serves: a cache cannot be set up for the
// others, and a Gateway whose kinds are missing is unavailable anyway.
func serving(cluster *rest.Config, kinds []schema.GroupVersionKind) []schema.GroupVersionKind {
	if len(kinds) == 0 {
		return nil
	}
	discovery, err := discovery.NewDiscoveryClientForConfig(rest.CopyConfig(cluster))
	if err != nil {
		return nil
	}
	var served []schema.GroupVersionKind
	for _, kind := range kinds {
		list, err := discovery.ServerResourcesForGroupVersion(kind.GroupVersion().String())
		if err == nil && list != nil && slices.ContainsFunc(list.APIResources, func(r metav1.APIResource) bool { return r.Kind == kind.Kind }) {
			served = append(served, kind)
		}
	}
	return served
}

// rivalChanged are the APIs to look at again when a resource that can prevail
// over those of Varco changes: those of Varco owners are looked at as usual,
// and any other puts every deployed API in doubt.
func rivalChanged(reader client.Reader) handler.MapFunc {
	return func(ctx context.Context, o client.Object) []reconcile.Request {
		if owned := owningAPIs(ctx, o); len(owned) > 0 {
			return owned
		}
		var apis v1alpha1.ApiList
		if err := reader.List(ctx, &apis); err != nil {
			return nil
		}
		var requests []reconcile.Request
		for _, api := range apis.Items {
			if api.Spec.Deployed != nil {
				requests = append(requests, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&api)})
			}
		}
		return requests
	}
}

// protectedAPIs are the APIs to look at again when a Key or a Consumer changes:
// those that are not public. They are read from the cache that tells of changes.
func protectedAPIs(reader client.Reader) handler.MapFunc {
	return func(ctx context.Context, o client.Object) []reconcile.Request {
		var apis v1alpha1.ApiList
		if err := reader.List(ctx, &apis, client.InNamespace(o.GetNamespace())); err != nil {
			return nil
		}
		var requests []reconcile.Request
		for _, api := range apis.Items {
			if e := api.Spec.Deployed; e != nil && e.Protection != v1alpha1.ProtectionPublic {
				requests = append(requests, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&api)})
			}
		}
		return requests
	}
}

// owningAPIs are the APIs to look at again when a generated resource changes.
func owningAPIs(_ context.Context, o client.Object) []reconcile.Request {
	var requests []reconcile.Request
	for _, ref := range o.GetOwnerReferences() {
		if isAPIReference(ref) {
			requests = append(requests, reconcile.Request{
				NamespacedName: types.NamespacedName{Namespace: o.GetNamespace(), Name: ref.Name},
			})
		}
	}
	return requests
}

// everyAPI looks at every API again when something they all depend on changes:
// the availability of a Gateway, or the encryption of the calls to Varco. next
// gives a channel that is closed at the next change.
func everyAPI(cluster client.Reader, o Options, next func() <-chan struct{}) source.Source {
	return source.Func(func(ctx context.Context, queue workqueue.TypedRateLimitingInterface[reconcile.Request]) error {
		changed := next()
		go func() {
			for {
				select {
				case <-ctx.Done():
					return
				case <-changed:
				}
				// Asked before listing, so that no change goes unnoticed.
				changed = next()
				var apis v1alpha1.ApiList
				if err := cluster.List(ctx, &apis, client.InNamespace(o.Namespace)); err != nil {
					// Each API is looked at again anyway.
					o.Logger.WarnContext(ctx, "APIs not listed after a change", "error", err)
					continue
				}
				for _, api := range apis.Items {
					queue.Add(reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&api)})
				}
			}
		}()
		return nil
	})
}

// setUpAccess sets up the controllers of Keys and Consumers, which hold them
// with a finalizer until the Gateways no longer accept them.
func setUpAccess(manager ctrl.Manager, uncached client.Client, o Options) error {
	cache := manager.GetCache()
	one := ctrloptions.Options{MaxConcurrentReconciles: 1}
	err := ctrl.NewControllerManagedBy(manager).
		Named("key").
		For(&v1alpha1.Key{}).
		Watches(&v1alpha1.Consumer{}, handler.EnqueueRequestsFromMapFunc(keysOfConsumer(cache))).
		Watches(&v1alpha1.Api{}, handler.EnqueueRequestsFromMapFunc(keysOfAccess(cache))).
		WithOptions(one).
		Complete(NewKeyReconciler(uncached, o))
	if err != nil {
		return fmt.Errorf("set up the controller of Keys: %w", err)
	}
	err = ctrl.NewControllerManagedBy(manager).
		Named("consumer").
		For(&v1alpha1.Consumer{}).
		Watches(&v1alpha1.Key{}, handler.EnqueueRequestsFromMapFunc(func(_ context.Context, obj client.Object) []reconcile.Request {
			key, ok := obj.(*v1alpha1.Key)
			if !ok {
				return nil
			}
			return []reconcile.Request{{NamespacedName: types.NamespacedName{Namespace: key.Namespace, Name: string(key.Spec.ConsumerName)}}}
		})).
		Watches(&v1alpha1.Api{}, handler.EnqueueRequestsFromMapFunc(consumersOfAccess)).
		WithOptions(one).
		Complete(NewConsumerReconciler(uncached, o))
	if err != nil {
		return fmt.Errorf("set up the controller of Consumers: %w", err)
	}
	return nil
}

// keysOfConsumer are the Keys to look at again when a Consumer changes.
func keysOfConsumer(reader client.Reader) handler.MapFunc {
	return func(ctx context.Context, o client.Object) []reconcile.Request {
		var keys v1alpha1.KeyList
		if err := reader.List(ctx, &keys, client.InNamespace(o.GetNamespace())); err != nil {
			return nil
		}
		var requests []reconcile.Request
		for _, key := range keys.Items {
			if string(key.Spec.ConsumerName) == o.GetName() {
				requests = append(requests, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&key)})
			}
		}
		return requests
	}
}

// keysOfAccess are the Keys to look at again when an API changes: those of the
// Consumers it has, or had, an Access for.
func keysOfAccess(reader client.Reader) handler.MapFunc {
	return func(ctx context.Context, o client.Object) []reconcile.Request {
		api, ok := o.(*v1alpha1.Api)
		if !ok {
			return nil
		}
		named := namedBy(api)
		var keys v1alpha1.KeyList
		if err := reader.List(ctx, &keys, client.InNamespace(o.GetNamespace())); err != nil {
			return nil
		}
		var requests []reconcile.Request
		for _, key := range keys.Items {
			if slices.Contains(named, key.Spec.ConsumerName) {
				requests = append(requests, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&key)})
			}
		}
		return requests
	}
}

// consumersOfAccess are the Consumers to look at again when an API changes.
func consumersOfAccess(_ context.Context, o client.Object) []reconcile.Request {
	api, ok := o.(*v1alpha1.Api)
	if !ok {
		return nil
	}
	var requests []reconcile.Request
	for _, name := range namedBy(api) {
		requests = append(requests, reconcile.Request{NamespacedName: types.NamespacedName{Namespace: o.GetNamespace(), Name: string(name)}})
	}
	return requests
}

// namedBy lists the Consumers an API names in its spec or in its status.
func namedBy(api *v1alpha1.Api) []v1alpha1.ConsumerName {
	var names []v1alpha1.ConsumerName
	for _, a := range api.Spec.Access {
		names = append(names, a.ConsumerName)
	}
	for _, a := range api.Status.Access {
		if !slices.Contains(names, a.ConsumerName) {
			names = append(names, a.ConsumerName)
		}
	}
	return names
}

// setUpRequests sets up the controller of the access requests, which reacts to
// the Apis and the Consumers that an approval or a pending request depends on.
// One reconciliation at a time: two approvals of a name must not race.
func setUpRequests(manager ctrl.Manager, uncached client.Client, o Options) error {
	cache := manager.GetCache()
	err := ctrl.NewControllerManagedBy(manager).
		Named("accessrequest").
		For(&v1alpha1.AccessRequest{}).
		Watches(&v1alpha1.Api{}, handler.EnqueueRequestsFromMapFunc(requestsOfAPI(cache))).
		Watches(&v1alpha1.Consumer{}, handler.EnqueueRequestsFromMapFunc(requestsOfConsumer(cache))).
		WithOptions(ctrloptions.Options{MaxConcurrentReconciles: 1}).
		Complete(NewAccessRequestReconciler(uncached, o))
	if err != nil {
		return fmt.Errorf("set up the controller of access requests: %w", err)
	}
	return nil
}

// waitingForChanges tells whether a request still depends on others: it is
// pending, or approved and not applied. The others are receipts.
func waitingForChanges(req *v1alpha1.AccessRequest) bool {
	d := req.Spec.Decision
	return d == nil || (d.Value == v1alpha1.DecisionApproved && req.Status.State != v1alpha1.RequestStateApproved)
}

// requestsOfAPI are the requests to look at again when an Api changes: those
// that wait for something and name it.
func requestsOfAPI(reader client.Reader) handler.MapFunc {
	return requestsWhere(reader, func(req *v1alpha1.AccessRequest, o client.Object) bool {
		return string(req.Spec.APIName) == o.GetName()
	})
}

// requestsOfConsumer are the requests to look at again when a Consumer changes:
// those that wait for something and ask for its name.
func requestsOfConsumer(reader client.Reader) handler.MapFunc {
	return requestsWhere(reader, func(req *v1alpha1.AccessRequest, o client.Object) bool {
		return string(req.Spec.Application) == o.GetName()
	})
}

func requestsWhere(reader client.Reader, concerns func(*v1alpha1.AccessRequest, client.Object) bool) handler.MapFunc {
	return func(ctx context.Context, o client.Object) []reconcile.Request {
		var list v1alpha1.AccessRequestList
		if err := reader.List(ctx, &list, client.InNamespace(o.GetNamespace())); err != nil {
			return nil
		}
		var requests []reconcile.Request
		for i := range list.Items {
			if req := &list.Items[i]; waitingForChanges(req) && concerns(req, o) {
				requests = append(requests, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(req)})
			}
		}
		return requests
	}
}
