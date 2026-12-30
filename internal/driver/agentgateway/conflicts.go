// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package agentgateway

import (
	"fmt"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/mattia33011/varcogateway/internal/driver"
)

// What agentgateway does with two policies on the same traffic decides what
// counts as a conflict (docs/research/agentgateway.md, sections 3 and 7). Every
// line below was tried on a real cluster, with agentgateway 1.8.1, beside a
// route and a policy exactly as Varco writes them (cmd/varco,
// agentgateway_foreign_cluster_test.go), with requests every 5 ms:
//
//   - traffic policies are merged field by field, and the more specific target
//     (Gateway, then listener, then route, then rule of the route) replaces the
//     whole field of the less specific one;
//   - at the same target and field the older policy wins, and both are
//     Accepted and Attached: there is no signal to read;
//   - strategy.inheritance: Override on a less specific target keeps the more
//     specific policies out of the result for the fields it sets, those of
//     Varco included. On 1.8.1 it does so for apiKeyAuthentication alone: an
//     Override that sets any other field leaves the route closed;
//   - of the fields that decide who is let in only apiKeyAuthentication can
//     open the route. basicAuthentication, jwtAuthentication, extAuth and
//     directResponse, on the route, on its listener, on the ListenerSet or on
//     the Gateway, with or without Override and in any mode, never let a
//     request without a Key through: they leave the route as it is or close it
//     more (a valid Key refused, or an error), so they are not conflicts. The
//     same goes for authorization, transformation, extProc, headerModifiers,
//     cors and timeouts, as long as they are not in the PreRouting phase;
//   - a policy with phase PreRouting runs before the policy of Varco, and its
//     apiKeyAuthentication, basicAuthentication, jwtAuthentication,
//     authorization and cors changed nothing, Override or not. A transformation
//     there opens the route, though: it can write the header with the Key, so
//     the request needs none (shown, with a Key in the transformation). An
//     extProc or an extAuth can rewrite the request as well and are taken to
//     do so, which is not proved: the one tried had no server and failed open;
//   - a policy that names a listener (sectionName) on a Gateway or a ListenerSet
//     takes effect on a route of a ListenerSet when it names the listener of
//     that ListenerSet, by name, and not when it names a listener of the
//     Gateway of another name (shown: a Gateway listener named http does not
//     reach a ListenerSet listener named other, and does reach one named http).
//     A rule of the route (sectionName on an HTTPRoute) is a rule by name, and
//     Varco names none, so such a policy takes effect on no route of Varco
//     (shown with the names of the rules of an unnamed one: none matched);
//   - a selector of Gateways selects those that have the labels, and the
//     selection of one that does not has no effect (shown). The labels of the
//     Gateway are not known, nobody tells Varco when they change, and a route
//     left open is not recovered: a selector is taken to select it.
//
// So a policy of others prevails over Varco, or can once it is accepted, when:
//
//   - it targets the HTTPRoute of the API and sets apiKeyAuthentication: it
//     ties with the policy of Varco;
//   - but a tie is lost by the newer policy. The policy of Varco is read: if
//     it is there and the policy of others was created after it, it is ignored
//     (shown on agentgateway 1.8.1). The creation time has the resolution of a
//     second, so a policy created in the same second prevails, and so does one
//     against a policy of Varco that is not there yet: it would be the newer;
//   - it targets the ListenerSet of the host, or its listener, and sets
//     apiKeyAuthentication: it ties with the reservation, which holds the route
//     until its own policy is in effect, and the older wins; with the Override
//     strategy it wins whatever its age;
//   - it targets the Gateway, or its listener of the name of the ListenerSet,
//     with the Override strategy and apiKeyAuthentication: the same, for every
//     route below. Without Override a policy of the Gateway is replaced by the
//     reservation and by the policy of the route;
//   - it is in the PreRouting phase, targets the Gateway or the ListenerSet and
//     sets transformation, extProc or extAuth.
//
// The status of the policy is not read: a policy that is rejected or not yet
// accepted takes effect as soon as it is, and the one that wins a tie is
// Accepted too. Policies that set none of the fields, or that target other
// resources, are not conflicts.
var authFields = []string{"apiKeyAuthentication"}

