// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

//go:build cluster

package main

// What is only of Envoy Gateway, on a real cluster and over real traffic (see
// agentgateway_cluster_test.go for the environment, and
// implementation_cluster_test.go for the scenarios it shares): the connections
// that outlive the listener they were accepted on, the verifier that goes away,
// the policies of others, and the replicas of the proxy.

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/mattia33011/varcogateway/internal/controller"
	"github.com/mattia33011/varcogateway/internal/driver"
	"github.com/mattia33011/varcogateway/internal/driver/envoygateway"
	"github.com/mattia33011/varcogateway/internal/httpapi"
)

// newEnvoyE2E is Varco on a cluster with Envoy Gateway, and what the cluster
// held before.
func newEnvoyE2E(t *testing.T) (*e2e, []string) {
	t.Helper()
	if !onEnvoy() {
		t.Skip("only for Envoy Gateway")
	}
	e := newE2E(t)
	e.eventually("the Gateway to be available", func() (bool, string) {
		res := e.i.request("GET", "http://"+e.i.address+"/api/v1/gateways", "")
		return res.status == http.StatusOK && strings.Contains(res.body, `"available":true`), fmt.Sprintf("%d %.200s", res.status, res.body)
	})
	return e, e.settled()
}

// leave deletes the APIs and the Consumers, and waits for the cluster to be as it
// was.
func (e *e2e) leave(before []string, apis, consumers []string) {
	e.t.Helper()
	for _, name := range apis {
		e.i.sendJSON("DELETE", "/api/v1/apis/"+name, "", http.StatusAccepted, nil)
	}
	for _, name := range consumers {
		e.i.sendJSON("DELETE", "/api/v1/consumers/"+name, "", http.StatusAccepted, nil)
	}
	e.eventually("the cluster to be as it was", func() (bool, string) {
		after := e.inventory()
		return slices.Equal(before, after), fmt.Sprintf("before %v, now %v", before, after)
	})
}

// idle is a connection that is opened now and used once, later.
type idle struct{ conn net.Conn }

func (e *e2e) openIdle(n int) []idle {
	e.t.Helper()
	var list []idle
	for range n {
		conn, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(e.t.Context(), "tcp", e.gateway)
		if err != nil {
			e.t.Fatal(err)
		}
		// One request, so that the proxy has surely accepted it: the load balancer
		// of k3d would otherwise answer for it.
		c := idle{conn}
		if status := c.get("warm.example.test", "/", ""); status != http.StatusNotFound {
			e.t.Fatalf("a request to a host nobody serves: %d", status)
		}
		list = append(list, c)
	}
	return list
}

