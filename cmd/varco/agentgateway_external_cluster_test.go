// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

//go:build cluster

package main

// APIs to a host outside the cluster, on the real cluster and over real
// traffic (see agentgateway_cluster_test.go for the environment). The host is
// the Service echo of the namespace "outside", reached by its DNS name: it is in
// no namespace Varco may use for Services, and the Gateway reaches it as it would
// any host. Everything measured is logged.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/mattia33011/varcogateway/internal/controller"
	"github.com/mattia33011/varcogateway/internal/httpapi"
)

const outsideHost = "echo.outside.svc.cluster.local"

// setBackend makes the backend of a draft what the JSON says.
func setBackend(t *testing.T, d *httpapi.ApiSpec, backend string) {
	t.Helper()
	d.Backend = &httpapi.Backend{}
	if err := json.Unmarshal([]byte(backend), d.Backend); err != nil {
		t.Fatal(err)
	}
}

// toHost makes the backend of a draft the external host, without TLS unless
// asked: the host speaks plain HTTP.
func toHost(t *testing.T, host string, tls bool) func(*httpapi.ApiSpec) {
	return func(d *httpapi.ApiSpec) {
		setBackend(t, d, fmt.Sprintf(`{"type":"external","external":{"host":%q,"port":80,"tls":%v}}`, host, tls))
	}
}

func toService(t *testing.T) func(*httpapi.ApiSpec) {
	return func(d *httpapi.ApiSpec) {
		setBackend(t, d, `{"type":"service","service":{"name":"echo","port":80}}`)
	}
}

func (e *e2e) backend(route string) (*unstructured.Unstructured, bool) {
	e.t.Helper()
	b := &unstructured.Unstructured{}
	b.SetGroupVersionKind(e.on.backend)
	err := e.kube.Get(e.t.Context(), client.ObjectKey{Namespace: e2eNamespace, Name: backendOf(route)}, b)
	if apierrors.IsNotFound(err) {
		return nil, false
	}
	if err != nil {
		e.t.Fatal(err)
	}
	return b, true
}

// backendOf is the name of the external backend of a route, the same for every driver.
func backendOf(route string) string { return route + "-backend" }

// hostPod is the name of the pod behind the host: what its answers say.
func (e *e2e) hostPod() string {
	e.t.Helper()
	var pods corev1.PodList
	if err := e.kube.List(e.t.Context(), &pods, client.InNamespace("outside")); err != nil || len(pods.Items) != 1 {
		e.t.Fatalf("pods of the host: %v, %d", err, len(pods.Items))
	}
	return pods.Items[0].Name
}