// rewriteFields change the request before the policy of Varco reads its Key,
// when they are in the PreRouting phase.
var rewriteFields = []string{"transformation", "extProc", "extAuth"}

const (
	gatewayKind     = "Gateway"
	listenerSetKind = "ListenerSet"
	routeKind       = "HTTPRoute"
)

// Rivals are the policies: only they can prevail over those of Varco.
func (agentgateway) Rivals() []schema.GroupVersionKind {
	return []schema.GroupVersionKind{PolicyGVK}
}

// Conflicts reports the policies of others that prevail over those of Varco on
// the route of the API, or may.
func (agentgateway) Conflicts(api driver.API, existing []*unstructured.Unstructured) []driver.Conflict {
	var found []driver.Conflict
	for _, o := range existing {
		if o.GroupVersionKind() != PolicyGVK || ownedByVarco(api.Host, api.Route, o) {
			continue
		}
		if why := prevails(api, o, existing); why != "" {
			found = append(found, driver.Conflict{
				Kind: PolicyGVK.GroupKind(), Namespace: o.GetNamespace(), Name: o.GetName(),
				Message: fmt.Sprintf("The %s %s/%s of others %s. Varco leaves it as it is: "+
					"remove or change it to let this API be deployed.", PolicyKind, o.GetNamespace(), o.GetName(), why),
			})
		}
	}
	slices.SortFunc(found, func(a, b driver.Conflict) int {
		return strings.Compare(a.Namespace+"/"+a.Name, b.Namespace+"/"+b.Name)
	})
	return found
}

// ownedByVarco tells whether a policy has the name of one Varco writes for the
// route or its host. A policy of others cannot hold the name of one of Varco:
// the core refuses to write over it, and says so.
func ownedByVarco(host driver.Host, route string, o *unstructured.Unstructured) bool {
	return o.GetNamespace() == host.Namespace &&
		(o.GetName() == PolicyName(route) || o.GetName() == LimitName(route) || o.GetName() == CORSName(route) ||
			o.GetName() == ExpiryName(route) || o.GetName() == UseName(route) ||
			host.ListenerSet != "" && o.GetName() == ReservationName(host.ListenerSet))
}

// prevails says, in words that follow "the policy ... of others", why a policy
// prevails over Varco on the API, or "" if it does not.
func prevails(api driver.API, o *unstructured.Unstructured, existing []*unstructured.Unstructured) string {
	traffic, hasTraffic, _ := unstructured.NestedMap(o.Object, "spec", "traffic")
	if !hasTraffic {
		return ""
	}
	setOf := func(fields []string) []string {
		var set []string
		for _, field := range fields {
			if _, ok := traffic[field]; ok {
				set = append(set, field)
			}
		}
		return set
	}
	phase, _ := traffic["phase"].(string)
	preRouting := phase == "PreRouting"
	var decides, rewrites []string
	if preRouting {
		rewrites = setOf(rewriteFields)
	} else {
		decides = setOf(authFields)
	}
	override, _, _ := unstructured.NestedString(o.Object, "spec", "strategy", "inheritance")
	overrides := override == "Override"

	for _, target := range targetsOf(o) {
		where := attachment(api, o.GetNamespace(), target)
		if !overrides && where != "" && loses(api, o, where, decides, existing) {
			continue
		}
		switch {
		case where == routeKind && len(decides) > 0:
			return fmt.Sprintf("sets %s on the route of this API", strings.Join(decides, ", "))
		case where == listenerSetKind && len(decides) > 0:
			return fmt.Sprintf("sets %s on the ListenerSet of the host of this API", strings.Join(decides, ", "))
		case where == gatewayKind && overrides && len(decides) > 0:
			return fmt.Sprintf("overrides, with %s, the policies of every route below the Gateway %s",
				strings.Join(decides, ", "), firstNonEmpty(target.name, "it selects"))
		case (where == listenerSetKind || where == gatewayKind) && len(rewrites) > 0:
			return fmt.Sprintf("sets %s before the policies of the routes of the %s %s are applied, and can write the Key the request lacks",
				strings.Join(rewrites, ", "), where, firstNonEmpty(target.name, "it selects"))
		}
	}
	return ""
}

