// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/controller"
)

// theirPolicy is a policy of others: it sets the fields it is given on the
// targets it is given, in a namespace.
func (f *fixture) theirPolicy(namespace, name string, targets []any, spec map[string]any) *unstructured.Unstructured {
	f.t.Helper()
	body := map[string]any{"targetRefs": targets}
	for k, v := range spec {
		body[k] = v
	}
	p := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": policyGVK.GroupVersion().String(), "kind": policyGVK.Kind,
		"metadata": map[string]any{"name": name, "namespace": namespace},
		"spec":     body,
	}}
	if err := kube.Create(f.t.Context(), p); err != nil {
		f.t.Fatal(err)
	}
	// The namespace of the Gateway is shared: nothing may be left in it.
	f.t.Cleanup(func() { _ = client.IgnoreNotFound(kube.Delete(context.Background(), p.DeepCopy())) })
	return p
}

func ref(kind, name string) any {
	return map[string]any{"group": "gateway.networking.k8s.io", "kind": kind, "name": name}
}

func permissiveSpec() map[string]any {
	return map[string]any{"traffic": map[string]any{"apiKeyAuthentication": map[string]any{"mode": "Permissive"}}}
}

// overridingSpec is a policy that opens the routes below its target whoever is
// older: it keeps theirs out of the result for the key (shown on agentgateway
// 1.8.1: only the fields that decide who is let in can do it, and of those only
// apiKeyAuthentication).
func overridingSpec() map[string]any {
	spec := permissiveSpec()
	spec["strategy"] = map[string]any{"inheritance": "Override"}
	return spec
}

// answeringSpec is a policy that makes the route answer by itself. It does
// not open it: shown on a cluster, the route answers 401 to a request without
// a Key beside it, so it is not a conflict.
func answeringSpec() map[string]any {
	return map[string]any{"traffic": map[string]any{"directResponse": map[string]any{"status": 200}}}
}

func (f *fixture) deleteTheirs(p *unstructured.Unstructured) {
	f.t.Helper()
	if err := kube.Delete(f.t.Context(), p); err != nil {
		f.t.Fatal(err)
	}
}

// unchanged fails if a policy of others is not as it was created.
func (f *fixture) unchanged(p *unstructured.Unstructured) {
	f.t.Helper()
	now := &unstructured.Unstructured{}
	now.SetGroupVersionKind(policyGVK)
	if err := kube.Get(f.t.Context(), client.ObjectKeyFromObject(p), now); err != nil {
		f.t.Fatalf("the policy of others is gone: %v", err)
	}
	if now.GetResourceVersion() != p.GetResourceVersion() || len(now.GetFinalizers()) != 0 || !now.GetDeletionTimestamp().IsZero() ||
		!equality.Semantic.DeepEqual(now.Object["spec"], p.Object["spec"]) {
		f.t.Errorf("Varco changed a policy of others")
	}
}

// A policy of others that permits requests without a key, on the route, is
// there before the deploy: nothing is written for the route, the API is in
// error and says which policy, and the policy is left alone. Deleting it lets
// the API through.
func TestForeignPolicyBeforeTheDeploy(t *testing.T) {
	f := newAgentgatewayFixture(t)
	theirs := f.theirPolicy(f.namespace, "open-sesame", []any{ref("HTTPRoute", controller.RouteName("orders"))}, permissiveSpec())

	f.api("orders", protectedExposure("/orders"))
	for range 3 {
		a := f.mustReconcile("orders")
		expectState(t, a, v1alpha1.ApiStateError, v1alpha1.ReasonForeignPolicy)
		if !strings.Contains(a.Status.Reason.Message, f.namespace+"/open-sesame") {
			t.Errorf("the message does not name the policy: %q", a.Status.Reason.Message)
		}
		if f.routeExists("orders") {
			t.Fatal("a route was written beside a policy of others that opens it")
		}
	}
	if _, ok := f.policy(policyOf("orders")); ok {
		t.Error("Varco wrote its policy for a route it may not write")
	}
	f.unchanged(theirs)

	f.deleteTheirs(theirs)
	f.mustReconcile("orders")
	f.acceptListenerSet(apiHost)
	f.mustReconcile("orders")
	f.acceptPolicy(f.reservationName(apiHost))
	a := f.mustReconcile("orders")
	if a.Status.Reason != nil && a.Status.Reason.Code == v1alpha1.ReasonForeignPolicy {
		t.Fatalf("still in error for a policy that is gone: %+v", a.Status.Reason)
	}
	if !f.routeExists("orders") {
		t.Error("the API does not recover when the policy of others is gone")
	}
}

// A policy of others created while the API is ready takes the route away at
// the next round, and no resync brings it back while the policy is there.
func TestForeignPolicyAfterTheDeploy(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.deployProtected("orders", protectedExposure("/orders"))

	theirs := f.theirPolicy(f.namespace, "open-sesame", []any{ref("ListenerSet", controller.ListenerSetName(gatewayNamespace, gatewayName, apiHost))}, overridingSpec())
	for range 3 {
		expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateError, v1alpha1.ReasonForeignPolicy)
		if f.routeExists("orders") {
			t.Fatal("the route stays beside a policy that opens it, or is written again")
		}
	}
	f.unchanged(theirs)
	// What Varco wrote stays: the policy of the route, its Keys and the reservation.
	f.mustObject(policyGVK, policyOf("orders"))
	f.mustObject(configMapGVK, keysOf("orders"))

	f.deleteTheirs(theirs)
	f.mustReconcile("orders")
	if !f.routeExists("orders") {
		t.Fatal("the route is not written again once the policy of others is gone")
	}
}

