// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

//go:build cluster

package main

// The rate limit of an API on the real cluster and over real traffic (see
// agentgateway_cluster_test.go for the environment). Every burst is logged with
// the status of each request and how long it took, so that what is claimed is
// what was measured. Each replica of the proxy counts on its own, so what is
// expected depends on how many there are (PROXY_REPLICAS of dev/cluster/up.sh).

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/internal/controller"
	"github.com/mattia33011/varcogateway/internal/driver/agentgateway"
	"github.com/mattia33011/varcogateway/internal/driver/envoygateway"
	"github.com/mattia33011/varcogateway/internal/httpapi"
)

// proxies is how many replicas of the proxy the cluster has.
func (e *e2e) proxies() int {
	e.t.Helper()
	list := &unstructured.UnstructuredList{}
	list.SetAPIVersion("apps/v1")
	list.SetKind("DeploymentList")
	in, label := e2eNamespace, "gateway.networking.k8s.io/gateway-name"
	if onEnvoy() {
		in, label = envoyNamespace, "gateway.envoyproxy.io/owning-gateway-name"
	}
	if err := e.kube.List(e.t.Context(), list, client.InNamespace(in), client.MatchingLabels{label: "varco"}); err != nil {
		e.t.Fatal(err)
	}
	if len(list.Items) != 1 {
		e.t.Fatalf("%d Deployments of the proxy", len(list.Items))
	}
	n, found, err := unstructured.NestedInt64(list.Items[0].Object, "spec", "replicas")
	if err != nil || !found || n < 1 {
		e.t.Fatalf("replicas of the proxy: %d, %t, %v", n, found, err)
	}
	return int(n)
}

// enough is how many requests spend a limit of a few on every one of the proxies,
// when each request reaches one of them by chance.
func enough(proxies, one int) int {
	if proxies == 1 {
		return one
	}
	return 20 * proxies
}

// refilled is how many more requests than the limit of five a second can pass
// while a burst takes the given time: the counter fills five a second.
func refilled(took time.Duration) int {
	return int(took.Seconds()*5) + 1
}

// burst sends n requests one after the other, as fast as the answers come, and
// returns the status of each and how long it took.
func (e *e2e) burst(host, path, key string, n int) ([]int, time.Duration) {
	e.t.Helper()
	statuses := make([]int, 0, n)
	start := time.Now()
	for range n {
		status, _ := e.requestAt(host, path, key)
		statuses = append(statuses, status)
	}
	return statuses, time.Since(start)
}

func tally(statuses []int, status int) int {
	return len(statuses) - len(slices.DeleteFunc(slices.Clone(statuses), func(s int) bool { return s == status }))
}

// refill waits until the counter of a limit per second is full again.
func refill() { time.Sleep(2 * time.Second) }

func (e *e2e) limitPolicy(route string) (*unstructured.Unstructured, bool) {
	e.t.Helper()
	p := &unstructured.Unstructured{}
	p.SetGroupVersionKind(e.on.limit)
	err := e.kube.Get(e.t.Context(), client.ObjectKey{Namespace: e2eNamespace, Name: route + "-limit"}, p)
	if apierrors.IsNotFound(err) {
		return nil, false
	}
	if err != nil {
		e.t.Fatal(err)
	}
	return p, true
}

func (e *e2e) awaitLimitPolicy(route string, present bool) {
	e.t.Helper()
	e.eventually(fmt.Sprintf("the limit policy of %s present=%v", route, present), func() (bool, string) {
		_, found := e.limitPolicy(route)
		return found == present, fmt.Sprintf("present %v", found)
	})
}

func (e *e2e) stayReady(name string, seconds int) {
	e.t.Helper()
	for range seconds * 4 {
		if a := e.api(name); a.Status == nil || *a.Status != httpapi.ApiStatusReady {
			e.t.Fatalf("%s is not ready: %s", name, describe(a))
		}
		time.Sleep(250 * time.Millisecond)
	}
}

