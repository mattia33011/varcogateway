// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package envoygateway_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/driver"
	"github.com/mattia33011/varcogateway/internal/driver/drivertest"
	"github.com/mattia33011/varcogateway/internal/driver/envoygateway"
	"github.com/mattia33011/varcogateway/internal/driver/keysmap"
)

const (
	route = "varco-orders"
	uid   = "0b6f1c1e-7f0a-4a52-9d4e-6f1f4c8f3a11"
	ours  = "example.com/gateway"
)

func newDriver() driver.Driver {
	return envoygateway.New(envoygateway.Options{Service: "varco-verifier", Port: 9090})
}

func api(protection v1alpha1.Protection) driver.API {
	return driver.API{
		Host: drivertest.Host(), Name: "orders", UID: uid, Route: route, Protection: protection, Keys: drivertest.Keys(),
		Hostname: "api.example.com", PathPrefix: "/orders",
	}
}

func generate(t *testing.T, a driver.API) driver.Output {
	t.Helper()
	out, err := newDriver().Generate(a)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func find(t *testing.T, out driver.Output, kind schema.GroupVersionKind) *unstructured.Unstructured {
	t.Helper()
	for _, r := range out.Resources {
		if r.Object.GroupVersionKind() == kind {
			return r.Object.DeepCopy()
		}
	}
	t.Fatalf("no %s in %+v", kind.Kind, out.Resources)
	return nil
}

func nested(t *testing.T, o *unstructured.Unstructured, path ...string) any {
	t.Helper()
	v, _, err := unstructured.NestedFieldNoCopy(o.Object, path...)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func ref(kind, name string) map[string]any {
	return map[string]any{"group": "gateway.networking.k8s.io", "kind": kind, "name": name}
}

func with(m map[string]any, field string, value any) map[string]any {
	m[field] = value
	return m
}

func foreign(kind schema.GroupVersionKind, namespace string, spec map[string]any) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": kind.GroupVersion().String(), "kind": kind.Kind,
		"metadata": map[string]any{"name": "theirs", "namespace": namespace}, "spec": spec,
	}}
}

func early(field string, headers any) map[string]any {
	return map[string]any{"earlyRequestHeaders": map[string]any{field: headers}}
}

