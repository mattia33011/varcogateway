// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/controller"
)

// removals notes what is deleted or released, in order, by kind and name.
func removals(steps *[]string) client.Client {
	return interceptor.NewClient(kube, interceptor.Funcs{
		Delete: func(ctx context.Context, c client.WithWatch, o client.Object, opts ...client.DeleteOption) error {
			*steps = append(*steps, fmt.Sprintf("delete %s %s", kindOf(o), o.GetName()))
			return c.Delete(ctx, o, opts...)
		},
		Patch: func(ctx context.Context, c client.WithWatch, o client.Object, p client.Patch, opts ...client.PatchOption) error {
			switch o := o.(type) {
			case *unstructured.Unstructured:
				*steps = append(*steps, fmt.Sprintf("release %s %s", o.GetKind(), o.GetName()))
			case *v1alpha1.Api:
				if !finalized(o) {
					*steps = append(*steps, "release the Api")
				}
			}
			return c.Patch(ctx, o, p, opts...)
		},
	})
}

func kindOf(o client.Object) string {
	switch o := o.(type) {
	case *unstructured.Unstructured:
		return o.GetKind()
	case *gatewayv1.HTTPRoute:
		return "HTTPRoute"
	case *gatewayv1.ListenerSet:
		return "ListenerSet"
	}
	return fmt.Sprintf("%T", o)
}

// neverOpen is the safety rule: a route that exists has the reservation of its
// host, or the policy of its own, as a resource of the cluster.
func (f *fixture) neverOpen(api string) {
	f.t.Helper()
	if !f.routeExists(api) {
		return
	}
	if _, ok := f.policy(f.reservationName(apiHost)); !ok {
		if _, ok := f.policy(policyOf(api)); !ok {
			f.t.Fatalf("the route of %s exists with neither the reservation nor a policy of its own", api)
		}
	}
}

// Taking an API down removes the route first, then what protected it, then the
// host, and the Api is released last; and whatever the garbage collector asked
// to delete meanwhile stays in effect until the route is gone.
func TestWithdrawalRemovesTheRouteBeforeItsProtection(t *testing.T) {
	for name, take := range map[string]func(*fixture){
		"withdraw": func(f *fixture) { f.withdraw("orders") },
		"delete":   func(f *fixture) { f.deleteAPI("orders") },
	} {
		t.Run(name, func(t *testing.T) {
			f := newAgentgatewayFixture(t)
			f.consumer("shop")
			f.key("shop-key", "shop", "a")
			f.deployProtected("orders", protectedExposure("/orders"))
			f.grant("orders", "shop")
			f.mustReconcile("orders")

			var steps []string
			f.use(removals(&steps))
			take(f)
			if _, err := f.reconcile("orders"); err != nil {
				t.Fatal(err)
			}

			if len(steps) == 0 || steps[0] != "delete HTTPRoute "+controller.RouteName("orders") {
				t.Fatalf("the route is not removed first: %v", steps)
			}
			// The ListenerSet comes before its reservation, and everything before the Api. The
			// policy comes before the Keys it cites.
			index := func(prefix string) int {
				return slices.IndexFunc(steps, func(s string) bool { return len(s) >= len(prefix) && s[:len(prefix)] == prefix })
			}
			route, policy, keys := index("delete HTTPRoute"), index("delete AgentgatewayPolicy "+policyOf("orders")), index("delete ConfigMap")
			ls, reservation := index("delete ListenerSet"), index("delete AgentgatewayPolicy "+f.reservationName(apiHost))
			if route >= policy || route >= keys || policy >= keys || policy >= ls || keys >= ls || ls >= reservation {
				t.Errorf("order = %v", steps)
			}
			if name == "delete" && steps[len(steps)-1] != "release the Api" {
				t.Errorf("the Api is not released last: %v", steps)
			}
			// Everything is gone.
			if f.routeExists("orders") || f.listenerSetExists(apiHost) {
				t.Error("the route or the host is still there")
			}
			for _, n := range []string{policyOf("orders"), f.reservationName(apiHost)} {
				if _, ok := f.policy(n); ok {
					t.Errorf("the policy %s is still there", n)
				}
			}
			if _, ok := f.object(configMapGVK, keysOf("orders")); ok {
				t.Error("the Keys are still there")
			}
		})
	}
}

