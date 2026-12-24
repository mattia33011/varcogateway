// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/config"
	"github.com/mattia33011/varcogateway/internal/controller"
	"github.com/mattia33011/varcogateway/internal/driver"
	"github.com/mattia33011/varcogateway/internal/driver/core"
	"github.com/mattia33011/varcogateway/internal/gateways"
)

// generous claims every capability, as the drivers to come will.
type generous struct{ driver.Driver }

func (generous) Capabilities() driver.Capabilities {
	return driver.Capabilities{
		ProtectedAPIs: true, ExternalBackends: true,
		RateLimitUnits: []v1alpha1.RateLimitUnit{v1alpha1.RateLimitPerSecond},
	}
}

// What cannot be deployed safely creates nothing at all and says why.
func TestRefusedDeploys(t *testing.T) {
	type change func(*v1alpha1.Exposure, *fixture)
	capable := func(d driver.Driver) func(*fixture) {
		return func(f *fixture) {
			f.options.Drivers = map[string]driver.Driver{config.DriverCore: d}
			f.gateways.list[0].Capabilities = d.Capabilities()
			f.use(kube)
		}
	}
	external := func(e *v1alpha1.Exposure) {
		e.Backend = &v1alpha1.Backend{Type: v1alpha1.BackendTypeExternal,
			External: &v1alpha1.ExternalBackend{Host: "backend.example.test", Port: 443}}
	}
	for name, test := range map[string]struct {
		change change
		code   v1alpha1.ReasonCode
		field  string
	}{
		"protected": {func(e *v1alpha1.Exposure, _ *fixture) { e.Protection = v1alpha1.ProtectionProtected },
			v1alpha1.ReasonCapabilityUnsupported, "protection"},
		"protection left to the default": {func(e *v1alpha1.Exposure, _ *fixture) { e.Protection = "" },
			v1alpha1.ReasonCapabilityUnsupported, "protection"},
		// A driver that claims what it cannot generate is not believed.
		"protected on a driver that offers it but generates nothing": {func(e *v1alpha1.Exposure, f *fixture) {
			e.Protection = v1alpha1.ProtectionProtected
			capable(generous{core.New()})(f)
		}, v1alpha1.ReasonCapabilityUnsupported, "address.gateway"},
		"external backend": {func(e *v1alpha1.Exposure, _ *fixture) { external(e) },
			v1alpha1.ReasonCapabilityUnsupported, "backend.type"},
		"external backend on a driver that offers it": {func(e *v1alpha1.Exposure, f *fixture) {
			external(e)
			capable(generous{core.New()})(f)
		}, v1alpha1.ReasonCapabilityUnsupported, "address.gateway"},
		"rate limit": {func(e *v1alpha1.Exposure, _ *fixture) {
			e.RateLimit = &v1alpha1.RateLimit{Requests: 1, Unit: v1alpha1.RateLimitPerSecond}
		}, v1alpha1.ReasonCapabilityUnsupported, "rateLimit"},
		"rate limit on a driver that offers it": {func(e *v1alpha1.Exposure, f *fixture) {
			e.RateLimit = &v1alpha1.RateLimit{Requests: 1, Unit: v1alpha1.RateLimitPerSecond}
			capable(generous{core.New()})(f)
		}, v1alpha1.ReasonCapabilityUnsupported, "address.gateway"},
		"unknown driver": {func(_ *v1alpha1.Exposure, f *fixture) { f.gateways.list[0].Driver = "other" },
			v1alpha1.ReasonGatewayUnavailable, "address.gateway"},
		"unavailable gateway": {func(_ *v1alpha1.Exposure, f *fixture) {
			f.gateways.list[0].Available = false
			f.gateways.list[0].Reason = &v1alpha1.Reason{Code: v1alpha1.ReasonGatewayUnavailable, Message: "down"}
		}, v1alpha1.ReasonGatewayUnavailable, "address.gateway"},
		"gateway not configured": {func(e *v1alpha1.Exposure, _ *fixture) { e.Address.Gateway.Name = "private" },
			v1alpha1.ReasonGatewayUnavailable, "address.gateway"},
		"host not allowed": {func(e *v1alpha1.Exposure, _ *fixture) { e.Address.Host = "www.example.test" },
			v1alpha1.ReasonHostNotAllowed, "address.host"},
		"backend namespace not allowed": {func(e *v1alpha1.Exposure, _ *fixture) {
			e.Backend.Service.Namespace = "kube-system"
		}, v1alpha1.ReasonBackendNamespaceNotAllowed, "backend.service.namespace"},
		"own namespace not listed": {func(_ *v1alpha1.Exposure, f *fixture) {
			f.options.BackendNamespaces = []string{backendNamespace}
			f.use(kube)
		}, v1alpha1.ReasonBackendNamespaceNotAllowed, "backend.service.namespace"},
		"no address": {func(e *v1alpha1.Exposure, _ *fixture) { e.Address = nil },
			v1alpha1.ReasonIncomplete, "address.gateway"},
		"no host": {func(e *v1alpha1.Exposure, _ *fixture) { e.Address.Host = "" },
			v1alpha1.ReasonIncomplete, "address.host"},
		"no path prefix": {func(e *v1alpha1.Exposure, _ *fixture) { e.Address.PathPrefix = "" },
			v1alpha1.ReasonIncomplete, "address.pathPrefix"},
		"no backend": {func(e *v1alpha1.Exposure, _ *fixture) { e.Backend = nil },
			v1alpha1.ReasonIncomplete, "backend"},
		"no service": {func(e *v1alpha1.Exposure, _ *fixture) { e.Backend.Service = nil },
			v1alpha1.ReasonIncomplete, "backend.service.name"},
		"no port": {func(e *v1alpha1.Exposure, _ *fixture) { e.Backend.Service.Port = 0 },
			v1alpha1.ReasonIncomplete, "backend.service.port"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			exposure := publicExposure("/orders")
			test.change(exposure, f)
			f.api("orders", exposure)
			a := f.mustReconcile("orders")
			expectState(t, a, v1alpha1.ApiStateError, test.code)
			if a.Status.Reason.Field != test.field {
				t.Errorf("field = %q, want %q", a.Status.Reason.Field, test.field)
			}
			if len(f.routes()) != 0 || len(f.listenerSets()) != 0 {
				t.Errorf("resources were generated: %d routes, %d ListenerSets", len(f.routes()), len(f.listenerSets()))
			}
		})
	}
}

