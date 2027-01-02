// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/config"
	"github.com/mattia33011/varcogateway/internal/controller"
	"github.com/mattia33011/varcogateway/internal/driver"
	"github.com/mattia33011/varcogateway/internal/driver/envoygateway"
	"github.com/mattia33011/varcogateway/internal/driver/keysmap"
	"github.com/mattia33011/varcogateway/internal/probe"
)

const verifierName = "varco-verifier"

var (
	envoyGatewayRef = driver.Gateway{Namespace: gatewayNamespace, Name: gatewayName}
	envoyGatewayID  = envoygateway.GatewayID(envoyGatewayRef)
	commonPolicy    = envoygateway.CommonName(envoyGatewayRef)
)

func newEnvoyFixture(t *testing.T) *fixture {
	f := newFixture(t)
	d := envoygateway.New(envoygateway.Options{Service: verifierName, Port: 9443})
	f.options.Drivers[config.DriverEnvoyGateway] = d
	f.gateways.list[0].Driver = config.DriverEnvoyGateway
	f.gateways.list[0].Capabilities = d.Capabilities()
	f.installVerifier()
	f.secure(authoritySecret)
	f.encrypt()
	return f
}

// envoySays plays Envoy Gateway on every resource of its own that exists.
func (f *fixture) envoySays(status, message string) {
	f.t.Helper()
	for _, ls := range f.listenerSets() {
		ls.Status.Conditions = goodListenerSet(ls.Generation)
		if err := kube.Status().Update(f.t.Context(), &ls); err != nil {
			f.t.Fatal(err)
		}
	}
	for _, r := range f.routes() {
		f.routeStatusOf(r.Name, controllerName, goodRoute)
	}
	for _, kind := range []string{"SecurityPolicy", "BackendTrafficPolicy", "Backend"} {
		var list unstructured.UnstructuredList
		list.SetGroupVersionKind(envoygateway.SecurityPolicyGVK.GroupVersion().WithKind(kind + "List"))
		if err := kube.List(f.t.Context(), &list, client.InNamespace(f.namespace)); err != nil {
			f.t.Fatal(err)
		}
		for _, o := range list.Items {
			conditions := []any{map[string]any{
				"type": "Accepted", "status": status, "reason": "x", "message": message,
				"observedGeneration": o.GetGeneration(), "lastTransitionTime": metav1.Now().UTC().Format("2006-01-02T15:04:05Z"),
			}}
			if kind == "Backend" {
				o.Object["status"] = map[string]any{"conditions": conditions}
			} else {
				var ancestors []any
				for _, ls := range f.listenerSets() {
					ancestors = append(ancestors, map[string]any{
						"ancestorRef": map[string]any{"name": ls.Name}, "controllerName": string(controllerName), "conditions": conditions,
					})
				}
				o.Object["status"] = map[string]any{"ancestors": ancestors}
			}
			if err := kube.Status().Update(f.t.Context(), &o); err != nil {
				f.t.Fatal(err)
			}
		}
	}
}

// acceptEnvoyPolicy accepts one SecurityPolicy.
func (f *fixture) acceptEnvoyPolicy(name string) {
	f.t.Helper()
	p := f.mustObject(envoygateway.SecurityPolicyGVK, name)
	ancestors, _, _ := unstructured.NestedSlice(p.Object, "status", "ancestors")
	c := ancestors[0].(map[string]any)["conditions"].([]any)[0].(map[string]any)
	c["status"], c["message"] = "True", ""
	_ = unstructured.SetNestedSlice(p.Object, ancestors, "status", "ancestors")
	if err := kube.Status().Update(f.t.Context(), p); err != nil {
		f.t.Fatal(err)
	}
}

// settle reconciles, with Envoy Gateway accepting everything in between.
func (f *fixture) settle(name string) *v1alpha1.Api {
	f.t.Helper()
	var a *v1alpha1.Api
	for range 5 {
		a = f.mustReconcile(name)
		f.envoySays("True", "")
	}
	return a
}