// get sends a request on the connection; zero is no answer.
func (c idle) get(host, path, key string, headers ...string) int {
	_ = c.conn.SetDeadline(time.Now().Add(5 * time.Second))
	req, err := http.NewRequest(http.MethodGet, "http://"+host+path, nil) //nolint:noctx // the deadline is that of the connection
	if err != nil {
		return 0
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	if err := req.Write(c.conn); err != nil {
		return 0
	}
	res, err := http.ReadResponse(bufio.NewReader(c.conn), req)
	if err != nil {
		return 0
	}
	_ = res.Body.Close()
	return res.StatusCode
}

// useOver uses the connections one after the other, evenly over a time, and
// returns what each was answered.
func useOver(list []idle, over time.Duration, host, path string) []int {
	statuses := make([]int, len(list))
	var all sync.WaitGroup
	for i, c := range list {
		all.Go(func() {
			time.Sleep(over * time.Duration(i) / time.Duration(len(list)))
			statuses[i] = c.get(host, path, "")
			_ = c.conn.Close()
		})
	}
	all.Wait()
	return statuses
}

// A policy of Envoy Gateway is a filter of the listener, and a changed listener
// leaves the connections it has on the old one for a minute, where the new routes
// arrive without the filter. A request without a Key on such a connection got a
// 200 before the routes had a gate (docs/research/envoy-gateway.md).
func TestEnvoyGatewayNeverOpensOnOldConnections(t *testing.T) {
	e, before := newEnvoyE2E(t)
	e.step("connections opened before the host exists, used over 70 seconds", func() {
		list := e.openIdle(140)
		start := time.Now()
		e.deploy("orders", "protected", "/orders")
		statuses := useOver(list, 70*time.Second, e2eHost, "/orders")
		t.Logf("140 connections, each used once in %s: 200 x%d, 401 x%d, 403 x%d, 404 x%d, 500 x%d, 503 x%d, none x%d",
			time.Since(start).Round(time.Second), tally(statuses, 200), tally(statuses, 401), tally(statuses, 403),
			tally(statuses, 404), tally(statuses, 500), tally(statuses, 503), tally(statuses, 0))
		if tally(statuses, http.StatusOK) != 0 {
			t.Errorf("requests without a key were let in: %v", statuses)
		}
		e.awaitReady("orders")
	})
	e.step("connections opened while an API was public, used once it is protected", func() {
		e.deploy("catalog", "public", "/catalog")
		e.awaitReady("catalog")
		e.awaitStatus("/catalog", "", http.StatusOK)
		list := e.openIdle(60)
		e.change("catalog", func(d *httpapi.ApiSpec) { d.Protection = httpapi.Protection("protected") })
		e.awaitReady("catalog")
		statuses := useOver(list, 30*time.Second, e2eHost, "/catalog")
		t.Logf("60 connections: 200 x%d, 401 x%d, 500 x%d, 503 x%d, none x%d",
			tally(statuses, 200), tally(statuses, 401), tally(statuses, 500), tally(statuses, 503), tally(statuses, 0))
		if tally(statuses, http.StatusOK) != 0 {
			t.Errorf("requests without a key were let in after the API was said to be ready: %v", statuses)
		}
	})
	e.step("what opens the gate opens nothing by itself", func() {
		r, _ := e.route(controller.RouteName("orders"))
		pass := r.Spec.Rules[0].Matches[0].Headers[0].Value
		for _, c := range e.openIdle(1) {
			if status := c.get(e2eHost, "/orders", "", envoygateway.PassHeader, pass); status != http.StatusUnauthorized {
				t.Errorf("the header without a key: %d", status)
			}
		}
	})
	e.leave(before, []string{"orders", "catalog"}, nil)
}

func (e *e2e) verifiers(replicas int) {
	e.t.Helper()
	e.patch(schema.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"}, "varco-verifier",
		fmt.Sprintf(`{"spec":{"replicas":%d}}`, replicas))
}

func (e *e2e) patch(kind schema.GroupVersionKind, name, patch string) {
	e.t.Helper()
	o := &unstructured.Unstructured{}
	o.SetGroupVersionKind(kind)
	o.SetNamespace(e2eNamespace)
	o.SetName(name)
	// Also at the end of the test, when its context is over.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := e.kube.Patch(ctx, o, client.RawPatch(types.MergePatchType, []byte(patch))); err != nil {
		e.t.Errorf("patch %s %s: %v", kind.Kind, name, err)
	}
}

func (e *e2e) readyVerifiers() []corev1.Pod {
	e.t.Helper()
	var pods corev1.PodList
	if err := e.kube.List(e.t.Context(), &pods, client.InNamespace(e2eNamespace), client.MatchingLabels{"app.kubernetes.io/name": "varco-verifier"}); err != nil {
		e.t.Fatal(err)
	}
	return slices.DeleteFunc(pods.Items, func(p corev1.Pod) bool {
		return p.DeletionTimestamp != nil || !slices.ContainsFunc(p.Status.Conditions, func(c corev1.PodCondition) bool {
			return c.Type == corev1.PodReady && c.Status == corev1.ConditionTrue
		})
	})
}

func (e *e2e) awaitVerifiers(n int) {
	e.t.Helper()
	e.eventually(fmt.Sprintf("%d verifiers", n), func() (bool, string) {
		got := len(e.readyVerifiers())
		return got == n, fmt.Sprint(got)
	})
}