func TestContract(t *testing.T) {
	security, client, patch := envoygateway.SecurityPolicyGVK, envoygateway.ClientTrafficPolicyGVK, envoygateway.EnvoyPatchPolicyGVK
	allow := map[string]any{"defaultAction": "Allow"}
	key := []any{map[string]any{"name": "Authorization", "value": "Bearer x"}}
	type build = func(h driver.Host, route string) *unstructured.Unstructured
	security1 := func(ref func(h driver.Host, route string) map[string]any) build {
		return func(h driver.Host, route string) *unstructured.Unstructured {
			return foreign(security, h.Namespace, map[string]any{"targetRefs": []any{ref(h, route)}, "authorization": allow})
		}
	}
	client1 := func(headers map[string]any) build {
		return func(h driver.Host, _ string) *unstructured.Unstructured {
			return foreign(client, h.Gateway.Namespace, map[string]any{"targetRefs": []any{ref("Gateway", h.Gateway.Name)}, "headers": headers})
		}
	}
	selector := func(sel map[string]any) build {
		return func(h driver.Host, _ string) *unstructured.Unstructured {
			return foreign(security, h.Namespace, map[string]any{"targetSelectors": []any{sel}, "authorization": allow})
		}
	}
	patchOn := func(ref func(h driver.Host) map[string]any) build {
		return func(h driver.Host, _ string) *unstructured.Unstructured {
			return foreign(patch, h.Gateway.Namespace, map[string]any{"targetRef": ref(h), "type": "JSONPatch"})
		}
	}
	drivertest.Run(t, newDriver(),
		drivertest.Rival{Name: "on the route", Prevails: true, Object: security1(func(_ driver.Host, route string) map[string]any { return ref("HTTPRoute", route) })},
		drivertest.Rival{Name: "on the route, by targetRef", Prevails: true, Object: func(h driver.Host, route string) *unstructured.Unstructured {
			return foreign(security, h.Namespace, map[string]any{"targetRef": ref("HTTPRoute", route)})
		}},
		drivertest.Rival{Name: "on the ListenerSet", Prevails: true, Object: security1(func(h driver.Host, _ string) map[string]any { return ref("ListenerSet", h.ListenerSet) })},
		drivertest.Rival{Name: "on every route, by selector", Prevails: true, Object: selector(map[string]any{"kind": "HTTPRoute"})},
		drivertest.Rival{Name: "by an expression that is not worked out", Prevails: true, Object: selector(map[string]any{
			"kind": "HTTPRoute", "matchExpressions": []any{map[string]any{"key": "x", "operator": "Exists"}},
		})},
		drivertest.Rival{Name: "adds a Key to every request", Prevails: true, Object: client1(early("add", key))},
		drivertest.Rival{Name: "sets a Key in every request", Prevails: true, Object: client1(early("set", key))},
		drivertest.Rival{Name: "sets what opens the gate", Prevails: true, Object: client1(early("set", []any{map[string]any{"name": "X-Varco-Pass", "value": "x"}}))},
		drivertest.Rival{Name: "a patch of the proxy", Prevails: true, Object: patchOn(func(h driver.Host) map[string]any { return ref("Gateway", h.Gateway.Name) })},
		drivertest.Rival{Name: "a patch of every proxy", Prevails: true, Object: patchOn(func(driver.Host) map[string]any { return ref("GatewayClass", "envoy") })},

		drivertest.Rival{Name: "on another route", Object: security1(func(driver.Host, string) map[string]any { return ref("HTTPRoute", "other") })},
		drivertest.Rival{Name: "on a rule", Object: security1(func(_ driver.Host, route string) map[string]any {
			return with(ref("HTTPRoute", route), "sectionName", "x")
		})},
		drivertest.Rival{Name: "on the Gateway", Object: func(h driver.Host, _ string) *unstructured.Unstructured {
			return foreign(security, h.Gateway.Namespace, map[string]any{"targetRefs": []any{ref("Gateway", h.Gateway.Name)}, "authorization": allow})
		}},
		drivertest.Rival{Name: "on the route, from another namespace", Object: func(_ driver.Host, route string) *unstructured.Unstructured {
			return foreign(security, "elsewhere", map[string]any{"targetRefs": []any{ref("HTTPRoute", route)}, "authorization": allow})
		}},
		drivertest.Rival{Name: "takes the Key away", Object: client1(early("remove", []any{"Authorization"}))},
		drivertest.Rival{Name: "sets another header", Object: client1(early("set", []any{map[string]any{"name": "X-Other", "value": "Authorization"}}))},
		drivertest.Rival{Name: "writes no header", Object: client1(nil)},
		drivertest.Rival{Name: "a patch of another proxy", Object: patchOn(func(driver.Host) map[string]any { return ref("Gateway", "other") })},
	)
}

// Which of two policies on the same target is applied is a matter of age.
func TestANewerPolicyDoesNotPrevail(t *testing.T) {
	now := time.Now()
	for name, test := range map[string]struct {
		target   map[string]any
		mine     string
		theirs   time.Time
		conflict bool
	}{
		"route, newer":           {ref("HTTPRoute", route), envoygateway.CommonName(drivertest.Host().Gateway), now.Add(time.Minute), false},
		"route, older":           {ref("HTTPRoute", route), envoygateway.CommonName(drivertest.Host().Gateway), now.Add(-time.Minute), true},
		"route, same time":       {ref("HTTPRoute", route), envoygateway.CommonName(drivertest.Host().Gateway), now, true},
		"ListenerSet, newer":     {ref("ListenerSet", drivertest.Host().ListenerSet), envoygateway.ReservationName(drivertest.Host().ListenerSet), now.Add(time.Minute), false},
		"ListenerSet, same time": {ref("ListenerSet", drivertest.Host().ListenerSet), envoygateway.ReservationName(drivertest.Host().ListenerSet), now, true},
	} {
		t.Run(name, func(t *testing.T) {
			theirs := foreign(envoygateway.SecurityPolicyGVK, "apim", map[string]any{"targetRefs": []any{test.target}})
			theirs.SetCreationTimestamp(metav1.NewTime(test.theirs))
			mine := foreign(envoygateway.SecurityPolicyGVK, "apim", map[string]any{})
			mine.SetName(test.mine)
			mine.SetCreationTimestamp(metav1.NewTime(now))
			got := newDriver().Conflicts(api(v1alpha1.ProtectionProtected), []*unstructured.Unstructured{mine, theirs})
			if (len(got) == 1) != test.conflict {
				t.Errorf("conflicts = %+v, want one: %v", got, test.conflict)
			}
		})
	}
}