func TestExternalBackendsOnAGateway(t *testing.T) {
	e := newE2E(t)
	e.eventually("the Gateway to be available", func() (bool, string) {
		res := e.i.request("GET", "http://"+e.i.address+"/api/v1/gateways", "")
		return res.status == http.StatusOK && strings.Contains(res.body, `"available":true`), fmt.Sprintf("%d %.200s", res.status, res.body)
	})
	before := e.inventory()
	pod := e.hostPod()
	route := controller.RouteName("orders")

	e.step("the Gateway offers external backends", func() {
		var list struct {
			Items []httpapi.Gateway `json:"items"`
		}
		e.i.sendJSON("GET", "/api/v1/gateways", "", http.StatusOK, &list)
		if len(list.Items) != 1 || !list.Items[0].Capabilities.ExternalBackends {
			t.Fatalf("gateways = %+v", list.Items)
		}
	})

	e.step("a host that is the proxy itself is refused before anything is written", func() {
		var created httpapi.Api
		e.i.sendJSON("POST", "/api/v1/apis", `{"name":"orders"}`, http.StatusCreated, &created)
		for _, host := range []string{"localhost", "127.0.0.1", "169.254.169.254"} {
			e.i.sendJSON("PUT", "/api/v1/apis/orders/draft", `{"draftRevision":"`+created.DraftRevision+`","draft":{
				"backend":{"type":"external","external":{"host":"`+host+`","port":80,"tls":false}}}}`,
				http.StatusUnprocessableEntity, nil)
		}
		e.saveAndDeployExternal("orders", created.DraftRevision, "protected", "/orders", outsideHost)
	})

	var key httpapi.KeyCreated
	e.step("a protected API to the host: 401 without a key, 200 with one, from the host", func() {
		start := time.Now()
		e.awaitReady("orders")
		t.Logf("ready after %s", time.Since(start).Round(100*time.Millisecond))
		e.expectStatus("/orders", "", http.StatusUnauthorized)
		e.expectStatus("/orders", "vk_wrong", http.StatusUnauthorized)
		key = e.createKey("/api/v1/apis/orders/keys", `{"name":"web-shop"}`)
		e.awaitStatus("/orders", key.Value, http.StatusOK)
		_, body := e.request("/orders", key.Value)
		t.Logf("the host answered:\n%s", body)
		if !strings.Contains(body, "Hostname: "+pod) {
			t.Errorf("the answer is not that of the host (%s)", pod)
		}
		// What the host sees: its own name as Host, and nothing of the key.
		if !strings.Contains(body, "Host: "+outsideHost) {
			t.Errorf("the host does not see its own name as Host")
		}
		if strings.Contains(strings.ToLower(body), "authorization") || strings.Contains(body, key.Value) {
			t.Errorf("the key reached the host")
		}
		b, ok := e.backend(route)
		if !ok {
			t.Fatal("no backend in the cluster")
		}
		spec, _, _ := unstructured.NestedMap(b.Object, "spec")
		t.Logf("backend spec: %v", spec)
		if _, has, _ := unstructured.NestedMap(b.Object, e.on.tls...); has {
			t.Errorf("the backend has TLS, which was turned off: %v", spec)
		}
		r, _ := e.route(route)
		if ref := r.Spec.Rules[0].BackendRefs[0]; string(*ref.Kind) != e.on.backend.Kind || string(ref.Name) != backendOf(route) {
			t.Errorf("the route reaches %+v", ref.BackendObjectReference)
		}
	})

	e.step("a revoked key stops working", func() {
		second := e.createKey("/api/v1/consumers/web-shop/keys", `{"note":"second"}`)
		e.awaitStatus("/orders", second.Value, http.StatusOK)
		e.i.sendJSON("DELETE", "/api/v1/consumers/web-shop/keys/"+key.Key.Id, "", http.StatusAccepted, nil)
		e.awaitStatus("/orders", key.Value, http.StatusUnauthorized)
		e.expectStatus("/orders", second.Value, http.StatusOK)
		key = second
	})

	e.step("from the host to a Service and back, with requests all along", func() {
		for _, change := range []struct {
			name string
			edit func(*httpapi.ApiSpec)
		}{{"to a Service", toService(t)}, {"to the host", toHost(t, outsideHost, false)}} {
			noKey := e.watch(change.name+" without key", e2eHost, "/orders", "")
			withKey := e.watch(change.name+" with key", e2eHost, "/orders", key.Value)
			time.Sleep(time.Second)
			start := time.Now()
			e.change("orders", change.edit)
			e.awaitReady("orders")
			took := time.Since(start)
			time.Sleep(2 * time.Second)
			n, k := noKey.stop(), withKey.stop()
			t.Logf("%s took %s; without a key %d (%s); with a key %d (%s)",
				change.name, took.Round(100*time.Millisecond), total(n), summary(n), total(k), summary(k))
			never(t, change.name+" without key", n, http.StatusOK)
			if countOf(k, http.StatusOK) == 0 {
				t.Errorf("%s: no request with a key was answered: %s", change.name, summary(k))
			}
			never(t, change.name+" with key", k, http.StatusNotFound)
		}
		e.eventually("the backend to follow the API", func() (bool, string) {
			_, ok := e.backend(route)
			return ok, "no backend"
		})
	})

	e.step("a Service backend leaves no backend object", func() {
		e.change("orders", toService(t))
		e.awaitReady("orders")
		e.eventually("the backend to be removed", func() (bool, string) {
			_, ok := e.backend(route)
			return !ok, "still there"
		})
		e.expectStatus("/orders", "", http.StatusUnauthorized)
		e.awaitStatus("/orders", key.Value, http.StatusOK)
		e.change("orders", toHost(t, outsideHost, false))
		e.awaitReady("orders")
		e.awaitStatus("/orders", key.Value, http.StatusOK)
	})

	e.step("TLS to a host that speaks plain HTTP fails at the Gateway, and the key is still asked first", func() {
		e.change("orders", toHost(t, outsideHost, true))
		e.awaitReady("orders")
		b, _ := e.backend(route)
		if _, has, _ := unstructured.NestedMap(b.Object, e.on.tls...); !has {
			t.Error("TLS is on and the backend has no tls policy")
		}
		e.awaitStatus("/orders", key.Value, http.StatusServiceUnavailable)
		_, body := e.request("/orders", key.Value)
		t.Logf("TLS to a plain host, with a key: %q", strings.TrimSpace(body))
		e.expectStatus("/orders", "", http.StatusUnauthorized)
		e.change("orders", toHost(t, outsideHost, false))
		e.awaitReady("orders")
		e.awaitStatus("/orders", key.Value, http.StatusOK)
	})

	e.step("a host that does not exist: protected is still refused first and ready, public answers 5xx", func() {
		e.change("orders", toHost(t, "nothing.invalid", false))
		e.awaitReady("orders")
		e.awaitStatus("/orders", key.Value, http.StatusServiceUnavailable)
		_, body := e.request("/orders", key.Value)
		t.Logf("a host that does not resolve, with a key: %q", strings.TrimSpace(body))
		e.expectStatus("/orders", "", http.StatusUnauthorized)
		a := e.api("orders")
		t.Logf("what the panel says: %s", describe(a))

		e.deploy("catalog", "public", "/catalog")
		e.awaitReady("catalog")
		e.change("catalog", toHost(t, "nothing.invalid", false))
		e.awaitReady("catalog")
		e.awaitStatus("/catalog", "", http.StatusServiceUnavailable)
		_, body = e.request("/catalog", "")
		t.Logf("a public API to a host that does not resolve: %q; the panel says: %s", strings.TrimSpace(body), describe(e.api("catalog")))
	})

	e.step("withdrawing and deleting leave nothing behind, the backend included", func() {
		e.i.sendJSON("POST", "/api/v1/apis/orders/withdraw", "", http.StatusAccepted, nil)
		e.awaitStatus("/orders", "", http.StatusNotFound)
		e.eventually("the backend of the withdrawn API to be gone", func() (bool, string) {
			_, ok := e.backend(route)
			return !ok, "still there"
		})
		for _, name := range []string{"orders", "catalog"} {
			e.i.sendJSON("DELETE", "/api/v1/apis/"+name, "", http.StatusAccepted, nil)
		}
		e.i.sendJSON("DELETE", "/api/v1/consumers/web-shop", "", http.StatusAccepted, nil)
		var after []string
		e.eventually("the cluster to be as it was", func() (bool, string) {
			after = e.inventory()
			return slices.Equal(before, after), fmt.Sprintf("before %v, now %v", before, after)
		})
	})

	if strings.Contains(e.i.Logs(), `"level":"ERROR"`) {
		t.Errorf("errors in the log of Varco")
	}
}

// saveAndDeployExternal saves the draft of an API to the host, and deploys it.
func (e *e2e) saveAndDeployExternal(name, revision, protection, prefix, host string) {
	e.t.Helper()
	draft := fmt.Sprintf(`{"protection":%q,
		"address":{"gateway":{"namespace":"apim","name":"varco"},"host":%q,"pathPrefix":%q},
		"backend":{"type":"external","external":{"host":%q,"port":80,"tls":false}},
		"rewritePrefix":"/","timeoutSeconds":5}`, protection, e2eHost, prefix, host)
	var saved httpapi.Api
	e.i.sendJSON("PUT", "/api/v1/apis/"+name+"/draft",
		`{"draftRevision":"`+revision+`","draft":`+draft+`}`, http.StatusOK, &saved)
	if len(saved.DeployBlockers) != 0 {
		e.t.Fatalf("deploy blockers: %+v", saved.DeployBlockers)
	}
	e.i.sendJSON("POST", "/api/v1/apis/"+name+"/deploy", `{"draftRevision":"`+saved.DraftRevision+`"}`,
		http.StatusAccepted, nil)
}