// A foreground deletion asks for everything to go at once: the policies are
// held by their finalizer, in effect, until the route is gone.
func TestGarbageCollectionCannotTakeThePoliciesBeforeTheRoute(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.consumer("shop")
	f.key("shop-key", "shop", "a")
	f.deployProtected("orders", protectedExposure("/orders"))
	f.deleteAPI("orders")
	// What the garbage collector does, in parallel and in any order.
	for _, name := range []string{f.reservationName(apiHost), policyOf("orders")} {
		p := f.mustObject(policyGVK, name)
		if err := kube.Delete(t.Context(), p); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{f.reservationName(apiHost), policyOf("orders")} {
		p, ok := f.policy(name)
		if !ok || p.GetDeletionTimestamp().IsZero() {
			t.Fatalf("the policy %s is gone, or not held, while the route still exists", name)
		}
	}
	if !f.routeExists("orders") {
		t.Fatal("setup")
	}
	var steps []string
	f.use(removals(&steps))
	if _, err := f.reconcile("orders"); err != nil {
		t.Fatal(err)
	}
	if f.apiExists("orders") || f.routeExists("orders") {
		t.Fatalf("the Api is still there: %v", steps)
	}
	// The finalizers are taken off only after the route is deleted.
	route := slices.Index(steps, "delete HTTPRoute "+controller.RouteName("orders"))
	for i, s := range steps {
		if len(s) > 8 && s[:8] == "release " && i < route {
			t.Errorf("%s before the route was deleted: %v", s, steps)
		}
	}
	if route < 0 {
		t.Errorf("steps = %v", steps)
	}
	for _, n := range []string{policyOf("orders"), f.reservationName(apiHost)} {
		if _, ok := f.policy(n); ok {
			t.Errorf("the policy %s is still there", n)
		}
	}
}

// A host shared by two APIs keeps its reservation until the last one goes.
func TestReservationIsSharedByTheAPIsOfAHost(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.deployProtected("orders", protectedExposure("/orders"))
	f.api("shop", publicExposure("/shop"))
	f.mustReconcile("shop")
	f.mustReconcile("shop")
	f.routeStatus("shop", controllerName, goodRoute)
	f.acceptPolicy(policyOf("shop"))
	expectState(t, f.mustReconcile("shop"), v1alpha1.ApiStateReady, "")

	r := f.mustObject(policyGVK, f.reservationName(apiHost))
	if len(r.GetOwnerReferences()) != 2 {
		t.Fatalf("owners = %v", r.GetOwnerReferences())
	}
	for _, o := range r.GetOwnerReferences() {
		if o.Controller != nil && *o.Controller {
			t.Error("the reservation of a host has a controller")
		}
	}

	f.withdraw("orders")
	f.mustReconcile("orders")
	if _, ok := f.policy(f.reservationName(apiHost)); !ok || !f.listenerSetExists(apiHost) {
		t.Fatal("the reservation of a host still in use was removed")
	}
	if _, ok := f.policy(policyOf("orders")); ok {
		t.Error("the policy of the withdrawn API is still there")
	}
	f.withdraw("shop")
	f.mustReconcile("shop")
	if _, ok := f.policy(f.reservationName(apiHost)); ok || f.listenerSetExists(apiHost) {
		t.Error("the reservation of an unused host was left")
	}
}

// A protected route that is in effect stays when a new deploy is refused, with
// the Keys brought up to date; any other is taken away.
func TestRefusedProtectedDeployKeepsOnlyARouteThatEnforcesProtection(t *testing.T) {
	// Refused at the same address: the route is the one that answers.
	refuse := func(f *fixture) {
		a := f.getAPI("orders")
		a.Spec.Deployed.Backend.Service.Namespace = "forbidden"
		f.update(a)
	}
	for name, test := range map[string]struct {
		damage func(*fixture)
		kept   bool
	}{
		"in effect": {func(*fixture) {}, true},
		"policy opened by hand": {func(f *fixture) {
			p := f.mustObject(policyGVK, policyOf("orders"))
			_ = unstructured.SetNestedField(p.Object, "Permissive", "spec", "traffic", "apiKeyAuthentication", "mode")
			if err := kube.Update(t.Context(), p); err != nil {
				t.Fatal(err)
			}
		}, false},
		"policy gone": {func(f *fixture) {
			p := f.mustObject(policyGVK, policyOf("orders"))
			p.SetFinalizers(nil)
			if err := kube.Update(t.Context(), p); err != nil {
				t.Fatal(err)
			}
			if err := kube.Delete(t.Context(), p); err != nil {
				t.Fatal(err)
			}
		}, false},
		"policy not accepted": {func(f *fixture) { f.policyStatus(policyOf("orders"), "False", "False", "Invalid") }, false},
		"policy not accepted as it is now": {func(f *fixture) {
			p := f.mustObject(policyGVK, policyOf("orders"))
			_ = unstructured.SetNestedField(p.Object, "x", "spec", "traffic", "apiKeyAuthentication", "configMapSelector", "matchLabels", "extra")
			if err := kube.Update(t.Context(), p); err != nil {
				t.Fatal(err)
			}
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newAgentgatewayFixture(t)
			f.consumer("shop")
			f.key("shop-key", "shop", "a")
			f.key("shop-second", "shop", "b")
			f.deployProtected("orders", protectedExposure("/orders"))
			f.grant("orders", "shop")
			f.mustReconcile("orders")
			f.deployProtected("other", protectedExposure("/other"))
			test.damage(f)

			// A Key is revoked while the deploy is refused.
			f.deleteKey("shop-second")
			refuse(f)
			a := f.mustReconcile("orders")
			expectState(t, a, v1alpha1.ApiStateError, v1alpha1.ReasonBackendNamespaceNotAllowed)
			if f.routeExists("orders") != test.kept {
				t.Fatalf("route exists = %v, want %v", f.routeExists("orders"), test.kept)
			}
			if !f.routeExists("other") {
				t.Error("another API lost its route")
			}
			if test.kept {
				if got, want := hashesOf(t, f.keysData("orders")), []string{hash("a")}; !slices.Equal(got, want) {
					t.Errorf("a Key revoked during a refused deploy is still accepted: %v", got)
				}
			}
			f.neverOpen("orders")
		})
	}
}

// A refused deploy of a Public API that asks for protection is not kept: its
// route answers without a Key.
func TestRefusedProtectedDeployRemovesAPublicRoute(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.deployProtected("orders", publicExposure("/orders"))
	a := f.getAPI("orders")
	a.Spec.Deployed.Protection = v1alpha1.ProtectionProtected
	a.Spec.Deployed.Backend.Service.Namespace = "forbidden"
	f.update(a)
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateError, v1alpha1.ReasonBackendNamespaceNotAllowed)
	if f.routeExists("orders") {
		t.Error("the public route still answers")
	}
}

