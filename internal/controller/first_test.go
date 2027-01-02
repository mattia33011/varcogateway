// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/priorityqueue"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
)

// listed answers with these APIs.
type listed []v1alpha1.Api

func (l listed) Get(context.Context, client.ObjectKey, client.Object, ...client.GetOption) error {
	return errors.New("not used")
}

func (l listed) List(_ context.Context, into client.ObjectList, _ ...client.ListOption) error {
	into.(*v1alpha1.ApiList).Items = l
	return nil
}

func asRequest(name string) reconcile.Request {
	return reconcile.Request{NamespacedName: client.ObjectKey{Namespace: "ns", Name: name}}
}

// Behind twenty APIs that are waiting for their turn, those that may still accept what is
// revoked are the first, and what is not a revocation puts nothing in front.
func TestWhatIsRevokedPassesInFront(t *testing.T) {
	now := time.Now()
	names := func(names ...v1alpha1.ConsumerName) (all []v1alpha1.Access) {
		for _, name := range names {
			all = append(all, v1alpha1.Access{ConsumerName: name})
		}
		return all
	}
	api := func(name string, status []v1alpha1.AccessStatus, consumers ...v1alpha1.ConsumerName) *v1alpha1.Api {
		return &v1alpha1.Api{ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: name},
			Spec: v1alpha1.ApiSpec{Deployed: &v1alpha1.Exposure{}, Access: names(consumers...)}, Status: v1alpha1.ApiStatus{Access: status}}
	}
	had := []v1alpha1.AccessStatus{{ConsumerName: "shop"}}
	apis := listed{*api("orders", nil, "shop"), *api("removing", had), *api("others", nil, "app")}
	draft := api("draft", nil, "shop")
	draft.Spec.Deployed = nil
	apis = append(apis, *draft)

	key := func(change ...func(*v1alpha1.Key)) *v1alpha1.Key {
		k := &v1alpha1.Key{ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: "k", Finalizers: []string{KeyFinalizer}},
			Spec: v1alpha1.KeySpec{ConsumerName: "shop"}, Status: v1alpha1.KeyStatus{State: v1alpha1.KeyStateActive}}
		for _, c := range change {
			c(k)
		}
		return k
	}
	deleted := func(k *v1alpha1.Key) { k.DeletionTimestamp = &metav1.Time{Time: now} }
	expired := func(k *v1alpha1.Key) { k.Spec.ExpiresAt = &metav1.Time{Time: now.Add(-time.Hour)} }
	state := func(s v1alpha1.KeyState) func(*v1alpha1.Key) { return func(k *v1alpha1.Key) { k.Status.State = s } }
	released := func(k *v1alpha1.Key) { k.Finalizers = nil }
	consumer := &v1alpha1.Consumer{ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: "shop"}}
	leaving := consumer.DeepCopy()
	leaving.DeletionTimestamp = &metav1.Time{Time: now}

	keys, consumers, accesses := (*revokedFirst).keys, (*revokedFirst).consumers, (*revokedFirst).accesses
	both := []string{"orders", "removing"}
	for name, tt := range map[string]struct {
		of         func(*revokedFirst) handler.EventHandler
		before, is client.Object
		want       []string
	}{
		"start, a Key":                    {keys, nil, key(), nil},
		"start, a revoked Key":            {keys, nil, key(deleted), both},
		"start, a Key being revoked":      {keys, nil, key(deleted, state(v1alpha1.KeyStateRevoking)), both},
		"start, an expired Key":           {keys, nil, key(expired), both},
		"start, a Key expired long ago":   {keys, nil, key(expired, state(v1alpha1.KeyStateExpired)), nil},
		"a Key becomes active":            {keys, key(state(v1alpha1.KeyStateWaiting)), key(), nil},
		"a Key is revoked":                {keys, key(), key(deleted), both},
		"a Key that has expired":          {keys, key(expired), key(expired, state(v1alpha1.KeyStateRevoking)), both},
		"told once of a revoked Key":      {keys, key(deleted), key(deleted, state(v1alpha1.KeyStateRevoking)), nil},
		"a revoked Key goes":              {keys, key(deleted), key(deleted, released), nil},
		"an expired Key is settled":       {keys, key(expired, state(v1alpha1.KeyStateRevoking)), key(expired, state(v1alpha1.KeyStateExpired)), nil},
		"start, a Consumer":               {consumers, nil, consumer, nil},
		"start, a deleted Consumer":       {consumers, nil, leaving, both},
		"a Consumer is deleted":           {consumers, consumer, leaving, both},
		"told once of a deleted Consumer": {consumers, leaving, leaving, nil},
		"start, an API":                   {accesses, nil, api("orders", had, "shop"), nil},
		"start, an Access removed":        {accesses, nil, api("removing", had), []string{"removing"}},
		"an Access is removed":            {accesses, api("orders", had, "shop", "app"), api("orders", had, "app"), []string{"orders"}},
		"an Access is added":              {accesses, api("orders", had, "shop"), api("orders", had, "shop", "app"), nil},
		"an Access of a draft is removed": {accesses, draft, &v1alpha1.Api{ObjectMeta: draft.ObjectMeta}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			q := priorityqueue.New[reconcile.Request]("test")
			defer q.ShutDown()
			for i := range 20 {
				// Half are there from the start, and half changed.
				q.AddWithOpts(priorityqueue.AddOpts{Priority: new(handler.LowPriority * (i % 2))}, asRequest(string(rune('a'+i))))
			}
			h := tt.of(newRevokedFirst(apis, func() time.Time { return now }))
			if tt.before == nil {
				h.Create(t.Context(), event.CreateEvent{Object: tt.is, IsInInitialList: true}, q)
			} else {
				h.Update(t.Context(), event.UpdateEvent{ObjectOld: tt.before, ObjectNew: tt.is}, q)
			}
			if got := q.Len(); got != 20+len(tt.want) {
				t.Errorf("%d in the queue, want %d", got, 20+len(tt.want))
			}
			var first []string
			for range tt.want {
				request, _ := q.Get()
				first = append(first, request.Name)
			}
			if slices.Sort(first); !slices.Equal(first, tt.want) {
				t.Errorf("first %v, want %v", first, tt.want)
			}
			if _, priority, _ := q.GetWithPriority(); priority > usualPriority {
				t.Error("something else was put in front")
			}
		})
	}
}