// expectGate fails unless the route is closed by construction: the only rule
// with a backend of the API asks for the header, and any other request goes to
// the verifier.
func expectGate(t *testing.T, r *gatewayv1.HTTPRoute, prefix string) (pass string) {
	t.Helper()
	if len(r.Spec.Rules) != 2 {
		t.Fatalf("%d rules: %+v", len(r.Spec.Rules), r.Spec.Rules)
	}
	open, closed := r.Spec.Rules[0], r.Spec.Rules[1]
	for _, rule := range r.Spec.Rules {
		if len(rule.Matches) != 1 || *rule.Matches[0].Path.Value != prefix || len(rule.BackendRefs) != 1 {
			t.Fatalf("rule = %+v", rule)
		}
	}
	if h := open.Matches[0].Headers; len(h) != 1 || string(h[0].Name) != envoygateway.PassHeader || *h[0].Type != gatewayv1.HeaderMatchExact || len(h[0].Value) != 40 {
		t.Fatalf("the rule with the backend matches the headers %+v", h)
	}
	if f := open.Filters[0].RequestHeaderModifier; f == nil || !slices.Contains(f.Remove, "authorization") || !slices.Contains(f.Remove, envoygateway.PassHeader) {
		t.Errorf("the backend is told of the Key: %+v", open.Filters)
	}
	if len(closed.Matches[0].Headers) != 0 || closed.BackendRefs[0].Name != verifierName ||
		*closed.Filters[0].URLRewrite.Path.ReplaceFullPath != envoygateway.UndecidedPath {
		t.Errorf("a request that nobody checked goes to %+v", closed)
	}
	return open.Matches[0].Headers[0].Value
}

func TestEnvoyGatewayProtected(t *testing.T) {
	f := newEnvoyFixture(t)
	f.consumer("shop")
	f.key("shop-key", "shop", "a")
	f.api("orders", protectedExposure("/orders"))
	f.grant("orders", "shop")

	// The reservation is accepted before there is a route.
	f.mustReconcile("orders")
	f.acceptListenerSet(apiHost)
	f.mustReconcile("orders")
	if _, ok := f.object(envoygateway.SecurityPolicyGVK, f.reservationName(apiHost)); !ok || f.routeExists("orders") {
		t.Fatal("the reservation does not come first")
	}
	expectState(t, f.settle("orders"), v1alpha1.ApiStateReady, "")

	pass := expectGate(t, f.route("orders"), "/orders")
	f.mustObject(envoygateway.SecurityPolicyGVK, commonPolicy)
	if _, own := f.object(envoygateway.SecurityPolicyGVK, policyOf("orders")); own {
		t.Error("a Protected API has a policy of its own")
	}
	if got := f.route("orders").Labels[driver.RouteLabel]; got != envoyGatewayID {
		t.Errorf("the route is labelled %q", got)
	}
	want := keysmap.Place{Gateway: envoyGatewayID, Host: apiHost, PathPrefix: "/orders", Pass: pass}
	if got, ok := keysmap.PlaceOf(f.keysData("orders")); !ok || got != want {
		t.Errorf("the verifier is told %+v, want %+v", got, want)
	}
	if hashes := hashesOf(t, f.keysData("orders")); !slices.Equal(hashes, []string{hash("a")}) {
		t.Errorf("hashes = %v", hashes)
	}
	// Nothing is written when nothing changes.
	version := f.route("orders").Generation
	f.settle("orders")
	if got := f.route("orders").Generation; got != version {
		t.Error("the route is written again and again")
	}

	// A gate that somebody took away is put back.
	r := f.route("orders")
	r.Spec.Rules = r.Spec.Rules[:1]
	r.Spec.Rules[0].Matches[0].Headers = nil
	f.update(r)
	f.settle("orders")
	if got := expectGate(t, f.route("orders"), "/orders"); got != pass {
		t.Errorf("the gate opens with %q, before with %q", got, pass)
	}
}

