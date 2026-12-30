// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package driver

import (
	"fmt"
	"slices"
	"strings"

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
	// Traffic names the metrics that tell the traffic of a route, nil when the
	// implementation has none that Varco can read.
	Traffic *TrafficMetrics
}

// TrafficMetrics are the metrics of an implementation, as Prometheus holds them.
type TrafficMetrics struct {
	// Requests is a counter, Duration a histogram in seconds, both with these
	// labels: the route and the Gateway as namespace/name, the status, and the
	// reason of the answer.
	Requests, Duration                                 string
	RouteLabel, GatewayLabel, StatusLabel, ReasonLabel string
	// Answered is the reason of what the backend answered itself.
	Answered string
	// RefusedKey are those of a request without a valid Key, an expired one
	// included, and RefusedRateLimit those of one over the limit, when it was
	// answered 429: a Gateway can have the same reason for other refusals.
	RefusedKey       []string
	RefusedRateLimit []string
	// NotReached are those of requests that got no answer from the backend.
	NotReached []string
}

// OverLimit tells whether a request was refused by a rate limit.
func (m *TrafficMetrics) OverLimit(reason, status string) bool {
	return status == "429" && slices.Contains(m.RefusedRateLimit, reason)
}

// BackendFailed tells whether a request ended with an error of the backend: it
// answered a 5xx, or was not reached.
func (m *TrafficMetrics) BackendFailed(reason, status string) bool {
	return slices.Contains(m.NotReached, reason) || reason == m.Answered && strings.HasPrefix(status, "5")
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
