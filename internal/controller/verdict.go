// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"fmt"
	"slices"
	"time"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
)

// outcome is a state of an API with its reason.
type outcome struct {
	state  v1alpha1.ApiState
	reason *v1alpha1.Reason
	// settled is set for a Protected API that is ready and whose resources have
	// been left alone long enough for the Gateway to apply them: a change of
	// Keys has taken effect. While an API moves it is also set for a Public one,
	// which is what lets the previous address go.
	settled bool
	// after, when set, is how soon the API is looked at again.
	after time.Duration
	// previous is the address of the version that still answers while a deploy
	// that changed gateway, host or path prefix is prepared. Nil when none does.
	previous *v1alpha1.Address
}

func failed(reason *v1alpha1.Reason) outcome {
	return outcome{state: v1alpha1.ApiStateError, reason: reason}
}

func waiting(message string, conditions ...v1alpha1.ClusterCondition) outcome {
	return outcome{state: v1alpha1.ApiStateWaiting, reason: &v1alpha1.Reason{
		Code: v1alpha1.ReasonWaitingForController, Message: message, Conditions: conditions,
	}}
}

var ready = outcome{state: v1alpha1.ApiStateReady}

// resource reads the conditions of a generated resource. A condition written
// about an older generation says nothing about the resource as it is now.
type resource struct {
	kind       string
	object     metav1.Object
	conditions []metav1.Condition
}

// current returns the condition of a type, if it is about this generation.
func (r resource) current(kind string) (metav1.Condition, bool) {
	c := meta.FindStatusCondition(r.conditions, kind)
	if c == nil || c.ObservedGeneration != r.object.GetGeneration() {
		return metav1.Condition{}, false
	}
	return *c, true
}

func (r resource) is(kind string, status metav1.ConditionStatus) (metav1.Condition, bool) {
	c, ok := r.current(kind)
	return c, ok && c.Status == status
}

func (r resource) detail(c metav1.Condition) v1alpha1.ClusterCondition {
	return v1alpha1.ClusterCondition{
		Kind: r.kind, Namespace: r.object.GetNamespace(), Name: r.object.GetName(),
		Type: c.Type, Status: string(c.Status), Reason: c.Reason, Message: c.Message,
	}
}

func (r resource) rejected(c metav1.Condition, code v1alpha1.ReasonCode, field, message string) outcome {
	reason := because(code, field, "%s", message)
	reason.Conditions = []v1alpha1.ClusterCondition{r.detail(c)}
	return failed(reason)
}