// The verifier is restarted, killed and taken away under a Protected API.
func TestEnvoyGatewayWhenTheVerifierGoesAway(t *testing.T) {
	e, before := newEnvoyE2E(t)
	t.Cleanup(func() { e.verifiers(2) })
	e.verifiers(2)
	e.awaitVerifiers(2)
	e.deploy("orders", "protected", "/orders")
	e.awaitReady("orders")
	key := e.createKey("/api/v1/apis/orders/keys", `{"name":"web-shop"}`)
	e.awaitStatus("/orders", key.Value, http.StatusOK)

	during := func(name string, act func()) (without, with []stretch) {
		n, k := e.watch(name+" without key", e2eHost, "/orders", ""), e.watch(name+" with key", e2eHost, "/orders", key.Value)
		time.Sleep(time.Second)
		act()
		time.Sleep(3 * time.Second)
		without, with = n.stop(), k.stop()
		t.Logf("%s: without a key %d (%s); with a key %d (%s)", name, total(without), summary(without), total(with), summary(with))
		never(t, name+" without key", without, http.StatusOK)
		return without, with
	}

	e.step("a rolling restart is not seen by who has a key", func() {
		_, with := during("rolling restart", func() {
			old := e.readyVerifiers()
			e.patch(schema.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"}, "varco-verifier",
				fmt.Sprintf(`{"spec":{"template":{"metadata":{"annotations":{"e2e":"%d"}}}}}`, time.Now().UnixNano()))
			e.eventually("two new verifiers", func() (bool, string) {
				now := e.readyVerifiers()
				kept := slices.ContainsFunc(now, func(p corev1.Pod) bool {
					return slices.ContainsFunc(old, func(o corev1.Pod) bool { return o.Name == p.Name })
				})
				return len(now) == 2 && !kept, fmt.Sprintf("%d ready, old ones among them: %v", len(now), kept)
			})
			// Those that stop go on for 10 seconds.
			time.Sleep(12 * time.Second)
		})
		if got := countOf(with, http.StatusOK); got != total(with) {
			t.Errorf("%d of %d requests with a key were not answered: %s", total(with)-got, total(with), summary(with))
		}
	})
	e.step("one of two is killed", func() {
		_, with := during("a verifier killed", func() {
			p := e.readyVerifiers()[0]
			if err := e.kube.Delete(t.Context(), &p, client.GracePeriodSeconds(0)); err != nil {
				t.Fatal(err)
			}
			time.Sleep(5 * time.Second)
		})
		// It is asked again, another one: a few may still fail.
		if bad := total(with) - countOf(with, http.StatusOK); bad*50 > total(with) {
			t.Errorf("%d of %d requests with a key were not answered: %s", bad, total(with), summary(with))
		}
		e.awaitVerifiers(2)
	})
	e.step("with none everything is refused, the API says why, and nothing is taken away", func() {
		during("no verifier", func() {
			e.verifiers(0)
			e.eventually("the API to wait for the verifier", func() (bool, string) {
				a := e.api("orders")
				return a.Status != nil && *a.Status == httpapi.ApiStatusWaiting && a.Reason != nil &&
					strings.Contains(a.Reason.Message, "verifier"), describe(a)
			})
			t.Logf("the panel says: %s", describe(e.api("orders")))
			for range 20 {
				if status, _ := e.request("/orders", key.Value); status != http.StatusServiceUnavailable && status != http.StatusInternalServerError {
					t.Errorf("a valid key without the verifier: %d", status)
				}
				time.Sleep(250 * time.Millisecond)
			}
			if _, ok := e.route(controller.RouteName("orders")); !ok {
				t.Error("the route was taken away")
			}
		})
	})
	e.step("a deploy while there is none waits, closed", func() {
		n := e.watch("deploy without a verifier", e2eHost, "/plain", "")
		e.deploy("plain", "protected", "/plain")
		time.Sleep(10 * time.Second)
		runs := n.stop()
		t.Logf("without a key: %s; the panel says: %s", summary(runs), describe(e.api("plain")))
		never(t, "deploy without a verifier", runs, http.StatusOK)
		if a := e.api("plain"); a.Status == nil || *a.Status != httpapi.ApiStatusWaiting {
			t.Errorf("status: %s", describe(a))
		}
	})
	e.step("the verifier comes back, and everything works again by itself", func() {
		during("back", func() {
			e.verifiers(2)
			start := time.Now()
			e.awaitStatus("/orders", key.Value, http.StatusOK)
			t.Logf("a valid key is let in %s after", time.Since(start).Round(100*time.Millisecond))
			e.awaitReady("orders")
			e.awaitReady("plain")
		})
	})
	e.leave(before, []string{"orders", "plain"}, []string{"web-shop"})
}