func TestRateLimitOnAGateway(t *testing.T) {
	e := newE2E(t)
	e.eventually("the Gateway to be available", func() (bool, string) {
		res := e.i.request("GET", "http://"+e.i.address+"/api/v1/gateways", "")
		return res.status == http.StatusOK && strings.Contains(res.body, `"available":true`), fmt.Sprintf("%d %.200s", res.status, res.body)
	})
	before := e.settled()
	proxies := e.proxies()
	t.Logf("%d proxies", proxies)

	// The panel is told that the limit is counted by each replica, and in which units.
	e.step("the Gateway says what it offers", func() {
		var list struct {
			Items []httpapi.Gateway `json:"items"`
		}
		e.i.sendJSON("GET", "/api/v1/gateways", "", http.StatusOK, &list)
		if len(list.Items) != 1 {
			t.Fatalf("gateways = %+v", list.Items)
		}
		c := list.Items[0].Capabilities
		t.Logf("capabilities: units %v, per replica %v", c.RateLimitUnits, c.RateLimitPerReplica)
		if !c.RateLimitPerReplica || len(c.RateLimitUnits) != 2 {
			t.Errorf("capabilities = %+v", c)
		}
	})

	var key httpapi.KeyCreated
	e.step("a protected API with a limit of 5 per second", func() {
		e.deployLimited("orders", "protected", "/orders", `{"requests":5,"unit":"second"}`)
		e.awaitReady("orders")
		key = e.createKey("/api/v1/apis/orders/keys", `{"name":"web-shop"}`)
		e.awaitStatus("/orders", key.Value, http.StatusOK)
		policy, ok := e.limitPolicy(controller.RouteName("orders"))
		if !ok {
			t.Fatal("no limit policy in the cluster")
		}
		spec, _, _ := unstructured.NestedMap(policy.Object, "spec")
		t.Logf("limit policy: %v", spec)
		if a := e.api("orders"); a.Draft.RateLimit == nil || a.Draft.RateLimit.Requests != 5 {
			t.Errorf("the API does not say it has a limit: %+v", a.Draft.RateLimit)
		}
	})

	e.step("beyond the limit 429, below it 200", func() {
		refill()
		n := enough(proxies, 12)
		statuses, took := e.burst(e2eHost, "/orders", key.Value, n)
		t.Logf("%d requests with a key in %s: %v", n, took.Round(time.Millisecond), statuses)
		if ok, limited := tally(statuses, 200), tally(statuses, 429); ok < 5*proxies || ok > proxies*(6+refilled(took)) || limited == 0 || ok+limited != n {
			t.Errorf("%d answered 200 and %d answered 429 of %d: %v", ok, limited, n, statuses)
		}
		// The 429 comes from the Gateway, with its own words.
		status, body := e.request("/orders", key.Value)
		if status != http.StatusTooManyRequests || strings.TrimSpace(body) != e.on.throttleBody {
			t.Errorf("beyond the limit: %d %q, want 429 %q", status, body, e.on.throttleBody)
		}

		// Three a second is below five a second: every one is answered.
		refill()
		var slow []int
		for range 12 {
			status, _ := e.request("/orders", key.Value)
			slow = append(slow, status)
			time.Sleep(330 * time.Millisecond)
		}
		t.Logf("12 requests with a key, one every 330 ms: %v", slow)
		if tally(slow, 200) != 12 {
			t.Errorf("below the limit: %v", slow)
		}
	})

	e.step("a protected API refuses a request without a key with 401 whatever the limit, and that request is not counted", func() {
		refill()
		exhausted, _ := e.burst(e2eHost, "/orders", key.Value, enough(proxies, 12))
		// The counter is empty now.
		noKey, tookNoKey := e.burst(e2eHost, "/orders", "", 30)
		wrong, _ := e.burst(e2eHost, "/orders", "vk_wrong", 10)
		t.Logf("exhausted with a key: %v", exhausted)
		t.Logf("30 requests without a key while it is empty, in %s: %d x 401, %d x other",
			tookNoKey.Round(time.Millisecond), tally(noKey, 401), 30-tally(noKey, 401))
		if tally(noKey, 401) != 30 || tally(wrong, 401) != 10 {
			t.Errorf("without a key %v, with a wrong one %v", noKey, wrong)
		}
		status, body := e.request("/orders", "")
		if status != http.StatusUnauthorized || strings.TrimSpace(body) != e.on.refusalBody {
			t.Errorf("without a key: %d %q", status, body)
		}

		// A request without a key takes nothing from the counter: after a full
		// refill, 40 of them and then the five that the counter allows.
		refill()
		e.burst(e2eHost, "/orders", "", 40)
		statuses, took := e.burst(e2eHost, "/orders", key.Value, 8)
		t.Logf("after 40 requests without a key, 8 with a key in %s: %v", took.Round(time.Millisecond), statuses)
		// At least five: the requests without a key took nothing. The upper
		// bound allows what the counter refills while a slow runner sends them.
		if ok := tally(statuses, 200); ok < 5 || ok > proxies*(6+refilled(took)) {
			t.Errorf("requests without a key were counted: %v", statuses)
		}
	})

	e.step("the check of Varco is not confused by an empty counter", func() {
		refill()
		e.burst(e2eHost, "/orders", key.Value, enough(proxies, 12))
		// A new Key makes Varco look at the API again, with its request without a key.
		second := e.createKey("/api/v1/consumers/web-shop/keys", `{"note":"second"}`)
		e.burst(e2eHost, "/orders", key.Value, enough(proxies, 12))
		e.stayReady("orders", 6)
		e.awaitStatus("/orders", second.Value, http.StatusOK)
		if strings.Contains(e.i.Logs(), "taken away") {
			t.Errorf("Varco took a route away")
		}
	})

	e.step("a public API is limited as well, with no key", func() {
		e.deployLimited("catalog", "public", "/catalog", `{"requests":3,"unit":"minute"}`)
		e.awaitReady("catalog")
		e.awaitStatus("/catalog", "", http.StatusOK)
		// The three of the minute are not all gone: the counter may be new or used.
		n := enough(proxies, 8)
		statuses, took := e.burst(e2eHost, "/catalog", "", n)
		t.Logf("%d requests without a key to a public API of 3 per minute, in %s: %v", n, took.Round(time.Millisecond), statuses)
		if tally(statuses, 200) > 3*proxies || tally(statuses, 429) < 4 || tally(statuses, 200)+tally(statuses, 429) != n {
			t.Errorf("public API: %v", statuses)
		}
		// The protected one is as it was.
		e.expectStatus("/orders", "", http.StatusUnauthorized)
	})

	e.step("the limit is changed, in place", func() {
		e.change("orders", func(d *httpapi.ApiSpec) { d.RateLimit = &httpapi.RateLimit{Requests: 2, Unit: httpapi.Second} })
		e.eventually("two a second", func() (bool, string) {
			refill()
			statuses, took := e.burst(e2eHost, "/orders", key.Value, enough(proxies, 8))
			return tally(statuses, 200) >= 2*proxies && tally(statuses, 200) <= proxies*(3+int(took.Seconds()*2)), fmt.Sprint(statuses)
		})
		refill()
		statuses, took := e.burst(e2eHost, "/orders", key.Value, enough(proxies, 8))
		t.Logf("limit 2 per second, %d requests in %s: %v", len(statuses), took.Round(time.Millisecond), statuses)
		e.awaitReady("orders")
	})

	e.step("the limit is removed", func() {
		e.change("orders", func(d *httpapi.ApiSpec) { d.RateLimit = nil })
		e.awaitLimitPolicy(controller.RouteName("orders"), false)
		e.eventually("no refusal by the limit any more", func() (bool, string) {
			statuses, took := e.burst(e2eHost, "/orders", key.Value, 60)
			t.Logf("no limit, 60 requests in %s: %d x 200", took.Round(time.Millisecond), tally(statuses, 200))
			return tally(statuses, 200) == 60, fmt.Sprint(statuses)
		})
		e.expectStatus("/orders", "", http.StatusUnauthorized)
		e.awaitReady("orders")
	})

	e.step("an address change keeps the limit on both versions", func() {
		e.change("orders", func(d *httpapi.ApiSpec) { d.RateLimit = &httpapi.RateLimit{Requests: 4, Unit: httpapi.Second} })
		e.awaitLimitPolicy(controller.RouteName("orders"), true)
		e.awaitReady("orders")
		refill()

		oldWithKey := e.watch("old with key", e2eHost, "/orders", key.Value)
		oldNoKey := e.watch("old without key", e2eHost, "/orders", "")
		newWithKey := e.watch("new with key", e2eHost, "/v2", key.Value)
		newNoKey := e.watch("new without key", e2eHost, "/v2", "")
		time.Sleep(time.Second)
		start := time.Now()

		e.change("orders", func(d *httpapi.ApiSpec) { d.Address.PathPrefix = new("/v2") })
		e.awaitPrevious("orders", true)
		e.eventually("both versions, each with its limit", func() (bool, string) {
			_, a := e.limitPolicy(controller.RouteName("orders"))
			_, b := e.limitPolicy(controller.SpareRouteName("orders"))
			return a && b, fmt.Sprintf("old %v new %v", a, b)
		})
		e.awaitReady("orders")
		took := time.Since(start)
		e.awaitStatus("/orders", "", http.StatusNotFound)
		time.Sleep(time.Second)
		ow, on, nw, nn := oldWithKey.stop(), oldNoKey.stop(), newWithKey.stop(), newNoKey.stop()
		t.Logf("prefix change with a limit of 4 per second took %s; with key: old %d requests (%s), new %d (%s); without key: old %d (%s), new %d (%s)",
			took.Round(100*time.Millisecond), total(ow), summary(ow), total(nw), summary(nw), total(on), summary(on), total(nn), summary(nn))
		never(t, "old without key", on, http.StatusOK)
		never(t, "new without key", nn, http.StatusOK)
		never(t, "old without key", on, http.StatusTooManyRequests)
		never(t, "new without key", nn, http.StatusTooManyRequests)
		// Each route counts on its own, in each proxy at most 4 a second and the 4 that the full counter holds.
		for label, runs := range map[string][]stretch{"old": ow, "new": nw} {
			first, last := runs[0].first, runs[len(runs)-1].last
			allowed := proxies * (int(last.Sub(first).Seconds()*4) + 8)
			if ok := countOf(runs, 200); ok > allowed || countOf(runs, 429) == 0 {
				t.Errorf("%s version: %d x 200 in %s (at most %d), %d x 429", label, ok, last.Sub(first).Round(time.Millisecond), allowed, countOf(runs, 429))
			}
		}
		e.awaitLimitPolicy(controller.RouteName("orders"), false)
		if _, ok := e.limitPolicy(controller.SpareRouteName("orders")); !ok {
			t.Error("the new version lost its limit")
		}
		refill()
		statuses, took := e.burst(e2eHost, "/v2", key.Value, enough(proxies, 12))
		t.Logf("new address after the change, %d requests: %v", len(statuses), statuses)
		if ok := tally(statuses, 200); ok < 4*proxies || ok > proxies*(5+int(took.Seconds()*4)) {
			t.Errorf("the new address does not hold the limit: %v", statuses)
		}
	})

	e.step("a policy of others with only a rate limit is no conflict", func() {
		e.deploy("plain", "protected", "/plain")
		e.awaitReady("plain")
		plainKey := e.createKey("/api/v1/apis/plain/keys", `{"name":"lab"}`)
		e.awaitStatus("/plain", plainKey.Value, http.StatusOK)
		theirs := &unstructured.Unstructured{Object: map[string]any{
			"metadata": map[string]any{"name": "e2e-their-limit", "namespace": e2eNamespace},
			"spec": map[string]any{
				"targetRefs": []any{target("Gateway", "varco")},
				"traffic": map[string]any{"rateLimit": map[string]any{
					"local": []any{map[string]any{"requests": int64(2), "unit": "Minutes"}},
				}},
			},
		}}
		theirs.SetGroupVersionKind(agentgateway.PolicyGVK)
		if onEnvoy() {
			theirs.SetGroupVersionKind(envoygateway.BackendTrafficPolicyGVK)
			theirs.Object["spec"] = map[string]any{
				"targetRefs": []any{target("Gateway", "varco")},
				"rateLimit": map[string]any{"local": map[string]any{"rules": []any{
					map[string]any{"limit": map[string]any{"requests": int64(2), "unit": "Minute"}},
				}}},
			}
		}
		if err := e.kube.Create(t.Context(), theirs); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { e.remove(theirs) })
		// A route with no limit of its own takes theirs; the API stays ready and
		// is not in error for a foreign policy.
		e.eventually("their limit to apply", func() (bool, string) {
			statuses, _ := e.burst(e2eHost, "/plain", plainKey.Value, 6)
			return tally(statuses, 429) > 0, fmt.Sprint(statuses)
		})
		// The Gateway tells Varco that a policy of others changed, and the API is
		// looked at again: it may wait a moment, but it is never in error.
		for range 20 {
			if a := e.api("plain"); a.Status != nil && *a.Status == httpapi.ApiStatusError {
				t.Fatalf("plain is in error for a policy that only limits: %s", describe(a))
			}
			time.Sleep(250 * time.Millisecond)
		}
		e.awaitReady("plain")
		e.expectStatus("/plain", "", http.StatusUnauthorized)
		a := e.api("plain")
		t.Logf("API %q with a policy of others that only limits: %s", "plain", describe(a))
		// The limit of Varco on the route of orders replaces theirs on the Gateway.
		e.remove(theirs)
	})

	e.step("deleting the APIs and the Consumers leaves nothing behind", func() {
		for _, name := range []string{"orders", "catalog", "plain"} {
			e.i.sendJSON("DELETE", "/api/v1/apis/"+name, "", http.StatusAccepted, nil)
		}
		for _, name := range []string{"web-shop", "lab"} {
			e.i.sendJSON("DELETE", "/api/v1/consumers/"+name, "", http.StatusAccepted, nil)
		}
		e.eventually("the cluster to be as it was", func() (bool, string) {
			after := e.inventory()
			return slices.Equal(before, after), fmt.Sprintf("before %v, now %v", before, after)
		})
	})

	if strings.Contains(e.i.Logs(), `"level":"ERROR"`) {
		t.Errorf("errors in the log of Varco")
	}
}

