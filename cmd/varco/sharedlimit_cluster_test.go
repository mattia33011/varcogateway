//go:build cluster

// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/mattia33011/varcogateway/internal/driver"
	"github.com/mattia33011/varcogateway/internal/httpapi"
	"github.com/mattia33011/varcogateway/internal/verifier"
)

// With a store a limit is that of all the replicas of the proxy together, and
// without an answer from it that of each replica.
func TestALimitIsSharedByTheReplicas(t *testing.T) {
	if os.Getenv("VARCO_E2E_STORE") == "" {
		t.Skip("no store: E2E_STORE=1 dev/cluster/e2e.sh")
	}
	e := newE2E(t)
	before := e.settled()
	e.awaitVerifiers(2)
	const five = `{"requests":5,"unit":"minute"}`
	// Every request is a new connection, which can reach another replica.
	exactly := func(path, key string) {
		t.Helper()
		// A new route can answer for a moment without its limit.
		time.Sleep(3 * time.Second)
		statuses, took := e.burst(e2eHost, path, key, 60)
		passed, refused := tally(statuses, http.StatusOK), tally(statuses, http.StatusTooManyRequests)
		t.Logf("%s: 60 requests in %s: %d x 200, %d x 429", path, took.Round(time.Millisecond), passed, refused)
		if passed != 5 || refused != 55 {
			t.Errorf("%s: %v", path, statuses)
		}
	}
	var issued httpapi.KeyCreated

	e.step("a protected API: only valid Keys count", func() {
		var list struct {
			Items []httpapi.Gateway `json:"items"`
		}
		e.i.sendJSON("GET", "/api/v1/gateways", "", http.StatusOK, &list)
		if c := list.Items[0].Capabilities; !c.RateLimitShared || c.RateLimitPerReplica {
			t.Errorf("capabilities = %+v", c)
		}
		e.deployLimited("orders", "protected", "/orders", five)
		e.awaitReady("orders")
		issued = e.createKey("/api/v1/apis/orders/keys", `{"name":"web-shop"}`)
		e.eventually("the Key to be accepted", func() (bool, string) {
			state := e.api("orders").Access[0].Keys[0].Status
			return state == httpapi.KeyStatusActive, string(state)
		})
		time.Sleep(3 * time.Second)
		for range 20 {
			e.expectStatus("/orders", "", http.StatusUnauthorized)
			e.expectStatus("/orders", "vk_wrong", http.StatusUnauthorized)
		}
		exactly("/orders", issued.Value)
		if status, body := e.requestAt(e2eHost, "/orders", issued.Value); status != http.StatusTooManyRequests || !strings.Contains(body, driver.SharedThrottleBody) {
			t.Errorf("over the limit: %d %q", status, body)
		}
	})
	e.step("a public API", func() {
		e.deployLimited("catalog", "public", "/catalog", five)
		e.awaitReady("catalog")
		exactly("/catalog", "")
	})
	e.step("what it costs", func() {
		e.deploy("plain", "public", "/plain")
		e.deployLimited("payments", "public", "/payments", `{"requests":1000000,"unit":"minute"}`)
		e.awaitReady("plain")
		e.awaitReady("payments")
		time.Sleep(3 * time.Second)
		times := map[string][]time.Duration{}
		for range 1000 {
			for _, path := range []string{"/plain", "/payments"} {
				from := time.Now()
				e.expectStatus(path, "", http.StatusOK)
				times[path] = append(times[path], time.Since(from))
			}
		}
		for path, list := range times {
			slices.Sort(list)
			t.Logf("%s: median %s, 99th percentile %s", path, list[500].Round(10*time.Microsecond), list[990].Round(10*time.Microsecond))
		}
	})
	// Through the Service and the port that Varco asks, as Varco is not in the cluster here.
	counting := func(want bool) {
		t.Helper()
		e.eventually(fmt.Sprintf("the verifier to say counting = %t", want), func() (bool, string) {
			out, err := exec.CommandContext(t.Context(), "kubectl", "--kubeconfig", os.Getenv("VARCO_E2E_KUBECONFIG"), "get", "--raw", //nolint:gosec // kubectl with the kubeconfig of this test
				"/api/v1/namespaces/apim/services/varco-verifier:9090/proxy"+verifier.CountingPath).CombinedOutput()
			text := strings.TrimSpace(string(out))
			// 503 is the answer for a store that is down; anything else is not one.
			return want == (err == nil) && (want || strings.Contains(text, "unable to handle the request")), text
		})
	}
	counting(true)
	store := func(replicas int) {
		e.patch(schema.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"}, "store", fmt.Sprintf(`{"spec":{"replicas":%d}}`, replicas))
	}
	t.Cleanup(func() { store(1) })
	e.step("the store goes: requests pass, and each replica counts", func() {
		e.deployLimited("spread", "public", "/spread", five)
		e.awaitReady("spread")
		time.Sleep(3 * time.Second)
		during := e.watch("during", e2eHost, "/payments", "")
		store(0)
		counting(false)
		time.Sleep(5 * time.Second)
		statuses, _ := e.burst(e2eHost, "/spread", "", 90)
		passed, refused := tally(statuses, http.StatusOK), tally(statuses, http.StatusTooManyRequests)
		seen := during.stop()
		t.Logf("90 requests: %d x 200, %d x 429; meanwhile %s", passed, refused, summary(seen))
		if passed <= 5 || passed > 15 || passed+refused != 90 {
			t.Errorf("%v", statuses)
		}
		if countOf(seen, http.StatusOK) != total(seen) {
			t.Error("a request was disturbed")
		}
	})
	e.step("the store comes back", func() {
		store(1)
		counting(true)
		e.deployLimited("guarded", "public", "/guarded", `{"requests":4,"unit":"second"}`)
		e.awaitReady("guarded")
		// At once each window starts: over 4 in a burst means that nobody counts.
		e.eventually("the count of all the replicas", func() (bool, string) {
			time.Sleep(1500 * time.Millisecond)
			statuses, _ := e.burst(e2eHost, "/guarded", "", 40)
			passed := tally(statuses, http.StatusOK)
			return passed == 4, fmt.Sprintf("%d x 200", passed)
		})
	})
	e.leave(before, []string{"orders", "catalog", "plain", "payments", "spread", "guarded"}, []string{"web-shop"})
}