// A deploy that cannot be honoured leaves what answers as it was.
func TestRefusedDeployLeavesResources(t *testing.T) {
	f := newFixture(t)
	a := f.deploy("orders", publicExposure("/orders"))
	route, ls := f.route("orders").ResourceVersion, f.listenerSet(apiHost).ResourceVersion
	for _, change := range []func(){
		func() { a.Spec.Deployed.Backend.Service.Namespace = "kube-system" },
		func() { a.Spec.Deployed.Address.Host = "www.example.test" },
	} {
		a.Spec.Deployed = publicExposure("/orders")
		change()
		f.update(a)
		a = f.mustReconcile("orders")
		if a.Status.State != v1alpha1.ApiStateError || a.Status.ObservedGeneration != a.Generation {
			t.Errorf("status = %+v", a.Status)
		}
		if f.route("orders").ResourceVersion != route || f.listenerSet(apiHost).ResourceVersion != ls {
			t.Error("a refused deploy changed the resources")
		}
	}
}

// An API that asks to be protected must not go on answering without a key: when
// the protection cannot be enforced its public route is taken away.
func TestProtectionThatCannotBeEnforcedRemovesTheRoute(t *testing.T) {
	for name, damage := range map[string]func(*fixture){
		"gateway available": func(*fixture) {},
		"gateway unavailable": func(f *fixture) {
			g := availableGateway()
			g.Available = false
			f.gateways.replace(g)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			a := f.deploy("orders", publicExposure("/orders"))
			other := f.deploy("shop", publicExposure("/shop"))
			ls := f.listenerSet(apiHost).ResourceVersion
			damage(f)

			a = f.getAPI(a.Name)
			a.Spec.Deployed.Protection = v1alpha1.ProtectionProtected
			f.update(a)
			a = f.mustReconcile("orders")

			if f.routeExists("orders") {
				t.Error("the public route still answers")
			}
			if !f.routeExists(other.Name) || f.listenerSet(apiHost).ResourceVersion != ls {
				t.Error("resources beside the route of the API changed")
			}
			if a.Status.State != v1alpha1.ApiStateError || a.Status.ObservedGeneration != a.Generation || a.Status.Reason == nil {
				t.Errorf("status = %+v", a.Status)
			}
		})
	}
}

