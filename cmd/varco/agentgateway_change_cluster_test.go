// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

//go:build cluster

package main

// Changing the address of a deployed API, on the real cluster and over real
// traffic (see agentgateway_cluster_test.go for the environment). Requests are
// sent without pause during each change, and what they were answered is counted:
// the numbers are logged, so that what was measured is what is claimed.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/controller"
	"github.com/mattia33011/varcogateway/internal/httpapi"
)

// stretch is a stretch of requests answered with the same status.
type stretch struct {
	status int
	count  int
	first  time.Time
	last   time.Time
}

// watcher sends one request after the other to an address until it is stopped.
type watcher struct {
	label string
	mu    sync.Mutex
	runs  []stretch
	done  chan struct{}
	end   sync.WaitGroup
}

// watch starts sending requests to host and path, with a key if given.
func (e *e2e) watch(label, host, path, key string) *watcher {
	w := &watcher{label: label, done: make(chan struct{})}
	// One connection kept open, and a pause: without them a few watchers use up
	// the ports of this machine, and what they count is their own errors.
	transport := &http.Transport{}
	client := &http.Client{Timeout: 5 * time.Second, Transport: transport}
	w.end.Add(1)
	go func() {
		defer w.end.Done()
		defer transport.CloseIdleConnections()
		for {
			select {
			case <-w.done:
				return
			case <-time.After(5 * time.Millisecond):
			}
			status := 0
			req, err := http.NewRequest(http.MethodGet, "http://"+e.gateway+path, nil) //nolint:noctx // the watcher outlives no test
			if err == nil {
				req.Host = host
				if key != "" {
					req.Header.Set("Authorization", "Bearer "+key)
				}
				if res, err := client.Do(req); err == nil {
					status = res.StatusCode
					_ = res.Body.Close()
				}
			}
			w.add(status)
		}
	}()
	return w
}

func (w *watcher) add(status int) {
	now := time.Now()
	w.mu.Lock()
	defer w.mu.Unlock()
	if n := len(w.runs); n > 0 && w.runs[n-1].status == status {
		w.runs[n-1].count++
		w.runs[n-1].last = now
		return
	}
	w.runs = append(w.runs, stretch{status: status, count: 1, first: now, last: now})
}

// stop ends the requests and returns what they were answered.
func (w *watcher) stop() []stretch {
	close(w.done)
	w.end.Wait()
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.runs)
}

func total(runs []stretch) int {
	n := 0
	for _, r := range runs {
		n += r.count
	}
	return n
}

func countOf(runs []stretch, status int) int {
	n := 0
	for _, r := range runs {
		if r.status == status {
			n += r.count
		}
	}
	return n
}

// summary is "status:count" for each stretch, in order.
func summary(runs []stretch) string {
	var parts []string
	for _, r := range runs {
		parts = append(parts, fmt.Sprintf("%d x%d", r.status, r.count))
	}
	return strings.Join(parts, ", ")
}

// firstAt and lastAt tell when a status was first and last answered.
func firstAt(runs []stretch, status int) (time.Time, bool) {
	for _, r := range runs {
		if r.status == status {
			return r.first, true
		}
	}
	return time.Time{}, false
}

func lastAt(runs []stretch, status int) (time.Time, bool) {
	for i := len(runs) - 1; i >= 0; i-- {
		if runs[i].status == status {
			return runs[i].last, true
		}
	}
	return time.Time{}, false
}

// neverAfter fails if a status is answered after another one was.
func neverAfter(t *testing.T, label string, runs []stretch, first, later int) {
	t.Helper()
	seen := false
	for _, r := range runs {
		switch {
		case r.status == first:
			seen = true
		case seen && r.status == later:
			t.Errorf("%s: %d was answered after %d: %s", label, later, first, summary(runs))
			return
		}
	}
}

// never fails if a status was ever answered.
func never(t *testing.T, label string, runs []stretch, status int) {
	t.Helper()
	if n := countOf(runs, status); n != 0 {
		t.Errorf("%s: %d requests answered %d: %s", label, n, status, summary(runs))
	}
}

