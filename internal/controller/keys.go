// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/driver"
)

// keysOf returns the Keys that open a Protected API: those of the Consumers it
// gives an Access, that exist. Nothing is remembered: they are read from the
// cluster each time, so a Key revoked or expired, a Consumer deleted or an Access removed
// takes effect at the next round whatever happened before. The value of a Key
// is not known, only its hash.
//
// A Key is accepted only if it holds the finalizer of Varco, so that its
// revocation can never go unseen, and if it is not being deleted. Two Keys with
// the same hash are not both accepted: see held.
//
// The address is the one of the route the Keys are for: while an API moves to a
// Gateway of another environment both answer, each to the Keys of its own.
func (r *reconciler) keysOf(ctx context.Context, api *v1alpha1.Api, address *v1alpha1.Address) ([]driver.Key, error) {
	if len(api.Spec.Access) == 0 {
		return nil, nil
	}
	var consumers v1alpha1.ConsumerList
	if err := r.cluster.List(ctx, &consumers, client.InNamespace(r.options.Namespace)); err != nil {
		return nil, fmt.Errorf("list the Consumers: %w", err)
	}
	var keys v1alpha1.KeyList
	if err := r.cluster.List(ctx, &keys, client.InNamespace(r.options.Namespace)); err != nil {
		return nil, fmt.Errorf("list the Keys: %w", err)
	}
	accepted := held(keys.Items)
	now := r.now()
	environment := r.environmentOf(address)
	var result []driver.Key
	for _, access := range api.Spec.Access {
		if !slices.ContainsFunc(consumers.Items, func(c v1alpha1.Consumer) bool {
			return c.Name == string(access.ConsumerName) && c.DeletionTimestamp.IsZero()
		}) {
			continue
		}
		for _, key := range keys.Items {
			if key.Spec.ConsumerName == access.ConsumerName && accepted[key.Name] && hasFinalizer(&key, KeyFinalizer) &&
				!key.Expired(now) && key.Opens(environment) {
				one := driver.Key{Name: key.Name, Consumer: string(key.Spec.ConsumerName), Hash: key.Spec.Hash}
				if end := key.Spec.ExpiresAt; end != nil {
					one.ExpiresAt = &end.Time
				}
				result = append(result, one)
			}
		}
	}
	return result, nil
}

// environmentOf is the environment of an address: that of its Gateway, empty when
// it has none or is not in the configuration, which only the Keys of every
// environment open.
func (r *reconciler) environmentOf(address *v1alpha1.Address) string {
	if address == nil || address.Gateway == nil {
		return ""
	}
	g, _ := r.options.Gateways.Get(string(address.Gateway.Namespace), address.Gateway.Name)
	return g.Environment
}

// held tells which Keys may be accepted at all, by name. The schema does not
// stop two Keys from having the same hash, and a Gateway that is given the same
// hash twice behaves in an undefined way, perhaps taking the wrong Consumer. So
// among the Keys not being deleted that share a hash only the oldest is held,
// by creation time and then by name, which a restart does not change. The
// others are in error until the one before them is revoked. A Key being
// deleted is no longer accepted. An expired Key still counts among them: its
// value must never be accepted again under another name.
func held(keys []v1alpha1.Key) map[string]bool {
	byHash := map[string][]v1alpha1.Key{}
	for _, k := range keys {
		if k.DeletionTimestamp.IsZero() {
			byHash[k.Spec.Hash] = append(byHash[k.Spec.Hash], k)
		}
	}
	accepted := map[string]bool{}
	for _, same := range byHash {
		oldest := slices.MinFunc(same, func(a, b v1alpha1.Key) int {
			if c := a.CreationTimestamp.Compare(b.CreationTimestamp.Time); c != 0 {
				return c
			}
			return cmp.Compare(a.Name, b.Name)
		})
		accepted[oldest.Name] = true
	}
	return accepted
}

// sameHash returns the name of the Key that is held instead of this one, if
// another one with the same hash is.
func sameHash(key *v1alpha1.Key, keys []v1alpha1.Key) (string, bool) {
	accepted := held(keys)
	if accepted[key.Name] {
		return "", false
	}
	for _, other := range keys {
		if other.Name != key.Name && other.DeletionTimestamp.IsZero() && other.Spec.Hash == key.Spec.Hash && accepted[other.Name] {
			return other.Name, true
		}
	}
	return "", false
}