// A Gateway that becomes unavailable keeps every resource, and ready does not
// survive it.
func TestUnavailableGatewayKeepsResources(t *testing.T) {
	f := newFixture(t)
	f.deploy("orders", publicExposure("/orders"))
	f.gateways.list[0] = availableGateway()
	f.gateways.list[0].Available = false
	f.gateways.list[0].Reason = &v1alpha1.Reason{Code: v1alpha1.ReasonGatewayUnavailable, Message: "down"}
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateError, v1alpha1.ReasonGatewayUnavailable)
	f.route("orders")
	f.gateways.list = []gateways.Gateway{availableGateway()}
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")
}

// Before the first check unavailable only means unknown: nothing is said.
func TestWaitsForTheFirstCheck(t *testing.T) {
	f := newFixture(t)
	f.api("orders", publicExposure("/orders"))
	f.gateways.unchecked = true
	result, err := f.reconcile("orders")
	if err != nil || result.RequeueAfter <= 0 {
		t.Fatalf("result = %+v, %v", result, err)
	}
	if a := f.getAPI("orders"); a.Status.ObservedGeneration != 0 || len(f.listenerSets()) != 0 {
		t.Errorf("status = %+v", a.Status)
	}
}

// Resources of others are never touched, even under the names Varco uses.
func TestForeignRouteIsNeverTouched(t *testing.T) {
	for name, metadata := range map[string]metav1.ObjectMeta{
		"plain":    {},
		"labelled": {Labels: map[string]string{"app.kubernetes.io/managed-by": "varco"}},
		"owned by something else": {OwnerReferences: []metav1.OwnerReference{
			{APIVersion: "v1", Kind: "ConfigMap", Name: "x", UID: "1234", Controller: new(true)},
		}},
		"owned by an earlier Api of the same name": {
			Labels: map[string]string{"app.kubernetes.io/managed-by": "varco"},
			OwnerReferences: []metav1.OwnerReference{
				{APIVersion: "varcogateway.dev/v1alpha1", Kind: "Api", Name: "orders", UID: "1234", Controller: new(true)},
			}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			metadata.Namespace, metadata.Name = f.namespace, controller.RouteName("orders")
			foreign := &gatewayv1.HTTPRoute{ObjectMeta: metadata}
			if err := kube.Create(t.Context(), foreign); err != nil {
				t.Fatal(err)
			}
			a := f.api("orders", publicExposure("/orders"))
			expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateError, v1alpha1.ReasonInvalidResource)
			if len(f.listenerSets()) != 0 {
				t.Error("a ListenerSet was created although the route cannot be")
			}
			f.expectUnchanged(foreign)

			// Neither does a withdraw, nor claiming that nothing is left.
			a = f.getAPI(a.Name)
			a.Spec.Deployed = nil
			f.update(a)
			f.mustReconcile("orders")
			f.expectUnchanged(foreign)
		})
	}
}

func (f *fixture) expectUnchanged(want client.Object) {
	f.t.Helper()
	got := want.DeepCopyObject().(client.Object)
	f.get(want.GetName(), got)
	if got.GetResourceVersion() != want.GetResourceVersion() {
		f.t.Errorf("%s was modified: %+v", want.GetName(), got)
	}
}