// change saves a new draft of the API and deploys it, as the panel does.
func (e *e2e) change(name string, edit func(*httpapi.ApiSpec)) {
	e.t.Helper()
	current := e.api(name)
	draft := current.Draft
	edit(&draft)
	var saved httpapi.Api
	encoded, err := json.Marshal(map[string]any{"draftRevision": current.DraftRevision, "draft": draft})
	if err != nil {
		e.t.Fatal(err)
	}
	body := string(encoded)
	e.i.sendJSON("PUT", "/api/v1/apis/"+name+"/draft", body, http.StatusOK, &saved)
	if len(saved.DeployBlockers) != 0 {
		e.t.Fatalf("deploy blockers: %+v", saved.DeployBlockers)
	}
	e.i.sendJSON("POST", "/api/v1/apis/"+name+"/deploy", `{"draftRevision":"`+saved.DraftRevision+`"}`,
		http.StatusAccepted, nil)
}

func (e *e2e) route(name string) (*gatewayv1.HTTPRoute, bool) {
	var route gatewayv1.HTTPRoute
	err := e.kube.Get(e.t.Context(), client.ObjectKey{Namespace: e2eNamespace, Name: name}, &route)
	if apierrors.IsNotFound(err) {
		return nil, false
	}
	if err != nil {
		e.t.Fatal(err)
	}
	return &route, true
}

// keyHashes are the hashes the ConfigMap with the Keys of a route holds.
func (e *e2e) keyEntries(route string) int {
	e.t.Helper()
	var cm corev1.ConfigMap
	if err := e.kube.Get(e.t.Context(), client.ObjectKey{Namespace: e2eNamespace, Name: route + "-keys"}, &cm); err != nil {
		if apierrors.IsNotFound(err) {
			return -1
		}
		e.t.Fatal(err)
	}
	return len(cm.Data)
}

func (e *e2e) awaitPrevious(name string, present bool) *httpapi.Address {
	e.t.Helper()
	var found *httpapi.Address
	e.eventually(fmt.Sprintf("previousAddress of %s present=%v", name, present), func() (bool, string) {
		a := e.api(name)
		found = a.PreviousAddress
		return (found != nil) == present, describe(a)
	})
	return found
}