// While the verifier is away the API waits, with its route in place, and is ready
// again by itself.
func TestEnvoyGatewayWithoutTheVerifier(t *testing.T) {
	const down = "ExtAuth: no ready endpoints for the related Service apim/varco-verifier."
	for name, away := range map[string]func(f *fixture){
		"the policy says so": func(f *fixture) {
			f.envoySays("False", down) // the reservation asks nobody
			f.acceptEnvoyPolicy(f.reservationName(apiHost))
		},
		"the Gateway cannot decide": func(f *fixture) {
			f.probe.answer(probe.Result{Outcome: probe.Undecided, Status: 503})
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newEnvoyFixture(t)
			f.api("orders", protectedExposure("/orders"))
			expectState(t, f.settle("orders"), v1alpha1.ApiStateReady, "")
			away(f)
			for range 3 {
				a := f.mustReconcile("orders")
				expectState(t, a, v1alpha1.ApiStateWaiting, v1alpha1.ReasonWaitingForController)
				if !strings.Contains(a.Status.Reason.Message, "verifier") {
					t.Errorf("message = %q", a.Status.Reason.Message)
				}
				if !f.routeExists("orders") {
					t.Fatal("the route was taken away")
				}
			}
			f.probe.answer(refusal)
			f.envoySays("True", "")
			expectState(t, f.settle("orders"), v1alpha1.ApiStateReady, "")
		})
	}
}

func TestEnvoyGatewayPublicHasNoGate(t *testing.T) {
	f := newEnvoyFixture(t)
	f.api("shop", publicExposure("/shop"))
	expectState(t, f.settle("shop"), v1alpha1.ApiStateReady, "")
	if rules := f.route("shop").Spec.Rules; len(rules) != 1 || len(rules[0].Matches[0].Headers) != 0 {
		t.Errorf("rules = %+v", rules)
	}
	// Made protected at the same address, it gets one; made public again, it loses it.
	f.moveTo("shop", func(e *v1alpha1.Exposure) { e.Protection = v1alpha1.ProtectionProtected })
	expectState(t, f.settle("shop"), v1alpha1.ApiStateReady, "")
	expectGate(t, f.route("shop"), "/shop")
	f.moveTo("shop", func(e *v1alpha1.Exposure) { e.Protection = v1alpha1.ProtectionPublic })
	expectState(t, f.settle("shop"), v1alpha1.ApiStateReady, "")
	if rules := f.route("shop").Spec.Rules; len(rules) != 1 {
		t.Errorf("rules = %+v", rules)
	}
}

// Both routes of a change of address are closed, each by a value of its own.
func TestEnvoyGatewayChangeOfAddress(t *testing.T) {
	f := newEnvoyFixture(t)
	f.api("orders", protectedExposure("/orders"))
	f.settle("orders")
	old := expectGate(t, f.route("orders"), "/orders")

	f.moveTo("orders", atPrefix("/v2"))
	next := ""
	for range 8 {
		f.mustReconcile("orders")
		f.envoySays("True", "")
		if f.spareExists("orders") {
			next = expectGate(t, f.spare("orders"), "/v2")
		}
		if f.routeExists("orders") {
			expectGate(t, f.route("orders"), "/orders")
		}
	}
	if next == "" || next == old {
		t.Errorf("the gates open with %q and %q", old, next)
	}
	expectState(t, f.getAPI("orders"), v1alpha1.ApiStateReady, "")
}

func TestEnvoyGatewayExternalHost(t *testing.T) {
	f := newEnvoyFixture(t)
	f.api("orders", outside(protectedExposure("/orders")))
	expectState(t, f.settle("orders"), v1alpha1.ApiStateReady, "")
	r := f.route("orders")
	expectGate(t, r, "/orders")
	ref := r.Spec.Rules[0].BackendRefs[0]
	if string(*ref.Kind) != "Backend" || string(ref.Name) != backendOf("orders") {
		t.Errorf("the route reaches %+v", ref)
	}
	if !slices.ContainsFunc(r.Spec.Rules[0].Filters, func(x gatewayv1.HTTPRouteFilter) bool {
		return x.URLRewrite != nil && x.URLRewrite.Hostname != nil && *x.URLRewrite.Hostname == "partner.example.com"
	}) {
		t.Errorf("the host does not receive its own name: %+v", r.Spec.Rules[0].Filters)
	}
}

