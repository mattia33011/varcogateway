// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"
	"slices"
	"sync"
	"time"

	"k8s.io/client-go/util/workqueue"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/priorityqueue"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
)

// The queue of controller-runtime gives the highest priority first: what is there when
// the controller starts has a negative one, and a change has zero.
const (
	usualPriority   = 0
	revokedPriority = 100
)

// revokedFirst lets the APIs that may still accept what was revoked pass in front of the
// others: a Key revoked, expired or deleted, a Consumer deleted, an Access removed. It
// changes nothing else: one API is still looked at at a time.
type revokedFirst struct {
	apis client.Reader
	now  func() time.Time

	mu sync.Mutex
	// asked are the APIs that were put in front and not looked at since.
	asked map[reconcile.Request]struct{}
}

func newRevokedFirst(apis client.Reader, now func() time.Time) *revokedFirst {
	return &revokedFirst{apis: apis, now: now, asked: map[reconcile.Request]struct{}{}}
}

// keys puts in front the APIs of a Key when it is revoked or expires. When the
// controller starts these are the Keys that no round has finished with.
func (f *revokedFirst) keys() handler.EventHandler {
	leaving := func(key *v1alpha1.Key) bool {
		if !key.DeletionTimestamp.IsZero() {
			return hasFinalizer(key, KeyFinalizer)
		}
		return key.Expired(f.now()) && key.Status.State != v1alpha1.KeyStateExpired
	}
	return watching(f, func(ctx context.Context, before, key *v1alpha1.Key) []reconcile.Request {
		switch {
		case !leaving(key):
			return nil
		case before == nil, before.DeletionTimestamp.IsZero() && !key.DeletionTimestamp.IsZero():
		// The controller of Keys writes it the moment a Key expires.
		case before.Status.State != v1alpha1.KeyStateRevoking && key.Status.State == v1alpha1.KeyStateRevoking && key.DeletionTimestamp.IsZero():
		default:
			return nil
		}
		return f.naming(ctx, key, key.Spec.ConsumerName)
	})
}

// consumers puts in front the APIs of a Consumer when it is deleted.
func (f *revokedFirst) consumers() handler.EventHandler {
	return watching(f, func(ctx context.Context, before, consumer *v1alpha1.Consumer) []reconcile.Request {
		if consumer.DeletionTimestamp.IsZero() || before != nil && !before.DeletionTimestamp.IsZero() {
			return nil
		}
		return f.naming(ctx, consumer, v1alpha1.ConsumerName(consumer.Name))
	})
}

// accesses puts in front an API when an Access is taken out of it.
func (f *revokedFirst) accesses() handler.EventHandler {
	return watching(f, func(_ context.Context, before, api *v1alpha1.Api) []reconcile.Request {
		var had []v1alpha1.ConsumerName
		if before == nil {
			had = namedBy(api)
		} else {
			for _, a := range before.Spec.Access {
				had = append(had, a.ConsumerName)
			}
		}
		for _, a := range api.Spec.Access {
			had = slices.DeleteFunc(had, func(name v1alpha1.ConsumerName) bool { return name == a.ConsumerName })
		}
		if len(had) == 0 || api.Spec.Deployed == nil {
			return nil
		}
		return []reconcile.Request{{NamespacedName: client.ObjectKeyFromObject(api)}}
	})
}

// naming are the deployed APIs that name a Consumer.
func (f *revokedFirst) naming(ctx context.Context, o client.Object, consumer v1alpha1.ConsumerName) []reconcile.Request {
	var apis v1alpha1.ApiList
	if err := f.apis.List(ctx, &apis, client.InNamespace(o.GetNamespace())); err != nil {
		return nil // they are looked at in their turn
	}
	var requests []reconcile.Request
	for i := range apis.Items {
		if api := &apis.Items[i]; api.Spec.Deployed != nil && slices.Contains(namedBy(api), consumer) {
			requests = append(requests, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(api)})
		}
	}
	return requests
}

// watching puts in front what concerned returns for an object that is there or that
// changed; before is nil for one that was not known.
func watching[T client.Object](f *revokedFirst, concerned func(ctx context.Context, before, now T) []reconcile.Request) handler.EventHandler {
	type queue = workqueue.TypedRateLimitingInterface[reconcile.Request]
	return handler.Funcs{
		CreateFunc: func(ctx context.Context, e event.CreateEvent, q queue) {
			var none T
			if o, ok := e.Object.(T); ok {
				f.ask(q, concerned(ctx, none, o))
			}
		},
		UpdateFunc: func(ctx context.Context, e event.UpdateEvent, q queue) {
			before, ok := e.ObjectOld.(T)
			if o, is := e.ObjectNew.(T); ok && is {
				f.ask(q, concerned(ctx, before, o))
			}
		},
	}
}

func (f *revokedFirst) ask(q workqueue.TypedRateLimitingInterface[reconcile.Request], requests []reconcile.Request) {
	first, ok := q.(priorityqueue.PriorityQueue[reconcile.Request])
	if !ok || len(requests) == 0 {
		return // the other watches put them in the queue
	}
	f.mu.Lock()
	for _, request := range requests {
		f.asked[request] = struct{}{}
	}
	f.mu.Unlock()
	first.AddWithOpts(priorityqueue.AddOpts{Priority: new(revokedPriority)}, requests...)
}

// once gives an API that was put in front its usual place back after a complete round:
// the queue would keep it in front for ever, before the others. A round that failed, that
// lost a race or that came too early did not write the Keys, and is repeated in front,
// after a wait that leaves room for the others.
func (f *revokedFirst) once(inner reconcile.Reconciler) reconcile.Reconciler {
	return reconcile.Func(func(ctx context.Context, request reconcile.Request) (reconcile.Result, error) {
		f.mu.Lock()
		_, asked := f.asked[request]
		// Before the round: what is revoked during it puts the API in front again.
		delete(f.asked, request)
		f.mu.Unlock()
		result, err := inner.Reconcile(ctx, request)
		switch {
		case !asked:
		case err != nil || result.RequeueAfter == lostRace || result.RequeueAfter == notChecked:
			f.mu.Lock()
			f.asked[request] = struct{}{}
			f.mu.Unlock()
		default:
			result.Priority = new(usualPriority)
		}
		return result, err
	})
}