func TestChangingTheAddressOnAgentgateway(t *testing.T) {
	e := newE2E(t)
	e.eventually("the Gateway to be available", func() (bool, string) {
		res := e.i.request("GET", "http://"+e.i.address+"/api/v1/gateways", "")
		return res.status == http.StatusOK && strings.Contains(res.body, `"available":true`), fmt.Sprintf("%d %.200s", res.status, res.body)
	})
	before := e.inventory()

	var keyA, keyB, keyLab httpapi.KeyCreated
	e.step("a protected API with two keys of one consumer", func() {
		e.deploy("orders", "protected", "/orders")
		e.awaitReady("orders")
		keyA = e.createKey("/api/v1/apis/orders/keys", `{"name":"web-shop"}`)
		keyB = e.createKey("/api/v1/consumers/web-shop/keys", `{"note":"second"}`)
		e.awaitStatus("/orders", keyA.Value, http.StatusOK)
		e.awaitStatus("/orders", keyB.Value, http.StatusOK)
		e.eventually("the access to be active", func() (bool, string) {
			a := e.api("orders")
			return len(a.Access) == 1 && a.Access[0].Status == httpapi.AccessStatusActive, fmt.Sprintf("%+v", a.Access)
		})
	})

	e.step("a new prefix: both answer, then only the new one, and a request without a key never goes through", func() {
		oldWithKey := e.watch("old with key", e2eHost, "/orders", keyA.Value)
		oldNoKey := e.watch("old without key", e2eHost, "/orders", "")
		newWithKey := e.watch("new with key", e2eHost, "/v2", keyA.Value)
		newNoKey := e.watch("new without key", e2eHost, "/v2", "")
		time.Sleep(time.Second)
		start := time.Now()

		e.change("orders", func(d *httpapi.ApiSpec) { d.Address.PathPrefix = new("/v2") })
		previous := e.awaitPrevious("orders", true)
		if previous.PathPrefix == nil || *previous.PathPrefix != "/orders" {
			t.Errorf("previous address = %+v", previous)
		}
		// Both routes, each with its policy and Keys, are in the cluster together.
		e.eventually("both versions to be in the cluster", func() (bool, string) {
			_, old := e.route(controller.RouteName("orders"))
			_, spare := e.route(controller.SpareRouteName("orders"))
			return old && spare && e.keyEntries(controller.RouteName("orders")) > 0 &&
				e.keyEntries(controller.SpareRouteName("orders")) > 0, fmt.Sprintf("old %v spare %v", old, spare)
		})
		e.awaitReady("orders")
		took := time.Since(start)
		e.awaitStatus("/orders", "", http.StatusNotFound)
		time.Sleep(time.Second)

		ow, on, nw, nn := oldWithKey.stop(), oldNoKey.stop(), newWithKey.stop(), newNoKey.stop()
		t.Logf("prefix change took %s; requests: old with key %d (%s); old without key %d (%s); new with key %d (%s); new without key %d (%s)",
			took.Round(100*time.Millisecond), total(ow), summary(ow), total(on), summary(on), total(nw), summary(nw), total(nn), summary(nn))
		never(t, "old without key", on, http.StatusOK)
		never(t, "new without key", nn, http.StatusOK)
		neverAfter(t, "old with key", ow, http.StatusNotFound, http.StatusOK)
		neverAfter(t, "new with key", nw, http.StatusOK, http.StatusNotFound)
		first200, okNew := firstAt(nw, http.StatusOK)
		last200, okOld := lastAt(ow, http.StatusOK)
		if !okNew || !okOld {
			t.Fatalf("a version never answered: old %v new %v", okOld, okNew)
		}
		t.Logf("the new prefix answered %s before the old one stopped", last200.Sub(first200).Round(10*time.Millisecond))
		if first200.After(last200) {
			t.Errorf("the old address stopped %s before the new one answered", first200.Sub(last200))
		}
		if _, ok := e.route(controller.SpareRouteName("orders")); !ok {
			t.Error("the new route is gone")
		}
		if _, ok := e.route(controller.RouteName("orders")); ok {
			t.Error("the old route is still there")
		}
		if a := e.api("orders"); a.PreviousAddress != nil {
			t.Errorf("previous address still reported: %+v", a.PreviousAddress)
		}
	})

	e.step("a new host: the new ListenerSet is prepared, the old one is given back", func() {
		oldNoKey := e.watch("old host without key", e2eHost, "/v2", "")
		oldWithKey := e.watch("old host with key", e2eHost, "/v2", keyA.Value)
		newNoKey := e.watch("new host without key", e2eOtherHost, "/v2", "")
		newWithKey := e.watch("new host with key", e2eOtherHost, "/v2", keyA.Value)
		time.Sleep(time.Second)

		e.change("orders", func(d *httpapi.ApiSpec) { d.Address.Host = new(e2eOtherHost) })
		e.awaitPrevious("orders", true)
		e.awaitReady("orders")
		e.eventually("the old ListenerSet to be given back", func() (bool, string) {
			var sets gatewayv1.ListenerSetList
			if err := e.kube.List(t.Context(), &sets, client.InNamespace(e2eNamespace)); err != nil {
				t.Fatal(err)
			}
			return len(sets.Items) == 1, fmt.Sprintf("%d ListenerSets", len(sets.Items))
		})
		e.awaitStatus("/v2", "", http.StatusNotFound)
		time.Sleep(time.Second)
		on, ow, nn, nw := oldNoKey.stop(), oldWithKey.stop(), newNoKey.stop(), newWithKey.stop()
		t.Logf("host change; requests: old host without key %d (%s); old host with key %d (%s); new host without key %d (%s); new host with key %d (%s)",
			total(on), summary(on), total(ow), summary(ow), total(nn), summary(nn), total(nw), summary(nw))
		never(t, "old host without key", on, http.StatusOK)
		never(t, "new host without key", nn, http.StatusOK)
		neverAfter(t, "old host with key", ow, http.StatusNotFound, http.StatusOK)
		neverAfter(t, "new host with key", nw, http.StatusOK, http.StatusNotFound)
		if status, _ := e.requestAt(e2eOtherHost, "/v2", keyA.Value); status != http.StatusOK {
			t.Errorf("the new host answers %d", status)
		}
	})

	theirs := &gatewayv1.HTTPRoute{}
	e.step("a new address that conflicts: the old one keeps answering, and a revocation still reaches it", func() {
		listenerSet := controller.ListenerSetName(e2eNamespace, "varco", e2eOtherHost)
		prefix, port := gatewayv1.PathMatchPathPrefix, gatewayv1.PortNumber(80)
		backend := gatewayv1.ObjectName("echo")
		kind, group, section := gatewayv1.Kind("ListenerSet"), gatewayv1.Group(gatewayv1.GroupName), gatewayv1.SectionName("http")
		theirs = &gatewayv1.HTTPRoute{
			ObjectMeta: metav1.ObjectMeta{Namespace: e2eNamespace, Name: "e2e-theirs"},
			Spec: gatewayv1.HTTPRouteSpec{
				CommonRouteSpec: gatewayv1.CommonRouteSpec{ParentRefs: []gatewayv1.ParentReference{{
					Group: &group, Kind: &kind, Name: gatewayv1.ObjectName(listenerSet), SectionName: &section,
				}}},
				Hostnames: []gatewayv1.Hostname{e2eOtherHost},
				Rules: []gatewayv1.HTTPRouteRule{{
					Matches:     []gatewayv1.HTTPRouteMatch{{Path: &gatewayv1.HTTPPathMatch{Type: &prefix, Value: new("/v3")}}},
					BackendRefs: []gatewayv1.HTTPBackendRef{{BackendRef: gatewayv1.BackendRef{BackendObjectReference: gatewayv1.BackendObjectReference{Name: backend, Port: &port}}}},
				}},
			},
		}
		if err := e.kube.Create(t.Context(), theirs); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { e.remove(theirs) })

		oldWithB := e.watch("old with key B", e2eOtherHost, "/v2", keyB.Value)
		oldWithA := e.watch("old with key A", e2eOtherHost, "/v2", keyA.Value)
		oldNoKey := e.watch("old without key", e2eOtherHost, "/v2", "")
		time.Sleep(time.Second)

		e.change("orders", func(d *httpapi.ApiSpec) { d.Address.PathPrefix = new("/v3") })
		e.eventually("the deploy to fail on the address", func() (bool, string) {
			a := e.api("orders")
			return a.Status != nil && *a.Status == httpapi.ApiStatusError && a.Reason != nil &&
				a.Reason.Code == httpapi.ReasonCodeAddressConflict && a.PreviousAddress != nil, describe(a)
		})
		if a := e.api("orders"); *a.PreviousAddress.PathPrefix != "/v2" || *a.PreviousAddress.Host != e2eOtherHost {
			t.Errorf("previous address = %+v", a.PreviousAddress)
		}
		if _, ok := e.route(controller.RouteName("orders")); !ok {
			t.Fatal("the old route was taken away")
		}
		if _, ok := e.route(controller.SpareRouteName("orders")); ok {
			t.Error("a route was written for an address that conflicts")
		}

		// A key is revoked while the old address is all that answers.
		e.i.sendJSON("DELETE", "/api/v1/consumers/web-shop/keys/"+keyB.Key.Id, "", http.StatusAccepted, nil)
		e.awaitStatusAt(e2eOtherHost, "/v2", keyB.Value, http.StatusUnauthorized)
		e.expectStatusAt(e2eOtherHost, "/v2", keyA.Value, http.StatusOK)
		time.Sleep(time.Second)

		b, a, n := oldWithB.stop(), oldWithA.stop(), oldNoKey.stop()
		t.Logf("failed change; requests: key B %d (%s); key A %d (%s); no key %d (%s)",
			total(b), summary(b), total(a), summary(a), total(n), summary(n))
		never(t, "no key", n, http.StatusOK)
		never(t, "key A", a, http.StatusUnauthorized)
		never(t, "key A", a, http.StatusNotFound)
		neverAfter(t, "key B", b, http.StatusUnauthorized, http.StatusOK)

		// The conflict goes: the same deploy, kept as it is, goes through.
		e.remove(theirs)
		e.awaitReady("orders")
		e.awaitStatusAt(e2eOtherHost, "/v3", keyA.Value, http.StatusOK)
		e.awaitStatusAt(e2eOtherHost, "/v2", "", http.StatusNotFound)
		e.expectStatusAt(e2eOtherHost, "/v3", keyB.Value, http.StatusUnauthorized)
	})

	e.step("a revocation and a new Access during a change reach both versions", func() {
		e.change("orders", func(d *httpapi.ApiSpec) { d.Address.PathPrefix = new("/v4") })
		e.eventually("both versions to be in the cluster", func() (bool, string) {
			_, old := e.route(controller.SpareRouteName("orders"))
			_, other := e.route(controller.RouteName("orders"))
			return old && other, fmt.Sprintf("spare %v first %v", old, other)
		})
		e.awaitPrevious("orders", true)

		keyLab = e.createKey("/api/v1/apis/orders/keys", `{"name":"lab"}`)
		e.i.sendJSON("DELETE", "/api/v1/consumers/web-shop/keys/"+keyA.Key.Id, "", http.StatusAccepted, nil)
		// Whichever of the two answers now is the old one or the new one: both are told.
		e.awaitStatusAt(e2eOtherHost, "/v3", keyA.Value, http.StatusUnauthorized)
		e.awaitStatusAt(e2eOtherHost, "/v3", keyLab.Value, http.StatusOK)
		e.eventually("the new version to take the changes too", func() (bool, string) {
			status, _ := e.requestAt(e2eOtherHost, "/v4", keyLab.Value)
			revoked, _ := e.requestAt(e2eOtherHost, "/v4", keyA.Value)
			return status == http.StatusOK && revoked == http.StatusUnauthorized, fmt.Sprintf("lab %d, revoked %d", status, revoked)
		})
		// Both ConfigMaps hold the Key of the new Consumer and not the revoked one.
		for _, name := range []string{controller.RouteName("orders"), controller.SpareRouteName("orders")} {
			if n := e.keyEntries(name); n == 0 {
				t.Errorf("the Keys of %s are empty", name)
			}
		}
		e.awaitReady("orders")
		e.awaitStatusAt(e2eOtherHost, "/v3", "", http.StatusNotFound)
		e.expectStatusAt(e2eOtherHost, "/v4", keyLab.Value, http.StatusOK)
		e.expectStatusAt(e2eOtherHost, "/v4", keyA.Value, http.StatusUnauthorized)
	})

	e.step("the same address, Public to Protected, then back, with requests the whole time", func() {
		e.deploy("catalog", "public", "/catalog")
		e.awaitReady("catalog")
		client := e.createKey("/api/v1/apis/catalog/keys", `{"name":"shoppers"}`)
		e.awaitStatus("/catalog", "", http.StatusOK)

		for _, test := range []struct {
			name, to string
			timeout  int
		}{{"public to protected", "protected", 6}, {"protected to public", "public", 7}} {
			noKey := e.watch(test.name+" without key", e2eHost, "/catalog", "")
			withKey := e.watch(test.name+" with key", e2eHost, "/catalog", client.Value)
			time.Sleep(time.Second)
			e.change("catalog", func(d *httpapi.ApiSpec) {
				d.Protection = httpapi.Protection(test.to)
				d.TimeoutSeconds = &test.timeout
			})
			e.awaitReady("catalog")
			want := http.StatusUnauthorized
			if test.to == "public" {
				want = http.StatusOK
			}
			e.awaitStatus("/catalog", "", want)
			time.Sleep(2 * time.Second)
			n, k := noKey.stop(), withKey.stop()
			t.Logf("%s; requests without a key %d (%s); with a key %d (%s)", test.name, total(n), summary(n), total(k), summary(k))
			if test.to == "protected" {
				neverAfter(t, test.name+" without key", n, http.StatusUnauthorized, http.StatusOK)
			} else {
				neverAfter(t, test.name+" without key", n, http.StatusOK, http.StatusUnauthorized)
			}
			never(t, test.name+" with key", k, http.StatusNotFound)
			for _, status := range []int{0, 500, 502, 503} {
				never(t, test.name, append(n, k...), status)
			}
		}
	})

	e.step("deleting the APIs leaves nothing behind", func() {
		for _, name := range []string{"orders", "catalog"} {
			e.i.sendJSON("DELETE", "/api/v1/apis/"+name, "", http.StatusAccepted, nil)
		}
		e.i.sendJSON("DELETE", "/api/v1/consumers/web-shop", "", http.StatusAccepted, nil)
		e.i.sendJSON("DELETE", "/api/v1/consumers/lab", "", http.StatusAccepted, nil)
		e.i.sendJSON("DELETE", "/api/v1/consumers/shoppers", "", http.StatusAccepted, nil)
		var after []string
		e.eventually("the cluster to be as it was", func() (bool, string) {
			after = e.inventory()
			return slices.Equal(before, after), fmt.Sprintf("before %v, now %v", before, after)
		})
	})

	if strings.Contains(e.i.Logs(), `"level":"ERROR"`) {
		t.Errorf("errors in the log of Varco")
	}
	_ = v1alpha1.ApiStateReady
}

func (e *e2e) awaitStatusAt(host, path, key string, want int) {
	e.t.Helper()
	e.eventually(fmt.Sprintf("GET %s%s to answer %d", host, path, want), func() (bool, string) {
		status, body := e.requestAt(host, path, key)
		return status == want, fmt.Sprintf("%d %.200s", status, body)
	})
}

func (e *e2e) expectStatusAt(host, path, key string, want int) {
	e.t.Helper()
	if status, body := e.requestAt(host, path, key); status != want {
		e.t.Fatalf("GET %s%s: status %d, want %d, body %.300s", host, path, status, want, body)
	}
}