// A policy of others on the route takes the API away, and nothing of theirs is
// touched.
func TestEnvoyGatewayPolicyOfOthers(t *testing.T) {
	f := newEnvoyFixture(t)
	f.api("orders", protectedExposure("/orders"))
	f.settle("orders")
	theirs := &unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{
		"targetSelectors": []any{map[string]any{"kind": "HTTPRoute"}}, "authorization": map[string]any{"defaultAction": "Allow"},
	}}}
	theirs.SetGroupVersionKind(envoygateway.SecurityPolicyGVK)
	theirs.SetNamespace(f.namespace)
	theirs.SetName("theirs")
	if err := kube.Create(t.Context(), theirs); err != nil {
		t.Fatal(err)
	}
	// Created in the same second as that of Varco, or after: only the first is a
	// conflict, so the answer is either, and never an open route.
	f.mustReconcile("orders")
	if f.routeExists("orders") {
		expectGate(t, f.route("orders"), "/orders")
	}
	f.mustObject(envoygateway.SecurityPolicyGVK, "theirs")
}

// What the panel asks before a deploy is about an Api that the cluster has not
// made, which has no UID.
func TestEnvoyGatewayDraftIsDeployable(t *testing.T) {
	f := newEnvoyFixture(t)
	if reason := controller.Refusal(f.options, "orders", *protectedExposure("/orders")); reason != nil {
		t.Errorf("%+v", reason)
	}
}

// A revoked Key goes away: what the cluster holds is recognised as what Varco
// wrote, whatever the API server filled in, and with every setting of the API that a
// policy can hold. (With CORS, 0.6.0-rc.1 did not recognise its own policy, and the Key
// stayed `revoking`.)
func TestEnvoyGatewayRevocation(t *testing.T) {
	f := newEnvoyFixture(t)
	f.consumer("shop")
	f.key("old", "shop", "a")
	f.key("new", "shop", "b")
	e := protectedExposure("/orders")
	e.CORS = &v1alpha1.CORS{AllowedOrigins: []v1alpha1.CORSOrigin{"https://app.example.com"}}
	e.RateLimit = &v1alpha1.RateLimit{Requests: 5, Unit: v1alpha1.RateLimitPerMinute}
	f.api("orders", e)
	f.grant("orders", "shop")
	f.settle("orders")
	if got := hashesOf(t, f.keysData("orders")); len(got) != 2 {
		t.Fatalf("hashes = %v", got)
	}
	f.deleteKey("old")
	f.settle("orders")
	if got := hashesOf(t, f.keysData("orders")); !slices.Equal(got, []string{hash("b")}) {
		t.Errorf("hashes = %v", got)
	}
	f.keyRound("old")
	f.settle("orders")
	f.keyRound("old")
	if _, there := f.keyExists("old"); there {
		t.Error("the revoked Key is never let go")
	}
}

// An API that comes or goes changes nothing that others need: what they share is
// there from the first, even a Public one, to the last.
func TestEnvoyGatewaySharesOnePolicy(t *testing.T) {
	f := newEnvoyFixture(t)
	hold := envoygateway.HoldName(controller.ListenerSetName(gatewayNamespace, gatewayName, apiHost))
	shared := func() string {
		var r gatewayv1.HTTPRoute
		f.get(hold, &r)
		if len(r.Finalizers) != 0 {
			t.Errorf("finalizers %v: Varco may not patch a route", r.Finalizers)
		}
		p := f.mustObject(envoygateway.SecurityPolicyGVK, commonPolicy)
		return fmt.Sprint(r.UID, r.Generation, p.GetUID(), p.GetGeneration())
	}
	f.api("shop", publicExposure("/shop"))
	expectState(t, f.settle("shop"), v1alpha1.ApiStateReady, "")
	before := shared()
	f.api("orders", protectedExposure("/orders"))
	expectState(t, f.settle("orders"), v1alpha1.ApiStateReady, "")
	elsewhere := protectedExposure("/orders")
	elsewhere.Address.Host = otherHost
	f.api("lab", elsewhere)
	expectState(t, f.settle("lab"), v1alpha1.ApiStateReady, "")
	remove := func(name string) {
		if err := kube.Delete(t.Context(), f.getAPI(name)); err != nil {
			t.Fatal(err)
		}
		for range 6 {
			if _, err := f.reconcile(name); err != nil {
				t.Fatal(err)
			}
		}
	}
	remove("lab")
	remove("orders")
	expectState(t, f.settle("shop"), v1alpha1.ApiStateReady, "")
	if after := shared(); after != before {
		t.Errorf("what is shared changed: %s, before %s", after, before)
	}
	remove("shop")
	if left := len(f.routes()) + len(f.listenerSets()); left != 0 {
		t.Errorf("%d routes and ListenerSets are left", left)
	}
	if _, there := f.object(envoygateway.SecurityPolicyGVK, commonPolicy); there {
		t.Error("the common policy is left")
	}
}