func TestForeignListenerSetIsNeverTouched(t *testing.T) {
	f := newFixture(t)
	foreign := &gatewayv1.ListenerSet{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: f.namespace, Name: controller.ListenerSetName(gatewayNamespace, gatewayName, apiHost),
			Labels: map[string]string{"app.kubernetes.io/managed-by": "varco"},
		},
		Spec: gatewayv1.ListenerSetSpec{
			ParentRef: gatewayv1.ParentGatewayReference{Name: "another"},
			Listeners: []gatewayv1.ListenerEntry{{Name: "http", Port: 8080, Protocol: gatewayv1.HTTPProtocolType}},
		},
	}
	if err := kube.Create(t.Context(), foreign); err != nil {
		t.Fatal(err)
	}
	f.api("orders", publicExposure("/orders"))
	// Even accepted, it is not ours to build on.
	f.listenerSetStatus(apiHost, goodListenerSet)
	f.get(foreign.Name, foreign)
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateError, v1alpha1.ReasonHostInUse)
	f.expectUnchanged(foreign)
	if len(f.routes()) != 0 {
		t.Error("a route was attached to a ListenerSet of others")
	}
}

// An API cannot take the address another route already holds, in particular by
// moving an older route onto it.
func TestAddressAlreadyHeld(t *testing.T) {
	f := newFixture(t)
	// The older route is the one that would win in the Gateway.
	mover := f.deploy("mover", publicExposure("/mover"))
	f.deploy("orders", publicExposure("/orders"))
	before := f.route("mover").ResourceVersion

	mover.Spec.Deployed = publicExposure("/orders/")
	f.update(mover)
	expectState(t, f.mustReconcile("mover"), v1alpha1.ApiStateError, v1alpha1.ReasonAddressConflict)
	if f.route("mover").ResourceVersion != before {
		t.Error("the route moved onto a held address")
	}
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")

	f.api("late", publicExposure("/orders"))
	expectState(t, f.mustReconcile("late"), v1alpha1.ApiStateError, v1alpha1.ReasonAddressConflict)
	if f.routeExists("late") {
		t.Error("a second route was created on the address")
	}

	// Nested prefixes are allowed.
	f.api("nested", publicExposure("/orders/archive"))
	expectState(t, f.mustReconcile("nested"), v1alpha1.ApiStateWaiting, v1alpha1.ReasonWaitingForController)
	f.route("nested")
}

// Ready is never inherited: only verdicts on the current generation, by the
// controller of the Gateway, count.
func TestNoStaleSuccess(t *testing.T) {
	f := newFixture(t)
	a := f.deploy("orders", publicExposure("/orders"))

	// A new deploy: the verdicts are about the previous route.
	a.Spec.Deployed.TimeoutSeconds = 5
	f.update(a)
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateWaiting, v1alpha1.ReasonWaitingForController)

	for name, test := range map[string]struct {
		writer     gatewayv1.GatewayController
		conditions func(int64) []metav1.Condition
		state      v1alpha1.ApiState
		code       v1alpha1.ReasonCode
	}{
		"older generation": {controllerName, func(g int64) []metav1.Condition { return goodRoute(g - 1) },
			v1alpha1.ApiStateWaiting, v1alpha1.ReasonWaitingForController},
		"another controller": {"other.example.com/gateway", goodRoute,
			v1alpha1.ApiStateWaiting, v1alpha1.ReasonWaitingForController},
		"references not judged": {controllerName, func(g int64) []metav1.Condition { return goodRoute(g)[:1] },
			v1alpha1.ApiStateWaiting, v1alpha1.ReasonWaitingForController},
		"rejected": {controllerName, verdict("Accepted", "NoMatchingParent"),
			v1alpha1.ApiStateError, v1alpha1.ReasonInvalidResource},
		"no backend": {controllerName, verdict("ResolvedRefs", "BackendNotFound"),
			v1alpha1.ApiStateError, v1alpha1.ReasonBackendNotFound},
		"no grant": {controllerName, verdict("ResolvedRefs", "RefNotPermitted"),
			v1alpha1.ApiStateError, v1alpha1.ReasonReferenceGrantMissing},
		"partially invalid": {controllerName, func(g int64) []metav1.Condition {
			return append(goodRoute(g), condition("PartiallyInvalid", metav1.ConditionTrue, "UnsupportedValue", g))
		}, v1alpha1.ApiStateError, v1alpha1.ReasonInvalidResource},
	} {
		t.Run(name, func(t *testing.T) {
			f.routeStatus("orders", test.writer, test.conditions)
			got := f.mustReconcile("orders")
			expectState(t, got, test.state, test.code)
			if test.state == v1alpha1.ApiStateError && len(got.Status.Reason.Conditions) == 0 {
				t.Error("no condition of the cluster in the reason")
			}
		})
	}
	f.routeStatus("orders", controllerName, goodRoute)
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")

	for name, test := range map[string]struct {
		conditions func(int64) []metav1.Condition
		state      v1alpha1.ApiState
		code       v1alpha1.ReasonCode
	}{
		"older generation": {func(g int64) []metav1.Condition { return goodListenerSet(g - 1) },
			v1alpha1.ApiStateWaiting, v1alpha1.ReasonWaitingForController},
		"not programmed": {func(g int64) []metav1.Condition { return goodListenerSet(g)[:1] },
			v1alpha1.ApiStateWaiting, v1alpha1.ReasonWaitingForController},
		"not allowed": {verdict("Accepted", "NotAllowed"),
			v1alpha1.ApiStateError, v1alpha1.ReasonGatewayUnavailable},
		"invalid": {verdict("Accepted", "Invalid"),
			v1alpha1.ApiStateError, v1alpha1.ReasonInvalidResource},
	} {
		t.Run("listener set "+name, func(t *testing.T) {
			f.listenerSetStatus(apiHost, test.conditions)
			expectState(t, f.mustReconcile("orders"), test.state, test.code)
		})
	}
}

