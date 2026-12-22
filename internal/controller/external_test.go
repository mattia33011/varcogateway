// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/controller"
	"github.com/mattia33011/varcogateway/internal/driver/agentgateway"
)

var backendGVK = agentgateway.BackendGVK

// creations notes what is created, in order, by kind and name.
func creations(steps *[]string) client.Client {
	return interceptor.NewClient(kube, interceptor.Funcs{
		Create: func(ctx context.Context, c client.WithWatch, o client.Object, opts ...client.CreateOption) error {
			*steps = append(*steps, fmt.Sprintf("create %s %s", kindOf(o), o.GetName()))
			return c.Create(ctx, o, opts...)
		},
	})
}

func backendOf(api string) string      { return controller.RouteName(api) + "-backend" }
func spareBackendOf(api string) string { return controller.SpareRouteName(api) + "-backend" }
func (f *fixture) backendExists(name string) bool {
	_, ok := f.object(backendGVK, name)
	return ok
}

// acceptEveryBackend plays agentgateway on the backends that exist.
func (f *fixture) acceptEveryBackend() {
	f.t.Helper()
	var list unstructured.UnstructuredList
	list.SetGroupVersionKind(backendGVK.GroupVersion().WithKind("AgentgatewayBackendList"))
	if err := kube.List(f.t.Context(), &list, client.InNamespace(f.namespace)); err != nil {
		f.t.Fatal(err)
	}
	for _, b := range list.Items {
		f.backendStatus(b.GetName(), "True", "Accepted")
	}
}

func (f *fixture) backendStatus(name, status, reason string) {
	f.t.Helper()
	b := f.mustObject(backendGVK, name)
	b.Object["status"] = map[string]any{"conditions": []any{map[string]any{
		"type": "Accepted", "status": status, "reason": reason, "message": "set by the test",
		"observedGeneration": b.GetGeneration(), "lastTransitionTime": metav1.Now().UTC().Format("2006-01-02T15:04:05Z"),
	}}}
	if err := kube.Status().Update(f.t.Context(), b); err != nil {
		f.t.Fatal(err)
	}
}

func outside(e *v1alpha1.Exposure) *v1alpha1.Exposure {
	e.Backend = &v1alpha1.Backend{
		Type:     v1alpha1.BackendTypeExternal,
		External: &v1alpha1.ExternalBackend{Host: "partner.example.com", Port: 8443},
	}
	return e
}

func (f *fixture) towardsExternal(api string) {
	f.t.Helper()
	f.moveTo(api, func(e *v1alpha1.Exposure) { outside(e) })
}

func (f *fixture) towardsService(api string) {
	f.t.Helper()
	f.moveTo(api, func(e *v1alpha1.Exposure) { e.Backend = publicExposure("/").Backend })
}

// backendRefOf is what the first rule of the route reaches.
func backendRefOf(t *testing.T, route string, f *fixture) (group, kind, name string) {
	t.Helper()
	var r = f.route("orders")
	if route != controller.RouteName("orders") {
		r = f.spare("orders")
	}
	ref := r.Spec.Rules[0].BackendRefs[0]
	if ref.Group != nil {
		group = string(*ref.Group)
	}
	if ref.Kind != nil {
		kind = string(*ref.Kind)
	}
	if kind != "Service" && (ref.Port != nil || ref.Namespace != nil) {
		t.Errorf("the reference carries a port or a namespace: %+v", ref.BackendObjectReference)
	}
	return group, kind, string(ref.Name)
}

