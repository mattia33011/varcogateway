// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package envoygateway

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/driver"
)

// What Envoy Gateway does with two policies on the same traffic
// (docs/research/envoy-gateway.md). The route of a Protected API has a gate, so no
// policy opens it to a request that the verifier did not check: a policy of
// others that takes the place of the one of Varco makes the API refuse everybody.
// What can still let a request through is what writes the request itself.
//
//   - Policies are not merged, unless the more specific one asks for it, and those
//     of Varco do not: the policy of the route takes the place of those of its
//     listener, of the ListenerSet and of the Gateway, which are therefore no
//     conflict.
//   - Two SecurityPolicies on the same target, by name or by label: the older one is applied and the
//     other is not accepted. In the same second it is by name, which is not
//     relied upon: the other is taken to prevail.
//   - A policy on a rule of the route (sectionName) needs the name of the rule,
//     and those of Varco have none.
//   - A SecurityPolicy on the ListenerSet that is older than the reservation keeps
//     it out, and the routes of the host would lose their second defence.
//   - A ClientTrafficPolicy can write the headers of a request before anything
//     reads them (earlyRequestHeaders): with a Key in it, requests need none.
//   - An EnvoyPatchPolicy changes the configuration of the proxy at will. What it
//     does cannot be told, so any on the Gateway is a conflict.

// Rivals are the kinds that can prevail.
func (envoyGateway) Rivals() []schema.GroupVersionKind {
	return []schema.GroupVersionKind{SecurityPolicyGVK, ClientTrafficPolicyGVK, EnvoyPatchPolicyGVK}
}

// Conflicts reports the resources of others that prevail over those of Varco on
// the route of the API, or may.
func (envoyGateway) Conflicts(api driver.API, existing []*unstructured.Unstructured) []driver.Conflict {
	var found []driver.Conflict
	for _, o := range existing {
		var why string
		switch o.GroupVersionKind() {
		case SecurityPolicyGVK:
			why = securityPolicy(api, o, existing)
		case ClientTrafficPolicyGVK:
			why = clientTrafficPolicy(api, o)
		case EnvoyPatchPolicyGVK:
			why = envoyPatchPolicy(api, o)
		}
		if why == "" {
			continue
		}
		kind := o.GroupVersionKind().GroupKind()
		found = append(found, driver.Conflict{
			Kind: kind, Namespace: o.GetNamespace(), Name: o.GetName(),
			Message: fmt.Sprintf("The %s %s/%s of others %s. Varco leaves it as it is: "+
				"remove or change it to let this API be deployed.", kind.Kind, o.GetNamespace(), o.GetName(), why),
		})
	}
	slices.SortFunc(found, func(a, b driver.Conflict) int {
		return cmp.Or(strings.Compare(a.Namespace+"/"+a.Name, b.Namespace+"/"+b.Name), strings.Compare(a.Kind.Kind, b.Kind.Kind))
	})
	return found
}

// securityPolicy says why a SecurityPolicy prevails, in words that follow "the
// ... of others", or "".
func securityPolicy(api driver.API, o *unstructured.Unstructured, existing []*unstructured.Unstructured) string {
	h := api.Host
	// A policy acts on its namespace. A selector may reach another one, if a
	// ReferenceGrant there allows it: the gate holds, and the policy of Varco says
	// that it is not accepted.
	if o.GetNamespace() != h.Namespace || o.GetName() == PolicyName(api.Route) || o.GetName() == CommonName(h.Gateway) ||
		h.ListenerSet != "" && o.GetName() == ReservationName(h.ListenerSet) {
		return ""
	}
	mine, label := CommonName(h.Gateway), GatewayID(h.Gateway)
	if api.Protection == v1alpha1.ProtectionPublic {
		mine, label = PolicyName(api.Route), ""
	}
	for _, t := range targetsOf(o) {
		switch {
		case t.section != "":
		case t.kind == routeKind && t.labels[driver.RouteLabel] != nil && t.labels[driver.RouteLabel] != label:
			// The common policy of another Gateway: this route is not of it.
		case t.is(routeKind, api.Route, labelled(api.Labels, label)) && !newer(o, h.Namespace, mine, existing):
			return "is applied to the route of this API in place of the policy of Varco"
		case t.is(listenerSetKind, h.ListenerSet, api.Labels) && !newer(o, h.Namespace, ReservationName(h.ListenerSet), existing):
			return "is applied to the ListenerSet of the host of this API in place of the one that denies every request"
		}
	}
	return ""
}

// labelled adds to the labels of a route the one that the common policy selects. Nil
// stays nil: the labels are not known.
func labelled(labels map[string]string, value string) map[string]string {
	if labels == nil || value == "" {
		return labels
	}
	all := maps.Clone(labels)
	all[driver.RouteLabel] = value
	return all
}

