// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

// Package controller keeps the resources of the cluster in step with the Apis of
// Varco. It is the only part of Varco that writes them.
//
// An API is exposed by two resources of the Gateway API, both generated from
// spec.deployed alone and both in the namespace of Varco: a ListenerSet per host
// of a Gateway, shared by the APIs of that host and owned by each, and an
// HTTPRoute per API. The ListenerSet is created first, and the route is written
// only once the ListenerSet is accepted as it is now.
//
// A host given to Varco is dedicated to it, because its ListenerSet takes the
// whole host: before creating one the controller looks for listeners and routes
// of others serving it on the Gateway, and refuses the deploy if there are any.
// Two APIs cannot have the same Gateway, host and path prefix: the later one is
// in error. A backend in another namespace needs a ReferenceGrant, which the
// controller asks for and never writes.
//
// This version deploys APIs over HTTP to a Service, public or protected as the
// driver of the Gateway allows. For anything else it writes nothing and tells
// why: what already answers is left as it is. A route is taken away only when
// spec.deployed is removed, when the Api is deleted, or when the deployed
// exposure asks for protection that cannot be enforced and the route does not
// enforce it already: a protected route in effect stays through a refusal that
// may be temporary, and only the Keys it accepts are brought up to date.
//
// A deploy that changes the Gateway, the host or the path prefix of an API does
// not move its route: the new route and what it needs are written beside the
// old ones, under the other of the two names an API has, and the old ones are
// removed only once the new ones are verified (see versions.go). Until then the
// old address answers, its Keys follow the Consumers, and the status says where
// (previousAddress). A route that stays where it is and only changes protection
// is written policy first towards Protected and route first towards Public, the
// second step waiting for the statuses of the first (see deploy).
//
// What the driver of the Gateway generates beside these resources is written
// by this package too, in a safe order. The host has a reservation, which
// refuses whatever has no policy of its own, and it is written and seen
// accepted before any route of the host. Then, for an API, what its policy
// cites (its Keys), the route, and the policy. A route that lacks its policy
// answers nothing. The Keys are read from the cluster at each round, from the
// Consumers an API gives an Access, and only their hashes are known.
//
// What exposes an API is removed one step at a time, each only once the one
// before is gone: the route, then what the driver generated for it, then the
// ListenerSet of the host if nothing else needs it and the reservation made for
// it. A finalizer keeps a deleted Api until then, so that the garbage collector
// does not decide the order, and the same finalizer of Varco holds every
// generated resource, so that the garbage collector cannot take a policy away
// while its route answers.
//
// Policies of others can undo all this, and Varco never changes or deletes
// them. Before anything is written, and at every round, the driver of the
// Gateway is asked which resources of others prevail over the protection of the
// API, in the namespace of Varco and in that of the Gateway (see
// foreignPolicy). If any does, the route is taken away, nothing is written for
// it, and the API is in error (foreignPolicy) naming the first. Nothing is
// remembered for it: the answer comes from the cluster each round, so a policy
// that is deleted lets the API through again at the next round, and one that
// stays can never be undone by a resync. The controller watches those
// resources, so a policy created while a route answers takes it away within
// one round, not at the next resync; the few milliseconds the Gateway needs to
// apply the policy remain, and were measured in dev/cluster/README.md.
//
// A Protected API is ready only when the statuses are good and a request
// without a key, sent to the probeAddress of its Gateway with the host and path
// of the API, is answered 401 (see protection.go for what each answer does: a
// route that answers without a key is taken away and kept away until the Api
// changes). Keys and Consumers have finalizers: a revoked Key stays, revoking,
// until the Gateway no longer accepts it, and a Consumer stays, deleting, until
// its Keys are gone and no API names it (see revocation.go). While Varco is
// stopped nothing is updated: a Key revoked meanwhile is still accepted, with
// the Keys the Gateway was last given, until Varco runs again.
//
// Nothing is remembered between two reconciliations: everything is read from the
// cluster, without a cache, so that a restart changes nothing. The caches of the
// manager only tell when to look again. The controller does not use the
// database. The only memory is that of Changes, which delays what is waited for
// after a restart and never hastens it.
package controller
