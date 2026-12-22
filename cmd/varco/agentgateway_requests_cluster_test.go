// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

//go:build cluster

package main

import (
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"slices"
	"strings"
	"testing"

	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/httpapi"
	"github.com/mattia33011/varcogateway/internal/oidctest"
)

// person logs somebody else in at the same Varco, with a session of their own.
// The email is what the permissions of the cluster are bound to
// (dev/cluster/permissions.sh): developer@example.com sees the APIs orders and
// payments by name, approver@example.com decides the requests for them.
func (e *e2e) person(email string) *instance {
	e.t.Helper()
	e.provider.Set(oidctest.Behaviour{Claims: map[string]any{"email": email}})
	jar, err := cookiejar.New(nil)
	if err != nil {
		e.t.Fatal(err)
	}
	p := &instance{t: e.t, address: e.i.address, client: &http.Client{
		Jar:           jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
	p.logIn(e.provider)
	return p
}

// accessRequest is the access request with this id, as the person sees it.
func (e *e2e) accessRequest(i *instance, id string) httpapi.AccessRequest {
	e.t.Helper()
	var list struct{ Items []httpapi.AccessRequest }
	i.sendJSON("GET", "/api/v1/requests", "", http.StatusOK, &list)
	for _, r := range list.Items {
		if r.Id == id {
			return r
		}
	}
	e.t.Fatalf("request %s is not listed", id)
	return httpapi.AccessRequest{}
}

func (e *e2e) awaitRequest(i *instance, id string, want httpapi.RequestState) httpapi.AccessRequest {
	e.t.Helper()
	var last httpapi.AccessRequest
	e.eventually("request "+id+" to be "+string(want), func() (bool, string) {
		last = e.accessRequest(i, id)
		return last.State == want, string(last.State)
	})
	return last
}

// A Developer asks for an API and an approver decides, end to end on the cluster
// and the Gateway: what the person sees, the request, the approval that the
// controller applies, the Key (shown once) that opens the API, the limit of
// Keys, a rotation and an API that is withdrawn while a request waits.
func TestAccessRequestsOnAgentgateway(t *testing.T) {
	e := newE2E(t)
	e.eventually("the Gateway to be available", func() (bool, string) {
		res := e.i.request("GET", "http://"+e.i.address+"/api/v1/gateways", "")
		return res.status == http.StatusOK && strings.Contains(res.body, `"available":true`), res.body
	})
	clean := func() {
		for _, target := range []string{"/apis/orders", "/apis/payments", "/apis/catalog", "/consumers/shop-web"} {
			e.i.request("DELETE", "http://"+e.i.address+"/api/v1"+target, "")
		}
		// Only what this test makes: a cluster of every day holds other things.
		mine := func(name string) bool {
			return slices.Contains([]string{"orders", "payments", "catalog", "shop-web"}, name)
		}
		e.eventually("the cluster to be clean", func() (bool, string) {
			var apis v1alpha1.ApiList
			var consumers v1alpha1.ConsumerList
			var requests v1alpha1.AccessRequestList
			_ = e.kube.List(e.t.Context(), &apis, client.InNamespace(e2eNamespace))
			_ = e.kube.List(e.t.Context(), &consumers, client.InNamespace(e2eNamespace))
			_ = e.kube.List(e.t.Context(), &requests, client.InNamespace(e2eNamespace))
			left := 0
			for _, a := range apis.Items {
				if mine(a.Name) {
					left++
				}
			}
			for _, c := range consumers.Items {
				if mine(c.Name) {
					left++
				}
			}
			// The requests of this test are deleted by hand: the controller keeps decided
			// ones for 90 days.
			for i := range requests.Items {
				if mine(string(requests.Items[i].Spec.APIName)) {
					_ = e.kube.Delete(e.t.Context(), &requests.Items[i])
					left++
				}
			}
			return left == 0, "waiting"
		})
	}
	clean()
	defer clean()

	var dev, approver *instance
	e.step("three APIs are deployed, the Developer is allowed two of them", func() {
		e.deploy("orders", "protected", "/orders")
		e.deploy("payments", "protected", "/payments")
		e.deploy("catalog", "protected", "/catalog")
		for _, name := range []string{"orders", "payments", "catalog"} {
			e.awaitReady(name)
		}
		dev = e.person("developer@example.com")
		approver = e.person("approver@example.com")
	})

	e.step("the Developer sees only their APIs", func() {
		var me httpapi.Me
		dev.sendJSON("GET", "/api/v1/me", "", http.StatusOK, &me)
		if me.Level != httpapi.Developer || me.User != "oidc:developer@example.com" {
			t.Fatalf("me = %+v", me)
		}
		e.eventually("the catalog to list orders and payments, and nothing else", func() (bool, string) {
			var catalog struct{ Items []httpapi.CatalogApi }
			dev.sendJSON("GET", "/api/v1/catalog", "", http.StatusOK, &catalog)
			var names []string
			for _, a := range catalog.Items {
				names = append(names, a.Name)
			}
			slices.Sort(names)
			return slices.Equal(names, []string{"orders", "payments"}), strings.Join(names, ",")
		})
		dev.expect("GET", "/api/v1/catalog/catalog", http.StatusNotFound)
		dev.expect("GET", "/api/v1/apis", http.StatusForbidden)
	})

	var ask httpapi.AccessRequest
	e.step("the Developer asks for orders with an application name", func() {
		dev.sendJSON("POST", "/api/v1/requests", `{"apiName":"orders","application":"shop-web","reason":"cluster test"}`,
			http.StatusCreated, &ask)
		if ask.State != httpapi.RequestStatePending || ask.Requester != "oidc:developer@example.com" {
			t.Fatalf("request = %+v", ask)
		}
		// Not allowed to ask for what they do not see.
		dev.sendJSON("POST", "/api/v1/requests", `{"apiName":"catalog","application":"shop-web"}`, http.StatusNotFound, nil)
	})

	e.step("the Developer cannot decide, the approver approves and the controller applies it", func() {
		dev.expect("POST", "/api/v1/requests/"+ask.Id+"/approve", http.StatusForbidden)
		// What the approver may decide is listed from a cache of permissions.
		e.eventually("the request to be pending for the approver", func() (bool, string) {
			var pending struct{ Items []httpapi.AccessRequest }
			approver.sendJSON("GET", "/api/v1/requests?state=pending", "", http.StatusOK, &pending)
			return len(pending.Items) == 1 && pending.Items[0].Id == ask.Id, fmt.Sprintf("%+v", pending.Items)
		})
		approver.sendJSON("POST", "/api/v1/requests/"+ask.Id+"/approve", "", http.StatusAccepted, nil)
		got := e.awaitRequest(dev, ask.Id, httpapi.RequestStateApproved)
		if got.DecidedBy == nil || *got.DecidedBy != "oidc:approver@example.com" {
			t.Errorf("decidedBy = %v", got.DecidedBy)
		}
		var consumer v1alpha1.Consumer
		if err := e.kube.Get(t.Context(), client.ObjectKey{Namespace: e2eNamespace, Name: "shop-web"}, &consumer); err != nil {
			t.Fatal(err)
		}
		if consumer.Spec.Owner != "oidc:developer@example.com" {
			t.Errorf("owner = %q", consumer.Spec.Owner)
		}
		var api v1alpha1.Api
		if err := e.kube.Get(t.Context(), client.ObjectKey{Namespace: e2eNamespace, Name: "orders"}, &api); err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(api.Spec.Access, func(a v1alpha1.Access) bool { return string(a.ConsumerName) == "shop-web" }) {
			t.Errorf("access of orders = %+v", api.Spec.Access)
		}
		// Approving makes no Key: the Developer makes it.
		if n := e.keysOf("shop-web"); n != 0 {
			t.Errorf("%d Keys after the approval, want none", n)
		}
	})

	keys := "/api/v1/consumers/shop-web/keys"
	var first httpapi.KeyCreated
	e.step("the Key opens the API: 200 with it, 401 without", func() {
		first = e.createKeyAs(dev, keys, `{"note":"first"}`)
		if !strings.HasPrefix(first.Value, "vk_") {
			t.Fatalf("value = %q", first.Value)
		}
		e.awaitStatus("/orders", first.Value, http.StatusOK)
		e.expectStatus("/orders", "", http.StatusUnauthorized)
		// The Key is for orders alone.
		e.expectStatus("/payments", first.Value, http.StatusUnauthorized)
		// The value is shown once.
		var apps struct{ Items []httpapi.Application }
		dev.sendJSON("GET", "/api/v1/me/applications", "", http.StatusOK, &apps)
		if len(apps.Items) != 1 || apps.Items[0].KeyCount != 1 || apps.Items[0].KeyLimit != 5 {
			t.Fatalf("applications = %+v", apps.Items)
		}
		if res := dev.expect("GET", "/api/v1/me/applications", http.StatusOK); strings.Contains(res.body, first.Value) {
			t.Error("the value of the Key is listed again")
		}
	})

	e.step("a rotation: the new Key works before the old one is revoked, and nothing fails meanwhile", func() {
		second := e.createKeyAs(dev, keys, `{"note":"second"}`)
		e.awaitStatus("/orders", second.Value, http.StatusOK)
		w := e.watch("new Key", e2eHost, "/orders", second.Value)
		dev.sendJSON("DELETE", keys+"/"+first.Key.Id, "", http.StatusAccepted, nil)
		e.awaitStatus("/orders", first.Value, http.StatusUnauthorized)
		runs := w.stop()
		for _, status := range []int{0, 401, 404, 500, 502, 503} {
			never(t, "new Key during the rotation", runs, status)
		}
		t.Logf("new Key during the rotation: %s", summary(runs))
		e.eventually("the old Key to be gone", func() (bool, string) {
			return e.keysOf("shop-web") == 1, "waiting"
		})
	})

	e.step("the Key limit stops the sixth Key", func() {
		// The second is the only one left; four more make five.
		for range 4 {
			e.createKeyAs(dev, keys, `{}`)
		}
		res := e.tryKeyAs(dev, keys, `{}`)
		if res.status != http.StatusConflict || !strings.Contains(res.body, "keyLimitReached") {
			t.Fatalf("sixth Key: %d %s", res.status, res.body)
		}
		if n := e.keysOf("shop-web"); n != 5 {
			t.Errorf("%d Keys in the cluster, want 5", n)
		}
	})

	e.step("withdrawing an API closes the pending request", func() {
		var again httpapi.AccessRequest
		dev.sendJSON("POST", "/api/v1/requests", `{"apiName":"payments","application":"shop-web"}`, http.StatusCreated, &again)
		e.i.sendJSON("POST", "/api/v1/apis/payments/withdraw", "", http.StatusAccepted, nil)
		got := e.awaitRequest(dev, again.Id, httpapi.RequestStateRejected)
		// The controller closes it as rejected, in its own name, with this reason,
		// and says why in the status.
		if got.DecisionReason == nil || *got.DecisionReason != "API no longer available" ||
			got.DecidedBy == nil || *got.DecidedBy != "varco-controller" {
			t.Errorf("closed request = %+v", got)
		}
		if got.StatusReason == nil || got.StatusReason.Code != httpapi.ReasonCodeApiUnavailable {
			t.Errorf("statusReason = %+v, want apiUnavailable", got.StatusReason)
		}
	})
}
