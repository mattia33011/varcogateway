// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

//go:build cluster

package main

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/httpapi"
)

// A person with a valid Key is never refused on either address of a change, and
// the two route names are used again and again: what was generated for the name
// that comes free must not take effect, or go half way, under the route that is
// written there next (it did: a valid Key got 401 for about two seconds, in 9
// changes out of 10). What is left is the moment between the new route and its
// policy, a few tens of milliseconds, before the new address ever answered. Every run logs when each status was first and last
// answered, in seconds from the start of the change.
func TestAValidKeyIsNeverRefusedWhileTheAddressChanges(t *testing.T) {
	e := newE2E(t)
	e.eventually("the Gateway to be available", func() (bool, string) {
		res := e.i.request("GET", "http://"+e.i.address+"/api/v1/gateways", "")
		return res.status == http.StatusOK && strings.Contains(res.body, `"available":true`), res.body
	})
	clean := func() {
		for _, target := range []string{"/apis/orders", "/consumers/web-shop"} {
			e.i.request("DELETE", "http://"+e.i.address+"/api/v1"+target, "")
		}
		e.eventually("the cluster to be clean", func() (bool, string) {
			var apis v1alpha1.ApiList
			var consumers v1alpha1.ConsumerList
			_ = e.kube.List(e.t.Context(), &apis, client.InNamespace(e2eNamespace))
			_ = e.kube.List(e.t.Context(), &consumers, client.InNamespace(e2eNamespace))
			return len(apis.Items)+len(consumers.Items) == 0, "waiting"
		})
	}
	clean()
	defer clean()

	e.deploy("orders", "protected", "/orders")
	e.awaitReady("orders")
	key := e.createKey("/api/v1/apis/orders/keys", `{"name":"web-shop"}`)
	e.awaitStatus("/orders", key.Value, http.StatusOK)

	host, prefix := e2eHost, "/orders"
	for i, c := range []struct{ name, host, path string }{
		{"prefix", e2eHost, "/o2"}, {"prefix", e2eHost, "/o3"}, {"prefix", e2eHost, "/o4"},
		{"host", e2eOtherHost, "/o4"}, {"host", e2eHost, "/o4"}, {"host", e2eOtherHost, "/o4"},
		{"host and prefix", e2eHost, "/o5"}, {"host and prefix", e2eOtherHost, "/o6"},
	} {
		oldHost, oldPrefix := host, prefix
		oldKey := e.watch("old", oldHost, oldPrefix, key.Value)
		newKey := e.watch("new", c.host, c.path, key.Value)
		time.Sleep(time.Second)
		t0 := time.Now()
		e.change("orders", func(d *httpapi.ApiSpec) { d.Address.Host = &c.host; d.Address.PathPrefix = &c.path })
		e.awaitPrevious("orders", true)
		e.awaitPrevious("orders", false)
		e.awaitReady("orders")
		e.awaitStatusAt(oldHost, oldPrefix, "", http.StatusNotFound)
		time.Sleep(time.Second)
		o, n := oldKey.stop(), newKey.stop()
		t.Logf("change %d, %s: %s%s -> %s%s\n  old address, valid Key: %s\n  new address, valid Key: %s", i, c.name,
			oldHost, oldPrefix, c.host, c.path, timeline(t0, o), timeline(t0, n))
		// The same moment at the other end: the proxy can leave the policy just before
		// the route, and the host refuses. Only then, right before the 404, and short.
		for i, r := range o {
			last := i+1 < len(o) && o[i+1].status == http.StatusNotFound
			if r.status == http.StatusUnauthorized && (!last || r.last.Sub(r.first) > 50*time.Millisecond) {
				t.Errorf("old address: a valid Key was refused: %s", timeline(t0, o))
			}
		}
		// The only refusal that is accepted: the route is written before its policy,
		// and for the moment between them the reservation of the host refuses all
		// (fail closed). Before the first 200, and short.
		neverAfter(t, "new address", n, http.StatusOK, http.StatusUnauthorized)
		for _, r := range n {
			if r.status == http.StatusUnauthorized && r.last.Sub(r.first) > 250*time.Millisecond {
				t.Errorf("new address: a valid Key was refused for %s: %s", r.last.Sub(r.first), timeline(t0, n))
			}
		}
		neverAfter(t, "old address", o, http.StatusNotFound, http.StatusOK)
		neverAfter(t, "new address", n, http.StatusOK, http.StatusNotFound)
		e.neverFails("either address", append(o, n...))
		host, prefix = c.host, c.path
	}
}

// timeline is "status xcount [first..last]" for each stretch, in seconds from t0.
func timeline(t0 time.Time, runs []stretch) string {
	var parts []string
	for _, r := range runs {
		parts = append(parts, fmt.Sprintf("%d x%d [%.2f..%.2f]", r.status, r.count, r.first.Sub(t0).Seconds(), r.last.Sub(t0).Seconds()))
	}
	return strings.Join(parts, ", ")
}
