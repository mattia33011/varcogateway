// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/gateways"
)

// NewKeyReconciler returns the reconciler of the Keys: it puts the finalizer on
// each, tells in its status whether the Gateway has it, and lets a deleted one
// go once the Gateway no longer accepts it. The client must read from the API
// server, not from a cache.
func NewKeyReconciler(cluster client.Client, o Options) reconcile.Reconciler {
	return reconcile.Func((&reconciler{cluster: cluster, options: withLogger(o)}).reconcileKey)
}

// NewConsumerReconciler returns the reconciler of the Consumers: it puts the
// finalizer on each, and carries out the deletion of one.
func NewConsumerReconciler(cluster client.Client, o Options) reconcile.Reconciler {
	return reconcile.Func((&reconciler{cluster: cluster, options: withLogger(o)}).reconcileConsumer)
}

func (r *reconciler) reconcileKey(ctx context.Context, request reconcile.Request) (reconcile.Result, error) {
	if request.Namespace != r.options.Namespace {
		return reconcile.Result{}, nil
	}
	var key v1alpha1.Key
	if err := r.cluster.Get(ctx, request.NamespacedName, &key); err != nil {
		return reconcile.Result{}, client.IgnoreNotFound(err)
	}
	if !key.DeletionTimestamp.IsZero() {
		return r.revoke(ctx, &key)
	}
	// Before any Gateway is given the Key: a revocation must always be seen.
	if err := r.setFinalizer(ctx, &key, KeyFinalizer, true); err != nil {
		return reconcile.Result{}, err
	}
	since := key.Status.UseKnownSince
	state, reason, orphan, err := r.stateOfKey(ctx, &key, &since)
	if err != nil {
		return reconcile.Result{}, err
	}
	if err := r.reportKey(ctx, &key, state, reason, since); err != nil {
		return retryOnConflict(err)
	}
	if orphan {
		return r.sweepOrphan(ctx, &key)
	}
	switch {
	case state == v1alpha1.KeyStateExpired:
		// Final: nothing brings it back.
		return reconcile.Result{}, nil
	case state == v1alpha1.KeyStateWaiting || state == v1alpha1.KeyStateRevoking:
		return reconcile.Result{RequeueAfter: again}, nil
	case key.Spec.ExpiresAt != nil:
		// Looked at again the moment it expires, which wakes its APIs up.
		return reconcile.Result{RequeueAfter: max(key.Spec.ExpiresAt.Sub(r.now()), time.Second)}, nil
	}
	return reconcile.Result{}, nil
}

func retryOnConflict(err error) (reconcile.Result, error) {
	if apierrors.IsConflict(err) {
		return reconcile.Result{RequeueAfter: lostRace}, nil
	}
	return reconcile.Result{}, err
}

