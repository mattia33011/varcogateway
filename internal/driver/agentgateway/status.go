// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package agentgateway

import (
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/driver"
)

// summary is the name agentgateway gives to the ancestor of a policy that could
// not be attached anywhere: it is not a Gateway.
const summary = "StatusSummary"

// Status translates what agentgateway says about a policy. A policy is accepted
// only if, for every Gateway the implementation of the host reports, it is
// Accepted with the reason Valid and Attached, both about the current
// generation. That still does not prove the proxy applies it: the core checks
// that with a request.
func (agentgateway) Status(host driver.Host, observed *unstructured.Unstructured) driver.Status {
	switch observed.GroupVersionKind().GroupKind() {
	case BackendGVK.GroupKind():
		return backendStatus(observed)
	case PolicyGVK.GroupKind():
		if observed.GetNamespace() == host.Namespace && observed.GetName() == PatienceName(host.Gateway) {
			// It is attached only once a route reaches the verifier, and such a route
			// must not wait for it. Nothing depends on it either.
			return driver.Status{Phase: driver.PhaseAccepted}
		}
	default:
		// A ConfigMap reports nothing.
		return driver.Status{Phase: driver.PhaseAccepted}
	}
	ancestors, _, _ := unstructured.NestedSlice(observed.Object, "status", "ancestors")
	result := driver.Status{Phase: driver.PhaseAccepted}
	judged := false
	for _, entry := range ancestors {
		ancestor, ok := entry.(map[string]any)
		if !ok || ancestor["controllerName"] != string(host.Gateway.ControllerName) {
			continue
		}
		judged = true
		result = worse(result, judge(observed, ancestor))
	}
	if !judged {
		return driver.Status{Phase: driver.PhasePending, Message: "Waiting for agentgateway to accept the policy."}
	}
	return result
}

// judge reads the conditions one ancestor reports.
func judge(observed *unstructured.Unstructured, ancestor map[string]any) driver.Status {
	conditions := map[string]condition{}
	list, _ := ancestor["conditions"].([]any)
	for _, entry := range list {
		if c, ok := entry.(map[string]any); ok {
			read := newCondition(observed, c)
			conditions[read.Type] = read
		}
	}
	var details []v1alpha1.ClusterCondition
	for _, kind := range []string{"Accepted", "Attached"} {
		if c, ok := conditions[kind]; ok {
			details = append(details, c.ClusterCondition)
		}
	}
	status := func(phase driver.Phase, message string) driver.Status {
		return driver.Status{Phase: phase, Message: message, Conditions: details}
	}

	accepted, attached := conditions["Accepted"], conditions["Attached"]
	// Written about an older generation, a condition says nothing about the
	// policy as it is now.
	acceptedNow := accepted.Type != "" && accepted.generation == observed.GetGeneration()
	attachedNow := attached.Type != "" && attached.generation == observed.GetGeneration()
	switch name, _, _ := unstructured.NestedString(ancestor, "ancestorRef", "name"); {
	case name == summary:
		return status(driver.PhaseRejected, "agentgateway could not attach the policy to any Gateway.")
	case acceptedNow && accepted.Status == "False":
		return status(driver.PhaseRejected, "agentgateway does not accept the policy.")
	case !acceptedNow || !attachedNow:
		return status(driver.PhasePending, "Waiting for agentgateway to accept the policy.")
	case accepted.Status != "True" || attached.Status != "True":
		return status(driver.PhasePending, "agentgateway has not attached the policy yet.")
	case accepted.Reason != "Valid":
		return status(driver.PhasePartiallyValid, "agentgateway applies only part of the policy.")
	}
	return status(driver.PhaseAccepted, "")
}

// worse returns the status of the two that is further from being accepted.
func worse(a, b driver.Status) driver.Status {
	rank := map[driver.Phase]int{
		driver.PhaseAccepted: 0, driver.PhasePending: 1, driver.PhasePartiallyValid: 2, driver.PhaseRejected: 3,
	}
	if rank[b.Phase] > rank[a.Phase] {
		return b
	}
	return a
}

type condition struct {
	v1alpha1.ClusterCondition
	generation int64
}

func newCondition(observed *unstructured.Unstructured, c map[string]any) condition {
	text := func(field string) string { s, _ := c[field].(string); return s }
	var generation int64
	switch n := c["observedGeneration"].(type) {
	case int64:
		generation = n
	case int:
		generation = int64(n)
	case float64:
		generation = int64(n)
	}
	return condition{generation: generation, ClusterCondition: v1alpha1.ClusterCondition{
		Kind: observed.GetKind(), Namespace: observed.GetNamespace(), Name: observed.GetName(),
		Type: text("type"), Status: text("status"), Reason: text("reason"), Message: text("message"),
	}}
}

// backendStatus reads the one condition agentgateway gives a backend: Accepted,
// with the reason Accepted, PartiallyValid, or TranslationError when it is
// False. A backend reports nothing about the host it names: whether the host
// answers is not known until a request goes there.
func backendStatus(observed *unstructured.Unstructured) driver.Status {
	list, _, _ := unstructured.NestedSlice(observed.Object, "status", "conditions")
	for _, entry := range list {
		c, ok := entry.(map[string]any)
		if !ok || c["type"] != "Accepted" {
			continue
		}
		read := newCondition(observed, c)
		details := []v1alpha1.ClusterCondition{read.ClusterCondition}
		status := func(phase driver.Phase, message string) driver.Status {
			return driver.Status{Phase: phase, Message: message, Conditions: details}
		}
		switch {
		case read.generation != observed.GetGeneration():
			// Written about an older generation: it says nothing of the backend now.
		case read.Status == "False":
			return status(driver.PhaseRejected, "agentgateway does not accept the external backend.")
		case read.Status != "True":
		case read.Reason != "Accepted":
			return status(driver.PhasePartiallyValid, "agentgateway applies only part of the external backend.")
		default:
			return status(driver.PhaseAccepted, "")
		}
		break
	}
	return driver.Status{Phase: driver.PhasePending, Message: "Waiting for agentgateway to accept the external backend."}
}