// A Protected API to an external host: the backend is written before the route,
// the route reaches it by reference, the API is not ready while agentgateway has
// not accepted the backend, and nothing about it holds a credential.
func TestAProtectedAPIToAnExternalHost(t *testing.T) {
	f := newAgentgatewayFixture(t)
	var steps []string
	f.use(creations(&steps))
	f.api("orders", outside(protectedExposure("/orders")))
	f.mustReconcile("orders")
	f.acceptListenerSet(apiHost)
	f.mustReconcile("orders")
	f.acceptPolicy(f.reservationName(apiHost))
	// The backend is written, and no route before it is in effect.
	a := f.mustReconcile("orders")
	expectState(t, a, v1alpha1.ApiStateWaiting, v1alpha1.ReasonWaitingForController)
	if f.routeExists("orders") {
		t.Fatal("the route was written before the backend was accepted")
	}
	b := f.mustObject(backendGVK, backendOf("orders"))
	if b.GetLabels()[controller.ManagedByLabel] != controller.ManagedBy || !slices.Contains(b.GetFinalizers(), controller.ProtectionFinalizer) {
		t.Errorf("the backend has labels %v and finalizers %v", b.GetLabels(), b.GetFinalizers())
	}
	host, _, _ := unstructured.NestedString(b.Object, "spec", "static", "host")
	port, _, _ := unstructured.NestedInt64(b.Object, "spec", "static", "port")
	if host != "partner.example.com" || port != 8443 {
		t.Errorf("static = %s:%d", host, port)
	}
	if _, has, _ := unstructured.NestedMap(b.Object, "spec", "policies", "tls"); !has {
		t.Error("TLS is on unless turned off, and it is not on")
	}

	f.acceptEveryBackend()
	f.mustReconcile("orders")
	if !f.routeExists("orders") {
		t.Fatal("the route is not there once the backend is accepted")
	}
	if g, k, n := backendRefOf(t, controller.RouteName("orders"), f); g != "agentgateway.dev" || k != "AgentgatewayBackend" || n != backendOf("orders") {
		t.Errorf("the route reaches %s %s %s", g, k, n)
	}
	f.routeStatus("orders", controllerName, goodRoute)
	f.acceptEveryPolicy()
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")
	if mode(t, f.mustObject(policyGVK, policyOf("orders"))) != "Strict" {
		t.Error("the policy is not Strict")
	}

	// Backend, then Keys, then the route; the policy last.
	at := func(prefix string) int {
		return slices.IndexFunc(steps, func(s string) bool { return strings.HasPrefix(s, prefix) })
	}
	if at("create AgentgatewayBackend") < 0 || at("create AgentgatewayBackend") > at("create HTTPRoute") ||
		at("create ConfigMap") > at("create HTTPRoute") || at("create HTTPRoute") > at("create AgentgatewayPolicy "+policyOf("orders")) {
		t.Errorf("order = %v", steps)
	}
}

// A Public API to an external host: the backend, then the route, then the policy
// that opens it; and it is ready without a probe of the backend.
func TestAPublicAPIToAnExternalHost(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.api("orders", outside(publicExposure("/orders")))
	f.mustReconcile("orders")
	f.acceptListenerSet(apiHost)
	f.mustReconcile("orders")
	f.acceptPolicy(f.reservationName(apiHost))
	f.mustReconcile("orders")
	f.acceptEveryBackend()
	f.mustReconcile("orders")
	f.routeStatus("orders", controllerName, goodRoute)
	f.mustReconcile("orders")
	f.acceptEveryPolicy()
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")
	if mode(t, f.mustObject(policyGVK, policyOf("orders"))) != "Permissive" {
		t.Error("the Public policy is not there")
	}
	f.neverOpen("orders")
}

// Without TLS the backend has no tls policy.
func TestAnExternalHostWithoutTLS(t *testing.T) {
	f := newAgentgatewayFixture(t)
	e := outside(publicExposure("/orders"))
	e.Backend.External.TLS = new(false)
	f.api("orders", e)
	f.mustReconcile("orders")
	f.acceptListenerSet(apiHost)
	f.mustReconcile("orders")
	f.acceptPolicy(f.reservationName(apiHost))
	f.mustReconcile("orders")
	b := f.mustObject(backendGVK, backendOf("orders"))
	if _, has, _ := unstructured.NestedMap(b.Object, "spec", "policies"); has {
		t.Errorf("a plain backend has policies: %v", b.Object["spec"])
	}
}