// stateOfKey tells what a Key is: in error if it cannot be accepted, whatever
// the Gateway does; waiting until every API that gives its Consumer an Access
// has been given it; active after.
//
// It writes in since the day from which the use of the Key is known. The last
// result is true for a Key whose Consumer does not exist.
func (r *reconciler) stateOfKey(ctx context.Context, key *v1alpha1.Key, since *string) (v1alpha1.KeyState, *v1alpha1.Reason, bool, error) {
	var consumer v1alpha1.Consumer
	switch found, err := r.find(ctx, string(key.Spec.ConsumerName), &consumer); {
	case err != nil:
		return "", nil, false, err
	case !found:
		message := "The Consumer %s of this Key does not exist: no API accepts it. Revoke the Key."
		if r.options.OrphanGrace > 0 {
			message = "The Consumer %s of this Key does not exist: no API accepts it. " +
				"If it is not created soon, Varco revokes the Key."
		}
		return v1alpha1.KeyStateError, because(v1alpha1.ReasonInvalidResource, "", message, key.Spec.ConsumerName), true, nil
	case !consumer.DeletionTimestamp.IsZero():
		return v1alpha1.KeyStateError, because(v1alpha1.ReasonInvalidResource, "",
			"The Consumer %s is being deleted: no API accepts this Key any more.", key.Spec.ConsumerName), false, nil
	}
	var keys v1alpha1.KeyList
	if err := r.cluster.List(ctx, &keys, client.InNamespace(r.options.Namespace)); err != nil {
		return "", nil, false, fmt.Errorf("list the Keys: %w", err)
	}
	if other, duplicate := sameHash(key, keys.Items); duplicate {
		return v1alpha1.KeyStateError, because(v1alpha1.ReasonInvalidResource, "",
			"The Key %s has the same hash as this one and is older: only that one is accepted, as a Gateway "+
				"given the same hash twice behaves in an undefined way. Revoke this Key.", other), false, nil
	}
	if !hasFinalizer(key, KeyFinalizer) {
		return v1alpha1.KeyStateWaiting, nil, false, nil
	}
	apis, err := r.accessing(ctx, key.Spec.ConsumerName)
	if err != nil {
		return "", nil, false, err
	}
	if key.Expired(r.now()) {
		// As for a revocation: it is expired only once no Gateway accepts it.
		gone, err := r.settledWithout(ctx, key, apis)
		if err != nil {
			return "", nil, false, err
		}
		if !gone {
			return v1alpha1.KeyStateRevoking, nil, false, nil
		}
		return v1alpha1.KeyStateExpired, nil, false, nil
	}
	if name := string(key.Spec.Environment); name != "" && !slices.ContainsFunc(r.options.Gateways.List(),
		func(g gateways.Gateway) bool { return g.Environment == name }) {
		return v1alpha1.KeyStateError, because(v1alpha1.ReasonInvalidResource, "",
			"The environment %s of this Key is not in the configuration of Varco: no API accepts it.", name), false, nil
	}
	*since = r.useKnownSince(key, apis)
	for i := range apis {
		// Those of another environment never have the Key.
		if e := apis[i].Spec.Deployed; e != nil && !key.Opens(r.environmentOf(e.Address)) {
			continue
		}
		// A Key that works under an Access that works keeps working while the
		// Gateway applies a change of the API, such as another Key added.
		if key.Status.State == v1alpha1.KeyStateActive && wasActive(&apis[i], key.Spec.ConsumerName) {
			continue
		}
		if effective, err := r.inEffect(ctx, &apis[i]); err != nil {
			return "", nil, false, err
		} else if !effective {
			return v1alpha1.KeyStateWaiting, nil, false, nil
		}
	}
	return v1alpha1.KeyStateActive, nil, false, nil
}

// useKnownSince is the first day from which every Gateway that accepts a Key tells
// its use, empty when one of them does not. The first day is that of the round
// that finds it so.
func (r *reconciler) useKnownSince(key *v1alpha1.Key, apis []v1alpha1.Api) string {
	for i := range apis {
		e := apis[i].Spec.Deployed
		if e == nil || e.Address == nil || e.Address.Gateway == nil || e.Protection == v1alpha1.ProtectionPublic ||
			!key.Opens(r.environmentOf(e.Address)) {
			continue
		}
		g, ok := r.options.Gateways.Get(string(e.Address.Gateway.Namespace), e.Address.Gateway.Name)
		if !ok || !g.Capabilities.LastUse {
			return ""
		}
	}
	if key.Status.UseKnownSince != "" {
		return key.Status.UseKnownSince
	}
	return r.now().UTC().Format(time.DateOnly)
}

// settledWithout tells whether every API that may have accepted a Key that has
// expired was brought up to date without it.
func (r *reconciler) settledWithout(ctx context.Context, key *v1alpha1.Key, apis []v1alpha1.Api) (bool, error) {
	if key.Status.State == v1alpha1.KeyStateExpired {
		return true, nil
	}
	for i := range apis {
		if effective, err := r.inEffect(ctx, &apis[i]); err != nil || !effective {
			return false, err
		}
	}
	return true, nil
}

