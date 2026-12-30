//go:build cluster

// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/httpapi"
)

// The panel tells the last day a Key was used, and that another was not.
func TestTheLastUseOfAKey(t *testing.T) {
	e := newE2E(t)
	before := e.settled()
	e.awaitVerifiers(2)
	e.deploy("orders", "protected", "/orders")
	e.awaitReady("orders")
	used := e.createKey("/api/v1/apis/orders/keys", `{"name":"web-shop"}`)
	idle := e.createKey("/api/v1/consumers/web-shop/keys", `{}`)
	key := func(id string) httpapi.Key {
		for _, a := range e.api("orders").Access {
			for _, k := range a.Keys {
				if k.Id == id {
					return k
				}
			}
		}
		t.Fatalf("no Key %s", id)
		return httpapi.Key{}
	}
	day := func(s *string) string {
		if s == nil {
			return "none"
		}
		return *s
	}
	today := func() string { return time.Now().UTC().Format(time.DateOnly) }

	e.step("the day is told", func() {
		start := today()
		e.awaitStatus("/orders", used.Value, http.StatusOK)
		from := time.Now()
		e.eventually("the last use", func() (bool, string) {
			// On agentgateway the policy may come a moment after the first requests.
			e.expectStatus("/orders", used.Value, http.StatusOK)
			k := key(used.Key.Id)
			seen := day(k.LastUsedOn)
			return (seen == start || seen == today()) && k.UseKnownSince != nil, fmt.Sprintf("last used %s, known since %s", seen, day(k.UseKnownSince))
		})
		t.Logf("told %s after the first request", time.Since(from).Round(10*time.Millisecond))
		// Each Key is reported in a round of its own.
		e.eventually("the other Key to be known as not used", func() (bool, string) {
			k := key(idle.Key.Id)
			if k.LastUsedOn != nil {
				t.Errorf("a Key that nobody used: last used %s", day(k.LastUsedOn))
			}
			return k.UseKnownSince != nil, "known since " + day(k.UseKnownSince)
		})
	})
	e.step("refusals are no use, and many requests are one write", func() {
		var k v1alpha1.Key
		name := client.ObjectKey{Namespace: e2eNamespace, Name: used.Key.Id}
		// Each replica of the verifier writes the day once: let both do it.
		for range 100 {
			e.expectStatus("/orders", used.Value, http.StatusOK)
			e.expectStatus("/orders", "", http.StatusUnauthorized)
			e.expectStatus("/orders", "vk_wrong", http.StatusUnauthorized)
		}
		if err := e.kube.Get(t.Context(), name, &k); err != nil {
			t.Fatal(err)
		}
		version := k.ResourceVersion
		for range 100 {
			e.expectStatus("/orders", used.Value, http.StatusOK)
		}
		time.Sleep(time.Second)
		if err := e.kube.Get(t.Context(), name, &k); err != nil {
			t.Fatal(err)
		}
		if k.ResourceVersion != version {
			t.Errorf("the Key was written again: %+v", k.Status)
		}
	})
	if !onEnvoy() {
		e.step("the APIs do not depend on the verifier", func() {
			valid, none := e.watch("with a key", e2eHost, "/orders", idle.Value), e.watch("without", e2eHost, "/orders", "")
			e.verifiers(0)
			e.eventually("the verifiers to be gone", func() (bool, string) {
				n := len(e.readyVerifiers())
				return n == 0, fmt.Sprintf("%d are ready", n)
			})
			// A Key that no proxy has told of: nothing is remembered of it.
			fresh := e.createKey("/api/v1/consumers/web-shop/keys", `{}`)
			e.awaitStatus("/orders", fresh.Value, http.StatusOK)
			slowest := time.Duration(0)
			for range 100 {
				from := time.Now()
				e.expectStatus("/orders", fresh.Value, http.StatusOK)
				slowest = max(slowest, time.Since(from))
			}
			e.verifiers(2)
			e.awaitVerifiers(2)
			time.Sleep(2 * time.Second)
			with, without := valid.stop(), none.stop()
			t.Logf("with a key %s; without %s; slowest %s", summary(with), summary(without), slowest)
			if countOf(with, http.StatusOK) != total(with) || countOf(without, http.StatusUnauthorized) != total(without) {
				t.Error("a request was disturbed")
			}
			e.eventually("the last use of the new Key", func() (bool, string) {
				e.expectStatus("/orders", fresh.Value, http.StatusOK)
				seen := day(key(fresh.Key.Id).LastUsedOn)
				return seen != "none", seen
			})
		})
	}
	e.leave(before, []string{"orders"}, []string{"web-shop"})
}