// A backend that agentgateway does not accept is an error the person can read,
// and the route is not written.
func TestARejectedExternalBackend(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.api("orders", outside(protectedExposure("/orders")))
	f.mustReconcile("orders")
	f.acceptListenerSet(apiHost)
	f.mustReconcile("orders")
	f.acceptPolicy(f.reservationName(apiHost))
	f.mustReconcile("orders")
	f.backendStatus(backendOf("orders"), "False", "TranslationError")
	a := f.mustReconcile("orders")
	expectState(t, a, v1alpha1.ApiStateError, v1alpha1.ReasonPolicyRejected)
	if !strings.Contains(a.Status.Reason.Message, "external backend") || f.routeExists("orders") {
		t.Errorf("message = %q, route = %v", a.Status.Reason.Message, f.routeExists("orders"))
	}
}

// Whoever can write an Api by hand is held to the same rule as the panel.
func TestAnExternalHostThatReachesTheProxyIsRefused(t *testing.T) {
	for _, host := range []string{"localhost", "127.0.0.1", "169.254.169.254", "2130706433"} {
		f := newAgentgatewayFixture(t)
		e := outside(protectedExposure("/orders"))
		e.Backend.External.Host = v1alpha1.Hostname(host)
		f.api("orders", e)
		a := f.mustReconcile("orders")
		expectState(t, a, v1alpha1.ApiStateError, v1alpha1.ReasonInvalidResource)
		if a.Status.Reason.Field != "backend.external.host" {
			t.Errorf("%s: field = %q", host, a.Status.Reason.Field)
		}
		if f.backendExists(backendOf("orders")) || f.routeExists("orders") {
			t.Errorf("%s: something was written", host)
		}
	}
}

func TestAnExternalBackendNeedsAHostAndAPort(t *testing.T) {
	for name, change := range map[string]func(*v1alpha1.ExternalBackend){
		"host": func(e *v1alpha1.ExternalBackend) { e.Host = "" },
		"port": func(e *v1alpha1.ExternalBackend) { e.Port = 0 },
	} {
		f := newAgentgatewayFixture(t)
		e := outside(protectedExposure("/orders"))
		change(e.Backend.External)
		f.api("orders", e)
		expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateError, v1alpha1.ReasonIncomplete)
		_ = name
	}
}

// A Gateway whose driver offers no external backends refuses the deploy, and
// writes nothing: the core driver, here.
func TestADriverWithoutExternalBackendsRefusesTheDeploy(t *testing.T) {
	f := newFixture(t)
	f.api("orders", outside(publicExposure("/orders")))
	a := f.mustReconcile("orders")
	expectState(t, a, v1alpha1.ApiStateError, v1alpha1.ReasonCapabilityUnsupported)
	if a.Status.Reason.Field != "backend.type" || !strings.Contains(a.Status.Reason.Message, "external backends") {
		t.Errorf("reason = %+v", a.Status.Reason)
	}
	if f.routeExists("orders") || f.listenerSetExists(apiHost) {
		t.Error("something was written")
	}
}

// A change of backend, towards the host and back, never leaves the route
// without the policy of its own, never writes that policy for it, and removes
// the backend only once the route reaches the Service.
func TestMovingBetweenAServiceAndAnExternalHost(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.deployProtected("orders", protectedExposure("/orders"))
	f.mustReconcile("orders")
	policy := func() int64 { return f.mustObject(policyGVK, policyOf("orders")).GetGeneration() }
	before := policy()

	// To the external host: the backend first, the route follows, nothing is open
	// at any step.
	f.towardsExternal("orders")
	f.mustReconcile("orders")
	f.neverOpen("orders")
	if !f.backendExists(backendOf("orders")) {
		t.Fatal("no backend")
	}
	// The route still goes to the Service while the backend is not accepted.
	if _, k, _ := backendRefOf(t, controller.RouteName("orders"), f); k != "Service" {
		t.Errorf("the route goes to %s before the backend is accepted", k)
	}
	f.acceptEveryBackend()
	f.mustReconcile("orders")
	f.neverOpen("orders")
	if _, k, n := backendRefOf(t, controller.RouteName("orders"), f); k != "AgentgatewayBackend" || n != backendOf("orders") {
		t.Fatalf("the route goes to %s %s", k, n)
	}
	f.catchUp()
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")
	if policy() != before {
		t.Error("the policy of the Keys was written for a change of backend")
	}

	// Back to the Service: the route first, and the backend only once nothing
	// reaches it.
	f.towardsService("orders")
	var steps []string
	f.use(removals(&steps))
	f.mustReconcile("orders")
	f.neverOpen("orders")
	if _, k, _ := backendRefOf(t, controller.RouteName("orders"), f); k != "Service" {
		t.Errorf("the route goes to %s", k)
	}
	f.catchUp()
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")
	if f.backendExists(backendOf("orders")) {
		t.Error("the backend was left behind")
	}
	if policy() != before {
		t.Error("the policy of the Keys was written for a change of backend")
	}
	if slices.Contains(steps, "delete HTTPRoute "+controller.RouteName("orders")) {
		t.Errorf("the route was deleted: %v", steps)
	}
}