// The answers to browsers are on both rules: a preflight has no Key.
func TestEnvoyGatewayCORSIsInTheRoute(t *testing.T) {
	f := newEnvoyFixture(t)
	e := protectedExposure("/orders")
	e.CORS = &v1alpha1.CORS{AllowedOrigins: []v1alpha1.CORSOrigin{"https://app.example.com"}}
	f.api("orders", e)
	expectState(t, f.settle("orders"), v1alpha1.ApiStateReady, "")
	for i, rule := range f.route("orders").Spec.Rules {
		if !slices.ContainsFunc(rule.Filters, func(x gatewayv1.HTTPRouteFilter) bool { return x.CORS != nil && len(x.CORS.AllowOrigins) == 1 }) {
			t.Errorf("rule %d: %+v", i, rule.Filters)
		}
	}
	version := f.route("orders").Generation
	f.settle("orders")
	if f.route("orders").Generation != version {
		t.Error("the route is written again and again")
	}
}

// What 0.6.0-rc.1 left, a policy for each route, is replaced with no moment in which
// the route is gone or open.
func TestEnvoyGatewayUpdateFromAPolicyForEachRoute(t *testing.T) {
	f := newEnvoyFixture(t)
	f.api("orders", protectedExposure("/orders"))
	f.settle("orders")
	pass := expectGate(t, f.route("orders"), "/orders")

	r := f.route("orders")
	delete(r.Labels, driver.RouteLabel)
	f.update(r)
	config := f.mustObject(configMapGVK, keysOf("orders"))
	unstructured.RemoveNestedField(config.Object, "data", "_route")
	f.update(config)
	old := f.mustObject(envoygateway.SecurityPolicyGVK, commonPolicy).DeepCopy()
	old.SetUID("")
	old.SetResourceVersion("")
	old.SetName(policyOf("orders"))
	old.SetOwnerReferences(r.OwnerReferences)
	old.SetAnnotations(map[string]string{controller.RouteAnnotation: r.Name})
	old.Object["spec"] = map[string]any{
		"targetRefs": []any{map[string]any{"group": "gateway.networking.k8s.io", "kind": "HTTPRoute", "name": r.Name}},
		"extAuth":    map[string]any{"http": map[string]any{"pathOverride": envoygateway.CheckPath(r.Name, pass)}},
	}
	if err := kube.Create(t.Context(), old); err != nil {
		t.Fatal(err)
	}
	// The verifiers may still be the old ones, which know only what the old policy asks.
	f.options.Handover = time.Hour
	f.use(kube)
	for range 3 {
		if res, err := f.reconcile("orders"); err != nil || res.RequeueAfter <= 0 {
			t.Errorf("nobody looks at the old policy again: %+v, %v", res, err)
		}
		expectGate(t, f.route("orders"), "/orders")
		f.envoySays("True", "")
	}
	f.mustObject(envoygateway.SecurityPolicyGVK, policyOf("orders"))
	// One that was Public goes at once: it opens the route.
	f.api("shop", publicExposure("/shop"))
	f.settle("shop")
	shop := f.getAPI("shop")
	shop.Spec.Deployed = protectedExposure("/shop")
	f.update(shop)
	expectState(t, f.settle("shop"), v1alpha1.ApiStateReady, "")
	if _, there := f.object(envoygateway.SecurityPolicyGVK, policyOf("shop")); there {
		t.Error("the policy that opened the route is left")
	}
	f.options.Handover = 0
	f.use(kube)
	for range 5 {
		f.mustReconcile("orders")
		if got := expectGate(t, f.route("orders"), "/orders"); got != pass {
			t.Fatalf("the gate opens with %q, before with %q", got, pass)
		}
		f.envoySays("True", "")
	}
	expectState(t, f.getAPI("orders"), v1alpha1.ApiStateReady, "")
	if _, there := f.object(envoygateway.SecurityPolicyGVK, policyOf("orders")); there {
		t.Error("the policy of the route is left")
	}
	if f.route("orders").Labels[driver.RouteLabel] == "" {
		t.Error("the common policy does not select the route")
	}
}