// listenerSetVerdict tells whether routes may be written on a ListenerSet, in
// which case the outcome is nil, and whether it is programmed as well.
func listenerSetVerdict(ls *gatewayv1.ListenerSet, secret string) (refusal *outcome, programmed bool) {
	set := resource{kind: listenerSetKind, object: ls, conditions: ls.Status.Conditions}
	refuse := func(o outcome) (*outcome, bool) { return &o, false }

	for _, entry := range ls.Status.Listeners {
		if entry.Name != listenerName {
			continue
		}
		listener := resource{kind: listenerSetKind, object: ls, conditions: entry.Conditions}
		if c, ok := listener.is(string(gatewayv1.ListenerEntryConditionConflicted), metav1.ConditionTrue); ok {
			return refuse(listener.rejected(c, v1alpha1.ReasonHostInUse, fieldHost,
				"Another listener of the Gateway already serves the host."))
		}
		// The Gateway cannot read the certificate: the Secret is missing, or holds
		// no certificate and key that go together. Nothing is taken away: the
		// route and its policy stay, and the API is back when the Secret is.
		if c, ok := listener.is(string(gatewayv1.ListenerEntryConditionResolvedRefs), metav1.ConditionFalse); ok &&
			gatewayv1.ListenerConditionReason(c.Reason) == gatewayv1.ListenerReasonInvalidCertificateRef {
			return refuse(listener.rejected(c, v1alpha1.ReasonCertificateInvalid, fieldHost, fmt.Sprintf(
				"The Gateway cannot use the certificate in the Secret %s of the namespace of Varco: it is missing, expired, "+
					"or it is not a certificate with the key that goes with it. Create or correct the Secret; "+
					"the APIs of this host keep their routes and policies, and are ready again by themselves.", secret)))
		}
		if c, ok := listener.is(string(gatewayv1.ListenerEntryConditionAccepted), metav1.ConditionFalse); ok {
			return refuse(listener.rejected(c, v1alpha1.ReasonInvalidResource, fieldHost,
				"The Gateway does not accept the listener of the host."))
		}
	}

	accepted, ok := set.current(string(gatewayv1.ListenerSetConditionAccepted))
	switch {
	case !ok || accepted.Status == metav1.ConditionUnknown:
		return refuse(waiting("Waiting for the Gateway to accept the ListenerSet of the host."))
	case accepted.Status == metav1.ConditionFalse:
		switch gatewayv1.ListenerSetConditionReason(accepted.Reason) {
		case gatewayv1.ListenerSetReasonNotAllowed, gatewayv1.ListenerSetReasonParentNotAccepted:
			return refuse(set.rejected(accepted, v1alpha1.ReasonGatewayUnavailable, fieldGateway,
				"The Gateway does not allow the ListenerSet of the host."))
		}
		return refuse(set.rejected(accepted, v1alpha1.ReasonInvalidResource, fieldHost,
			"The Gateway does not accept the ListenerSet of the host."))
	}
	_, programmed = set.is(string(gatewayv1.ListenerSetConditionProgrammed), metav1.ConditionTrue)
	return nil, programmed
}

// routeVerdict translates what the implementation of the Gateway says about a
// route on its ListenerSet.
func routeVerdict(route *gatewayv1.HTTPRoute, listenerSet string, controller gatewayv1.GatewayController) outcome {
	pending := "Waiting for the Gateway to accept the route."
	judged := false
	for _, parent := range route.Status.Parents {
		if parent.ControllerName != controller || !refersTo(parent.ParentRef, route.Namespace, listenerSet) {
			continue
		}
		r := resource{kind: "HTTPRoute", object: route, conditions: parent.Conditions}
		if c, ok := r.is(string(gatewayv1.RouteConditionResolvedRefs), metav1.ConditionFalse); ok {
			return unresolved(r, c)
		}
		if c, ok := r.is(string(gatewayv1.RouteConditionAccepted), metav1.ConditionFalse); ok {
			return r.rejected(c, v1alpha1.ReasonInvalidResource, "", "The Gateway does not accept the route.")
		}
		if c, ok := r.is(string(gatewayv1.RouteConditionPartiallyInvalid), metav1.ConditionTrue); ok {
			return r.rejected(c, v1alpha1.ReasonInvalidResource, "", "The Gateway applies only part of the route.")
		}
		good := !slices.ContainsFunc(
			[]gatewayv1.RouteConditionType{gatewayv1.RouteConditionAccepted, gatewayv1.RouteConditionResolvedRefs},
			func(kind gatewayv1.RouteConditionType) bool {
				_, ok := r.is(string(kind), metav1.ConditionTrue)
				return !ok
			})
		if !good {
			return waiting(pending)
		}
		judged = true
	}
	if !judged {
		return waiting(pending)
	}
	return ready
}

func unresolved(r resource, c metav1.Condition) outcome {
	switch gatewayv1.RouteConditionReason(c.Reason) {
	case gatewayv1.RouteReasonBackendNotFound:
		return r.rejected(c, v1alpha1.ReasonBackendNotFound, "backend.service.name",
			"The Gateway does not find the backend.")
	case gatewayv1.RouteReasonRefNotPermitted:
		return r.rejected(c, v1alpha1.ReasonReferenceGrantMissing, "backend.service.namespace",
			"No ReferenceGrant lets the route reach the backend in its namespace.")
	}
	return r.rejected(c, v1alpha1.ReasonInvalidResource, "backend", "The Gateway cannot use the backend.")
}
