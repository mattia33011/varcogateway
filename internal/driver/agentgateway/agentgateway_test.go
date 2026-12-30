// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package agentgateway_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/api/equality"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/driver"
	"github.com/mattia33011/varcogateway/internal/driver/agentgateway"
	"github.com/mattia33011/varcogateway/internal/driver/drivertest"
)

func routeNamed(name string) *gatewayv1.HTTPRoute {
	return &gatewayv1.HTTPRoute{ObjectMeta: metav1.ObjectMeta{Name: name}}
}

func TestContract(t *testing.T) {
	drivertest.Run(t, agentgateway.New(agentgateway.Options{}), rivals()...)
	t.Run("with the verifier", func(t *testing.T) {
		drivertest.Run(t, agentgateway.New(agentgateway.Options{Service: "varco-verifier", Port: 9443}), rivals()...)
	})
	t.Run("with a store", func(t *testing.T) {
		drivertest.Run(t, agentgateway.New(agentgateway.Options{Service: "varco-verifier", Port: 9443, SharedLimit: true}), rivals()...)
	})
}

func host() driver.Host { return drivertest.Host() }

func generate(t *testing.T, protection v1alpha1.Protection, keys []driver.Key) driver.Output {
	t.Helper()
	out, err := agentgateway.New(agentgateway.Options{}).Generate(driver.API{
		Host: host(), Name: "orders", Route: "varco-orders", Protection: protection, Keys: keys,
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func field(t *testing.T, o *unstructured.Unstructured, path ...string) string {
	t.Helper()
	value, _, err := unstructured.NestedString(o.Object, path...)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func TestCapabilities(t *testing.T) {
	c := agentgateway.New(agentgateway.Options{}).Capabilities()
	if !c.CORS || !c.ProtectedAPIs || !c.ExternalBackends || !c.RateLimitPerReplica ||
		!slices.Equal(c.RateLimitUnits, []v1alpha1.RateLimitUnit{v1alpha1.RateLimitPerSecond, v1alpha1.RateLimitPerMinute}) {
		t.Errorf("capabilities = %+v", c)
	}
}

// Whatever reaches the host without a policy of its own is refused: a policy
// that accepts no Key, on the ListenerSet.
func TestReservationAcceptsNoKey(t *testing.T) {
	reservation, err := agentgateway.New(agentgateway.Options{}).Reservation(host())
	if err != nil || len(reservation) != 1 {
		t.Fatalf("reservation = %v, %v", reservation, err)
	}
	o := reservation[0].Object
	if o.GetName() != host().ListenerSet+"-deny" || o.GetNamespace() != "apim" {
		t.Errorf("name = %s/%s", o.GetNamespace(), o.GetName())
	}
	targets, _, _ := unstructured.NestedSlice(o.Object, "spec", "targetRefs")
	target := targets[0].(map[string]any)
	if len(targets) != 1 || target["kind"] != "ListenerSet" || target["name"] != host().ListenerSet {
		t.Errorf("targets = %v", targets)
	}
	if mode := field(t, o, "spec", "traffic", "apiKeyAuthentication", "mode"); mode != "Strict" {
		t.Errorf("mode = %s", mode)
	}
	selector, _, _ := unstructured.NestedStringMap(o.Object, "spec", "traffic", "apiKeyAuthentication", "configMapSelector", "matchLabels")
	if selector[agentgateway.KeysLabel] != agentgateway.NoKeys {
		t.Errorf("selector = %v", selector)
	}
}

// A Protected API accepts the Keys of its Consumers with an Access, as hashes.
func TestProtectedAPI(t *testing.T) {
	keys := drivertest.Keys()
	out := generate(t, v1alpha1.ProtectionProtected, keys)
	if len(out.Resources) != 3 || out.BackendRef != nil {
		t.Fatalf("output = %+v", out)
	}
	cm, pol := out.Resources[0], out.Resources[1]
	// What a policy cites comes first, and the policy says so.
	if cm.Object.GetKind() != "ConfigMap" || cm.Object.GetName() != "varco-orders-keys" {
		t.Fatalf("first = %s %s", cm.Object.GetKind(), cm.Object.GetName())
	}
	if len(pol.References) != 1 || pol.References[0].Name != cm.Object.GetName() || pol.References[0].Kind != "ConfigMap" {
		t.Errorf("references = %+v", pol.References)
	}
	if pol.Object.GetName() != "varco-orders-auth" {
		t.Errorf("policy = %s", pol.Object.GetName())
	}
	if mode := field(t, pol.Object, "spec", "traffic", "apiKeyAuthentication", "mode"); mode != "Strict" {
		t.Errorf("mode = %s", mode)
	}
	targets, _, _ := unstructured.NestedSlice(pol.Object.Object, "spec", "targetRefs")
	if target := targets[0].(map[string]any); target["kind"] != "HTTPRoute" || target["name"] != "varco-orders" {
		t.Errorf("target = %v", target)
	}

	// The policy selects the ConfigMap of this route and nothing else.
	selector, _, _ := unstructured.NestedStringMap(pol.Object.Object, "spec", "traffic", "apiKeyAuthentication", "configMapSelector", "matchLabels")
	if len(selector) != 1 || selector[agentgateway.KeysLabel] == "" || selector[agentgateway.KeysLabel] == agentgateway.NoKeys ||
		cm.Object.GetLabels()[agentgateway.KeysLabel] != selector[agentgateway.KeysLabel] || len(selector[agentgateway.KeysLabel]) > 63 {
		t.Errorf("selector = %v, labels = %v", selector, cm.Object.GetLabels())
	}

	data, _, _ := unstructured.NestedStringMap(cm.Object.Object, "data")
	if len(data) != 2 {
		t.Fatalf("data = %v", data)
	}
	var entry struct {
		KeyHash  string            `json:"keyHash"`
		Metadata map[string]string `json:"metadata"`
	}
	if err := json.Unmarshal([]byte(data["key-a"]), &entry); err != nil {
		t.Fatal(err)
	}
	if entry.KeyHash != keys[1].Hash || entry.Metadata["consumer"] != "shop" {
		t.Errorf("entry = %+v", entry)
	}
	for _, value := range data {
		if strings.Contains(value, `"key"`) {
			t.Errorf("an entry holds a plain key: %s", value)
		}
	}
}

// With no Access the API refuses everything: it selects a ConfigMap with no
// Key, and stays Strict.
func TestProtectedAPIWithoutKeysRefusesEverything(t *testing.T) {
	out := generate(t, v1alpha1.ProtectionProtected, nil)
	data, _, _ := unstructured.NestedMap(out.Resources[0].Object.Object, "data")
	if len(data) != 0 {
		t.Errorf("data = %v", data)
	}
	if mode := field(t, out.Resources[1].Object, "spec", "traffic", "apiKeyAuthentication", "mode"); mode != "Strict" {
		t.Errorf("mode = %s", mode)
	}
}

// A hash given twice makes agentgateway behave in an undefined way; a value
// that is not a hash must never end up in a resource.
func TestKeysAreOnlyHashesAndOnlyOnce(t *testing.T) {
	same := "sha256:" + strings.Repeat("c", 64)
	out := generate(t, v1alpha1.ProtectionProtected, []driver.Key{
		{Name: "second", Consumer: "b", Hash: same},
		{Name: "first", Consumer: "a", Hash: same},
		{Name: "plain", Consumer: "a", Hash: "my-secret-key"},
		{Name: "short", Consumer: "a", Hash: "sha256:abc"},
		{Name: "upper", Consumer: "a", Hash: "sha256:" + strings.Repeat("C", 64)},
	})
	data, _, _ := unstructured.NestedStringMap(out.Resources[0].Object.Object, "data")
	if len(data) != 1 || data["first"] == "" {
		t.Errorf("data = %v", data)
	}
	text, _ := json.Marshal(out)
	if strings.Contains(string(text), "my-secret-key") {
		t.Error("a value that is not a hash was written")
	}
}

// A Public API opens through a policy of its own that selects no Key: no
// Consumer can change it, even one with an Access.
func TestPublicAPIOpensThroughItsOwnPolicy(t *testing.T) {
	out := generate(t, v1alpha1.ProtectionPublic, drivertest.Keys())
	if len(out.Resources) != 1 {
		t.Fatalf("output = %+v", out)
	}
	o := out.Resources[0].Object
	if o.GetName() != "varco-orders-auth" || o.GetKind() != "AgentgatewayPolicy" {
		t.Errorf("resource = %s %s", o.GetKind(), o.GetName())
	}
	if mode := field(t, o, "spec", "traffic", "apiKeyAuthentication", "mode"); mode != "Permissive" {
		t.Errorf("mode = %s", mode)
	}
	selector, _, _ := unstructured.NestedStringMap(o.Object, "spec", "traffic", "apiKeyAuthentication", "configMapSelector", "matchLabels")
	if selector[agentgateway.KeysLabel] != agentgateway.NoKeys {
		t.Errorf("selector = %v", selector)
	}
}

// The expiry is a condition more, in a policy of its own: what lets requests in is
// as it was, and a policy that lacks the condition is no reason to close a route.
func TestExpiredKeysAreRefusedByAPolicyOfTheirOwn(t *testing.T) {
	out := generate(t, v1alpha1.ProtectionProtected, nil)
	if len(out.Resources) != 3 {
		t.Fatalf("output = %+v", out)
	}
	o := out.Resources[2].Object
	traffic, _, _ := unstructured.NestedMap(o.Object, "spec", "traffic")
	if o.GetName() != "varco-orders-expiry" || len(traffic) != 1 || field(t, o, "spec", "traffic", "authorization", "action") != "Require" {
		t.Errorf("policy = %+v", o)
	}
	rules, _, _ := unstructured.NestedStringSlice(o.Object, "spec", "traffic", "authorization", "policy", "matchExpressions")
	if want := "!has(apiKey.expiresAt) || timestamp(request.startTime) < timestamp(apiKey.expiresAt)"; len(rules) != 1 || rules[0] != want {
		t.Errorf("rules = %q", rules)
	}
	if auth, _, _ := unstructured.NestedMap(out.Resources[1].Object.Object, "spec", "traffic"); len(auth) != 1 {
		t.Errorf("the authentication has more than itself: %v", auth)
	}
}

// The verifier is told the name of the Key, and nothing depends on it.
func TestTheUseOfAKeyIsTold(t *testing.T) {
	d := agentgateway.New(agentgateway.Options{Service: "varco-verifier", Port: 9443})
	if !d.Capabilities().LastUse || d.Capabilities().Service != "" || agentgateway.New(agentgateway.Options{}).Capabilities().LastUse {
		t.Errorf("capabilities = %+v", d.Capabilities())
	}
	api := driver.API{Host: host(), Name: "orders", Route: "varco-orders", Protection: v1alpha1.ProtectionProtected}
	with, err := d.Generate(api)
	if err != nil {
		t.Fatal(err)
	}
	without := generate(t, v1alpha1.ProtectionProtected, nil)
	if len(with.Resources) != len(without.Resources)+1 {
		t.Fatalf("output = %+v", with)
	}
	o := with.Resources[len(with.Resources)-1].Object
	traffic, _, _ := unstructured.NestedMap(o.Object, "spec", "traffic")
	if o.GetName() != "varco-orders-use" || len(traffic) != 1 || field(t, o, "spec", "traffic", "extAuth", "failureMode") != "FailOpen" ||
		field(t, o, "spec", "traffic", "extAuth", "http", "path") != `"/used/varco-orders"` {
		t.Errorf("policy = %+v", o)
	}
	told, _, _ := unstructured.NestedStringMap(o.Object, "spec", "traffic", "extAuth", "http", "addRequestHeaders")
	if len(told) != 1 || told[agentgateway.KeyHeader] != "apiKey.name" {
		t.Errorf("told = %v", told)
	}
	api.Protection = v1alpha1.ProtectionPublic
	if public, err := d.Generate(api); err != nil || len(public.Resources) != 1 {
		t.Errorf("a Public API tells a use: %+v, %v", public, err)
	}
}

// With a store the verifier is asked at every request, and the limit of each replica
// stays beside it.
func TestTheLimitIsAskedForAllTheReplicas(t *testing.T) {
	d := agentgateway.New(agentgateway.Options{Service: "varco-verifier", Port: 9443, SharedLimit: true})
	if c := d.Capabilities(); !c.RateLimitShared || c.RateLimitPerReplica {
		t.Errorf("capabilities = %+v", c)
	}
	if c := agentgateway.New(agentgateway.Options{SharedLimit: true}).Capabilities(); c.RateLimitShared || !c.RateLimitPerReplica {
		t.Errorf("without the verifier: %+v", c)
	}
	for _, protection := range []v1alpha1.Protection{v1alpha1.ProtectionProtected, v1alpha1.ProtectionPublic} {
		api := driver.API{Host: host(), Name: "orders", Route: "varco-orders", Protection: protection}
		for _, limited := range []bool{false, true} {
			if limited {
				api.RateLimit = &v1alpha1.RateLimit{Requests: 5, Unit: v1alpha1.RateLimitPerMinute}
			}
			out, err := d.Generate(api)
			if err != nil {
				t.Fatal(err)
			}
			found := map[string]*unstructured.Unstructured{}
			for _, r := range out.Resources {
				found[r.Object.GetName()] = r.Object
			}
			use := found[agentgateway.UseName(api.Route)]
			if found[agentgateway.LimitName(api.Route)] != nil != limited || use != nil != (limited || protection == v1alpha1.ProtectionProtected) {
				t.Errorf("%s, limited %v: %v", protection, limited, found)
			}
			if use == nil {
				continue
			}
			ask, _, _ := unstructured.NestedMap(use.Object, "spec", "traffic", "extAuth")
			http, _ := ask["http"].(map[string]any)
			want := `"/used/varco-orders"`
			if limited {
				want = `"/limit/varco-orders/5/minute"`
			}
			_, cached := ask["cache"]
			_, told := http["addRequestHeaders"]
			if http["path"] != want || cached == limited || told != (protection == v1alpha1.ProtectionProtected) || ask["failureMode"] != "FailOpen" {
				t.Errorf("%s, limited %v: %v", protection, limited, ask)
			}
		}
	}
}

// A route cannot wait for the policy on the Service of the verifier: agentgateway
// attaches it only once a route reaches the Service.
func TestNoRouteWaitsForThePatience(t *testing.T) {
	d := agentgateway.New(agentgateway.Options{Service: "varco-verifier", Port: 9443})
	common, err := d.Common(host())
	if err != nil || len(common) != 1 {
		t.Fatalf("common = %+v, %v", common, err)
	}
	if got := d.Status(host(), common[0].Object); got.Phase != driver.PhaseAccepted {
		t.Errorf("status = %+v", got)
	}
}

func TestRoutesDoNotShareKeys(t *testing.T) {
	a := generate(t, v1alpha1.ProtectionProtected, nil).Resources[0].Object.GetLabels()[agentgateway.KeysLabel]
	other, err := agentgateway.New(agentgateway.Options{}).Generate(driver.API{
		Host: host(), Name: "x", Route: "varco-orders-2", Protection: v1alpha1.ProtectionProtected,
	})
	if err != nil {
		t.Fatal(err)
	}
	if b := other.Resources[0].Object.GetLabels()[agentgateway.KeysLabel]; a == b {
		t.Errorf("two routes select the same Keys: %s", a)
	}
}

func TestRefusesWhatItDoesNotOffer(t *testing.T) {
	for name, change := range map[string]func(*driver.API){
		"rate limit of an unknown unit": func(a *driver.API) {
			a.RateLimit = &v1alpha1.RateLimit{Requests: 1, Unit: "hour"}
		},
		"rate limit of no requests": func(a *driver.API) {
			a.RateLimit = &v1alpha1.RateLimit{Requests: 0, Unit: v1alpha1.RateLimitPerSecond}
		},
		"external backend without a host": func(a *driver.API) { a.External = &driver.ExternalBackend{Port: 443} },
		"external backend without a port": func(a *driver.API) { a.External = &driver.ExternalBackend{Host: "example.org"} },
		"no route":                        func(a *driver.API) { a.Route = "" },
	} {
		t.Run(name, func(t *testing.T) {
			a := driver.API{Host: host(), Name: "orders", Route: "varco-orders", Protection: v1alpha1.ProtectionProtected}
			change(&a)
			if _, err := agentgateway.New(agentgateway.Options{}).Generate(a); err == nil {
				t.Error("generated")
			}
		})
	}
}

// policyWith returns the policy of a Protected API with the status the
// implementation of the Gateway wrote.
func policyWith(generation int64, ancestors ...any) *unstructured.Unstructured {
	pol := generate1().Object
	pol.SetGeneration(generation)
	if ancestors != nil {
		_ = unstructured.SetNestedSlice(pol.Object, ancestors, "status", "ancestors")
	}
	return pol
}

func generate1() driver.Resource {
	out, _ := agentgateway.New(agentgateway.Options{}).Generate(driver.API{
		Host: host(), Name: "orders", Route: "varco-orders", Protection: v1alpha1.ProtectionProtected,
	})
	return out.Resources[1]
}

func cond(kind, status, reason string, generation int64) any {
	return map[string]any{"type": kind, "status": status, "reason": reason, "message": "m", "observedGeneration": generation}
}

func ancestor(controller, name string, conditions ...any) any {
	return map[string]any{
		"ancestorRef": map[string]any{"name": name}, "controllerName": controller, "conditions": conditions,
	}
}

const ours = "example.com/gateway"

func TestStatus(t *testing.T) {
	good := func(g int64) []any {
		return []any{cond("Accepted", "True", "Valid", g), cond("Attached", "True", "Attached", g)}
	}
	for name, test := range map[string]struct {
		policy *unstructured.Unstructured
		want   driver.Phase
	}{
		"no status": {policyWith(1), driver.PhasePending},
		"accepted":  {policyWith(2, ancestor(ours, "public", good(2)...)), driver.PhaseAccepted},
		"about an older generation": {
			policyWith(3, ancestor(ours, "public", good(2)...)), driver.PhasePending,
		},
		"only accepted": {
			policyWith(1, ancestor(ours, "public", cond("Accepted", "True", "Valid", 1))), driver.PhasePending,
		},
		"not attached": {
			policyWith(1, ancestor(ours, "public", cond("Accepted", "True", "Valid", 1), cond("Attached", "False", "Pending", 1))),
			driver.PhasePending,
		},
		"rejected": {
			policyWith(1, ancestor(ours, "public", cond("Accepted", "False", "Invalid", 1), cond("Attached", "False", "Pending", 1))),
			driver.PhaseRejected,
		},
		"partially valid": {
			policyWith(1, ancestor(ours, "public", cond("Accepted", "True", "PartiallyValid", 1), cond("Attached", "True", "Attached", 1))),
			driver.PhasePartiallyValid,
		},
		"a stale attached beside a partially valid": {
			policyWith(2, ancestor(ours, "public", cond("Accepted", "True", "PartiallyValid", 2), cond("Attached", "True", "Attached", 1))),
			driver.PhasePending,
		},
		"another implementation": {
			policyWith(1, ancestor("example.org/other", "public", good(1)...)), driver.PhasePending,
		},
		"the summary of a policy attached nowhere": {
			policyWith(1, ancestor(ours, "StatusSummary", good(1)...)), driver.PhaseRejected,
		},
		"one Gateway accepts, another rejects": {
			policyWith(1, ancestor(ours, "a", good(1)...), ancestor(ours, "b", cond("Accepted", "False", "Invalid", 1))),
			driver.PhaseRejected,
		},
		"generation as a number read from JSON": {
			policyWith(1, ancestor(ours, "public", cond("Accepted", "True", "Valid", 1), cond("Attached", "True", "Attached", 1))),
			driver.PhaseAccepted,
		},
	} {
		t.Run(name, func(t *testing.T) {
			if got := agentgateway.New(agentgateway.Options{}).Status(host(), test.policy).Phase; got != test.want {
				t.Errorf("phase = %s, want %s", got, test.want)
			}
		})
	}
}

func TestEnforced(t *testing.T) {
	good := ancestor(ours, "public", cond("Accepted", "True", "Valid", 1), cond("Attached", "True", "Attached", 1))
	d := agentgateway.New(agentgateway.Options{})
	enforced := func(o *unstructured.Unstructured) bool {
		return d.Enforced(host(), routeNamed("varco-orders"), []*unstructured.Unstructured{o})
	}
	if !enforced(policyWith(1, good)) {
		t.Error("the policy of a Protected API in effect does not enforce")
	}
	if enforced(policyWith(1)) {
		t.Error("a policy without status enforces")
	}
	loosened := policyWith(1, good)
	_ = unstructured.SetNestedField(loosened.Object, "Permissive", "spec", "traffic", "apiKeyAuthentication", "mode")
	if enforced(loosened) {
		t.Error("a Permissive policy enforces")
	}
	widened := policyWith(1, good)
	_ = unstructured.SetNestedField(widened.Object, map[string]any{"allow": "all"}, "spec", "traffic", "authorization")
	if enforced(widened) {
		t.Error("a policy with more than Varco wrote enforces")
	}
	public := generate(t, v1alpha1.ProtectionPublic, nil).Resources[0].Object
	public.SetGeneration(1)
	_ = unstructured.SetNestedSlice(public.Object, []any{good}, "status", "ancestors")
	if enforced(public) {
		t.Error("the policy of a Public API enforces")
	}
	if d.Enforced(host(), routeNamed("varco-other"), []*unstructured.Unstructured{policyWith(1, good)}) {
		t.Error("the policy of another route enforces")
	}
}

// While an API moves its two routes exist together, each with a policy and
// Keys of its own: the policy of one never targets, selects the Keys of or is
// reported as a conflict for the other.
func TestTwoVersionsOfAnAPIBesideEachOther(t *testing.T) {
	d := agentgateway.New(agentgateway.Options{})
	keys := []driver.Key{{Name: "k", Consumer: "shop", Hash: "sha256:" + strings.Repeat("a", 64)}}
	api := func(route string, protection v1alpha1.Protection) driver.API {
		return driver.API{Host: host(), Name: "orders", Route: route, Protection: protection, Keys: keys}
	}
	old, err := d.Generate(api("varco-orders", v1alpha1.ProtectionProtected))
	if err != nil {
		t.Fatal(err)
	}
	next, err := d.Generate(api("varco-orders.2", v1alpha1.ProtectionPublic))
	if err != nil {
		t.Fatal(err)
	}
	var existing []*unstructured.Unstructured
	for _, res := range append(old.Resources, next.Resources...) {
		existing = append(existing, res.Object)
	}
	for _, route := range []string{"varco-orders", "varco-orders.2"} {
		if found := d.Conflicts(api(route, v1alpha1.ProtectionProtected), existing); len(found) != 0 {
			t.Errorf("the other version is a conflict for %s: %+v", route, found)
		}
	}
	if old.Resources[1].Object.GetName() == next.Resources[0].Object.GetName() {
		t.Error("the two versions share a policy")
	}
	// The Keys one selects are not the ones the other selects.
	selector := func(o *unstructured.Unstructured) string {
		return field(t, o, "spec", "traffic", "apiKeyAuthentication", "configMapSelector", "matchLabels", agentgateway.KeysLabel)
	}
	if selector(old.Resources[1].Object) == selector(next.Resources[0].Object) {
		t.Error("the two versions select the same Keys")
	}
}

// The limit is a policy of its own on the route: the policy that decides who is
// let in is the same with and without it, for a Protected and for a Public API.
func TestRateLimitIsAPolicyOfItsOwn(t *testing.T) {
	for _, protection := range []v1alpha1.Protection{v1alpha1.ProtectionProtected, v1alpha1.ProtectionPublic} {
		for unit, want := range map[v1alpha1.RateLimitUnit]string{
			v1alpha1.RateLimitPerSecond: "Seconds", v1alpha1.RateLimitPerMinute: "Minutes",
		} {
			t.Run(string(protection)+" per "+string(unit), func(t *testing.T) {
				a := driver.API{
					Host: host(), Name: "orders", Route: "varco-orders", Protection: protection,
					Keys: drivertest.Keys(), RateLimit: &v1alpha1.RateLimit{Requests: 30, Unit: unit},
				}
				limited, err := agentgateway.New(agentgateway.Options{}).Generate(a)
				if err != nil {
					t.Fatal(err)
				}
				a.RateLimit = nil
				plain, err := agentgateway.New(agentgateway.Options{}).Generate(a)
				if err != nil {
					t.Fatal(err)
				}
				if len(limited.Resources) != len(plain.Resources)+1 {
					t.Fatalf("%d resources, %d without the limit", len(limited.Resources), len(plain.Resources))
				}
				for i, res := range plain.Resources {
					if !equality.Semantic.DeepEqual(res, limited.Resources[i]) {
						t.Errorf("resource %d changes with the limit: %+v", i, limited.Resources[i])
					}
				}
				o := limited.Resources[len(limited.Resources)-1].Object
				if o.GetName() != "varco-orders-limit" || o.GetNamespace() != "apim" || o.GetKind() != agentgateway.PolicyKind {
					t.Errorf("resource = %s %s/%s", o.GetKind(), o.GetNamespace(), o.GetName())
				}
				targets, _, _ := unstructured.NestedSlice(o.Object, "spec", "targetRefs")
				if len(targets) != 1 || targets[0].(map[string]any)["kind"] != "HTTPRoute" || targets[0].(map[string]any)["name"] != "varco-orders" {
					t.Errorf("targets = %v", targets)
				}
				traffic, _, _ := unstructured.NestedMap(o.Object, "spec", "traffic")
				if len(traffic) != 1 {
					t.Errorf("the policy sets more than the limit: %v", traffic)
				}
				local, _, _ := unstructured.NestedSlice(traffic, "rateLimit", "local")
				if len(local) != 1 {
					t.Fatalf("local = %v", local)
				}
				rule := local[0].(map[string]any)
				if rule["requests"] != int64(30) || rule["unit"] != want || len(rule) != 2 {
					t.Errorf("rule = %v", rule)
				}
			})
		}
	}
}

// The answers to browsers are a policy of its own too, which never lets the
// browser out of the header of the Key.
func TestCORSIsAPolicyOfItsOwn(t *testing.T) {
	everything := []any{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"}
	origin := []v1alpha1.CORSOrigin{"https://app.example.com"}
	for name, tt := range map[string]struct {
		protection       v1alpha1.Protection
		cors             v1alpha1.CORS
		methods, headers []any
	}{
		"defaults": {
			v1alpha1.ProtectionProtected, v1alpha1.CORS{AllowedOrigins: origin},
			everything, []any{"Authorization", "Content-Type"},
		},
		"protected without the header of the Key": {
			v1alpha1.ProtectionProtected,
			v1alpha1.CORS{AllowedOrigins: origin, AllowedMethods: []v1alpha1.CORSMethod{"GET"}, AllowedHeaders: []v1alpha1.CORSHeader{"X-Trace"}},
			[]any{"GET"}, []any{"X-Trace", "Authorization"},
		},
		"protected that names it": {
			"", v1alpha1.CORS{AllowedOrigins: origin, AllowedHeaders: []v1alpha1.CORSHeader{"authorization"}},
			everything, []any{"authorization"},
		},
		"protected with every header": {
			v1alpha1.ProtectionProtected, v1alpha1.CORS{AllowedOrigins: origin, AllowedHeaders: []v1alpha1.CORSHeader{"*"}},
			everything, []any{"*"},
		},
		"public": {
			v1alpha1.ProtectionPublic, v1alpha1.CORS{AllowedOrigins: origin, AllowedHeaders: []v1alpha1.CORSHeader{"X-Trace"}},
			everything, []any{"X-Trace"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			a := driver.API{
				Host: host(), Name: "orders", Route: "varco-orders", Protection: tt.protection, Keys: drivertest.Keys(),
			}
			plain, err := agentgateway.New(agentgateway.Options{}).Generate(a)
			if err != nil {
				t.Fatal(err)
			}
			a.CORS = &tt.cors
			out, err := agentgateway.New(agentgateway.Options{}).Generate(a)
			if err != nil {
				t.Fatal(err)
			}
			last := len(out.Resources) - 1
			if !equality.Semantic.DeepEqual(plain.Resources, out.Resources[:last]) {
				t.Errorf("the other resources change with CORS")
			}
			o := out.Resources[last].Object
			traffic, _, _ := unstructured.NestedMap(o.Object, "spec", "traffic")
			want := map[string]any{"cors": map[string]any{
				"allowOrigins": []any{"https://app.example.com"}, "allowMethods": tt.methods, "allowHeaders": tt.headers,
				"maxAge": int64(600),
			}}
			if o.GetName() != "varco-orders-cors" || !equality.Semantic.DeepEqual(traffic, want) {
				t.Errorf("%s = %v, want %v", o.GetName(), traffic, want)
			}
			if got := agentgateway.New(agentgateway.Options{}).Conflicts(driver.API{Host: host(), Route: "varco-orders"}, []*unstructured.Unstructured{o}); len(got) != 0 {
				t.Errorf("the policy of Varco is a conflict: %+v", got)
			}
		})
	}
}

// The limit policy of Varco sits beside the policy that decides who is let in
// without changing what Enforced says of it, and its presence is not a rival.
func TestEnforcedWithARateLimit(t *testing.T) {
	a := driver.API{
		Host: host(), Name: "orders", Route: "varco-orders", Protection: v1alpha1.ProtectionProtected,
		Keys: drivertest.Keys(), RateLimit: &v1alpha1.RateLimit{Requests: 1, Unit: v1alpha1.RateLimitPerMinute},
	}
	out, err := agentgateway.New(agentgateway.Options{}).Generate(a)
	if err != nil {
		t.Fatal(err)
	}
	existing := []*unstructured.Unstructured{policyWith(1, ancestor(ours, "public",
		cond("Accepted", "True", "Valid", 1), cond("Attached", "True", "Attached", 1)))}
	for _, res := range out.Resources {
		if res.Object.GetName() == "varco-orders-limit" {
			existing = append(existing, res.Object)
		}
	}
	if len(existing) != 2 {
		t.Fatalf("no limit policy among %d resources", len(out.Resources))
	}
	d := agentgateway.New(agentgateway.Options{})
	if !d.Enforced(host(), routeNamed("varco-orders"), existing) {
		t.Error("a route with a limit policy beside its own is not enforced")
	}
	if got := d.Conflicts(driver.API{Host: host(), Route: "varco-orders"}, existing); len(got) != 0 {
		t.Errorf("the limit policy of Varco is a conflict: %+v", got)
	}
}

func external(t *testing.T, protection v1alpha1.Protection, tls bool) driver.Output {
	t.Helper()
	out, err := agentgateway.New(agentgateway.Options{}).Generate(driver.API{
		Host: host(), Name: "orders", Route: "varco-orders", Protection: protection, Keys: drivertest.Keys(),
		External: &driver.ExternalBackend{Host: "partner.example.com", Port: 8443, TLS: tls},
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// An external host is an AgentgatewayBackend with a static host and port, and
// the route reaches it by a reference to that resource. TLS is the policy tls of
// the backend, with nothing in it: system certificate authorities, the name of
// the host. No credentials are written: not for the host, not for a provider.
func TestExternalBackend(t *testing.T) {
	for _, protection := range []v1alpha1.Protection{v1alpha1.ProtectionProtected, v1alpha1.ProtectionPublic} {
		out := external(t, protection, true)
		backend := out.Resources[0].Object
		if backend.GetKind() != "AgentgatewayBackend" || backend.GetName() != "varco-orders-backend" || backend.GetNamespace() != "apim" {
			t.Fatalf("%s: first = %s %s/%s", protection, backend.GetKind(), backend.GetNamespace(), backend.GetName())
		}
		static, _, _ := unstructured.NestedMap(backend.Object, "spec", "static")
		if static["host"] != "partner.example.com" || static["port"] != int64(8443) || len(static) != 2 {
			t.Errorf("static = %v", static)
		}
		spec, _ := backend.Object["spec"].(map[string]any)
		if policies, _ := spec["policies"].(map[string]any); len(spec) != 2 || len(policies) != 1 || policies["tls"] == nil {
			t.Errorf("spec = %v", spec)
		}
		ref := out.BackendRef
		if ref == nil || string(*ref.Group) != "agentgateway.dev" || string(*ref.Kind) != "AgentgatewayBackend" ||
			ref.Name != "varco-orders-backend" || ref.Namespace != nil || ref.Port != nil {
			t.Errorf("reference = %+v", ref)
		}
		// The protection is what it is without a backend, with the backend first.
		plain := generate(t, protection, drivertest.Keys())
		if len(out.Resources) != len(plain.Resources)+1 || !equality.Semantic.DeepEqual(out.Resources[1:], plain.Resources) {
			t.Errorf("%s: the other resources changed", protection)
		}
	}
}

func TestExternalBackendWithoutTLS(t *testing.T) {
	out := external(t, v1alpha1.ProtectionPublic, false)
	spec, _ := out.Resources[0].Object.Object["spec"].(map[string]any)
	if _, has := spec["policies"]; has || len(spec) != 1 {
		t.Errorf("spec = %v", spec)
	}
}

func TestStatusOfABackend(t *testing.T) {
	backend := func(generation int64, status, reason string) *unstructured.Unstructured {
		o := external(t, v1alpha1.ProtectionPublic, true).Resources[0].Object.DeepCopy()
		o.SetGeneration(generation)
		if status != "" {
			_ = unstructured.SetNestedSlice(o.Object, []any{map[string]any{
				"type": "Accepted", "status": status, "reason": reason, "observedGeneration": generation,
			}}, "status", "conditions")
		}
		return o
	}
	for name, test := range map[string]struct {
		object *unstructured.Unstructured
		want   driver.Phase
	}{
		"no status":     {backend(1, "", ""), driver.PhasePending},
		"accepted":      {backend(1, "True", "Accepted"), driver.PhaseAccepted},
		"partly":        {backend(1, "True", "PartiallyValid"), driver.PhasePartiallyValid},
		"not accepted":  {backend(1, "False", "TranslationError"), driver.PhaseRejected},
		"older verdict": {func() *unstructured.Unstructured { o := backend(1, "True", "Accepted"); o.SetGeneration(2); return o }(), driver.PhasePending},
	} {
		if got := agentgateway.New(agentgateway.Options{}).Status(host(), test.object); got.Phase != test.want {
			t.Errorf("%s: %s, want %s", name, got.Phase, test.want)
		}
	}
}