// Each replica of the proxy counts on its own, and Varco tells how many there are.
func TestRateLimitWithSeveralReplicas(t *testing.T) {
	e := newE2E(t)
	before := e.settled()
	replicas := func() int {
		var list struct {
			Items []httpapi.Gateway `json:"items"`
		}
		e.i.sendJSON("GET", "/api/v1/gateways", "", http.StatusOK, &list)
		if len(list.Items) != 1 || list.Items[0].Replicas == nil {
			return 0
		}
		return *list.Items[0].Replicas
	}
	scale := func(ctx context.Context, n int) {
		if onEnvoy() {
			e.scaleEnvoy(ctx, n)
			return
		}
		proxy := &unstructured.Unstructured{}
		proxy.SetAPIVersion("apps/v1")
		proxy.SetKind("Deployment")
		proxy.SetNamespace(e2eNamespace)
		proxy.SetName("varco")
		if err := e.kube.Patch(ctx, proxy, client.RawPatch(types.MergePatchType,
			fmt.Appendf(nil, `{"spec":{"replicas":%d}}`, n))); err != nil {
			t.Errorf("scale the proxy to %d: %v", n, err)
		}
	}
	await := func(n int) {
		e.eventually(fmt.Sprintf("%d replicas", n), func() (bool, string) {
			got := replicas()
			return got == n, fmt.Sprint(got)
		})
	}

	from, to := e.proxies(), 3
	if from == to {
		to = 2
	}
	await(from)
	t.Cleanup(func() { scale(context.Background(), from) })
	e.step(fmt.Sprintf("Varco counts %d replicas", to), func() {
		scale(t.Context(), to)
		await(to)
	})
	e.step(fmt.Sprintf("5 per minute lets through up to %d", 5*to), func() {
		e.deployLimited("spread", "public", "/spread", `{"requests":5,"unit":"minute"}`)
		e.awaitReady("spread")
		// A new route can answer for a moment without its limit.
		time.Sleep(3 * time.Second)
		// Every request is a new connection, which can reach another replica.
		statuses, took := e.burst(e2eHost, "/spread", "", 90)
		passed, refused := tally(statuses, http.StatusOK), tally(statuses, http.StatusTooManyRequests)
		t.Logf("5 per minute, %d replicas, 90 requests in %s: %d x 200, %d x 429", to, took.Round(time.Millisecond), passed, refused)
		if passed <= 5 || passed > 5*to || passed+refused != 90 {
			t.Errorf("%d x 200 and %d x 429 of 90", passed, refused)
		}
	})
	e.step(fmt.Sprintf("and %d again", from), func() {
		scale(t.Context(), from)
		await(from)
	})
	e.step("deleting the API leaves nothing behind", func() {
		e.i.sendJSON("DELETE", "/api/v1/apis/spread", "", http.StatusAccepted, nil)
		e.eventually("the cluster to be as it was", func() (bool, string) {
			after := e.inventory()
			return slices.Equal(before, after), fmt.Sprintf("before %v, now %v", before, after)
		})
	})
}

