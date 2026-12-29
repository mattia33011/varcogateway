// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package agentgateway_test

import (
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/mattia33011/varcogateway/internal/driver"
	"github.com/mattia33011/varcogateway/internal/driver/agentgateway"
	"github.com/mattia33011/varcogateway/internal/driver/drivertest"
)

// foreign builds a policy of others in a namespace, with its targets and the
// traffic fields it sets.
func foreign(namespace, name string, targets []any, traffic map[string]any, extra ...func(*unstructured.Unstructured)) *unstructured.Unstructured {
	spec := map[string]any{"targetRefs": targets}
	if traffic != nil {
		spec["traffic"] = traffic
	}
	o := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": agentgateway.PolicyGVK.GroupVersion().String(), "kind": agentgateway.PolicyKind,
		"metadata": map[string]any{"name": name, "namespace": namespace},
		"spec":     spec,
	}}
	for _, f := range extra {
		f(o)
	}
	return o
}

func ref(kind, name string) map[string]any {
	return map[string]any{"group": "gateway.networking.k8s.io", "kind": kind, "name": name}
}

func refSection(kind, name, section string) map[string]any {
	r := ref(kind, name)
	r["sectionName"] = section
	return r
}

func selectorSection(kind string, labels map[string]any, section string) func(*unstructured.Unstructured) {
	return func(o *unstructured.Unstructured) {
		_ = unstructured.SetNestedSlice(o.Object, []any{map[string]any{
			"group": "gateway.networking.k8s.io", "kind": kind, "matchLabels": labels, "sectionName": section,
		}}, "spec", "targetSelectors")
		_ = unstructured.SetNestedSlice(o.Object, nil, "spec", "targetRefs")
	}
}

func override(o *unstructured.Unstructured) {
	_ = unstructured.SetNestedField(o.Object, "Override", "spec", "strategy", "inheritance")
}

var rateLimit = map[string]any{"rateLimit": map[string]any{"local": []any{map[string]any{"requests": int64(1), "unit": "Seconds"}}}}

var permissive = map[string]any{"apiKeyAuthentication": map[string]any{"mode": "Permissive"}}

// rivals are what the contract needs to see: what prevails, and what must be
// left alone.
func rivals() []drivertest.Rival {
	return []drivertest.Rival{
		{Name: "permissive on the route", Prevails: true, Object: func(h driver.Host, route string) *unstructured.Unstructured {
			return foreign(h.Namespace, "theirs", []any{ref("HTTPRoute", route)}, permissive)
		}},
		{Name: "override on the Gateway", Prevails: true, Object: func(h driver.Host, _ string) *unstructured.Unstructured {
			return foreign(h.Gateway.Namespace, "theirs", []any{ref("Gateway", h.Gateway.Name)},
				permissive, override)
		}},
		{Name: "a transformation before the route on the Gateway", Prevails: true, Object: func(h driver.Host, _ string) *unstructured.Unstructured {
			return foreign(h.Gateway.Namespace, "theirs", []any{ref("Gateway", h.Gateway.Name)},
				map[string]any{"phase": "PreRouting", "transformation": map[string]any{}})
		}},
		{Name: "basic authentication on the route", Object: func(h driver.Host, route string) *unstructured.Unstructured {
			return foreign(h.Namespace, "theirs", []any{ref("HTTPRoute", route)}, map[string]any{"basicAuthentication": map[string]any{}})
		}},
		{Name: "override on the Gateway for another listener", Object: func(h driver.Host, _ string) *unstructured.Unstructured {
			return foreign(h.Gateway.Namespace, "theirs", []any{refSection("Gateway", h.Gateway.Name, "other-listener")},
				permissive, override)
		}},
		{Name: "a timeout on the route", Object: func(h driver.Host, route string) *unstructured.Unstructured {
			return foreign(h.Namespace, "theirs", []any{ref("HTTPRoute", route)}, map[string]any{"timeouts": map[string]any{}})
		}},
		// A limit decides nothing about who is let in: it is not a rival, wherever it is.
		{Name: "a rate limit on the route", Object: func(h driver.Host, route string) *unstructured.Unstructured {
			return foreign(h.Namespace, "theirs", []any{ref("HTTPRoute", route)}, rateLimit)
		}},
		{Name: "a rate limit on the ListenerSet", Object: func(h driver.Host, _ string) *unstructured.Unstructured {
			return foreign(h.Namespace, "theirs", []any{ref("ListenerSet", h.ListenerSet)}, rateLimit)
		}},
		{Name: "a rate limit on the Gateway", Object: func(h driver.Host, _ string) *unstructured.Unstructured {
			return foreign(h.Gateway.Namespace, "theirs", []any{ref("Gateway", h.Gateway.Name)}, rateLimit)
		}},
		{Name: "permissive on another route", Object: func(h driver.Host, _ string) *unstructured.Unstructured {
			return foreign(h.Namespace, "theirs", []any{ref("HTTPRoute", "someone-else")}, permissive)
		}},
		{Name: "permissive on the Gateway, replaced by the policy of the route", Object: func(h driver.Host, _ string) *unstructured.Unstructured {
			return foreign(h.Gateway.Namespace, "theirs", []any{ref("Gateway", h.Gateway.Name)}, permissive)
		}},
	}
}