// Of two policies that tie, on the route, the older wins: one created after the
// policy of Varco loses, and the API is left alone. Creation times have the
// resolution of a second.
func TestANewerPolicyThatLosesTheTieIsIgnored(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.deployProtected("orders", protectedExposure("/orders"))
	time.Sleep(1100 * time.Millisecond)
	theirs := f.theirPolicy(f.namespace, "late", []any{ref("HTTPRoute", controller.RouteName("orders"))}, permissiveSpec())

	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")
	if !f.routeExists("orders") {
		t.Error("the route was taken away for a policy that loses")
	}
	f.unchanged(theirs)

	// Were the policy of Varco written again it would be the newer: not while
	// it is not there.
	if err := kube.Delete(t.Context(), f.mustObject(policyGVK, policyOf("orders"))); err != nil {
		t.Fatal(err)
	}
	a := f.mustReconcile("orders")
	if a.Status.State == v1alpha1.ApiStateReady {
		t.Errorf("state = %+v", a.Status)
	}
}

// Policies that do not prevail leave the API alone, whoever they belong to.
func TestUnrelatedPoliciesDoNotStopAnything(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.deployProtected("orders", protectedExposure("/orders"))

	other := []any{ref("HTTPRoute", "someone-else")}
	f.theirPolicy(f.namespace, "elsewhere", other, permissiveSpec())
	f.theirPolicy(f.namespace, "a-timeout", []any{ref("HTTPRoute", controller.RouteName("orders"))},
		map[string]any{"traffic": map[string]any{"timeouts": map[string]any{}}})
	// Replaced by the reservation and the policy of the route.
	f.theirPolicy(gatewayNamespace, "gateway-wide", []any{ref("Gateway", gatewayName)}, permissiveSpec())

	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")
	if !f.routeExists("orders") {
		t.Error("the route was taken away")
	}
}

// A policy of the Gateway that no route below may replace prevails too, and it
// is in the namespace of the Gateway, not of Varco.
func TestForeignOverrideOnTheGateway(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.deployProtected("orders", protectedExposure("/orders"))

	spec := permissiveSpec()
	spec["strategy"] = map[string]any{"inheritance": "Override"}
	theirs := f.theirPolicy(gatewayNamespace, "gateway-"+f.namespace, []any{ref("Gateway", gatewayName)}, spec)

	a := f.mustReconcile("orders")
	expectState(t, a, v1alpha1.ApiStateError, v1alpha1.ReasonForeignPolicy)
	if !strings.Contains(a.Status.Reason.Message, gatewayNamespace+"/gateway-"+f.namespace) || f.routeExists("orders") {
		t.Errorf("state = %+v, route: %v", a.Status.Reason, f.routeExists("orders"))
	}
	f.unchanged(theirs)
}

// A protected route that enforces its protection is not kept through a refused
// deploy when a policy of others prevails.
func TestForeignPolicyBeatsTheKeptRoute(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.deployProtected("orders", protectedExposure("/orders"))
	f.theirPolicy(f.namespace, "open-sesame", []any{ref("ListenerSet", controller.ListenerSetName(gatewayNamespace, gatewayName, apiHost))}, overridingSpec())

	a := f.getAPI("orders")
	a.Spec.Deployed.Backend.Service.Namespace = "kube-system" // refused: not allowed
	f.update(a)
	f.mustReconcile("orders")
	if f.routeExists("orders") {
		t.Error("the route was kept by what it enforces, which a policy of others undoes")
	}
}

// The running controller does not wait for the next resync: a policy of others
// that appears, in the namespace of Varco or in that of the Gateway, takes the
// route away at once, and deleting it brings the route back.
func TestRunTakesTheRouteAwayForAPolicyOfOthers(t *testing.T) {
	for name, namespace := range map[string]func(*fixture) string{
		"in the namespace of Varco":   func(f *fixture) string { return f.namespace },
		"in the namespace of Gateway": func(*fixture) string { return gatewayNamespace },
	} {
		t.Run(name, func(t *testing.T) {
			f := newAgentgatewayFixture(t)
			start(t, restConfig, f.options)
			f.api("orders", protectedExposure("/orders"))

			exists := func() bool { return f.routeExists("orders") }
			ls := controller.ListenerSetName(gatewayNamespace, gatewayName, apiHost)
			eventually(t, "the ListenerSet", func() bool {
				var set gatewayv1.ListenerSet
				return kube.Get(t.Context(), client.ObjectKey{Namespace: f.namespace, Name: ls}, &set) == nil
			})
			f.acceptListenerSet(apiHost)
			eventually(t, "the reservation", func() bool { _, ok := f.policy(f.reservationName(apiHost)); return ok })
			f.acceptPolicy(f.reservationName(apiHost))
			eventually(t, "the route", exists)

			spec := overridingSpec()
			target := ref("ListenerSet", ls)
			if namespace(f) != f.namespace {
				target = ref("Gateway", gatewayName)
			}
			theirs := f.theirPolicy(namespace(f), "theirs-"+f.namespace, []any{target}, spec)
			eventually(t, "the route to be taken away", func() bool { return !exists() })
			eventually(t, "the error", func() bool {
				a := f.getAPI("orders")
				return a.Status.State == v1alpha1.ApiStateError && a.Status.Reason != nil &&
					a.Status.Reason.Code == v1alpha1.ReasonForeignPolicy
			})
			f.unchanged(theirs)

			f.deleteTheirs(theirs)
			eventually(t, "the route again", exists)
		})
	}
}
