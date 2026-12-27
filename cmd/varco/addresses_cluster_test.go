// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

//go:build cluster

package main

import (
	"net/http"
	"testing"
	"time"
)

// A Key opens the API it is of, whichever way the path is written, and never the
// one whose address is inside it or around it. Where the Keys are checked apart
// from the proxy, the two must choose the same API: a 503 is them not agreeing.
func TestAddressesOneInsideTheOtherOnAGateway(t *testing.T) {
	e := newE2E(t)
	before := e.settled()
	e.deploy("orders", "protected", "/orders")
	e.deploy("catalog", "protected", "/orders/v2")
	e.awaitReady("orders")
	e.awaitReady("catalog")
	outer := e.createKey("/api/v1/apis/orders/keys", `{"name":"web-shop"}`).Value
	inner := e.createKey("/api/v1/apis/catalog/keys", `{"name":"lab"}`).Value
	e.awaitStatus("/orders", outer, http.StatusOK)
	e.awaitStatus("/orders/v2", inner, http.StatusOK)
	time.Sleep(5 * time.Second)

	const nobody, orders, catalog, either = "nobody", "orders", "catalog", "either"
	for _, c := range []struct{ path, of string }{
		{"/orders", orders}, {"/orders/", orders}, {"/orders/v1", orders}, {"/orders/v22", orders}, {"/orders?x=/orders/v2", orders},
		{"/orders/v2", catalog}, {"/orders/v2/", catalog}, {"/orders/v2/x?y=1", catalog}, {"/ordersx", nobody}, {"/ORDERS", nobody},
		// What these become is for the proxy to say.
		{"/orders/v2/../v1", either}, {"/orders/v1/../v2", either}, {"/orders/v2/%2e%2e/v1", either}, {"/orders/%2e%2e/orders/v2", either},
		{"//orders", either}, {"/orders//v2", either}, {"/orders/%76%32", either}, {"/%6frders", either}, {"/orders%2fv2", either},
		{"/orders%2Fv2/x", either}, {"/orders/v2;a=b", either}, {"/orders;/v2", either}, {"/x/../orders/v2", either}, {"/orders/v2%00", either},
		{"/orders\\v2", either}, {"/orders/./v2", either}, {"/orders%5cv2", either},
	} {
		ask := func(key string) int {
			list := e.openIdle(1)
			return list[0].get(e2eHost, c.path, key)
		}
		without, a, b := ask(""), ask(outer), ask(inner)
		t.Logf("%-28s without a key %d, with that of /orders %d, with that of /orders/v2 %d", c.path, without, a, b)
		if without == http.StatusOK || a == http.StatusOK && b == http.StatusOK {
			t.Errorf("%s is open", c.path)
		}
		for _, status := range []int{without, a, b} {
			if status >= 500 || status == 0 {
				t.Errorf("%s: %d", c.path, status)
			}
		}
		if (c.of == orders) != (a == http.StatusOK) && c.of != either || (c.of == catalog) != (b == http.StatusOK) && c.of != either {
			t.Errorf("%s is of %s", c.path, c.of)
		}
	}
	e.leave(before, []string{"orders", "catalog"}, []string{"web-shop", "lab"})
}