func TestConflicts(t *testing.T) {
	h := host()
	api := driver.API{Host: h, Name: "orders", Route: "varco-orders", Labels: map[string]string{"app.kubernetes.io/managed-by": "varco"}}

	selector := func(kind string, labels map[string]any) func(*unstructured.Unstructured) {
		return func(o *unstructured.Unstructured) {
			_ = unstructured.SetNestedSlice(o.Object, []any{map[string]any{
				"group": "gateway.networking.k8s.io", "kind": kind, "matchLabels": labels,
			}}, "spec", "targetSelectors")
			_ = unstructured.SetNestedSlice(o.Object, nil, "spec", "targetRefs")
		}
	}
	labels := map[string]any{"app.kubernetes.io/managed-by": "varco"}

	for name, test := range map[string]struct {
		policy *unstructured.Unstructured
		want   bool
	}{
		// Shown on a cluster not to open the route, whatever the mode: they leave
		// it as it is, or close it more (agentgateway_foreign_cluster_test.go).
		"jwt on the route":                           {foreign(h.Namespace, "p", []any{ref("HTTPRoute", "varco-orders")}, map[string]any{"jwtAuthentication": map[string]any{"mode": "Permissive"}}), false},
		"extAuth on the route":                       {foreign(h.Namespace, "p", []any{ref("HTTPRoute", "varco-orders")}, map[string]any{"extAuth": map[string]any{"failureMode": "FailOpen"}}), false},
		"basic on the route":                         {foreign(h.Namespace, "p", []any{ref("HTTPRoute", "varco-orders")}, map[string]any{"basicAuthentication": map[string]any{"mode": "Optional"}}), false},
		"a direct response on the route":             {foreign(h.Namespace, "p", []any{ref("HTTPRoute", "varco-orders")}, map[string]any{"directResponse": map[string]any{}}), false},
		"basic on the Gateway, override":             {foreign(h.Gateway.Namespace, "p", []any{ref("Gateway", h.Gateway.Name)}, map[string]any{"basicAuthentication": map[string]any{"mode": "Optional"}}, override), false},
		"jwt on the ListenerSet, override":           {foreign(h.Namespace, "p", []any{ref("ListenerSet", h.ListenerSet)}, map[string]any{"jwtAuthentication": map[string]any{"mode": "Permissive"}}, override), false},
		"extAuth on the ListenerSet":                 {foreign(h.Namespace, "p", []any{ref("ListenerSet", h.ListenerSet)}, map[string]any{"extAuth": map[string]any{}}), false},
		"a direct response on the Gateway, override": {foreign(h.Gateway.Namespace, "p", []any{ref("Gateway", h.Gateway.Name)}, map[string]any{"directResponse": map[string]any{}}, override), false},
		"authorization allow on the route":           {foreign(h.Namespace, "p", []any{ref("HTTPRoute", "varco-orders")}, map[string]any{"authorization": map[string]any{"action": "Allow"}}), false},
		"a transformation on the route":              {foreign(h.Namespace, "p", []any{ref("HTTPRoute", "varco-orders")}, map[string]any{"transformation": map[string]any{}}), false},
		"a transformation on the Gateway, override":  {foreign(h.Gateway.Namespace, "p", []any{ref("Gateway", h.Gateway.Name)}, map[string]any{"transformation": map[string]any{}}, override), false},
		"an extProc on the Gateway, override":        {foreign(h.Gateway.Namespace, "p", []any{ref("Gateway", h.Gateway.Name)}, map[string]any{"extProc": map[string]any{}}, override), false},

		// The phase before the route: what is written there is read by the policy
		// of Varco as the Key of the request.
		"a transformation before the route, on the Gateway":      {foreign(h.Gateway.Namespace, "p", []any{ref("Gateway", h.Gateway.Name)}, map[string]any{"phase": "PreRouting", "transformation": map[string]any{}}), true},
		"a transformation before the route, on the ListenerSet":  {foreign(h.Namespace, "p", []any{ref("ListenerSet", h.ListenerSet)}, map[string]any{"phase": "PreRouting", "transformation": map[string]any{}}, override), true},
		"an extProc before the route, on the Gateway":            {foreign(h.Gateway.Namespace, "p", []any{ref("Gateway", h.Gateway.Name)}, map[string]any{"phase": "PreRouting", "extProc": map[string]any{}}), true},
		"an extAuth before the route, on the Gateway":            {foreign(h.Gateway.Namespace, "p", []any{ref("Gateway", h.Gateway.Name)}, map[string]any{"phase": "PreRouting", "extAuth": map[string]any{}}), true},
		"a transformation before the route, selecting Gateways":  {foreign(h.Gateway.Namespace, "p", nil, map[string]any{"phase": "PreRouting", "transformation": map[string]any{}}, selector("Gateway", map[string]any{})), true},
		"a transformation before the route, of another Gateway":  {foreign(h.Gateway.Namespace, "p", []any{ref("Gateway", "other")}, map[string]any{"phase": "PreRouting", "transformation": map[string]any{}}), false},
		"a transformation before the route, on its listener":     {foreign(h.Gateway.Namespace, "p", []any{refSection("Gateway", h.Gateway.Name, "http")}, map[string]any{"phase": "PreRouting", "transformation": map[string]any{}}), true},
		"a transformation before the route, on another listener": {foreign(h.Gateway.Namespace, "p", []any{refSection("Gateway", h.Gateway.Name, "web")}, map[string]any{"phase": "PreRouting", "transformation": map[string]any{}}), false},
		"authentication before the route, override":              {foreign(h.Gateway.Namespace, "p", []any{ref("Gateway", h.Gateway.Name)}, map[string]any{"phase": "PreRouting", "apiKeyAuthentication": map[string]any{}, "basicAuthentication": map[string]any{}, "jwtAuthentication": map[string]any{}, "authorization": map[string]any{}, "cors": map[string]any{}}, override), false},
		"a transformation after the route, on the Gateway":       {foreign(h.Gateway.Namespace, "p", []any{ref("Gateway", h.Gateway.Name)}, map[string]any{"phase": "PostRouting", "transformation": map[string]any{}}), false},

		// A listener or a rule named by the policy.
		"a rule of the route, which Varco does not name":           {foreign(h.Namespace, "p", []any{refSection("HTTPRoute", "varco-orders", "rule")}, permissive), false},
		"a rule of the route selected by labels":                   {foreign(h.Namespace, "p", nil, permissive, selectorSection("HTTPRoute", labels, "rule")), false},
		"override on the Gateway, the listener of the ListenerSet": {foreign(h.Gateway.Namespace, "p", []any{refSection("Gateway", h.Gateway.Name, "http")}, permissive, override), true},
		"override on the Gateway, another listener":                {foreign(h.Gateway.Namespace, "p", []any{refSection("Gateway", h.Gateway.Name, "web")}, permissive, override), false},
		"override on a selection of Gateways, another listener":    {foreign(h.Gateway.Namespace, "p", nil, permissive, selectorSection("Gateway", map[string]any{"team": "x"}, "web"), override), false},
		"override on a selection of Gateways, the listener":        {foreign(h.Gateway.Namespace, "p", nil, permissive, selectorSection("Gateway", map[string]any{"team": "x"}, "http"), override), true},
		"override on the ListenerSet, the listener":                {foreign(h.Namespace, "p", []any{refSection("ListenerSet", h.ListenerSet, "http")}, permissive, override), true},
		"override on the ListenerSet, another listener":            {foreign(h.Namespace, "p", []any{refSection("ListenerSet", h.ListenerSet, "web")}, permissive, override), false},
		"authentication on the ListenerSet, another listener":      {foreign(h.Namespace, "p", []any{refSection("ListenerSet", h.ListenerSet, "web")}, permissive), false},
		"a list of targets with ours among them":                   {foreign(h.Namespace, "p", []any{ref("HTTPRoute", "x"), ref("HTTPRoute", "varco-orders")}, permissive), true},
		"a Strict policy of others on the route": {foreign(h.Namespace, "p", []any{ref("HTTPRoute", "varco-orders")},
			map[string]any{"apiKeyAuthentication": map[string]any{"mode": "Strict"}}), true},
		"authentication on the ListenerSet": {foreign(h.Namespace, "p", []any{ref("ListenerSet", h.ListenerSet)}, permissive), true},
		"override on the ListenerSet":       {foreign(h.Namespace, "p", []any{ref("ListenerSet", h.ListenerSet)}, permissive, override), true},
		"override on the Gateway":           {foreign(h.Gateway.Namespace, "p", []any{ref("Gateway", h.Gateway.Name)}, permissive, override), true},
		"selecting the route by its labels": {foreign(h.Namespace, "p", nil, permissive, selector("HTTPRoute", labels)), true},
		"selecting every Gateway, override": {foreign(h.Gateway.Namespace, "p", nil, permissive, selector("Gateway", map[string]any{}), override), true},

		"selecting other routes by labels": {foreign(h.Namespace, "p", nil, permissive, selector("HTTPRoute", map[string]any{"team": "blue"})), false},
		"no traffic at all":                {foreign(h.Namespace, "p", []any{ref("HTTPRoute", "varco-orders")}, nil), false},
		"override that sets no authentication, shown to leave the route closed": {foreign(h.Gateway.Namespace, "p", []any{ref("Gateway", h.Gateway.Name)}, map[string]any{"timeouts": map[string]any{}}, override), false},
		"override without traffic":            {foreign(h.Gateway.Namespace, "p", []any{ref("Gateway", h.Gateway.Name)}, nil, override), false},
		"another namespace has no such route": {foreign("elsewhere", "p", []any{ref("HTTPRoute", "varco-orders")}, permissive), false},
		"another Gateway":                     {foreign(h.Gateway.Namespace, "p", []any{ref("Gateway", "other")}, permissive, override), false},
		"another ListenerSet":                 {foreign(h.Namespace, "p", []any{ref("ListenerSet", "other")}, permissive), false},
		"a Service":                           {foreign(h.Namespace, "p", []any{map[string]any{"group": "", "kind": "Service", "name": "varco-orders"}}, permissive), false},
		"a route of another group":            {foreign(h.Namespace, "p", []any{map[string]any{"group": "example.org", "kind": "HTTPRoute", "name": "varco-orders"}}, permissive), false},
		"a timeout on the route":              {foreign(h.Namespace, "p", []any{ref("HTTPRoute", "varco-orders")}, map[string]any{"timeouts": map[string]any{}}), false},
		"authentication on the Gateway":       {foreign(h.Gateway.Namespace, "p", []any{ref("Gateway", h.Gateway.Name)}, permissive), false},
		"the policy of Varco itself":          {foreign(h.Namespace, "varco-orders-auth", []any{ref("HTTPRoute", "varco-orders")}, permissive), false},
		"the reservation itself":              {foreign(h.Namespace, h.ListenerSet+"-deny", []any{ref("ListenerSet", h.ListenerSet)}, permissive), false},
	} {
		t.Run(name, func(t *testing.T) {
			got := agentgateway.New(agentgateway.Options{}).Conflicts(api, []*unstructured.Unstructured{test.policy})
			if (len(got) == 1) != test.want || len(got) > 1 {
				t.Fatalf("conflicts = %+v, want one: %v", got, test.want)
			}
			if test.want {
				c := got[0]
				if c.Kind.Kind != agentgateway.PolicyKind || c.Name != "p" || !strings.Contains(c.Message, test.policy.GetNamespace()+"/p") {
					t.Errorf("conflict = %+v", c)
				}
			}
		})
	}

	t.Run("of two policies that tie the newer loses", func(t *testing.T) {
		mine := policyWith(1)
		mine.SetCreationTimestamp(metav1.NewTime(time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)))
		for name, test := range map[string]struct {
			created time.Time
			traffic map[string]any
			want    bool
		}{
			"newer":              {mine.GetCreationTimestamp().Add(time.Second), permissive, false},
			"older":              {mine.GetCreationTimestamp().Add(-time.Second), permissive, true},
			"in the same second": {mine.GetCreationTimestamp().Time, permissive, true},
			// Shown: the key of the newer policy loses beside the others it sets.
			"newer, with another method": {mine.GetCreationTimestamp().Add(time.Second), map[string]any{"apiKeyAuthentication": map[string]any{}, "basicAuthentication": map[string]any{}}, false},
			"older, with another method": {mine.GetCreationTimestamp().Add(-time.Second), map[string]any{"apiKeyAuthentication": map[string]any{}, "basicAuthentication": map[string]any{}}, true},
		} {
			t.Run(name, func(t *testing.T) {
				theirs := foreign(h.Namespace, "p", []any{ref("HTTPRoute", "varco-orders")}, test.traffic)
				theirs.SetCreationTimestamp(metav1.NewTime(test.created))
				got := agentgateway.New(agentgateway.Options{}).Conflicts(api, []*unstructured.Unstructured{mine, theirs})
				if (len(got) == 1) != test.want {
					t.Errorf("conflicts = %+v, want one: %v", got, test.want)
				}
				// Without the policy of Varco, which would then be the newer, it prevails.
				if got := agentgateway.New(agentgateway.Options{}).Conflicts(api, []*unstructured.Unstructured{theirs}); len(got) != 1 {
					t.Errorf("against a policy that is not there: %+v", got)
				}
			})
		}
		// A policy that overrides prevails whatever its age.
		theirs := foreign(h.Gateway.Namespace, "p", []any{ref("Gateway", h.Gateway.Name)}, permissive, override)
		theirs.SetCreationTimestamp(metav1.NewTime(mine.GetCreationTimestamp().Add(time.Hour)))
		if got := agentgateway.New(agentgateway.Options{}).Conflicts(api, []*unstructured.Unstructured{mine, theirs}); len(got) != 1 {
			t.Errorf("a newer override: %+v", got)
		}
		// An enforced route stays enforced beside a newer policy of others.
		good := ancestor(ours, "public", cond("Accepted", "True", "Valid", 1), cond("Attached", "True", "Attached", 1))
		enforced := policyWith(1, good)
		enforced.SetCreationTimestamp(mine.GetCreationTimestamp())
		newer := foreign(h.Namespace, "p", []any{ref("HTTPRoute", "varco-orders")}, permissive)
		newer.SetCreationTimestamp(metav1.NewTime(mine.GetCreationTimestamp().Add(time.Second)))
		if !agentgateway.New(agentgateway.Options{}).Enforced(h, routeNamed("varco-orders"), []*unstructured.Unstructured{enforced, newer}) {
			t.Error("a newer policy of others, which loses, takes the protection away")
		}
	})

	t.Run("a status does not matter", func(t *testing.T) {
		p := foreign(h.Namespace, "p", []any{ref("HTTPRoute", "varco-orders")}, permissive)
		_ = unstructured.SetNestedField(p.Object, "False", "status", "x")
		if got := agentgateway.New(agentgateway.Options{}).Conflicts(api, []*unstructured.Unstructured{p}); len(got) != 1 {
			t.Errorf("a policy that is not accepted does not conflict: %+v", got)
		}
	})

	t.Run("they come in order of namespace and name", func(t *testing.T) {
		b := foreign(h.Namespace, "b", []any{ref("HTTPRoute", "varco-orders")}, permissive)
		a := foreign(h.Gateway.Namespace, "a", []any{ref("Gateway", h.Gateway.Name)}, permissive, override)
		got := agentgateway.New(agentgateway.Options{}).Conflicts(api, []*unstructured.Unstructured{b, a})
		if len(got) != 2 || got[0].Name != "b" || got[1].Name != "a" {
			t.Errorf("conflicts = %+v", got)
		}
	})

	t.Run("a route is not enforced beside a policy that prevails", func(t *testing.T) {
		good := ancestor(ours, "public", cond("Accepted", "True", "Valid", 1), cond("Attached", "True", "Attached", 1))
		mine := policyWith(1, good)
		theirs := foreign(h.Namespace, "p", []any{ref("HTTPRoute", "varco-orders")}, permissive)
		d := agentgateway.New(agentgateway.Options{})
		if !d.Enforced(h, routeNamed("varco-orders"), []*unstructured.Unstructured{mine}) {
			t.Fatal("the policy alone enforces")
		}
		if d.Enforced(h, routeNamed("varco-orders"), []*unstructured.Unstructured{mine, theirs}) {
			t.Error("enforced beside a permissive policy of others")
		}
	})
}