// A selector counts for what is known of the labels of the route.
func TestASelectorIsReadAgainstTheLabels(t *testing.T) {
	theirs := foreign(envoygateway.SecurityPolicyGVK, "apim", map[string]any{"targetSelectors": []any{
		map[string]any{"kind": "HTTPRoute", "matchLabels": map[string]any{"team": "shop"}},
	}})
	for name, test := range map[string]struct {
		labels   map[string]string
		conflict bool
	}{"selected": {map[string]string{"team": "shop"}, true}, "not selected": {map[string]string{"team": "lab"}, false}, "not known": {nil, true}} {
		a := api(v1alpha1.ProtectionProtected)
		a.Labels = test.labels
		if got := newDriver().Conflicts(a, []*unstructured.Unstructured{theirs}); (len(got) == 1) != test.conflict {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestReservationDeniesEverything(t *testing.T) {
	r, err := newDriver().Reservation(drivertest.Host())
	if err != nil || len(r) != 3 {
		t.Fatalf("%v, %v", r, err)
	}
	if got := nested(t, r[0].Object, "spec", "authorization", "defaultAction"); got != "Deny" {
		t.Errorf("defaultAction = %v", got)
	}
	if _, err := newDriver().Reservation(driver.Host{Namespace: "apim"}); err == nil {
		t.Error("a reservation of nothing")
	}
	// The route that holds the listener asks for a header nobody is told, and
	// needs every filter an API may need.
	hold := r[1].Object
	if hold.GetKind() != "HTTPRoute" || hold.GetLabels()[driver.RouteLabel] != envoygateway.GatewayID(drivertest.Host().Gateway) {
		t.Errorf("hold = %+v", hold)
	}
	if text, _ := json.Marshal(hold.Object); !strings.Contains(string(text), `"type":"CORS"`) || !strings.Contains(string(text), `"varco-verifier"`) {
		t.Errorf("hold = %s", text)
	}
	if limit := r[2].Object; limit.GetKind() != "BackendTrafficPolicy" || !strings.Contains(fmt.Sprint(limit.Object["spec"]), hold.GetName()) {
		t.Errorf("limit = %+v", limit)
	}
	// Without the verifier there are no Protected APIs, and nothing to hold.
	if r, err := envoygateway.New(envoygateway.Options{}).Reservation(drivertest.Host()); err != nil || len(r) != 1 {
		t.Errorf("without the verifier: %v, %v", r, err)
	}
}

// common is the policy of the Protected APIs of the Gateway.
func common(t *testing.T) *unstructured.Unstructured {
	t.Helper()
	r, err := newDriver().Common(drivertest.Host())
	if err != nil || len(r) != 1 {
		t.Fatalf("%v, %v", r, err)
	}
	return r[0].Object
}

func TestProtected(t *testing.T) {
	out := generate(t, api(v1alpha1.ProtectionProtected))
	p, id := common(t), envoygateway.GatewayID(drivertest.Host().Gateway)
	for path, want := range map[string]any{"failOpen": false, "recomputeRoute": true, "statusOnError": int64(503)} {
		if got := nested(t, p, "spec", "extAuth", path); got != want {
			t.Errorf("%s = %v, want %v", path, got, want)
		}
	}
	if got := nested(t, p, "spec", "extAuth", "http", "path"); got != envoygateway.AskPath(id) {
		t.Errorf("the policy asks at %v", got)
	}
	selectors, _ := nested(t, p, "spec", "targetSelectors").([]any)
	if len(selectors) != 1 || selectors[0].(map[string]any)["matchLabels"].(map[string]any)[driver.RouteLabel] != id || out.RouteLabel != id {
		t.Errorf("the policy selects %v, the route has %q", selectors, out.RouteLabel)
	}
	place, ok := keysmap.PlaceOf(stringData(t, find(t, out, keysmap.GVK)))
	if !ok || out.Gate == nil || place != (keysmap.Place{Gateway: id, Host: "api.example.com", PathPrefix: "/orders", Pass: out.Gate.Value}) {
		t.Errorf("place = %+v, gate = %+v", place, out.Gate)
	}
	for _, res := range out.Resources {
		if res.Object.GetKind() == "SecurityPolicy" {
			t.Errorf("a policy of its own: %+v", res.Object)
		}
	}
	if out.Gate.Header != envoygateway.PassHeader || string(out.Gate.Refusal.Name) != "varco-verifier" || *out.Gate.Refusal.Port != 9090 ||
		string(*out.Gate.Refusal.Namespace) != "apim" {
		t.Errorf("gate = %+v", out.Gate)
	}
	hashes := keysmap.Hashes(stringData(t, find(t, out, keysmap.GVK)))
	if _, ok := hashes[drivertest.Keys()[0].Hash]; !ok || len(hashes) != 2 {
		t.Errorf("hashes = %v", hashes)
	}
	// What the verifier needs is not said when there is no verifier.
	if _, err := envoygateway.New(envoygateway.Options{}).Generate(api(v1alpha1.ProtectionProtected)); err == nil {
		t.Error("a Protected API without the verifier")
	}
}

func stringData(t *testing.T, o *unstructured.Unstructured) map[string]string {
	t.Helper()
	data, _, err := unstructured.NestedStringMap(o.Object, "data")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestPublic(t *testing.T) {
	out := generate(t, api(v1alpha1.ProtectionPublic))
	if len(out.Resources) != 1 || out.Gate != nil {
		t.Fatalf("output = %+v", out)
	}
	if got := nested(t, out.Resources[0].Object, "spec", "authorization", "defaultAction"); got != "Allow" {
		t.Errorf("defaultAction = %v", got)
	}
}

func TestLimitCORSAndExternal(t *testing.T) {
	a := api(v1alpha1.ProtectionProtected)
	a.RateLimit = &v1alpha1.RateLimit{Requests: 5, Unit: v1alpha1.RateLimitPerMinute}
	a.CORS = &v1alpha1.CORS{AllowedOrigins: []v1alpha1.CORSOrigin{"https://app.example.com"}, AllowedHeaders: []v1alpha1.CORSHeader{"X-One"}}
	a.External = &driver.ExternalBackend{Host: "partner.example.com", Port: 443, TLS: true}
	out := generate(t, a)

	rules, _ := nested(t, find(t, out, envoygateway.BackendTrafficPolicyGVK), "spec", "rateLimit", "local", "rules").([]any)
	if text, _ := json.Marshal(rules); string(text) != `[{"limit":{"requests":5,"unit":"Minute"}}]` {
		t.Errorf("rules = %s", text)
	}
	if text, _ := json.Marshal(out.CORS); !strings.Contains(string(text), `"allowHeaders":["X-One","Authorization"]`) {
		t.Errorf("no page could send the Key: %s", text)
	}
	if out.CORS.MaxAge != 600 || len(out.CORS.AllowMethods) != 7 {
		t.Errorf("cors = %+v", out.CORS)
	}
	b := find(t, out, envoygateway.BackendGVK)
	if nested(t, b, "spec", "tls", "sni") != "partner.example.com" || nested(t, b, "spec", "tls", "wellKnownCACertificates") != "System" {
		t.Errorf("tls = %v", nested(t, b, "spec", "tls"))
	}
	if out.BackendHost != "partner.example.com" || out.BackendRef == nil || string(out.BackendRef.Name) != b.GetName() {
		t.Errorf("backend = %+v, host %q", out.BackendRef, out.BackendHost)
	}
	a.External.TLS = false
	if nested(t, find(t, generate(t, a), envoygateway.BackendGVK), "spec", "tls") != nil {
		t.Error("TLS that was turned off")
	}
}

func TestCheckPath(t *testing.T) {
	pass := strings.Repeat("a", 40)
	if r, p, ok := envoygateway.ParseCheckPath(envoygateway.CheckPath("varco-orders.2", pass)); !ok || r != "varco-orders.2" || p != pass {
		t.Errorf("%q %q %v", r, p, ok)
	}
	for _, path := range []string{"", "/", "/undecided", "/check/", "/check/x", "/check/x/", "/check//" + pass, "/check/x/" + pass + "/y",
		"/check/x/" + strings.Repeat("A", 40), "/check/x/\r\n" + pass[2:]} {
		if _, _, ok := envoygateway.ParseCheckPath(path); ok {
			t.Errorf("%q is taken", path)
		}
	}
}

func condition(status, message string, generation int64) any {
	return map[string]any{"type": "Accepted", "status": status, "reason": "x", "message": message, "observedGeneration": generation}
}

func ancestor(controller string, conditions ...any) any {
	return map[string]any{"ancestorRef": map[string]any{"name": "x"}, "controllerName": controller, "conditions": conditions}
}

const outage = "ExtAuth: no ready endpoints for the related Service apim/varco-verifier."

func TestStatus(t *testing.T) {
	policy := func(ancestors ...any) *unstructured.Unstructured {
		p := find(t, generate(t, api(v1alpha1.ProtectionPublic)), envoygateway.SecurityPolicyGVK)
		p.SetGeneration(2)
		_ = unstructured.SetNestedSlice(p.Object, ancestors, "status", "ancestors")
		return p
	}
	backend := func(conditions ...any) *unstructured.Unstructured {
		b := foreign(envoygateway.BackendGVK, "apim", map[string]any{})
		b.SetGeneration(2)
		_ = unstructured.SetNestedSlice(b.Object, conditions, "status", "conditions")
		return b
	}
	for name, test := range map[string]struct {
		object *unstructured.Unstructured
		want   driver.Phase
		says   string
	}{
		"nothing said":                    {policy(), driver.PhasePending, ""},
		"accepted":                        {policy(ancestor(ours, condition("True", "", 2))), driver.PhaseAccepted, ""},
		"accepted before it changed":      {policy(ancestor(ours, condition("True", "", 1))), driver.PhasePending, ""},
		"accepted by another":             {policy(ancestor("example.org/other", condition("True", "", 2))), driver.PhasePending, ""},
		"not decided":                     {policy(ancestor(ours, condition("Unknown", "", 2))), driver.PhasePending, ""},
		"rejected":                        {policy(ancestor(ours, condition("False", "no such thing", 2))), driver.PhaseRejected, "no such thing"},
		"one parent accepts, one rejects": {policy(ancestor(ours, condition("True", "", 2)), ancestor(ours, condition("False", "why", 2))), driver.PhaseRejected, "why"},
		"the verifier is down":            {policy(ancestor(ours, condition("False", outage, 2))), driver.PhasePending, "verifier"},
		"a backend no route uses yet":     {backend(), driver.PhaseAccepted, ""},
		"a backend":                       {backend(condition("True", "", 2)), driver.PhaseAccepted, ""},
		"a backend that is refused":       {backend(condition("False", "bad", 2)), driver.PhaseRejected, "bad"},
	} {
		t.Run(name, func(t *testing.T) {
			got := newDriver().Status(drivertest.Host(), test.object)
			if got.Phase != test.want || !strings.Contains(got.Message+got.Hint, test.says) {
				t.Errorf("status = %+v, want %s %q", got, test.want, test.says)
			}
		})
	}
}

// The common policy has an entry for each host, and room for 16.
func TestStatusOfTheCommonPolicy(t *testing.T) {
	on := func(listenerSet, status, reason, message string, generation int64) any {
		c := condition(status, message, generation).(map[string]any)
		c["reason"] = reason
		return map[string]any{"ancestorRef": map[string]any{"name": listenerSet}, "controllerName": ours, "conditions": []any{c}}
	}
	mine := drivertest.Host().ListenerSet
	good := func(name string) any { return on(name, "True", "Accepted", "", 2) }
	bad := func(name string) any { return on(name, "False", "Invalid", "why", 2) }
	many := func(n int, entry func(string) any, more ...any) []any {
		for i := range n {
			more = append(more, entry(fmt.Sprint("other-", i)))
		}
		return more
	}
	for name, test := range map[string]struct {
		ancestors []any
		want      driver.Phase
	}{
		"nothing said":                          {nil, driver.PhasePending},
		"accepted here":                         {[]any{good(mine)}, driver.PhaseAccepted},
		"accepted elsewhere only":               {[]any{good("other")}, driver.PhasePending},
		"refused elsewhere only":                {[]any{bad("other"), good(mine)}, driver.PhaseAccepted},
		"refused here":                          {[]any{good("other"), bad(mine)}, driver.PhaseRejected},
		"accepted here before it changed":       {[]any{on(mine, "True", "Accepted", "", 1)}, driver.PhasePending},
		"one route of the host has another one": {[]any{on(mine, "False", "Conflicted", "x", 2)}, driver.PhaseAccepted},
		"the verifier is down":                  {[]any{on(mine, "False", "Invalid", outage, 2)}, driver.PhasePending},
		"more hosts than fit":                   {many(16, good), driver.PhaseAccepted},
		"more hosts than fit, one refused":      {many(15, good, bad("first")), driver.PhaseAccepted},
		"more hosts than fit, all refused":      {many(16, bad), driver.PhasePending},
		"more hosts than fit, of before":        {many(16, func(n string) any { return on(n, "True", "Accepted", "", 1) }), driver.PhasePending},
		"fifteen hosts, not this one":           {many(15, good), driver.PhasePending},
	} {
		t.Run(name, func(t *testing.T) {
			p := common(t).DeepCopy()
			p.SetGeneration(2)
			_ = unstructured.SetNestedSlice(p.Object, test.ancestors, "status", "ancestors")
			if got := newDriver().Status(drivertest.Host(), p); got.Phase != test.want {
				t.Errorf("status = %+v, want %s", got, test.want)
			}
		})
	}
}

// The common policy of another Gateway is not a rival, nor is that of this one.
func TestTheCommonPoliciesDoNotConflict(t *testing.T) {
	other := drivertest.Host()
	other.Gateway.Name = "another"
	theirs, err := newDriver().Common(other)
	if err != nil {
		t.Fatal(err)
	}
	existing := []*unstructured.Unstructured{common(t), theirs[0].Object}
	for _, protection := range []v1alpha1.Protection{v1alpha1.ProtectionProtected, v1alpha1.ProtectionPublic} {
		for _, labels := range []map[string]string{nil, {}} {
			a := api(protection)
			a.Labels = labels
			if got := newDriver().Conflicts(a, existing); len(got) != 0 {
				t.Errorf("%s: %+v", protection, got)
			}
		}
	}
	// One of others that selects by the label of Varco does prevail.
	copied := common(t).DeepCopy()
	copied.SetName("theirs")
	if got := newDriver().Conflicts(api(v1alpha1.ProtectionProtected), []*unstructured.Unstructured{copied}); len(got) != 1 {
		t.Errorf("%+v", got)
	}
}

func TestEnforced(t *testing.T) {
	gate := generate(t, api(v1alpha1.ProtectionProtected)).Gate
	build := func(change func(open, closed *gatewayv1.HTTPRouteRule)) *gatewayv1.HTTPRoute {
		open := gatewayv1.HTTPRouteRule{
			Matches:     []gatewayv1.HTTPRouteMatch{{Headers: []gatewayv1.HTTPHeaderMatch{{Name: gatewayv1.HTTPHeaderName(gate.Header), Value: gate.Value}}}},
			BackendRefs: []gatewayv1.HTTPBackendRef{{BackendRef: gatewayv1.BackendRef{BackendObjectReference: gatewayv1.BackendObjectReference{Name: "orders"}}}},
		}
		closed := gatewayv1.HTTPRouteRule{
			Matches:     []gatewayv1.HTTPRouteMatch{{}},
			BackendRefs: []gatewayv1.HTTPBackendRef{{BackendRef: gatewayv1.BackendRef{BackendObjectReference: gate.Refusal}}},
		}
		if change != nil {
			change(&open, &closed)
		}
		r := &gatewayv1.HTTPRoute{}
		r.Name, r.Spec.Rules = route, []gatewayv1.HTTPRouteRule{open, closed}
		return r
	}
	theirs := foreign(envoygateway.SecurityPolicyGVK, "apim", map[string]any{"targetRefs": []any{ref("HTTPRoute", route)}})
	for name, test := range map[string]struct {
		change   func(open, closed *gatewayv1.HTTPRouteRule)
		existing []*unstructured.Unstructured
		want     bool
	}{
		"closed":                  {nil, nil, true},
		"another policy wins":     {nil, []*unstructured.Unstructured{theirs}, false},
		"without the header":      {func(open, _ *gatewayv1.HTTPRouteRule) { open.Matches[0].Headers = nil }, nil, false},
		"a value that is not one": {func(open, _ *gatewayv1.HTTPRouteRule) { open.Matches[0].Headers[0].Value = "x" }, nil, false},
		"an expression": {func(open, _ *gatewayv1.HTTPRouteRule) {
			open.Matches[0].Headers[0].Type = new(gatewayv1.HeaderMatchRegularExpression)
		}, nil, false},
		"another way in": {func(open, _ *gatewayv1.HTTPRouteRule) {
			open.Matches = append(open.Matches, gatewayv1.HTTPRouteMatch{})
		}, nil, false},
		"no match":                    {func(open, _ *gatewayv1.HTTPRouteRule) { open.Matches = nil }, nil, false},
		"the refusal goes to the API": {func(_, closed *gatewayv1.HTTPRouteRule) { closed.BackendRefs[0].Name = "orders" }, nil, false},
		"the refusal goes to both": {func(open, closed *gatewayv1.HTTPRouteRule) {
			closed.BackendRefs = append(closed.BackendRefs, open.BackendRefs...)
		}, nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			if got := newDriver().Enforced(drivertest.Host(), build(test.change), test.existing); got != test.want {
				t.Errorf("enforced = %v", got)
			}
		})
	}
	if newDriver().Enforced(drivertest.Host(), &gatewayv1.HTTPRoute{}, nil) {
		t.Error("a route without rules")
	}
}

func TestAskPath(t *testing.T) {
	for target, want := range map[string][2]string{
		"/ask/gw/orders": {"gw", "/orders"}, "/ask/gw/": {"gw", "/"}, "/ask/gw/a/%62?x=/c": {"gw", "/a/%62"}, "/ask/gw//a#b": {"gw", "//a"},
		"/ask/": {}, "/ask/gw": {}, "/ask//a": {}, "/check/gw/a": {}, "/orders": {}, "": {}, "/ask/gw?/a": {},
	} {
		gateway, path, ok := envoygateway.ParseAskPath(target)
		if gateway != want[0] || path != want[1] || ok != (want[0] != "") {
			t.Errorf("%q = %q %q %v", target, gateway, path, ok)
		}
	}
}

// The verifier finds the limit of a Protected API beside its address, and that of a
// Public one in the path: only the first closes when it does not answer.
func TestTheLimitIsAskedForAllTheReplicas(t *testing.T) {
	d := envoygateway.New(envoygateway.Options{Service: "varco-verifier", Port: 9443, SharedLimit: true})
	if c := d.Capabilities(); !c.RateLimitShared || c.RateLimitPerReplica || newDriver().Capabilities().RateLimitShared {
		t.Errorf("capabilities = %+v", c)
	}
	limit := &v1alpha1.RateLimit{Requests: 5, Unit: v1alpha1.RateLimitPerMinute}
	for _, with := range []driver.Driver{d, newDriver()} {
		shared := with.Capabilities().RateLimitShared
		for _, protection := range []v1alpha1.Protection{v1alpha1.ProtectionProtected, v1alpha1.ProtectionPublic} {
			a := api(protection)
			a.RateLimit = limit
			out, err := with.Generate(a)
			if err != nil {
				t.Fatal(err)
			}
			local := false
			for _, r := range out.Resources {
				switch r.Object.GetKind() {
				case "BackendTrafficPolicy":
					local = true
				case "ConfigMap":
					data, _, _ := unstructured.NestedStringMap(r.Object.Object, "data")
					place, ok := keysmap.PlaceOf(data)
					if !ok || (place.Limit != nil) != shared || shared && *place.Limit != *limit {
						t.Errorf("shared %v: place = %+v", shared, place)
					}
				case "SecurityPolicy":
					ask, asks, _ := unstructured.NestedMap(r.Object.Object, "spec", "extAuth")
					if asks != shared {
						t.Errorf("shared %v: %v", shared, ask)
					}
					if http, _ := ask["http"].(map[string]any); asks && (ask["failOpen"] != true || http["path"] != "/limit/"+a.Route+"/5/minute") {
						t.Errorf("asks %v", ask)
					}
				}
			}
			if !local {
				t.Errorf("%s: the limit of each replica is gone", protection)
			}
		}
	}
}