// A Key is checked while Varco itself is stopped.
func TestEnvoyGatewayWithoutThePanel(t *testing.T) {
	e, before := newEnvoyE2E(t)
	e.deploy("orders", "protected", "/orders")
	e.awaitReady("orders")
	key := e.createKey("/api/v1/apis/orders/keys", `{"name":"web-shop"}`)
	e.awaitStatus("/orders", key.Value, http.StatusOK)
	e.i.stop()
	for range 40 {
		e.expectStatus("/orders", key.Value, http.StatusOK)
		e.expectStatus("/orders", "", http.StatusUnauthorized)
		time.Sleep(50 * time.Millisecond)
	}
	// Another one takes over, and cleans up.
	again, _ := newEnvoyE2E(t)
	again.awaitReady("orders")
	again.expectStatus("/orders", key.Value, http.StatusOK)
	again.leave(before, []string{"orders"}, []string{"web-shop"})
}

func (e *e2e) theirs(kind schema.GroupVersionKind, name string, spec map[string]any) *unstructured.Unstructured {
	e.t.Helper()
	p := &unstructured.Unstructured{Object: map[string]any{
		"metadata": map[string]any{"name": name, "namespace": e2eNamespace}, "spec": spec,
	}}
	p.SetGroupVersionKind(kind)
	if err := e.kube.Create(e.t.Context(), p); err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { e.remove(p) })
	return p
}

