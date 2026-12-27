// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package envoygateway

import (
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/driver"
	"github.com/mattia33011/varcogateway/internal/driver/keysmap"
)

// noReplica is how Envoy Gateway 1.10.1 says, in the message of a policy it then
// does not accept, that the Service of the verifier has no Pod that is ready. The
// route answers 500 to every request meanwhile.
const noReplica = "ExtAuth: no ready endpoints"

// Status translates what Envoy Gateway says about a resource. A policy is
// accepted only if every parent that the implementation of the host reports has
// the condition Accepted, about the current generation. The condition Overridden
// is not read: the reservation always is, by the policy of every route.
func (envoyGateway) Status(host driver.Host, observed *unstructured.Unstructured) driver.Status {
	switch observed.GroupVersionKind() {
	case BackendGVK:
		list, _, _ := unstructured.NestedSlice(observed.Object, "status", "conditions")
		if len(list) == 0 {
			// Envoy Gateway judges a Backend only once a route uses it, and the core
			// writes the route after what it refers to: there is nothing to wait for.
			// If Backends are turned off, it is the route that says so.
			return driver.Status{Phase: driver.PhaseAccepted}
		}
		return judge(observed, list)
	case keysmap.GVK:
		// It reports nothing.
		return driver.Status{Phase: driver.PhaseAccepted}
	}
	field := "ancestors"
	if observed.GroupVersionKind() == RouteGVK {
		field = "parents"
	}
	// The common policy is judged for the host that is asked about.
	common := observed.GroupVersionKind() == SecurityPolicyGVK && observed.GetName() == CommonName(host.Gateway)
	result, judged := driver.Status{Phase: driver.PhaseAccepted}, false
	listed, accepted := 0, false
	entries, _, _ := unstructured.NestedSlice(observed.Object, "status", field)
	for _, entry := range entries {
		ancestor, ok := entry.(map[string]any)
		if !ok || ancestor["controllerName"] != string(host.Gateway.ControllerName) {
			continue
		}
		list, _ := ancestor["conditions"].([]any)
		s := judge(observed, list)
		listed++
		accepted = accepted || s.Phase == driver.PhaseAccepted
		if common {
			ref, _ := ancestor["ancestorRef"].(map[string]any)
			if ref["name"] != host.ListenerSet {
				continue
			}
			if conflicted(s) {
				// Of one route of the host, and it does not say which: Conflicts does.
				s = driver.Status{Phase: driver.PhaseAccepted, Conditions: s.Conditions}
			}
		}
		if !judged || worse(s.Phase, result.Phase) {
			result = s
		}
		judged = true
	}
	if common && !judged && listed >= maxAncestors && accepted {
		// A status has no room for more, and those that are not accepted are listed
		// first: this host is not one of them. If it is not known yet, its APIs are
		// not ready until a request without a Key is refused.
		return driver.Status{Phase: driver.PhaseAccepted}
	}
	if !judged {
		return driver.Status{Phase: driver.PhasePending, Message: "Waiting for Envoy Gateway to accept the resource."}
	}
	return result
}

// maxAncestors is how many entries the status of a policy can hold.
const maxAncestors = 16

// conflicted tells whether a policy was refused for another one on the same target.
func conflicted(s driver.Status) bool {
	return len(s.Conditions) == 1 && s.Conditions[0].Status == "False" && s.Conditions[0].Reason == "Conflicted"
}

// judge reads the condition Accepted.
func judge(observed *unstructured.Unstructured, conditions []any) driver.Status {
	for _, entry := range conditions {
		c, ok := entry.(map[string]any)
		if !ok || c["type"] != "Accepted" {
			continue
		}
		text := func(field string) string { s, _ := c[field].(string); return s }
		if generationOf(c) != observed.GetGeneration() {
			break // about an older generation: it says nothing of the resource now
		}
		s := driver.Status{Conditions: []v1alpha1.ClusterCondition{{
			Kind: observed.GetKind(), Namespace: observed.GetNamespace(), Name: observed.GetName(),
			Type: "Accepted", Status: text("status"), Reason: text("reason"), Message: text("message"),
		}}}
		switch {
		case text("status") == "True":
			s.Phase = driver.PhaseAccepted
		case text("status") != "False":
			s.Phase, s.Message = driver.PhasePending, "Waiting for Envoy Gateway to accept the resource."
		case strings.HasPrefix(text("message"), noReplica):
			s.Phase = driver.PhasePending
			s.Message = "The verifier of Varco has no replica that is ready."
			s.Hint = "The verifier of Varco has no replica that is ready, so the Gateway refuses every request, " +
				"even with a valid Key. Look at the Pods of the verifier: it works again by itself."
		case conflicted(s):
			// Another policy is on the target. One of others is a conflict, which the
			// core looks for; the one of Varco that this takes the place of is going.
			s.Phase, s.Message = driver.PhasePending, "Another policy is still applied: "+text("message")
		default:
			s.Phase, s.Message = driver.PhaseRejected, "Envoy Gateway does not accept the resource: "+text("message")
		}
		return s
	}
	return driver.Status{Phase: driver.PhasePending, Message: "Waiting for Envoy Gateway to accept the resource."}
}

func generationOf(condition map[string]any) int64 {
	switch n := condition["observedGeneration"].(type) {
	case int64:
		return n
	case float64:
		return int64(n)
	}
	return 0
}

func worse(a, b driver.Phase) bool {
	rank := map[driver.Phase]int{driver.PhaseAccepted: 0, driver.PhasePending: 1, driver.PhaseRejected: 2}
	return rank[a] > rank[b]
}
