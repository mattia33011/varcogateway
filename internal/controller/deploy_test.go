// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller_test

import (
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/controller"
)

// The ListenerSet comes first, the route only once it is accepted, and ready
// only once the route is too.
func TestDeployInOrder(t *testing.T) {
	f := newFixture(t)
	exposure := publicExposure("/orders")
	exposure.RewritePrefix = "/v2"
	exposure.TimeoutSeconds = 15
	f.api("orders", exposure)

	a := f.mustReconcile("orders")
	expectState(t, a, v1alpha1.ApiStateWaiting, v1alpha1.ReasonWaitingForController)
	if n := len(f.routes()); n != 0 {
		t.Fatalf("%d routes before the ListenerSet is accepted", n)
	}
	ls := f.listenerSet(apiHost)
	parent := ls.Spec.ParentRef
	if string(parent.Name) != gatewayName || parent.Namespace == nil || string(*parent.Namespace) != gatewayNamespace {
		t.Errorf("parent of the ListenerSet = %+v", parent)
	}
	if len(ls.Spec.Listeners) != 1 {
		t.Fatalf("listeners = %+v", ls.Spec.Listeners)
	}
	l := ls.Spec.Listeners[0]
	if l.Port != 80 || l.Protocol != gatewayv1.HTTPProtocolType || l.Hostname == nil || string(*l.Hostname) != apiHost ||
		*l.AllowedRoutes.Namespaces.From != gatewayv1.NamespacesFromSame {
		t.Errorf("listener = %+v", l)
	}
	expectOwned(t, ls, a, false)

	f.acceptListenerSet(apiHost)
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateWaiting, v1alpha1.ReasonWaitingForController)
	route := f.route("orders")
	expectOwned(t, route, a, true)
	ref := route.Spec.ParentRefs[0]
	if string(*ref.Group) != gatewayv1.GroupName || string(*ref.Kind) != "ListenerSet" || string(ref.Name) != ls.Name {
		t.Errorf("parent of the route = %+v", ref)
	}
	if len(route.Spec.Hostnames) != 1 || string(route.Spec.Hostnames[0]) != apiHost {
		t.Errorf("hostnames = %v", route.Spec.Hostnames)
	}
	rule := route.Spec.Rules[0]
	if *rule.Matches[0].Path.Type != gatewayv1.PathMatchPathPrefix || *rule.Matches[0].Path.Value != "/orders" {
		t.Errorf("match = %+v", rule.Matches[0].Path)
	}
	if len(rule.Filters) != 1 || *rule.Filters[0].URLRewrite.Path.ReplacePrefixMatch != "/v2" {
		t.Errorf("filters = %+v", rule.Filters)
	}
	if *rule.Timeouts.Request != "15s" {
		t.Errorf("timeout = %v", *rule.Timeouts.Request)
	}
	backend := rule.BackendRefs[0]
	if string(backend.Name) != "orders" || *backend.Port != 8080 || string(*backend.Namespace) != f.namespace {
		t.Errorf("backend = %+v", backend)
	}

	f.routeStatus("orders", controllerName, goodRoute)
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")
}

func expectOwned(t *testing.T, o metav1.Object, a *v1alpha1.Api, asController bool) {
	t.Helper()
	if got := o.GetLabels()["app.kubernetes.io/managed-by"]; got != "varco" {
		t.Errorf("%s: managed-by = %q", o.GetName(), got)
	}
	for _, ref := range o.GetOwnerReferences() {
		if ref.UID == a.UID {
			if ref.Kind != "Api" || ref.Name != a.Name || ref.APIVersion != "varcogateway.dev/v1alpha1" ||
				(ref.Controller != nil && *ref.Controller) != asController {
				t.Errorf("%s: owner = %+v", o.GetName(), ref)
			}
			return
		}
	}
	t.Errorf("%s is not owned by %s: %+v", o.GetName(), a.Name, o.GetOwnerReferences())
}

// Without a rewrite or a timeout the route says nothing about them.
func TestDeployWithoutOptions(t *testing.T) {
	f := newFixture(t)
	f.deploy("orders", publicExposure("/orders"))
	rule := f.route("orders").Spec.Rules[0]
	if len(rule.Filters) != 0 || rule.Timeouts != nil {
		t.Errorf("rule = %+v", rule)
	}
}

// Nothing is rewritten once the cluster says what Varco wants.
func TestReconcileIsStable(t *testing.T) {
	f := newFixture(t)
	exposure := publicExposure("/orders")
	exposure.RewritePrefix = "/"
	exposure.TimeoutSeconds = 99999
	before := f.deploy("orders", exposure)
	route, ls := f.route("orders").ResourceVersion, f.listenerSet(apiHost).ResourceVersion
	after := f.mustReconcile("orders")
	if f.route("orders").ResourceVersion != route || f.listenerSet(apiHost).ResourceVersion != ls ||
		after.ResourceVersion != before.ResourceVersion {
		t.Error("a reconciliation without changes wrote something")
	}
}

// The draft is never exposed, whatever it says.
func TestDraftGeneratesNothing(t *testing.T) {
	f := newFixture(t)
	f.api("orders", nil)
	a := f.mustReconcile("orders")
	expectState(t, a, v1alpha1.ApiStateDraft, "")
	if len(f.routes()) != 0 || len(f.listenerSets()) != 0 {
		t.Errorf("a draft generated resources")
	}
}