// Whatever others put on the route, its host or its Gateway, a request without a
// Key does not get to the backend.
func TestEnvoyGatewayPoliciesOfOthers(t *testing.T) {
	e, before := newEnvoyE2E(t)
	allow := map[string]any{"defaultAction": "Allow"}
	e.deploy("orders", "protected", "/orders")
	e.awaitReady("orders")
	key := e.createKey("/api/v1/apis/orders/keys", `{"name":"web-shop"}`)
	e.awaitStatus("/orders", key.Value, http.StatusOK)
	route, host := controller.RouteName("orders"), controller.ListenerSetName("apim", "varco", e2eHost)
	section := func(kind, name, section string) map[string]any {
		x := target(kind, name)
		x["sectionName"] = section
		return x
	}

	// None of these is a conflict: the API stays ready, and the Key works.
	for _, c := range []struct {
		name string
		kind schema.GroupVersionKind
		spec map[string]any
	}{
		{"allow on the route, newer", envoygateway.SecurityPolicyGVK, map[string]any{"targetRefs": []any{target("HTTPRoute", route)}, "authorization": allow}},
		{"allow on the ListenerSet, newer", envoygateway.SecurityPolicyGVK, map[string]any{"targetRefs": []any{target("ListenerSet", host)}, "authorization": allow}},
		{"allow on the listener of the ListenerSet", envoygateway.SecurityPolicyGVK, map[string]any{"targetRefs": []any{section("ListenerSet", host, "http")}, "authorization": allow}},
		{"allow on the Gateway", envoygateway.SecurityPolicyGVK, map[string]any{"targetRefs": []any{target("Gateway", "varco")}, "authorization": allow}},
		{"allow on a rule of the route", envoygateway.SecurityPolicyGVK, map[string]any{"targetRefs": []any{section("HTTPRoute", route, "0")}, "authorization": allow}},
		{"a policy of traffic on the Gateway", envoygateway.BackendTrafficPolicyGVK, map[string]any{"targetRefs": []any{target("Gateway", "varco")}, "timeout": map[string]any{"http": map[string]any{"requestTimeout": "9s"}}}},
		{"a header of theirs in every request", envoygateway.ClientTrafficPolicyGVK, map[string]any{"targetRefs": []any{target("Gateway", "varco")},
			"headers": map[string]any{"earlyRequestHeaders": map[string]any{"set": []any{map[string]any{"name": "x-theirs", "value": "1"}}}}}},
	} {
		e.step(c.name, func() {
			w := e.watch(c.name, e2eHost, "/orders", "")
			theirs := e.theirs(c.kind, "e2e-theirs", c.spec)
			time.Sleep(6 * time.Second)
			status, _ := e.request("/orders", key.Value)
			a := e.api("orders")
			e.remove(theirs)
			time.Sleep(3 * time.Second)
			runs := w.stop()
			t.Logf("without a key: %s; with a key %d; the panel says: %s", summary(runs), status, describe(a))
			never(t, c.name, runs, http.StatusOK)
			if status != http.StatusOK || a.Status == nil || *a.Status == httpapi.ApiStatusError {
				t.Errorf("with a key %d, %s", status, describe(a))
			}
			e.awaitReady("orders")
			e.awaitStatus("/orders", key.Value, http.StatusOK)
		})
	}

	e.step("whoever deletes the policies of Varco opens nothing", func() {
		w := e.watch("policies deleted", e2eHost, "/orders", "")
		for range 3 {
			for _, name := range []string{envoygateway.CommonName(driver.Gateway{Namespace: "apim", Name: "varco"}), host + "-deny"} {
				p := &unstructured.Unstructured{}
				p.SetGroupVersionKind(envoygateway.SecurityPolicyGVK)
				p.SetNamespace(e2eNamespace)
				p.SetName(name)
				// Varco writes again the one deleted the turn before.
				e.eventually("the policy "+name+" to be there", func() (bool, string) {
					err := e.kube.Get(t.Context(), client.ObjectKeyFromObject(p), p)
					return err == nil && p.GetDeletionTimestamp() == nil, fmt.Sprint(err)
				})
				// The finalizer of Varco holds it: it is taken off by force.
				e.patch(envoygateway.SecurityPolicyGVK, name, `{"metadata":{"finalizers":null}}`)
				_ = e.kube.Delete(t.Context(), p)
			}
			time.Sleep(3 * time.Second)
		}
		e.awaitReady("orders")
		runs := w.stop()
		t.Logf("without a key: %s", summary(runs))
		never(t, "policies deleted", runs, http.StatusOK)
		e.awaitStatus("/orders", key.Value, http.StatusOK)
	})

	e.step("a policy that writes a valid key into every request takes the API away", func() {
		w := e.watch("a key of theirs", e2eHost, "/orders", "")
		theirs := e.theirs(envoygateway.ClientTrafficPolicyGVK, "e2e-theirs", map[string]any{
			"targetRefs": []any{target("Gateway", "varco")},
			"headers": map[string]any{"earlyRequestHeaders": map[string]any{
				"set": []any{map[string]any{"name": "Authorization", "value": "Bearer " + key.Value}},
			}},
		})
		e.eventually("the API to be in error for the foreign policy", func() (bool, string) {
			a := e.api("orders")
			return a.Status != nil && *a.Status == httpapi.ApiStatusError && a.Reason != nil && a.Reason.Code == httpapi.ReasonCodeForeignPolicy, describe(a)
		})
		e.awaitStatus("/orders", "", http.StatusNotFound)
		t.Logf("without a key: %s", summary(w.stop()))
		e.remove(theirs)
		e.awaitReady("orders")
	})

	e.step("a policy on the route of a new API, newer than the common one: it opens nothing", func() {
		theirs := e.theirs(envoygateway.SecurityPolicyGVK, "e2e-theirs", map[string]any{
			"targetRefs": []any{target("HTTPRoute", controller.RouteName("plain"))}, "authorization": allow,
		})
		w := e.watch("a policy already there", e2eHost, "/plain", "")
		e.deploy("plain", "protected", "/plain")
		e.awaitReady("plain")
		time.Sleep(3 * time.Second)
		runs := w.stop()
		e.remove(theirs)
		t.Logf("without a key: %s", summary(runs))
		never(t, "a policy already there", runs, http.StatusOK)
	})
	e.leave(before, []string{"orders", "plain"}, []string{"web-shop"})

	e.step("a policy on the route of a new API, older than all of Varco: it is never written", func() {
		theirs := e.theirs(envoygateway.SecurityPolicyGVK, "e2e-theirs", map[string]any{
			"targetRefs": []any{target("HTTPRoute", controller.RouteName("guarded"))}, "authorization": allow,
		})
		w := e.watch("an older policy", e2eHost, "/guarded", "")
		e.deploy("guarded", "protected", "/guarded")
		e.eventually("the API to be in error for the foreign policy", func() (bool, string) {
			a := e.api("guarded")
			return a.Status != nil && *a.Status == httpapi.ApiStatusError && a.Reason != nil && a.Reason.Code == httpapi.ReasonCodeForeignPolicy, describe(a)
		})
		time.Sleep(3 * time.Second)
		e.remove(theirs)
		e.awaitReady("guarded")
		runs := w.stop()
		t.Logf("without a key: %s", summary(runs))
		never(t, "an older policy", runs, http.StatusOK)
	})
	e.leave(before, []string{"guarded"}, nil)
}