// newer tells whether a policy was created after one of Varco, which is there.
func newer(o *unstructured.Unstructured, namespace, name string, existing []*unstructured.Unstructured) bool {
	for _, mine := range existing {
		if mine.GroupVersionKind() == SecurityPolicyGVK && mine.GetNamespace() == namespace && mine.GetName() == name {
			return o.GetCreationTimestamp().After(mine.GetCreationTimestamp().Time)
		}
	}
	return false
}

// clientTrafficPolicy says why a ClientTrafficPolicy lets requests through.
func clientTrafficPolicy(api driver.API, o *unstructured.Unstructured) string {
	early, _, _ := unstructured.NestedMap(o.Object, "spec", "headers", "earlyRequestHeaders")
	// What only takes headers away lets nobody in.
	delete(early, "remove")
	delete(early, "removeOnMatch")
	if !names(early, "authorization", PassHeader) {
		return ""
	}
	for _, t := range targetsOf(o) {
		if o.GetNamespace() == api.Host.Namespace && t.is(listenerSetKind, api.Host.ListenerSet, api.Labels) ||
			o.GetNamespace() == api.Host.Gateway.Namespace && t.is(gatewayKind, api.Host.Gateway.Name, nil) {
			return "writes the header with the Key of the requests (earlyRequestHeaders), and can let through those that have none"
		}
	}
	return ""
}

// names tells whether a value holds, at any depth, the name of one of the headers.
func names(value any, headers ...string) bool {
	switch v := value.(type) {
	case map[string]any:
		for field, inner := range v {
			if text, ok := inner.(string); ok && field == "name" &&
				slices.ContainsFunc(headers, func(h string) bool { return strings.EqualFold(h, strings.TrimSpace(text)) }) {
				return true
			}
			if names(inner, headers...) {
				return true
			}
		}
	case []any:
		return slices.ContainsFunc(v, func(inner any) bool { return names(inner, headers...) })
	}
	return false
}

// envoyPatchPolicy says why an EnvoyPatchPolicy is a conflict.
func envoyPatchPolicy(api driver.API, o *unstructured.Unstructured) string {
	kind, _, _ := unstructured.NestedString(o.Object, "spec", "targetRef", "kind")
	name, _, _ := unstructured.NestedString(o.Object, "spec", "targetRef", "name")
	switch {
	case o.GetNamespace() != api.Host.Gateway.Namespace:
	case kind == gatewayKind && name != api.Host.Gateway.Name:
	case kind == gatewayKind, kind == "GatewayClass":
		return "changes the configuration of the proxy of the Gateway, and Varco cannot tell whether requests without a Key get through"
	}
	return ""
}

// target is what a policy points at.
type target struct {
	kind, name string
	// section is the listener, or the rule of the route, it is limited to.
	section string
	// labels is set for a selection by labels, nil for a reference.
	labels map[string]any
}

// is tells whether the target is, or may be, an object. Labels that are not known
// may be those that are selected.
func (t target) is(kind, name string, labels map[string]string) bool {
	if t.kind != kind {
		return false
	}
	if t.labels == nil {
		return name != "" && t.name == name
	}
	if labels != nil {
		for key, want := range t.labels {
			if got, ok := labels[key]; !ok || got != want {
				return false
			}
		}
	}
	return true
}

// targetsOf lists the references and the selectors of a policy. As Envoy Gateway
// does, targetRef hides targetRefs.
func targetsOf(o *unstructured.Unstructured) []target {
	var targets []target
	refs, _, _ := unstructured.NestedSlice(o.Object, "spec", "targetRefs")
	if one, ok, _ := unstructured.NestedMap(o.Object, "spec", "targetRef"); ok {
		refs = []any{one}
	}
	text := func(m map[string]any, field string) string { s, _ := m[field].(string); return s }
	for _, entry := range refs {
		if ref, ok := entry.(map[string]any); ok && text(ref, "group") == gatewayAPI {
			targets = append(targets, target{kind: text(ref, "kind"), name: text(ref, "name"), section: text(ref, "sectionName")})
		}
	}
	selectors, _, _ := unstructured.NestedSlice(o.Object, "spec", "targetSelectors")
	for _, entry := range selectors {
		if sel, ok := entry.(map[string]any); ok && (text(sel, "group") == "" || text(sel, "group") == gatewayAPI) {
			labels, _, _ := unstructured.NestedMap(sel, "matchLabels")
			if labels == nil {
				labels = map[string]any{}
			}
			// matchExpressions are not worked out: the object may be selected.
			targets = append(targets, target{kind: text(sel, "kind"), labels: labels})
		}
	}
	return targets
}
