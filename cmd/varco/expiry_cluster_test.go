//go:build cluster

// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/controller"
	"github.com/mattia33011/varcogateway/internal/driver/agentgateway"
)

// refusedStatus is what the Gateway answers to an expired Key that Varco has not
// taken away yet.
func refusedStatus() int {
	if onEnvoy() {
		return http.StatusUnauthorized
	}
	return http.StatusForbidden
}

// Keys expire with Varco stopped, on every implementation: one without an expiry,
// one far away, one that passes during the test and one that cannot be read.
func TestKeysExpireWithoutVarco(t *testing.T) {
	e := newE2E(t)
	before := e.settled()
	e.deploy("orders", "protected", "/orders")
	e.awaitReady("orders")

	in := func(d time.Duration) string {
		return `{"expiresAt":"` + time.Now().Add(d).UTC().Format(time.RFC3339) + `"}`
	}
	never := e.createKey("/api/v1/apis/orders/keys", `{"name":"web-shop"}`).Value
	far := e.createKey("/api/v1/consumers/web-shop/keys", in(time.Hour)).Value
	broken := e.createKey("/api/v1/consumers/web-shop/keys", in(time.Hour)).Value
	for _, key := range []string{never, far, broken} {
		e.awaitStatus("/orders", key, http.StatusOK)
	}
	if !onEnvoy() {
		e.step("the policy with the expiry comes back under traffic, and lets everybody be", func() {
			valid, none := e.watch("with a key", e2eHost, "/orders", never), e.watch("without a key", e2eHost, "/orders", "")
			policy := &unstructured.Unstructured{}
			policy.SetGroupVersionKind(agentgateway.PolicyGVK)
			policy.SetNamespace(e2eNamespace)
			policy.SetName(agentgateway.ExpiryName(controller.RouteName("orders")))
			if err := e.kube.Get(t.Context(), client.ObjectKeyFromObject(policy), policy); err != nil {
				t.Fatal(err)
			}
			old := policy.GetUID()
			if err := e.kube.Delete(t.Context(), policy); err != nil {
				t.Fatal(err)
			}
			e.eventually("the policy to be back", func() (bool, string) {
				err := e.kube.Get(t.Context(), client.ObjectKeyFromObject(policy), policy)
				return err == nil && policy.GetUID() != old, fmt.Sprint(err)
			})
			time.Sleep(time.Second)
			with, without := valid.stop(), none.stop()
			t.Logf("with a key %s; without %s", summary(with), summary(without))
			if countOf(with, http.StatusOK) != total(with) || countOf(without, http.StatusUnauthorized) != total(without) {
				t.Error("a request was disturbed")
			}
		})
	}

	const life = 25 * time.Second
	soon := e.createKey("/api/v1/consumers/web-shop/keys", in(life))
	end := soon.Key.ExpiresAt.UTC()
	e.awaitStatus("/orders", soon.Value, http.StatusOK)
	if left := time.Until(end); left < 3*time.Second {
		t.Fatalf("the Key expires in %s: too late to stop Varco", left)
	}
	e.i.stop()
	watched := map[string]*watcher{
		"never": e.watch("never", e2eHost, "/orders", never), "far": e.watch("far", e2eHost, "/orders", far),
		"soon": e.watch("soon", e2eHost, "/orders", soon.Value), "none": e.watch("none", e2eHost, "/orders", ""),
		"wrong": e.watch("wrong", e2eHost, "/orders", "vk_wrong"),
	}
	e.step("an expiry that cannot be read refuses", func() {
		name := controller.RouteName("orders") + "-keys"
		var m corev1.ConfigMap
		if err := e.kube.Get(t.Context(), client.ObjectKey{Namespace: e2eNamespace, Name: name}, &m); err != nil {
			t.Fatal(err)
		}
		was := m.DeepCopy()
		var list v1alpha1.KeyList
		if err := e.kube.List(t.Context(), &list, client.InNamespace(e2eNamespace)); err != nil {
			t.Fatal(err)
		}
		for _, k := range list.Items {
			if strings.HasPrefix(broken, k.Spec.Prefix) {
				m.Data[k.Name] = strings.Replace(m.Data[k.Name], k.Spec.ExpiresAt.UTC().Format(time.RFC3339), "tomorrow", 1)
			}
		}
		if err := e.kube.Patch(t.Context(), &m, client.MergeFrom(was)); err != nil {
			t.Fatal(err)
		}
		e.awaitStatus("/orders", broken, refusedStatus())
	})
	e.step("a Key expires with Varco stopped", func() {
		time.Sleep(time.Until(end.Add(5 * time.Second)))
		seen := map[string][]stretch{}
		for name, w := range watched {
			seen[name] = w.stop()
			t.Logf("%s: %s", name, summary(seen[name]))
		}
		for name, want := range map[string]int{"never": 200, "far": 200, "none": 401, "wrong": 401} {
			if countOf(seen[name], want) != total(seen[name]) {
				t.Errorf("%s: %s, want only %d", name, summary(seen[name]), want)
			}
		}
		opened, ok := lastAt(seen["soon"], http.StatusOK)
		refused, stopped := firstAt(seen["soon"], refusedStatus())
		if !ok || !stopped {
			t.Fatalf("soon: %s", summary(seen["soon"]))
		}
		t.Logf("last let in %s, first refused %s after the expiry", opened.Sub(end), refused.Sub(end))
		if opened.After(end.Add(time.Second)) || refused.Before(end.Add(-time.Second)) ||
			countOf(seen["soon"], 200)+countOf(seen["soon"], refusedStatus()) != total(seen["soon"]) {
			t.Error("the Key did not end at its expiry")
		}
	})
	// Documented: it is Varco that writes the ConfigMap.
	e.step("an expiry changed while Varco is stopped reaches no Gateway", func() {
		var list v1alpha1.KeyList
		if err := e.kube.List(t.Context(), &list, client.InNamespace(e2eNamespace)); err != nil {
			t.Fatal(err)
		}
		for _, k := range list.Items {
			if strings.HasPrefix(far, k.Spec.Prefix) {
				k.Spec.ExpiresAt = new(metav1.NewTime(time.Now().Add(time.Second)))
				if err := e.kube.Update(t.Context(), &k); err != nil {
					t.Fatal(err)
				}
			}
		}
		time.Sleep(4 * time.Second)
		e.expectStatus("/orders", far, http.StatusOK)
	})
	if !onEnvoy() {
		// Documented too: only somebody who may write policies on the Gateway can.
		e.step("a policy of others on the Gateway that overrides the rule", func() {
			theirs := &unstructured.Unstructured{Object: map[string]any{
				"metadata": map[string]any{"name": "e2e-their-rule", "namespace": e2eNamespace},
				"spec": map[string]any{
					"targetRefs": []any{target("Gateway", "varco")},
					"strategy":   map[string]any{"inheritance": "Override"},
					"traffic": map[string]any{"authorization": map[string]any{
						"action": "Allow", "policy": map[string]any{"matchExpressions": []any{"true"}},
					}},
				},
			}}
			theirs.SetGroupVersionKind(agentgateway.PolicyGVK)
			if err := e.kube.Create(t.Context(), theirs); err != nil && !apierrors.IsAlreadyExists(err) {
				t.Fatal(err)
			}
			t.Cleanup(func() { e.remove(theirs) })
			time.Sleep(3 * time.Second)
			expired, _ := e.request("/orders", soon.Value)
			none, _ := e.request("/orders", "")
			t.Logf("overridden: an expired Key %d, no Key %d", expired, none)
			if none != http.StatusUnauthorized {
				t.Errorf("without a Key: %d", none)
			}
			e.remove(theirs)
			e.awaitStatus("/orders", soon.Value, refusedStatus())
		})
	}
	e.step("Varco is back, and takes every expired Key away", func() {
		again := newE2E(t)
		again.awaitReady("orders")
		for _, key := range []string{soon.Value, far} {
			again.awaitStatus("/orders", key, http.StatusUnauthorized)
		}
		// It also writes again what somebody broke.
		again.awaitStatus("/orders", broken, http.StatusOK)
		again.expectStatus("/orders", never, http.StatusOK)
		again.leave(before, []string{"orders"}, []string{"web-shop"})
	})
}