// Withdrawing, and deleting, remove the route first, then the backend and what
// protected the route, and nothing stays.
func TestTakingDownAnAPIToAnExternalHostLeavesNothing(t *testing.T) {
	for name, take := range map[string]func(*fixture){
		"withdraw": func(f *fixture) { f.withdraw("orders") },
		"delete":   func(f *fixture) { f.deleteAPI("orders") },
	} {
		t.Run(name, func(t *testing.T) {
			f := newAgentgatewayFixture(t)
			f.api("orders", outside(protectedExposure("/orders")))
			for range 6 {
				f.mustReconcile("orders")
				f.catchUp()
			}
			expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")
			var steps []string
			f.use(removals(&steps))
			take(f)
			if _, err := f.reconcile("orders"); err != nil {
				t.Fatal(err)
			}
			if len(steps) == 0 || steps[0] != "delete HTTPRoute "+controller.RouteName("orders") {
				t.Fatalf("the route is not removed first: %v", steps)
			}
			if f.backendExists(backendOf("orders")) || f.routeExists("orders") {
				t.Errorf("the backend or the route is still there: %v", steps)
			}
		})
	}
}

// The two versions of an address change each reach the host with a backend of
// their own, and the old one goes with its route.
func TestAnAddressChangeToAnExternalHost(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.api("orders", outside(protectedExposure("/orders")))
	for range 6 {
		f.mustReconcile("orders")
		f.catchUp()
	}
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")

	f.moveTo("orders", atPrefix("/v2"))
	f.mustReconcile("orders")
	if !f.backendExists(backendOf("orders")) || !f.backendExists(spareBackendOf("orders")) {
		t.Fatal("each version does not have its backend")
	}
	f.acceptEveryBackend()
	f.mustReconcile("orders")
	if _, _, n := backendRefOf(t, controller.SpareRouteName("orders"), f); n != spareBackendOf("orders") {
		t.Errorf("the new route reaches %s", n)
	}
	if _, _, n := backendRefOf(t, controller.RouteName("orders"), f); n != backendOf("orders") {
		t.Errorf("the old route reaches %s", n)
	}
	for range 4 {
		f.catchUp()
		f.mustReconcile("orders")
	}
	if f.backendExists(backendOf("orders")) || !f.backendExists(spareBackendOf("orders")) {
		t.Errorf("old: %v, new: %v", f.backendExists(backendOf("orders")), f.backendExists(spareBackendOf("orders")))
	}
}

// What the driver generated is put back when somebody changes it.
func TestAChangedExternalBackendIsPutBack(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.api("orders", outside(publicExposure("/orders")))
	for range 6 {
		f.mustReconcile("orders")
		f.catchUp()
	}
	b := f.mustObject(backendGVK, backendOf("orders"))
	_ = unstructured.SetNestedField(b.Object, "elsewhere.example.com", "spec", "static", "host")
	if err := kube.Update(f.t.Context(), b); err != nil {
		t.Fatal(err)
	}
	f.mustReconcile("orders")
	if host, _, _ := unstructured.NestedString(f.mustObject(backendGVK, backendOf("orders")).Object, "spec", "static", "host"); host != "partner.example.com" {
		t.Errorf("host = %s", host)
	}
}