func verdict(kind, reason string) func(int64) []metav1.Condition {
	return func(g int64) []metav1.Condition {
		conditions := []metav1.Condition{condition(kind, metav1.ConditionFalse, reason, g)}
		if kind != "Accepted" {
			conditions = append(conditions, condition("Accepted", metav1.ConditionTrue, "Accepted", g))
		}
		return conditions
	}
}

// A host the Gateway already serves through other listeners gets no route.
func TestConflictingListener(t *testing.T) {
	f := newFixture(t)
	f.api("orders", publicExposure("/orders"))
	f.mustReconcile("orders")
	ls := f.listenerSet(apiHost)
	ls.Status.Conditions = goodListenerSet(ls.Generation)
	ls.Status.Listeners = []gatewayv1.ListenerEntryStatus{{
		Name:           "http",
		SupportedKinds: []gatewayv1.RouteGroupKind{},
		Conditions:     []metav1.Condition{condition("Conflicted", metav1.ConditionTrue, "HostnameConflict", ls.Generation)},
	}}
	if err := kube.Status().Update(t.Context(), ls); err != nil {
		t.Fatal(err)
	}
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateError, v1alpha1.ReasonHostInUse)
	if len(f.routes()) != 0 {
		t.Error("a route was created on a conflicted listener")
	}
}

// A write that fails halfway leaves no success behind, and the next round, even
// after a restart, completes the work.
func TestPartialFailures(t *testing.T) {
	denied := errors.New("refused by the test")
	failing := func(kind client.Object) client.Client {
		matches := func(o client.Object) bool { return reflect.TypeOf(o) == reflect.TypeOf(kind) }
		return interceptor.NewClient(kube, interceptor.Funcs{
			Create: func(ctx context.Context, c client.WithWatch, o client.Object, opts ...client.CreateOption) error {
				if matches(o) {
					return denied
				}
				return c.Create(ctx, o, opts...)
			},
			Update: func(ctx context.Context, c client.WithWatch, o client.Object, opts ...client.UpdateOption) error {
				if matches(o) {
					return denied
				}
				return c.Update(ctx, o, opts...)
			},
		})
	}
	f := newFixture(t)
	f.api("orders", publicExposure("/orders"))

	f.use(failing(&gatewayv1.ListenerSet{}))
	if _, err := f.reconcile("orders"); !errors.Is(err, denied) {
		t.Fatalf("err = %v", err)
	}
	expectState(t, f.getAPI("orders"), v1alpha1.ApiStateWaiting, v1alpha1.ReasonWaitingForController)
	if len(f.routes()) != 0 {
		t.Fatal("a route without its ListenerSet")
	}

	f.use(kube)
	f.mustReconcile("orders")
	f.acceptListenerSet(apiHost)
	f.use(failing(&gatewayv1.HTTPRoute{}))
	if _, err := f.reconcile("orders"); !errors.Is(err, denied) {
		t.Fatalf("err = %v", err)
	}
	expectState(t, f.getAPI("orders"), v1alpha1.ApiStateWaiting, v1alpha1.ReasonWaitingForController)

	f.use(kube)
	f.mustReconcile("orders")
	f.routeStatus("orders", controllerName, goodRoute)
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")

	// A revert that fails must take ready away.
	route := f.route("orders")
	route.Spec.Hostnames = []gatewayv1.Hostname{"stolen.example.test"}
	f.update(route)
	f.use(failing(&gatewayv1.HTTPRoute{}))
	if _, err := f.reconcile("orders"); !errors.Is(err, denied) {
		t.Fatalf("err = %v", err)
	}
	expectState(t, f.getAPI("orders"), v1alpha1.ApiStateWaiting, v1alpha1.ReasonWaitingForController)
}