// Changing the protection of a route in place moves between its policy and its
// Keys in the safe order, and the status does not say ready for a policy that
// agentgateway has not seen yet.
func TestChangingProtectionInPlace(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.consumer("shop")
	f.key("shop-key", "shop", "a")
	f.deployProtected("orders", publicExposure("/orders"))
	f.grant("orders", "shop")
	f.mustReconcile("orders")

	// Public to protected: the Keys, then the policy that cites them, then the expiry.
	var writes []string
	f.use(interceptor.NewClient(kube, interceptor.Funcs{
		Create: func(ctx context.Context, c client.WithWatch, o client.Object, opts ...client.CreateOption) error {
			writes = append(writes, "create "+kindOf(o))
			return c.Create(ctx, o, opts...)
		},
		Update: func(ctx context.Context, c client.WithWatch, o client.Object, opts ...client.UpdateOption) error {
			writes = append(writes, "update "+kindOf(o))
			return c.Update(ctx, o, opts...)
		},
	}))
	a := f.getAPI("orders")
	a.Spec.Deployed.Protection = v1alpha1.ProtectionProtected
	f.update(a)
	a = f.mustReconcile("orders")
	if want := []string{"create ConfigMap", "update AgentgatewayPolicy", "create AgentgatewayPolicy"}; !slices.Equal(writes, want) {
		t.Errorf("writes = %v, want %v", writes, want)
	}
	// The policy changed and agentgateway has not said anything about it yet.
	expectState(t, a, v1alpha1.ApiStateWaiting, v1alpha1.ReasonWaitingForController)
	if mode(t, f.mustObject(policyGVK, policyOf("orders"))) != "Strict" {
		t.Error("not Strict")
	}
	// The policy says what it cites, so that the Keys are deleted after it.
	cited := f.mustObject(policyGVK, policyOf("orders")).GetAnnotations()[controller.ReferencesAnnotation]
	if !strings.Contains(cited, keysOf("orders")) || !strings.Contains(cited, `"kind":"ConfigMap"`) {
		t.Errorf("references = %q", cited)
	}
	f.acceptPolicy(policyOf("orders"))
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")

	// Protected to public: the policy first, then the Keys go.
	writes = nil
	a = f.getAPI("orders")
	a.Spec.Deployed.Protection = v1alpha1.ProtectionPublic
	f.update(a)
	f.mustReconcile("orders")
	if mode(t, f.mustObject(policyGVK, policyOf("orders"))) != "Permissive" {
		t.Error("not Permissive")
	}
	if _, ok := f.object(configMapGVK, keysOf("orders")); ok {
		t.Error("the Keys of a Public API are still there")
	}
	if cited, ok := f.mustObject(policyGVK, policyOf("orders")).GetAnnotations()[controller.ReferencesAnnotation]; ok {
		t.Errorf("a policy that cites nothing says it cites %q", cited)
	}
}

