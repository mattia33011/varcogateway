// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"
	"sync"
	"time"

	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/live"
)

// What the panel asks the controller. The status of a resource alone cannot
// tell whether somebody still looks after it: a controller that stopped, or
// that cannot read or write the cluster, leaves the last status as it was.

// ConfirmedFor is how long a confirmation of a status holds: two rounds missed,
// and some slack for a slow one.
const ConfirmedFor = 2*resync + 15*time.Second

// Confirmations remembers when the status of each API was last found, or made,
// to say what a fresh read of the cluster shows. It lives in memory, as the
// controller and the panel run in the same single process: after a restart
// nothing is confirmed until it has been looked at again.
type Confirmations struct {
	now func() time.Time

	mu sync.Mutex
	at map[types.NamespacedName]time.Time
}

// NewConfirmations returns an empty record.
func NewConfirmations() *Confirmations { return newConfirmations(time.Now) }

func newConfirmations(now func() time.Time) *Confirmations {
	return &Confirmations{now: now, at: map[types.NamespacedName]time.Time{}}
}

// Confirmed tells whether the status of an API has been confirmed recently
// enough to be trusted, for the generation it says it observed. A nil record
// confirms nothing.
func (c *Confirmations) Confirmed(namespace, name string) bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	at, ok := c.at[types.NamespacedName{Namespace: namespace, Name: name}]
	return ok && c.now().Sub(at) < ConfirmedFor
}

// observing records the rounds of the reconciler that end well. Only a complete
// round asks to be repeated after resync, or after `again` while it waits for the
// Gateway to settle: one that could not read or write the
// cluster returns an error, one that lost a race or came too early asks to be
// repeated sooner. Neither confirms anything. A round about an Api that is gone
// asks for nothing, and forgets it.
// The hub hears of a status that was not confirmed before the round: until then
// the panel shows that it is not known, and nothing in the cluster changes.
func (c *Confirmations) observing(inner reconcile.Reconciler, hub *live.Hub) reconcile.Reconciler {
	if c == nil {
		return inner
	}
	return reconcile.Func(func(ctx context.Context, request reconcile.Request) (reconcile.Result, error) {
		// As old as the oldest thing the round has read.
		started := c.now()
		result, err := inner.Reconcile(ctx, request)
		if err != nil {
			return result, err
		}
		known := c.Confirmed(request.Namespace, request.Name)
		c.mu.Lock()
		defer c.mu.Unlock()
		switch result.RequeueAfter {
		case resync, again:
			c.at[request.NamespacedName] = started
			if !known {
				hub.Changed(live.APIs)
			}
		case 0:
			delete(c.at, request.NamespacedName)
		}
		return result, nil
	})
}

// Refusal returns why the controller would not generate the resources of an
// exposure, were it deployed as it is, going by the configuration and the
// Gateways alone; nil if it would try. It reads and writes nothing in the
// cluster.
func Refusal(o Options, api string, e v1alpha1.Exposure) *v1alpha1.Reason {
	r := &reconciler{options: o}
	candidate := &v1alpha1.Api{Spec: v1alpha1.ApiSpec{Draft: e, Deployed: e.DeepCopy()}}
	candidate.Name = api
	_, refused := r.plan(candidate)
	return refused
}