// sweepOrphan revokes a Key whose Consumer does not exist, once it has been
// left so for OrphanGrace: a Consumer deleted before the controller put its
// finalizer on it never deleted the Keys. Nothing can open through such a Key,
// as no API accepts the Keys of a Consumer that is not there. The Key is
// deleted, so it goes through the revocation of any Key, and nothing else is
// touched. The grace is counted from when this process first saw the Key as it
// is now (a change of its status starts it again, and so does a restart, which
// only delays): a Consumer created meanwhile, as when a Key is applied before
// its Consumer, gives the Key back. Without a grace nothing is deleted.
func (r *reconciler) sweepOrphan(ctx context.Context, key *v1alpha1.Key) (reconcile.Result, error) {
	if r.options.OrphanGrace <= 0 {
		return reconcile.Result{}, nil
	}
	if left := r.options.OrphanGrace - time.Since(r.options.Changes.since(key)); left > 0 {
		return reconcile.Result{RequeueAfter: left + lostRace}, nil
	}
	// The Consumer is looked for again, so that one that appeared a moment ago
	// keeps its Key.
	var consumer v1alpha1.Consumer
	if found, err := r.find(ctx, string(key.Spec.ConsumerName), &consumer); err != nil || found {
		return reconcile.Result{}, err
	}
	uid, version := key.UID, key.ResourceVersion
	err := r.cluster.Delete(ctx, key, client.Preconditions{UID: &uid, ResourceVersion: &version})
	if client.IgnoreNotFound(err) != nil {
		return retryOnConflict(err)
	}
	r.options.Logger.InfoContext(ctx, "key of a consumer that does not exist revoked", "key", key.Name, "consumer", key.Spec.ConsumerName)
	return reconcile.Result{}, nil
}

// accessing returns the APIs that have, or had until the Gateway has caught up,
// an Access of a Consumer.
func (r *reconciler) accessing(ctx context.Context, consumer v1alpha1.ConsumerName) ([]v1alpha1.Api, error) {
	apis, err := r.apis(ctx)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(apis, func(api v1alpha1.Api) bool {
		return !slices.ContainsFunc(api.Spec.Access, func(a v1alpha1.Access) bool { return a.ConsumerName == consumer }) &&
			!slices.ContainsFunc(api.Status.Access, func(a v1alpha1.AccessStatus) bool { return a.ConsumerName == consumer })
	}), nil
}

// reportKey writes what was found, and leaves the last use to the verifier: a Key
// that it wrote meanwhile is read again.
func (r *reconciler) reportKey(ctx context.Context, key *v1alpha1.Key, state v1alpha1.KeyState, reason *v1alpha1.Reason, since string) error {
	status := v1alpha1.KeyStatus{State: state, Reason: reason, LastUsedOn: key.Status.LastUsedOn, UseKnownSince: since}
	if equality.Semantic.DeepEqual(key.Status, status) {
		return nil
	}
	key.Status = status
	return client.IgnoreNotFound(r.cluster.Status().Update(ctx, key))
}

// revoke keeps a deleted Key, revoking, until no API accepts it.
func (r *reconciler) revoke(ctx context.Context, key *v1alpha1.Key) (reconcile.Result, error) {
	if !hasFinalizer(key, KeyFinalizer) {
		return reconcile.Result{}, nil
	}
	apis, err := r.accessing(ctx, key.Spec.ConsumerName)
	if err != nil {
		return reconcile.Result{}, err
	}
	gone := true
	for i := range apis {
		effective, err := r.inEffect(ctx, &apis[i])
		if err != nil {
			return reconcile.Result{}, err
		}
		gone = gone && effective
	}
	if !gone {
		if err := r.reportKey(ctx, key, v1alpha1.KeyStateRevoking, nil, key.Status.UseKnownSince); err != nil {
			return retryOnConflict(err)
		}
		return reconcile.Result{RequeueAfter: again}, nil
	}
	if err := r.setFinalizer(ctx, key, KeyFinalizer, false); err != nil {
		return retryOnConflict(err)
	}
	r.options.Logger.InfoContext(ctx, "key revoked", "key", key.Name, "consumer", key.Spec.ConsumerName)
	return reconcile.Result{}, nil
}