// loses tells whether a policy of others that ties with one of Varco, on the
// same target and the only field it sets, is the newer: then it is ignored.
func loses(api driver.API, o *unstructured.Unstructured, where string, decides []string, existing []*unstructured.Unstructured) bool {
	if len(decides) != 1 || decides[0] != "apiKeyAuthentication" {
		return false
	}
	name := PolicyName(api.Route)
	if where == listenerSetKind {
		name = ReservationName(api.Host.ListenerSet)
	}
	for _, mine := range existing {
		if mine.GroupVersionKind() == PolicyGVK && mine.GetNamespace() == api.Host.Namespace && mine.GetName() == name {
			return o.GetCreationTimestamp().After(mine.GetCreationTimestamp().Time)
		}
	}
	return false
}

// target is what a policy points at.
type target struct {
	kind, name string
	// section is the listener, or the rule of the route, it is limited to.
	section string
	// matchLabels is set for a selection by labels, nil for a reference.
	matchLabels map[string]any
	selector    bool
}

// targetsOf lists the references and the selectors of a policy.
func targetsOf(o *unstructured.Unstructured) []target {
	var targets []target
	refs, _, _ := unstructured.NestedSlice(o.Object, "spec", "targetRefs")
	for _, entry := range refs {
		if ref, ok := entry.(map[string]any); ok && inGatewayAPI(ref) {
			targets = append(targets, target{kind: text(ref, "kind"), name: text(ref, "name"), section: text(ref, "sectionName")})
		}
	}
	selectors, _, _ := unstructured.NestedSlice(o.Object, "spec", "targetSelectors")
	for _, entry := range selectors {
		if sel, ok := entry.(map[string]any); ok && inGatewayAPI(sel) {
			labels, _, _ := unstructured.NestedMap(sel, "matchLabels")
			targets = append(targets, target{kind: text(sel, "kind"), matchLabels: labels, selector: true, section: text(sel, "sectionName")})
		}
	}
	return targets
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func text(m map[string]any, field string) string { s, _ := m[field].(string); return s }

func inGatewayAPI(m map[string]any) bool {
	group := text(m, "group")
	return group == "" || group == gatewayAPI
}

// attachment returns the kind of the object of this API a target of a policy in
// the namespace points at (HTTPRoute, ListenerSet or Gateway), or "".
func attachment(api driver.API, namespace string, t target) string {
	h := api.Host
	switch {
	case t.kind == routeKind && namespace == h.Namespace:
		if t.selector && !selects(t, api.Labels) || !t.selector && t.name != api.Route {
			return ""
		}
		// A section of a route is one of its rules, by name, and the core
		// names none of the rule of the routes it writes.
		if t.section != "" {
			return ""
		}
	case t.kind == listenerSetKind && namespace == h.Namespace:
		if t.selector && !selects(t, api.Labels) || !t.selector && t.name != h.ListenerSet || !reaches(h, t.section) {
			return ""
		}
	case t.kind == gatewayKind && namespace == h.Gateway.Namespace:
		// The labels of the Gateway are not known: a selection may be of it.
		if !t.selector && t.name != h.Gateway.Name || !reaches(h, t.section) {
			return ""
		}
	default:
		return ""
	}
	return t.kind
}

// reaches tells whether a policy that names a listener of a Gateway or a
// ListenerSet takes effect on the routes of the host: by the name of the
// listener of its ListenerSet. When that is not known it may.
func reaches(h driver.Host, section string) bool {
	return section == "" || h.Listener == "" || section == h.Listener
}

// selects tells whether a selector may select an object with the labels. When
// they are not known it may.
func selects(t target, labels map[string]string) bool {
	if labels == nil {
		return true
	}
	for key, want := range t.matchLabels {
		if got, ok := labels[key]; !ok || got != want {
			return false
		}
	}
	return true
}
