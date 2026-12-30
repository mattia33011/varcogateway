// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package driver

import (
	"fmt"
	"slices"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
)

// SharedThrottleBody is the body of the 429 of the verifier of Varco, which counts
// for all the replicas of a Gateway together. The Gateway passes it on as it is.
const SharedThrottleBody = "varco: rate limit exceeded"

// Capabilities is what a driver offers beyond Public APIs to a Service. The
// panel hides a missing one and a deploy that needs it is refused.
type Capabilities struct {
	// ProtectedAPIs requires Keys and the "deny all" reservation of a host.
	ProtectedAPIs bool
	// ExternalBackends are backends outside the cluster.
	ExternalBackends bool
	// RateLimitUnits is empty when rate limits are not offered.
	RateLimitUnits []v1alpha1.RateLimitUnit
	// RateLimitPerReplica is true when each proxy replica counts on its own.
	RateLimitPerReplica bool
	// RateLimitShared is true when the verifier of Varco counts for all the replicas
	// together. Each still counts on its own as well, which is all that is left while
	// the verifier or its store does not answer.
	RateLimitShared bool
	// GatewayNamespaceLabel is the label with the namespace of the Gateway on what the
	// implementation makes for it in another namespace, beside the standard one with
	// its name. Empty when it makes nothing elsewhere.
	GatewayNamespaceLabel string
	// CORS tells whether the Gateway can answer the preflight of browsers before
	// it asks for a Key.
	CORS bool
	// Recording tells whether the driver is a Recorder.
	Recording bool
	// RecordingCanStall is true when the proxy sends the copies while the call passes: a
	// recorder that stops reading holds back a large answer, until the cluster kills it.
	RecordingCanStall bool
	// RecordingByPolicy is true when the proxy finds the recorder by its Service, so
	// that a BackendTLSPolicy is what encrypts the copies.
	RecordingByPolicy bool
	// RefusalBody is the body of the 401 the Gateway answers to a request
	// without a Key, empty when it is not known. A route that is open to a
	// backend that answers 401 by itself looks refused to a request that only
	// looks at the status: with this the check also needs the body, which the
	// backend has no reason to copy. A backend that answers exactly this cannot
	// be told from the Gateway.
	RefusalBody string
	// ThrottleBody is the body of the 429 the Gateway answers when a rate limit
	// refuses a request, empty when it is not known. The check of a Protected
	// API takes a 429 for the rate limit, and waits, only if it carries this
	// body: a backend answers 429 as well, and a route that is open to it must
	// not be left in place for that.
	ThrottleBody string
	// UndecidedStatus is the status the Gateway answers to every request while it
	// cannot ask whether a Key is valid, zero when that cannot happen. Only a
	// driver whose routes have a Gate may state it: nothing but the Gateway
	// answers a request without a Key there, so such an answer never comes from
	// the backend of a route that is open, and the route is left in place.
	UndecidedStatus int
	// Service is the Service of Varco that the Gateway sends the Keys to, to ask
	// whether they are valid; empty for one that checks them itself. Nothing is
	// written that calls it before the call can be encrypted.
	Service string
	// LastUse tells whether the verifier of Varco learns which Key every request
	// that is let in has: it then keeps the last day each was used.
	LastUse bool
	// Traffic tells how Prometheus holds the traffic of an API, nil when the
	// implementation has no metrics that Varco can read.
	Traffic func(TrafficScope) Traffic
}

// Missing returns a reason for every setting of the exposure that needs
// something these capabilities do not offer.
func (c Capabilities) Missing(e v1alpha1.Exposure) []v1alpha1.Reason {
	var reasons []v1alpha1.Reason
	add := func(field, message string) {
		reasons = append(reasons, v1alpha1.Reason{
			Code: v1alpha1.ReasonCapabilityUnsupported, Field: field, Message: message,
		})
	}
	// Anything but an explicit choice to be public is protected.
	if e.Protection != v1alpha1.ProtectionPublic && !c.ProtectedAPIs {
		add("protection", "This Gateway does not support protected APIs.")
	}
	if e.Backend != nil && e.Backend.Type == v1alpha1.BackendTypeExternal && !c.ExternalBackends {
		add("backend.type", "This Gateway does not support external backends.")
	}
	switch {
	case e.RateLimit == nil:
	case len(c.RateLimitUnits) == 0:
		add("rateLimit", "This Gateway does not support rate limits.")
	case !slices.Contains(c.RateLimitUnits, e.RateLimit.Unit):
		add("rateLimit.unit", fmt.Sprintf("This Gateway does not support rate limits per %s.", e.RateLimit.Unit))
	}
	if e.CORS != nil && !c.CORS {
		add("cors", "This Gateway does not support CORS settings.")
	}
	return reasons
}
