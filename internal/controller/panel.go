// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"
	"maps"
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
// to say what a fresh read of the cluster shows. It lives in memory: after a restart
// nothing is confirmed until it has been looked at again. With several replicas only
// the one that leads finds anything, and the others learn it: see Share and Learn.
type Confirmations struct {
	now func() time.Time

	mu sync.Mutex
	at map[types.NamespacedName]time.Time
	// learned are those of the replica that leads.
	learned map[types.NamespacedName]time.Time
	// untold has what changed in at since it was last shared.
	untold map[types.NamespacedName]struct{}
}

// NewConfirmations returns an empty record.
func NewConfirmations() *Confirmations { return newConfirmations(time.Now) }

func newConfirmations(now func() time.Time) *Confirmations {
	return &Confirmations{now: now, at: map[types.NamespacedName]time.Time{}, untold: map[types.NamespacedName]struct{}{}}
}

// Share passes on what was confirmed since the last time, with how long ago, and the
// APIs that are gone. What could not be told is told again the next time. The rounds
// of the controller do not wait for it.
func (c *Confirmations) Share(tell func(found map[types.NamespacedName]time.Duration, gone []types.NamespacedName) error) error {
	c.mu.Lock()
	found, gone := map[types.NamespacedName]time.Duration{}, []types.NamespacedName(nil)
	for key := range c.untold {
		if at, ok := c.at[key]; ok {
			found[key] = c.now().Sub(at)
		} else {
			gone = append(gone, key)
		}
	}
	telling := c.untold
	c.untold = map[types.NamespacedName]struct{}{}
	c.mu.Unlock()
	if len(telling) == 0 {
		return nil
	}
	err := tell(found, gone)
	if err != nil {
		c.mu.Lock()
		defer c.mu.Unlock()
		maps.Copy(c.untold, telling)
	}
	return err
}

// Learn takes what the replica that leads has confirmed, with how long ago, in place
// of what was learned before. It tells whether the panel now has something else to
// show.
func (c *Confirmations) Learn(found map[types.NamespacedName]time.Duration) (news bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now, before := c.now(), c.learned
	c.learned = make(map[types.NamespacedName]time.Time, len(found))
	for key, ago := range found {
		c.learned[key] = now.Add(-ago)
		news = news || now.Sub(before[key]) >= ConfirmedFor && ago < ConfirmedFor
	}
	for key, at := range before {
		news = news || now.Sub(at) < ConfirmedFor && now.Sub(c.learned[key]) >= ConfirmedFor
	}
	return news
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
	key, now := types.NamespacedName{Namespace: namespace, Name: name}, c.now()
	return now.Sub(c.at[key]) < ConfirmedFor || now.Sub(c.learned[key]) < ConfirmedFor
}

// Found records that the status of an API was true at a moment.
func (c *Confirmations) Found(api types.NamespacedName, at time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at[api] = at
	c.untold[api] = struct{}{}
}

// Gone forgets an API.
func (c *Confirmations) Gone(api types.NamespacedName) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.at, api)
	c.untold[api] = struct{}{}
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
		switch result.RequeueAfter {
		case resync, again:
			known := c.Confirmed(request.Namespace, request.Name)
			c.Found(request.NamespacedName, started)
			if !known {
				hub.Changed(live.APIs)
			}
		case 0:
			c.Gone(request.NamespacedName)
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
