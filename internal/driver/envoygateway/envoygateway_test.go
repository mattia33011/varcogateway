// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package envoygateway_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"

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
	return driver.API{Host: drivertest.Host(), Name: "orders", UID: uid, Route: route, Protection: protection, Keys: drivertest.Keys()}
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
		"route, newer":           {ref("HTTPRoute", route), envoygateway.PolicyName(route), now.Add(time.Minute), false},
		"route, older":           {ref("HTTPRoute", route), envoygateway.PolicyName(route), now.Add(-time.Minute), true},
		"route, same time":       {ref("HTTPRoute", route), envoygateway.PolicyName(route), now, true},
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
	if err != nil || len(r) != 1 {
		t.Fatalf("%v, %v", r, err)
	}
	if got := nested(t, r[0].Object, "spec", "authorization", "defaultAction"); got != "Deny" {
		t.Errorf("defaultAction = %v", got)
	}
	if _, err := newDriver().Reservation(driver.Host{Namespace: "apim"}); err == nil {
		t.Error("a reservation of nothing")
	}
}

func TestProtected(t *testing.T) {
	out := generate(t, api(v1alpha1.ProtectionProtected))
	p := find(t, out, envoygateway.SecurityPolicyGVK)
	for path, want := range map[string]any{"failOpen": false, "recomputeRoute": true, "statusOnError": int64(503)} {
		if got := nested(t, p, "spec", "extAuth", path); got != want {
			t.Errorf("%s = %v, want %v", path, got, want)
		}
	}
	path, _ := nested(t, p, "spec", "extAuth", "http", "pathOverride").(string)
	asked, pass, ok := envoygateway.ParseCheckPath(path)
	if !ok || asked != route || out.Gate == nil || pass != out.Gate.Value {
		t.Errorf("the policy asks at %q, the gate is %+v", path, out.Gate)
	}
	if out.Gate.Header != envoygateway.PassHeader || string(out.Gate.Refusal.Name) != "varco-verifier" || *out.Gate.Refusal.Port != 9090 ||
		string(*out.Gate.Refusal.Namespace) != "apim" {
		t.Errorf("gate = %+v", out.Gate)
	}
	hashes := keysmap.Hashes(stringData(t, find(t, out, keysmap.GVK)))
	if len(hashes) != 2 || !hashes[drivertest.Keys()[0].Hash] {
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
	cors := nested(t, find(t, out, envoygateway.SecurityPolicyGVK), "spec", "cors")
	if text, _ := json.Marshal(cors); !strings.Contains(string(text), `"allowHeaders":["X-One","Authorization"]`) {
		t.Errorf("no page could send the Key: %s", text)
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
		p := find(t, generate(t, api(v1alpha1.ProtectionProtected)), envoygateway.SecurityPolicyGVK)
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
		"a backend nobody reads":          {backend(), driver.PhasePending, "enableBackend"},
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

func TestEnforced(t *testing.T) {
	policy := func(protection v1alpha1.Protection, c any, change func(spec map[string]any)) []*unstructured.Unstructured {
		a := api(protection)
		a.CORS = &v1alpha1.CORS{AllowedOrigins: []v1alpha1.CORSOrigin{"*"}}
		p := find(t, generate(t, a), envoygateway.SecurityPolicyGVK)
		p.SetGeneration(1)
		_ = unstructured.SetNestedSlice(p.Object, []any{ancestor(ours, c)}, "status", "ancestors")
		if change != nil {
			spec, _, _ := unstructured.NestedMap(p.Object, "spec")
			change(spec)
			_ = unstructured.SetNestedMap(p.Object, spec, "spec")
		}
		return []*unstructured.Unstructured{p}
	}
	good := condition("True", "", 1)
	extAuth := func(field string, value any) func(map[string]any) {
		return func(spec map[string]any) { spec["extAuth"].(map[string]any)[field] = value }
	}
	theirs := foreign(envoygateway.SecurityPolicyGVK, "apim", map[string]any{"targetRefs": []any{ref("HTTPRoute", route)}})
	for name, test := range map[string]struct {
		route    string
		existing []*unstructured.Unstructured
		want     bool
	}{
		"accepted":             {route, policy(v1alpha1.ProtectionProtected, good, nil), true},
		"the verifier is down": {route, policy(v1alpha1.ProtectionProtected, condition("False", outage, 1), nil), true},
		"rejected":             {route, policy(v1alpha1.ProtectionProtected, condition("False", "bad", 1), nil), false},
		"not accepted yet":     {route, policy(v1alpha1.ProtectionProtected, condition("True", "", 0), nil), false},
		"public":               {route, policy(v1alpha1.ProtectionPublic, good, nil), false},
		"another route":        {"varco-other", policy(v1alpha1.ProtectionProtected, good, nil), false},
		"open when in doubt":   {route, policy(v1alpha1.ProtectionProtected, good, extAuth("failOpen", true)), false},
		"asks about another API": {route, policy(v1alpha1.ProtectionProtected, good, func(spec map[string]any) {
			spec["extAuth"].(map[string]any)["http"].(map[string]any)["pathOverride"] = envoygateway.CheckPath("varco-open", strings.Repeat("a", 40))
		}), false},
		"more than Varco wrote": {route, policy(v1alpha1.ProtectionProtected, good, func(spec map[string]any) { spec["authorization"] = map[string]any{"defaultAction": "Allow"} }), false},
		"another policy wins":   {route, append(policy(v1alpha1.ProtectionProtected, good, nil), theirs), false},
	} {
		t.Run(name, func(t *testing.T) {
			if got := newDriver().Enforced(drivertest.Host(), test.route, test.existing); got != test.want {
				t.Errorf("enforced = %v", got)
			}
		})
	}
}