// A draft that was exposed stops being: the route goes, and only once it is gone
// is the status that of a draft.
func TestRemovedDeploy(t *testing.T) {
	f := newFixture(t)
	a := f.deploy("orders", publicExposure("/orders"))
	f.deploy("users", publicExposure("/users"))

	route := f.route("orders")
	route.Finalizers = []string{"example.com/hold"}
	f.update(route)
	a.Spec.Deployed = nil
	f.update(a)
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateWithdrawing, "")
	route = f.route("orders")
	if route.DeletionTimestamp == nil {
		t.Fatal("the route is not being deleted")
	}
	route.Finalizers = nil
	f.update(route)
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateWithdrawn, "")
	if f.routeExists("orders") {
		t.Error("the route is still there")
	}
	// The host is still in use, and the ListenerSet is left to a later version.
	f.listenerSet(apiHost)
	f.route("users")
}

// Withdrawing needs neither the Gateway nor its configuration.
func TestWithdrawWithoutGateway(t *testing.T) {
	f := newFixture(t)
	a := f.deploy("orders", publicExposure("/orders"))
	f.gateways.list, f.gateways.unchecked = nil, true
	a.Spec.Deployed = nil
	f.update(a)
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateWithdrawn, "")
	if f.routeExists("orders") {
		t.Error("the route is still there")
	}
}

// While something else holds a deleted Api, it is no longer exposed and nothing
// is generated for it.
func TestDeletingAPI(t *testing.T) {
	f := newFixture(t)
	a := f.deploy("orders", publicExposure("/orders"))
	a.Finalizers = []string{"example.com/hold"}
	f.update(a)
	if err := kube.Delete(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateDeleting, "")
	if f.routeExists("orders") {
		t.Error("the route of a deleted API is still there")
	}
	f.mustReconcile("orders")
	if f.routeExists("orders") {
		t.Error("a route was generated for a deleted API")
	}
	a = f.getAPI("orders")
	a.Finalizers = nil
	f.update(a)
	if _, err := f.reconcile("orders"); err != nil {
		t.Error(err)
	}
}

// The implementation writes its verdicts while Varco writes the resource: a
// write that lost the race is repeated shortly, without raising an alarm.
func TestLostRace(t *testing.T) {
	f := newFixture(t)
	f.deploy("orders", publicExposure("/orders"))
	route := f.route("orders")
	route.Spec.Hostnames = []gatewayv1.Hostname{"stolen.example.test"}
	f.update(route)
	f.use(interceptor.NewClient(kube, interceptor.Funcs{
		Update: func(_ context.Context, _ client.WithWatch, o client.Object, _ ...client.UpdateOption) error {
			return apierrors.NewConflict(schema.GroupResource{Resource: "httproutes"}, o.GetName(), errors.New("changed"))
		},
	}))
	result, err := f.reconcile("orders")
	if err != nil || result.RequeueAfter <= 0 || result.RequeueAfter > 5*time.Second {
		t.Fatalf("result = %+v, %v", result, err)
	}
	expectState(t, f.getAPI("orders"), v1alpha1.ApiStateWaiting, v1alpha1.ReasonWaitingForController)
}