// A policy deleted by hand keeps taking effect until it is gone, and is written
// again; the route is not touched.
func TestPolicyDeletedByHandIsWrittenAgain(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.deployProtected("orders", protectedExposure("/orders"))
	route := f.route("orders").ResourceVersion
	for _, name := range []string{policyOf("orders"), f.reservationName(apiHost)} {
		if err := kube.Delete(t.Context(), f.mustObject(policyGVK, name)); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 4; i++ {
		a := f.mustReconcile("orders")
		f.neverOpen("orders")
		if a.Status.State == v1alpha1.ApiStateReady {
			t.Fatalf("round %d: ready while policies are being replaced", i)
		}
		if i == 1 {
			f.acceptEveryPolicy()
		}
	}
	f.acceptEveryPolicy()
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")
	if f.route("orders").ResourceVersion != route {
		t.Error("the route was written")
	}
}

// Whatever fails half way, a route never exists without its reservation, and
// the next round finishes.
func TestFailuresHalfWayNeverOpenAnAPI(t *testing.T) {
	for name, fail := range map[string]func(client.Object) bool{
		"the Keys":  func(o client.Object) bool { return kindOf(o) == "ConfigMap" },
		"the route": func(o client.Object) bool { return kindOf(o) == "HTTPRoute" },
		"the policy": func(o client.Object) bool {
			return kindOf(o) == "AgentgatewayPolicy" && o.GetName() == policyOf("orders")
		},
		"the reservation": func(o client.Object) bool {
			return kindOf(o) == "AgentgatewayPolicy" && o.GetName() != policyOf("orders")
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newAgentgatewayFixture(t)
			f.api("orders", protectedExposure("/orders"))
			failing := true
			f.use(interceptor.NewClient(kube, interceptor.Funcs{
				Create: func(ctx context.Context, c client.WithWatch, o client.Object, opts ...client.CreateOption) error {
					if failing && fail(o) {
						return errRefused
					}
					return c.Create(ctx, o, opts...)
				},
			}))
			f.mustReconcile("orders")
			f.acceptListenerSet(apiHost)
			for i := 0; i < 3; i++ {
				_, err := f.reconcile("orders")
				_ = err
				f.neverOpen("orders")
				if i == 0 {
					f.acceptEveryPolicy()
				}
			}
			a := f.getAPI("orders")
			if a.Status.State == v1alpha1.ApiStateReady {
				t.Fatal("ready after a failed write")
			}
			failing = false
			f.mustReconcile("orders")
			f.acceptEveryPolicy()
			f.mustReconcile("orders")
			f.routeStatus("orders", controllerName, goodRoute)
			f.acceptEveryPolicy()
			expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")
			f.neverOpen("orders")
		})
	}
}

// A new controller after every step arrives at the same place: nothing is
// remembered between rounds.
func TestRestartAfterEveryStep(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.consumer("shop")
	f.key("shop-key", "shop", "a")
	f.api("orders", protectedExposure("/orders"))
	f.grant("orders", "shop")
	steps := []func(){
		func() { f.acceptListenerSet(apiHost) },
		func() { f.acceptPolicy(f.reservationName(apiHost)) },
		func() { f.routeStatus("orders", controllerName, goodRoute); f.acceptPolicy(policyOf("orders")) },
	}
	for _, step := range steps {
		f.use(kube)
		f.mustReconcile("orders")
		f.neverOpen("orders")
		step()
	}
	f.use(kube)
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")
	if got, want := hashesOf(t, f.keysData("orders")), []string{hash("a")}; !slices.Equal(got, want) {
		t.Errorf("hashes = %v", got)
	}
}

// A hash given twice, as a Consumer may do with the same Key, is written once.
func TestSameHashIsWrittenOnce(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.consumer("shop")
	f.consumer("billing")
	f.key("one", "shop", "a")
	f.key("two", "billing", "a")
	f.deployProtected("orders", protectedExposure("/orders"))
	f.grant("orders", "shop", "billing")
	f.mustReconcile("orders")
	if data := f.keysData("orders"); len(data) != 1 {
		t.Errorf("data = %v", data)
	}
}

// Keys and Consumers are read from the cluster even if the cluster reads fail
// once: nothing is written and nothing is open.
func TestUnreadableKeysWriteNothing(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.api("orders", protectedExposure("/orders"))
	f.grant("orders", "shop")
	f.use(interceptor.NewClient(kube, interceptor.Funcs{
		List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
			if _, ok := list.(*v1alpha1.KeyList); ok {
				return apierrors.NewForbidden(v1alpha1.GroupVersion.WithResource("keys").GroupResource(), "", errRefused)
			}
			return c.List(ctx, list, opts...)
		},
	}))
	f.consumer("shop")
	if _, err := f.reconcile("orders"); err == nil {
		t.Error("the failure was not reported")
	}
	if a := f.getAPI("orders"); a.Status.State != v1alpha1.ApiStateWaiting {
		t.Errorf("status = %+v", a.Status)
	}
	if f.routeExists("orders") || len(f.listenerSets()) != 0 {
		t.Error("something was written")
	}
}