// Each replica of the proxy counts on its own. Varco does not know how many
// there are: the proxies are not in the namespace of the Gateway.
func TestEnvoyGatewayRateLimitWithSeveralReplicas(t *testing.T) {
	e, before := newEnvoyE2E(t)
	proxies := schema.GroupVersionKind{Group: envoygateway.Group, Version: "v1alpha1", Kind: "EnvoyProxy"}
	gateway := schema.GroupVersionKind{Group: "gateway.networking.k8s.io", Version: "v1", Kind: "Gateway"}
	e.theirs(proxies, "e2e-replicas", map[string]any{"provider": map[string]any{
		"type": "Kubernetes", "kubernetes": map[string]any{"envoyDeployment": map[string]any{"replicas": int64(3)}},
	}})
	running := func(n int) {
		e.eventually(fmt.Sprintf("%d proxies", n), func() (bool, string) {
			var pods corev1.PodList
			if err := e.kube.List(t.Context(), &pods, client.InNamespace("envoy-gateway-system"),
				client.MatchingLabels{"gateway.envoyproxy.io/owning-gateway-name": "varco"}); err != nil {
				return false, err.Error()
			}
			ready := 0
			for _, p := range pods.Items {
				if slices.ContainsFunc(p.Status.Conditions, func(c corev1.PodCondition) bool {
					return c.Type == corev1.PodReady && c.Status == corev1.ConditionTrue
				}) {
					ready++
				}
			}
			return ready == n && len(pods.Items) == n, fmt.Sprintf("%d ready of %d", ready, len(pods.Items))
		})
	}
	single := `{"spec":{"infrastructure":null}}`
	t.Cleanup(func() { e.patch(gateway, "varco", single) })
	e.patch(gateway, "varco", `{"spec":{"infrastructure":{"parametersRef":{"group":"gateway.envoyproxy.io","kind":"EnvoyProxy","name":"e2e-replicas"}}}}`)
	running(3)
	e.deployLimited("spread", "public", "/spread", `{"requests":5,"unit":"minute"}`)
	e.awaitReady("spread")
	time.Sleep(3 * time.Second)
	statuses, took := e.burst(e2eHost, "/spread", "", 90)
	passed, refused := tally(statuses, http.StatusOK), tally(statuses, http.StatusTooManyRequests)
	t.Logf("5 per minute, 3 replicas, 90 requests in %s: %d x 200, %d x 429", took.Round(time.Millisecond), passed, refused)
	if passed <= 5 || passed > 15 || passed+refused != 90 {
		t.Errorf("%d x 200 and %d x 429 of 90", passed, refused)
	}
	var list struct {
		Items []httpapi.Gateway `json:"items"`
	}
	e.i.sendJSON("GET", "/api/v1/gateways", "", http.StatusOK, &list)
	if list.Items[0].Replicas != nil {
		t.Errorf("Varco says there are %d replicas: it cannot know", *list.Items[0].Replicas)
	}
	e.patch(gateway, "varco", single)
	running(1)
	e.leave(before, []string{"spread"}, nil)
}

// An API that nobody touches does not notice what happens to the others of its
// Gateway.
func TestEnvoyGatewayOtherAPIsAreNotDisturbed(t *testing.T) {
	e, before := newEnvoyE2E(t)
	e.deploy("orders", "protected", "/orders")
	e.awaitReady("orders")
	key := e.createKey("/api/v1/apis/orders/keys", `{"name":"web-shop"}`)
	e.awaitStatus("/orders", key.Value, http.StatusOK)
	// The Gateway may still be applying the last of it.
	time.Sleep(5 * time.Second)
	with, without := e.watch("with key", e2eHost, "/orders", key.Value), e.watch("without key", e2eHost, "/orders", "")
	e.deploy("catalog", "protected", "/catalog")
	e.awaitReady("catalog")
	e.change("catalog", func(d *httpapi.ApiSpec) { d.Address.PathPrefix = new("/v2") })
	e.awaitPrevious("catalog", true)
	e.awaitPrevious("catalog", false)
	e.change("catalog", func(d *httpapi.ApiSpec) { d.Protection = httpapi.Protection("public") })
	e.awaitReady("catalog")
	e.i.sendJSON("DELETE", "/api/v1/apis/catalog", "", http.StatusAccepted, nil)
	e.awaitStatus("/v2", "", http.StatusNotFound)
	k, n := with.stop(), without.stop()
	t.Logf("with a key %d (%s); without %d (%s)", total(k), summary(k), total(n), summary(n))
	if countOf(k, http.StatusOK) != total(k) || countOf(n, http.StatusUnauthorized) != total(n) {
		t.Error("the API was disturbed")
	}
	e.leave(before, []string{"orders"}, []string{"web-shop"})
}