// scaleEnvoy sets the replicas as an Operator does, with an EnvoyProxy of the class.
func (e *e2e) scaleEnvoy(ctx context.Context, n int) {
	e.t.Helper()
	settings := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "gateway.envoyproxy.io/v1alpha1", "kind": "EnvoyProxy",
		"metadata": map[string]any{"name": "replicas", "namespace": envoyNamespace},
		"spec": map[string]any{"provider": map[string]any{
			"type": "Kubernetes", "kubernetes": map[string]any{"envoyDeployment": map[string]any{"replicas": int64(n)}},
		}},
	}}
	patch := fmt.Appendf(nil, `{"spec":%s}`, mustJSON(settings.Object["spec"]))
	err := e.kube.Create(ctx, settings.DeepCopy())
	if apierrors.IsAlreadyExists(err) {
		err = e.kube.Patch(ctx, settings, client.RawPatch(types.MergePatchType, patch))
	}
	if err != nil {
		e.t.Errorf("scale the proxy to %d: %v", n, err)
	}
	class := &gatewayv1.GatewayClass{}
	class.Name = "envoy"
	if err := e.kube.Patch(ctx, class, client.RawPatch(types.MergePatchType, []byte(
		`{"spec":{"parametersRef":{"group":"gateway.envoyproxy.io","kind":"EnvoyProxy","name":"replicas","namespace":"`+envoyNamespace+`"}}}`))); err != nil {
		e.t.Errorf("the settings of the class: %v", err)
	}
}

func mustJSON(v any) []byte {
	text, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return text
}