// Editing the draft of a deployed API changes nothing that answers.
func TestOnlyDeployedCounts(t *testing.T) {
	f := newFixture(t)
	a := f.deploy("orders", publicExposure("/orders"))
	before := f.route("orders").ResourceVersion
	a.Spec.Draft = *publicExposure("/changed")
	a.Spec.Draft.Protection = v1alpha1.ProtectionProtected
	f.update(a)
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")
	if f.route("orders").ResourceVersion != before {
		t.Error("the draft changed the route")
	}
}

// Whatever is changed or removed by hand comes back.
func TestManualChangesAreReverted(t *testing.T) {
	f := newFixture(t)
	a := f.deploy("orders", publicExposure("/orders"))

	route := f.route("orders")
	route.Labels = map[string]string{"team": "mine"}
	route.Spec.Hostnames = []gatewayv1.Hostname{"stolen.example.test"}
	route.Spec.Rules[0].BackendRefs[0].Name = "elsewhere"
	route.Spec.Rules = append(route.Spec.Rules, gatewayv1.HTTPRouteRule{})
	f.update(route)
	got := f.mustReconcile("orders")
	// The route just reverted has no verdict yet: ready would be stale.
	expectState(t, got, v1alpha1.ApiStateWaiting, v1alpha1.ReasonWaitingForController)
	route = f.route("orders")
	if string(route.Spec.Hostnames[0]) != apiHost || len(route.Spec.Rules) != 1 ||
		string(route.Spec.Rules[0].BackendRefs[0].Name) != "orders" || route.Labels["team"] != "mine" {
		t.Errorf("route = %+v %+v", route.Labels, route.Spec)
	}
	expectOwned(t, route, a, true)

	ls := f.listenerSet(apiHost)
	ls.Labels = nil
	wrong := gatewayv1.Hostname("stolen.example.test")
	ls.Spec.Listeners[0].Hostname = &wrong
	all := gatewayv1.NamespacesFromAll
	ls.Spec.Listeners[0].AllowedRoutes.Namespaces.From = &all
	f.update(ls)
	f.mustReconcile("orders")
	ls = f.listenerSet(apiHost)
	if string(*ls.Spec.Listeners[0].Hostname) != apiHost ||
		*ls.Spec.Listeners[0].AllowedRoutes.Namespaces.From != gatewayv1.NamespacesFromSame {
		t.Errorf("listener = %+v", ls.Spec.Listeners[0])
	}
	expectOwned(t, ls, a, false)

	// Removed resources are created again, in order.
	if err := kube.Delete(t.Context(), f.listenerSet(apiHost)); err != nil {
		t.Fatal(err)
	}
	if err := kube.Delete(t.Context(), f.route("orders")); err != nil {
		t.Fatal(err)
	}
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateWaiting, v1alpha1.ReasonWaitingForController)
	if f.routeExists("orders") {
		t.Error("the route came back before its ListenerSet was accepted")
	}
	f.acceptListenerSet(apiHost)
	f.mustReconcile("orders")
	f.route("orders")
}

// APIs of one host share its ListenerSet, and each owns it.
func TestOneListenerSetPerHost(t *testing.T) {
	f := newFixture(t)
	first := f.deploy("orders", publicExposure("/orders"))
	second := f.api("users", publicExposure("/users"))
	f.mustReconcile("users")
	if n := len(f.listenerSets()); n != 1 {
		t.Fatalf("%d ListenerSets", n)
	}
	ls := f.listenerSet(apiHost)
	expectOwned(t, ls, first, false)
	expectOwned(t, ls, second, false)
	f.route("users")

	other := publicExposure("/orders")
	other.Address.Host = otherHost
	f.api("reports", other)
	f.mustReconcile("reports")
	if n := len(f.listenerSets()); n != 2 {
		t.Errorf("%d ListenerSets for two hosts", n)
	}
	if controller.ListenerSetName("a", "b", apiHost) == controller.ListenerSetName("a", "c", apiHost) {
		t.Error("one name for two Gateways")
	}
}

// A new host is prepared before anything is written for the route: the new
// version is a route of its own, beside the old one, which is not touched.
func TestNewHostIsPreparedFirst(t *testing.T) {
	f := newFixture(t)
	a := f.deploy("orders", publicExposure("/orders"))
	old := f.route("orders").ResourceVersion
	a.Spec.Deployed.Address.Host = otherHost
	f.update(a)
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateWaiting, v1alpha1.ReasonWaitingForController)
	if f.route("orders").ResourceVersion != old {
		t.Error("the old route was written")
	}
	if f.spareExists("orders") {
		t.Error("a route was written before the new ListenerSet was accepted")
	}
	f.acceptListenerSet(otherHost)
	f.mustReconcile("orders")
	if got := f.spare("orders").Spec.Hostnames[0]; string(got) != otherHost {
		t.Errorf("hostname = %s", got)
	}
	if got := f.route("orders").Spec.Hostnames[0]; string(got) != apiHost {
		t.Errorf("the old route says %s", got)
	}
}