// An API stays in front only until a round has written its Keys: otherwise the queue
// would look at it before the others for ever.
func TestAnAPIDoesNotStayInFront(t *testing.T) {
	q := priorityqueue.New[reconcile.Request]("test")
	defer q.ShutDown()
	f := newRevokedFirst(nil, time.Now)
	var result reconcile.Result
	var failure error
	during := func() {}
	round := func(name string) *int {
		t.Helper()
		got, _ := f.once(reconcile.Func(func(context.Context, reconcile.Request) (reconcile.Result, error) {
			during()
			return result, failure
		})).Reconcile(t.Context(), asRequest(name))
		return got.Priority
	}
	usual := func(p *int) bool { return p != nil && *p == usualPriority }

	result = reconcile.Result{RequeueAfter: resync}
	if round("orders") != nil {
		t.Error("the place of an API that nobody put in front was changed")
	}
	f.ask(q, []reconcile.Request{asRequest("orders")})
	failure = errors.New("no answer")
	if round("orders") != nil {
		t.Error("a round that failed took the API from the front")
	}
	failure = nil
	for _, early := range []time.Duration{lostRace, notChecked} {
		if result.RequeueAfter = early; round("orders") != nil {
			t.Error("a round that wrote nothing took the API from the front")
		}
	}
	result.RequeueAfter = again
	during = func() { f.ask(q, []reconcile.Request{asRequest("orders")}) }
	if !usual(round("orders")) {
		t.Error("the API stays in front after a complete round")
	}
	during = func() {}
	if !usual(round("orders")) {
		t.Error("what was revoked during a round was forgotten")
	}
	if round("orders") != nil {
		t.Error("the API was put in front twice")
	}
}