func (r *reconciler) reconcileConsumer(ctx context.Context, request reconcile.Request) (reconcile.Result, error) {
	if request.Namespace != r.options.Namespace {
		return reconcile.Result{}, nil
	}
	var consumer v1alpha1.Consumer
	if err := r.cluster.Get(ctx, request.NamespacedName, &consumer); err != nil {
		return reconcile.Result{}, client.IgnoreNotFound(err)
	}
	if consumer.DeletionTimestamp.IsZero() {
		if err := r.setFinalizer(ctx, &consumer, ConsumerFinalizer, true); err != nil {
			return retryOnConflict(err)
		}
		return reconcile.Result{}, nil
	}
	if !hasFinalizer(&consumer, ConsumerFinalizer) {
		return reconcile.Result{}, nil
	}
	pending, err := r.cascade(ctx, &consumer)
	if err != nil {
		return retryOnConflict(err)
	}
	if pending {
		return reconcile.Result{RequeueAfter: again}, nil
	}
	if err := r.setFinalizer(ctx, &consumer, ConsumerFinalizer, false); err != nil {
		return retryOnConflict(err)
	}
	r.options.Logger.InfoContext(ctx, "consumer deleted", "consumer", consumer.Name)
	return reconcile.Result{}, nil
}

// cascade deletes the Keys of a Consumer and takes it out of spec.access of
// every API, and tells whether any of it, or of what follows, is still there:
// a Key that is not gone, or an API that still names the Consumer in its spec or
// in its status. Both are repeated each round, so what appears meanwhile is
// caught. The Consumer was not accepted by any API from the moment it was
// deleted, so the order matters for the cleaning up and not for safety.
func (r *reconciler) cascade(ctx context.Context, consumer *v1alpha1.Consumer) (bool, error) {
	name := v1alpha1.ConsumerName(consumer.Name)
	var keys v1alpha1.KeyList
	if err := r.cluster.List(ctx, &keys, client.InNamespace(r.options.Namespace)); err != nil {
		return false, fmt.Errorf("list the Keys: %w", err)
	}
	pending := false
	var failures []error
	for i := range keys.Items {
		key := &keys.Items[i]
		if key.Spec.ConsumerName != name {
			continue
		}
		pending = true
		if !key.DeletionTimestamp.IsZero() {
			continue
		}
		uid := key.UID
		if err := r.cluster.Delete(ctx, key, client.Preconditions{UID: &uid}); client.IgnoreNotFound(err) != nil {
			failures = append(failures, fmt.Errorf("delete the Key %s: %w", key.Name, err))
		}
	}

	apis, err := r.apis(ctx)
	if err != nil {
		return false, err
	}
	for i := range apis {
		api := &apis[i]
		if slices.ContainsFunc(api.Status.Access, func(a v1alpha1.AccessStatus) bool { return a.ConsumerName == name }) {
			pending = true
		}
		if !slices.ContainsFunc(api.Spec.Access, func(a v1alpha1.Access) bool { return a.ConsumerName == name }) {
			continue
		}
		pending = true
		if err := r.dropAccess(ctx, api, name); err != nil {
			failures = append(failures, err)
		}
	}
	return pending, errors.Join(failures...)
}

// dropAccess takes a Consumer out of spec.access of an API, only if the API is
// still as it was read: the panel and Varco write the same list.
func (r *reconciler) dropAccess(ctx context.Context, api *v1alpha1.Api, consumer v1alpha1.ConsumerName) error {
	before := api.DeepCopy()
	api.Spec.Access = slices.DeleteFunc(api.Spec.Access, func(a v1alpha1.Access) bool { return a.ConsumerName == consumer })
	patch := client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{})
	if err := r.cluster.Patch(ctx, api, patch); client.IgnoreNotFound(err) != nil {
		return fmt.Errorf("take the Consumer %s out of the Access of the API %s: %w", consumer, api.Name, err)
	}
	r.options.Logger.InfoContext(ctx, "access removed with its consumer", "api", api.Name, "consumer", consumer)
	return nil
}
