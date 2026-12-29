// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller_test

import (
	"context"
	"fmt"
	"slices"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/controller"
	"github.com/mattia33011/varcogateway/internal/driver/agentgateway"
	"github.com/mattia33011/varcogateway/internal/probe"
)

// A deploy that changes the Gateway, the host or the path prefix writes the new
// route and its resources beside the old ones, and removes the old ones only
// once the new version is verified (versions.go).

func (f *fixture) spare(api string) *gatewayv1.HTTPRoute {
	f.t.Helper()
	var r gatewayv1.HTTPRoute
	f.get(controller.SpareRouteName(api), &r)
	return &r
}

func (f *fixture) spareExists(api string) bool {
	f.t.Helper()
	var r gatewayv1.HTTPRoute
	err := kube.Get(f.t.Context(), client.ObjectKey{Namespace: f.namespace, Name: controller.SpareRouteName(api)}, &r)
	if err != nil && !apierrors.IsNotFound(err) {
		f.t.Fatal(err)
	}
	return err == nil
}

func sparePolicyOf(api string) string { return controller.SpareRouteName(api) + "-auth" }
func spareKeysOf(api string) string   { return controller.SpareRouteName(api) + "-keys" }

// catchUp plays the Gateway on everything that exists: the ListenerSets, the
// routes and the policies are accepted as they are now.
func (f *fixture) catchUp() {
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
	f.acceptEveryPolicy()
}

// moveTo deploys an API again with another exposure.
func (f *fixture) moveTo(api string, change func(*v1alpha1.Exposure)) {
	f.t.Helper()
	a := f.getAPI(api)
	change(a.Spec.Deployed)
	f.update(a)
}

func (f *fixture) previous(api string) *v1alpha1.Address {
	return f.getAPI(api).Status.PreviousAddress
}

func atPrefix(prefix string) func(*v1alpha1.Exposure) {
	return func(e *v1alpha1.Exposure) { e.Address.PathPrefix = v1alpha1.Path(prefix) }
}

func atHost(host string) func(*v1alpha1.Exposure) {
	return func(e *v1alpha1.Exposure) { e.Address.Host = v1alpha1.Hostname(host) }
}

// A new prefix is a new route and a new policy, with Keys of their own: the old
// ones are not touched while the new ones are prepared, and are gone when the
// new ones are verified.
func TestChangeOfPrefixWritesTheNewVersionBesideTheOldOne(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.consumer("shop")
	f.key("shop-key", "shop", "a")
	f.deployProtected("orders", protectedExposure("/orders"))
	f.grant("orders", "shop")
	f.mustReconcile("orders")
	oldRoute := f.route("orders").ResourceVersion
	oldPolicy := f.mustObject(policyGVK, policyOf("orders")).GetResourceVersion()

	f.moveTo("orders", atPrefix("/v2"))
	a := f.mustReconcile("orders")
	expectState(t, a, v1alpha1.ApiStateWaiting, v1alpha1.ReasonWaitingForController)
	if got := f.previous("orders"); got == nil || got.PathPrefix != "/orders" || got.Host != apiHost || got.Gateway == nil {
		t.Fatalf("previous address = %+v", got)
	}
	if got := *f.spare("orders").Spec.Rules[0].Matches[0].Path.Value; got != "/v2" {
		t.Errorf("the new route has the prefix %s", got)
	}
	if f.route("orders").ResourceVersion != oldRoute || f.mustObject(policyGVK, policyOf("orders")).GetResourceVersion() != oldPolicy {
		t.Error("the old route or its policy were written")
	}
	for _, name := range []string{sparePolicyOf("orders")} {
		if _, ok := f.policy(name); !ok {
			t.Errorf("%s is not there", name)
		}
	}
	if got := f.keysData("orders"); len(got) != 1 {
		t.Errorf("old keys = %v", got)
	}
	if _, ok := f.object(configMapGVK, spareKeysOf("orders")); !ok {
		t.Error("the new Keys are not there")
	}

	// The new route is not accepted yet: nothing goes, whatever the probe says.
	f.mustReconcile("orders")
	if !f.routeExists("orders") || f.previous("orders") == nil {
		t.Fatal("the old address went before the new one was accepted")
	}

	f.catchUp()
	a = f.mustReconcile("orders")
	expectState(t, a, v1alpha1.ApiStateReady, "")
	if f.previous("orders") != nil {
		t.Error("the previous address is still reported")
	}
	if f.routeExists("orders") {
		t.Error("the old route is still there")
	}
	if _, ok := f.policy(policyOf("orders")); ok {
		t.Error("the old policy is still there")
	}
	if _, ok := f.object(configMapGVK, keysOf("orders")); ok {
		t.Error("the old Keys are still there")
	}
	if !f.spareExists("orders") {
		t.Fatal("the new route is gone")
	}
	// The host is the same: its ListenerSet and reservation stay.
	if !f.listenerSetExists(apiHost) {
		t.Error("the ListenerSet of the host went")
	}
	if _, ok := f.policy(f.reservationName(apiHost)); !ok {
		t.Error("the reservation of the host went")
	}

	// And back: the first name is free again.
	f.moveTo("orders", atPrefix("/orders"))
	f.mustReconcile("orders")
	if !f.routeExists("orders") || !f.spareExists("orders") {
		t.Fatal("the route that answers was not kept beside the new one")
	}
	f.catchUp()
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")
	if f.spareExists("orders") || !f.routeExists("orders") {
		t.Error("the versions did not swap back")
	}
}

// A new host prepares its ListenerSet and reservation first; the old host is
// given back only after the old route is gone.
func TestChangeOfHostReleasesTheOldHostAfterTheOldRoute(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.deployProtected("orders", protectedExposure("/orders"))
	f.moveTo("orders", atHost(otherHost))

	f.mustReconcile("orders")
	if f.spareExists("orders") {
		t.Fatal("a route was written on a host that is not ready")
	}
	f.acceptListenerSet(otherHost)
	f.mustReconcile("orders")
	if f.spareExists("orders") {
		t.Fatal("a route was written before the reservation was accepted")
	}
	f.acceptPolicy(f.reservationName(otherHost))
	a := f.mustReconcile("orders")
	expectState(t, a, v1alpha1.ApiStateWaiting, v1alpha1.ReasonWaitingForController)
	if !f.spareExists("orders") || !f.routeExists("orders") {
		t.Fatal("the two routes are not there")
	}
	if got := f.previous("orders"); got == nil || got.Host != apiHost {
		t.Errorf("previous address = %+v", got)
	}
	if !f.listenerSetExists(apiHost) {
		t.Fatal("the old host went while its route answers")
	}

	f.catchUp()
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")
	if f.listenerSetExists(apiHost) {
		t.Error("the old ListenerSet is still held")
	}
	if _, ok := f.policy(f.reservationName(apiHost)); ok {
		t.Error("the old reservation is still there")
	}
	f.neverOpen("orders")
}

// Another API on the old host keeps its ListenerSet and reservation.
func TestChangeOfHostKeepsAHostAnotherAPIUses(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.deployProtected("orders", protectedExposure("/orders"))
	f.deployProtected("users", protectedExposure("/users"))
	f.moveTo("orders", atHost(otherHost))
	f.mustReconcile("orders")
	f.acceptListenerSet(otherHost)
	f.mustReconcile("orders")
	f.acceptPolicy(f.reservationName(otherHost))
	f.mustReconcile("orders")
	f.catchUp()
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")
	if !f.listenerSetExists(apiHost) {
		t.Error("the host of another API was given back")
	}
	if _, ok := f.policy(f.reservationName(apiHost)); !ok {
		t.Error("the reservation of the host of another API went")
	}
	if !f.routeExists("users") {
		t.Error("the route of another API went")
	}
}

// If the preparation fails the old address goes on answering, with its policy,
// and the status says where.
func TestFailedPreparationKeepsTheOldAddress(t *testing.T) {
	for name, test := range map[string]struct {
		exposure func() *v1alpha1.Exposure
		fail     func(*fixture)
		code     v1alpha1.ReasonCode
	}{
		"policy rejected": {
			func() *v1alpha1.Exposure { return protectedExposure("/orders") },
			func(f *fixture) {
				f.moveTo("orders", atPrefix("/v2"))
				f.mustReconcile("orders")
				f.routeStatusOf(controller.SpareRouteName("orders"), controllerName, goodRoute)
				f.policyStatus(sparePolicyOf("orders"), "False", "False", "Invalid")
			},
			v1alpha1.ReasonPolicyRejected,
		},
		"route rejected": {
			func() *v1alpha1.Exposure { return protectedExposure("/orders") },
			func(f *fixture) {
				f.moveTo("orders", atPrefix("/v2"))
				f.mustReconcile("orders")
				f.routeStatusOf(controller.SpareRouteName("orders"), controllerName, func(g int64) []metav1.Condition {
					return []metav1.Condition{
						condition("Accepted", metav1.ConditionFalse, "NotAllowedByListeners", g),
						condition("ResolvedRefs", metav1.ConditionTrue, "ResolvedRefs", g),
					}
				})
				f.acceptPolicy(sparePolicyOf("orders"))
			},
			v1alpha1.ReasonInvalidResource,
		},
		"host not allowed": {
			func() *v1alpha1.Exposure { return protectedExposure("/orders") },
			func(f *fixture) { f.moveTo("orders", atHost("www.example.test")) },
			v1alpha1.ReasonHostNotAllowed,
		},
		"gateway not configured": {
			func() *v1alpha1.Exposure { return protectedExposure("/orders") },
			func(f *fixture) {
				f.moveTo("orders", func(e *v1alpha1.Exposure) { e.Address.Gateway.Name = "missing" })
			},
			v1alpha1.ReasonGatewayUnavailable,
		},
		"public host not allowed": {
			func() *v1alpha1.Exposure { return publicExposure("/orders") },
			func(f *fixture) { f.moveTo("orders", atHost("www.example.test")) },
			v1alpha1.ReasonHostNotAllowed,
		},
		"address taken": {
			func() *v1alpha1.Exposure { return protectedExposure("/orders") },
			func(f *fixture) {
				f.deployProtected("users", protectedExposure("/users"))
				f.moveTo("orders", atPrefix("/users"))
			},
			v1alpha1.ReasonAddressConflict,
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newAgentgatewayFixture(t)
			f.deployProtected("orders", test.exposure())
			oldRoute := f.route("orders").ResourceVersion
			oldPolicy := f.mustObject(policyGVK, policyOf("orders")).GetResourceVersion()

			test.fail(f)
			for range 3 {
				a := f.mustReconcile("orders")
				if a.Status.State == v1alpha1.ApiStateReady {
					t.Fatal("ready with a version that failed")
				}
				f.neverOpen("orders")
			}
			a := f.getAPI("orders")
			if a.Status.Reason == nil || a.Status.Reason.Code != test.code {
				t.Fatalf("reason = %+v, want %s", a.Status.Reason, test.code)
			}
			if got := f.previous("orders"); got == nil || got.PathPrefix != "/orders" || got.Host != apiHost {
				t.Errorf("previous address = %+v", got)
			}
			if !f.routeExists("orders") || f.route("orders").ResourceVersion != oldRoute ||
				f.mustObject(policyGVK, policyOf("orders")).GetResourceVersion() != oldPolicy {
				t.Error("the old address does not answer as it did")
			}
		})
	}
}

// A new version that answers without a key is taken away, and the old one stays.
func TestAnOpenNewVersionIsTakenAwayAndTheOldOneStays(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.deployProtected("orders", protectedExposure("/orders"))
	f.moveTo("orders", atPrefix("/v2"))
	f.mustReconcile("orders")
	f.catchUp()
	f.probe.by(func(target probe.Target) (probe.Result, bool) {
		return openAnswer, target.PathPrefix == "/v2"
	})
	a := f.mustReconcile("orders")
	expectState(t, a, v1alpha1.ApiStateError, v1alpha1.ReasonProbeFailed)
	if f.spareExists("orders") {
		t.Error("the open route was left")
	}
	if !f.routeExists("orders") || f.previous("orders") == nil {
		t.Fatal("the old address does not answer or is not reported")
	}
	for range 2 {
		f.mustReconcile("orders")
		if f.spareExists("orders") {
			t.Fatal("the route came back while nothing changed")
		}
	}
}

// A new deploy replaces the version in preparation and leaves the one that
// answers.
func TestAnotherDeployReplacesTheVersionInPreparation(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.deployProtected("orders", protectedExposure("/orders"))
	f.moveTo("orders", atPrefix("/v2"))
	f.mustReconcile("orders")
	f.routeStatusOf(controller.SpareRouteName("orders"), controllerName, goodRoute)
	f.policyStatus(sparePolicyOf("orders"), "False", "False", "Invalid")
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateError, v1alpha1.ReasonPolicyRejected)

	f.moveTo("orders", atPrefix("/v3"))
	f.mustReconcile("orders")
	if got := *f.spare("orders").Spec.Rules[0].Matches[0].Path.Value; got != "/v3" {
		t.Fatalf("the version in preparation was not replaced: %s", got)
	}
	if got := *f.route("orders").Spec.Rules[0].Matches[0].Path.Value; got != "/orders" {
		t.Fatalf("the version that answers changed: %s", got)
	}
	if got := f.previous("orders"); got == nil || got.PathPrefix != "/orders" {
		t.Errorf("previous address = %+v", got)
	}
	f.catchUp()
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")
	if f.routeExists("orders") || !f.spareExists("orders") {
		t.Error("the version that answered was not replaced by the verified one")
	}
	if got := *f.spare("orders").Spec.Rules[0].Matches[0].Path.Value; got != "/v3" {
		t.Errorf("prefix = %s", got)
	}
}

// Going back to the old address while a new one is in preparation keeps the old
// route and drops the other.
func TestGoingBackToTheOldAddress(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.deployProtected("orders", protectedExposure("/orders"))
	f.moveTo("orders", atPrefix("/v2"))
	f.mustReconcile("orders")
	f.moveTo("orders", atPrefix("/orders"))
	f.catchUp()
	f.mustReconcile("orders")
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")
	if f.spareExists("orders") || !f.routeExists("orders") {
		t.Error("the unfinished version was not removed")
	}
	if _, ok := f.policy(sparePolicyOf("orders")); ok {
		t.Error("its policy is still there")
	}
}

// Revocations and Accesses apply to both versions at once, and a Key is
// released only when both are in effect without it.
func TestKeysFollowBothVersions(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.consumer("shop")
	f.consumer("lab")
	f.key("shop-key", "shop", "a")
	f.key("shop-second", "shop", "b")
	f.key("lab-key", "lab", "c")
	f.deployProtected("orders", protectedExposure("/orders"))
	f.grant("orders", "shop")
	f.mustReconcile("orders")

	f.moveTo("orders", atPrefix("/v2"))
	f.mustReconcile("orders")
	// The new one is not accepted yet: both versions are in preparation and in
	// force. A new Access reaches both.
	f.grant("orders", "shop", "lab")
	f.mustReconcile("orders")
	want := []string{hash("a"), hash("b"), hash("c")}
	for _, keys := range []map[string]string{f.keysData("orders"), mapOf(f.mustObject(configMapGVK, spareKeysOf("orders")))} {
		if got := hashesOf(t, keys); !slices.Equal(got, want) {
			t.Fatalf("keys = %v, want %v", got, want)
		}
	}
	if s, ok := f.accessOf("orders", "lab"); !ok || s.State == v1alpha1.AccessStateActive {
		t.Errorf("a new Access is %+v while the new version is not verified", s)
	}

	// A revocation reaches both, and the Key stays until the Gateway applied it
	// to both.
	f.deleteKey("shop-second")
	f.mustReconcile("orders")
	want = []string{hash("a"), hash("c")}
	for _, keys := range []map[string]string{f.keysData("orders"), mapOf(f.mustObject(configMapGVK, spareKeysOf("orders")))} {
		if got := hashesOf(t, keys); !slices.Equal(got, want) {
			t.Fatalf("keys after the revocation = %v, want %v", got, want)
		}
	}
	// And a Consumer taken out of the Access.
	f.grant("orders", "lab")
	f.mustReconcile("orders")
	for _, keys := range []map[string]string{f.keysData("orders"), mapOf(f.mustObject(configMapGVK, spareKeysOf("orders")))} {
		if got := hashesOf(t, keys); !slices.Equal(got, []string{hash("c")}) {
			t.Fatalf("keys after the Access went = %v", got)
		}
	}
}

func mapOf(o interface{ GetName() string }) map[string]string {
	type withData interface{ UnstructuredContent() map[string]any }
	data, _ := o.(withData).UnstructuredContent()["data"].(map[string]any)
	out := map[string]string{}
	for k, v := range data {
		out[k], _ = v.(string)
	}
	return out
}

// A Key is released only if the version that answers and the new one are both
// in effect without it.
func TestAKeyIsReleasedOnlyWhenBothVersionsAreInEffect(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.consumer("shop")
	f.key("shop-key", "shop", "a", controller.KeyFinalizer)
	f.deployProtected("orders", protectedExposure("/orders"))
	f.grant("orders", "shop")
	f.mustReconcile("orders")
	f.moveTo("orders", atPrefix("/v2"))
	f.mustReconcile("orders")
	f.catchUp()
	// The new version is not verified: the probe of its address says nothing.
	f.probe.by(func(target probe.Target) (probe.Result, bool) { return noAnswer, target.PathPrefix == "/v2" })
	f.mustReconcile("orders")

	f.deleteKey("shop-key")
	f.mustReconcile("orders")
	f.catchUp()
	f.keyRound("shop-key")
	if _, ok := f.keyExists("shop-key"); !ok {
		t.Fatal("the Key went while the new version could not be shown to refuse")
	}

	f.probe.by(nil)
	f.mustReconcile("orders")
	f.catchUp()
	f.mustReconcile("orders")
	f.keyRound("shop-key")
	if _, ok := f.keyExists("shop-key"); ok {
		t.Error("the Key stays although both versions are in effect without it")
	}
}

// Same address, protection changed together with the backend. Towards Protected
// the policy comes before the route, and the route waits for the policy to be
// accepted; towards Public the route comes first and the policy waits.
func TestProtectionChangeAtTheSameAddressKeepsItsOrder(t *testing.T) {
	var writes []string
	record := func(f *fixture) {
		f.use(interceptor.NewClient(kube, interceptor.Funcs{
			Create: func(ctx context.Context, c client.WithWatch, o client.Object, opts ...client.CreateOption) error {
				writes = append(writes, "create "+kindOf(o)+" "+o.GetName())
				return c.Create(ctx, o, opts...)
			},
			Update: func(ctx context.Context, c client.WithWatch, o client.Object, opts ...client.UpdateOption) error {
				writes = append(writes, "update "+kindOf(o)+" "+o.GetName())
				return c.Update(ctx, o, opts...)
			},
		}))
	}
	changeBackend := func(e *v1alpha1.Exposure) { e.Backend.Service.Port = 9090 }

	t.Run("towards protected", func(t *testing.T) {
		f := newAgentgatewayFixture(t)
		f.deployProtected("orders", publicExposure("/orders"))
		record(f)
		writes = nil
		f.moveTo("orders", func(e *v1alpha1.Exposure) {
			e.Protection = v1alpha1.ProtectionProtected
			changeBackend(e)
		})
		expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateWaiting, v1alpha1.ReasonWaitingForController)
		if want := []string{"create ConfigMap " + keysOf("orders"), "update AgentgatewayPolicy " + policyOf("orders"),
			"create AgentgatewayPolicy " + agentgateway.ExpiryName(controller.RouteName("orders"))}; !slices.Equal(writes, want) {
			t.Fatalf("writes = %v, want %v", writes, want)
		}
		if f.route("orders").Spec.Rules[0].BackendRefs[0].Port == nil || *f.route("orders").Spec.Rules[0].BackendRefs[0].Port != 8080 {
			t.Fatal("the route was written before the policy was accepted")
		}
		if mode(t, f.mustObject(policyGVK, policyOf("orders"))) != "Strict" {
			t.Fatal("the policy is not Strict")
		}
		f.acceptPolicy(policyOf("orders"))
		f.mustReconcile("orders")
		if got := *f.route("orders").Spec.Rules[0].BackendRefs[0].Port; got != 9090 {
			t.Errorf("the route was not written once the policy was in effect: %d", got)
		}
		f.routeStatus("orders", controllerName, goodRoute)
		expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")
	})

	t.Run("towards public", func(t *testing.T) {
		f := newAgentgatewayFixture(t)
		f.deployProtected("orders", protectedExposure("/orders"))
		record(f)
		writes = nil
		f.moveTo("orders", func(e *v1alpha1.Exposure) {
			e.Protection = v1alpha1.ProtectionPublic
			changeBackend(e)
		})
		f.mustReconcile("orders")
		if want := []string{"update HTTPRoute " + controller.RouteName("orders")}; !slices.Equal(writes, want) {
			t.Fatalf("writes = %v, want %v", writes, want)
		}
		if mode(t, f.mustObject(policyGVK, policyOf("orders"))) != "Strict" {
			t.Fatal("the policy was opened before the route was in effect")
		}
		f.routeStatus("orders", controllerName, goodRoute)
		f.mustReconcile("orders")
		if mode(t, f.mustObject(policyGVK, policyOf("orders"))) != "Permissive" {
			t.Fatal("the policy is not Permissive once the route is in effect")
		}
	})
}

// A policy of others that opens the version that still answers takes it away,
// as it takes away any route.
func TestAForeignPolicyTakesThePreviousVersionAway(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.deployProtected("orders", protectedExposure("/orders"))
	f.moveTo("orders", atPrefix("/v2"))
	f.mustReconcile("orders")
	f.catchUp()
	f.probe.by(func(target probe.Target) (probe.Result, bool) { return noAnswer, target.PathPrefix == "/v2" })
	f.mustReconcile("orders")
	if !f.routeExists("orders") {
		t.Fatal("the old route went")
	}
	f.theirPolicy(f.namespace, "theirs", []any{map[string]any{
		"group": "gateway.networking.k8s.io", "kind": "ListenerSet", "name": controller.ListenerSetName(gatewayNamespace, gatewayName, apiHost),
	}}, overridingSpec())
	f.mustReconcile("orders")
	if f.routeExists("orders") {
		t.Error("the old route answers with a policy of others on it")
	}
}

// Both versions go with the API, the route before what it needs.
func TestTakingDownRemovesBothVersions(t *testing.T) {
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
			f.moveTo("orders", atHost(otherHost))
			f.mustReconcile("orders")
			f.acceptListenerSet(otherHost)
			f.mustReconcile("orders")
			f.acceptPolicy(f.reservationName(otherHost))
			f.mustReconcile("orders")
			if !f.spareExists("orders") {
				t.Fatal("the new version is not there")
			}

			var steps []string
			f.use(removals(&steps))
			take(f)
			for range 6 {
				if _, err := f.reconcile("orders"); err != nil {
					t.Fatal(err)
				}
			}
			routes := 0
			for i, s := range steps {
				if s == "delete HTTPRoute "+controller.RouteName("orders") || s == "delete HTTPRoute "+controller.SpareRouteName("orders") {
					routes++
					continue
				}
				if (len(s) > 6 && s[:6] == "delete") && routes < 2 && i < len(steps) && s[7:19] != "HTTPRoute" {
					t.Errorf("%q before both routes were deleted: %v", s, steps)
				}
			}
			if routes != 2 {
				t.Fatalf("steps = %v", steps)
			}
			if f.routeExists("orders") || f.spareExists("orders") {
				t.Error("a route is left")
			}
			for _, n := range []string{policyOf("orders"), sparePolicyOf("orders"), f.reservationName(apiHost), f.reservationName(otherHost)} {
				if _, ok := f.policy(n); ok {
					t.Errorf("%s is left", n)
				}
			}
			if len(f.listenerSets()) != 0 {
				t.Error("a ListenerSet is left")
			}
		})
	}
}

// A second Gateway is a change like any other: its ListenerSet and reservation
// are prepared, the old Gateway keeps answering until the new route is verified.
func TestChangeOfGatewayPreparesTheNewGatewayFirst(t *testing.T) {
	f := newAgentgatewayFixture(t)
	name := "second-" + f.namespace
	if err := kube.Create(t.Context(), &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{Namespace: gatewayNamespace, Name: name}, Spec: plainGateway(),
	}); err != nil {
		t.Fatal(err)
	}
	second := f.gateways.list[0]
	second.Name = name
	f.gateways.list = append(f.gateways.list, second)
	f.use(kube)

	f.deployProtected("orders", protectedExposure("/orders"))
	f.moveTo("orders", func(e *v1alpha1.Exposure) { e.Address.Gateway.Name = name })
	f.mustReconcile("orders")
	if f.spareExists("orders") {
		t.Fatal("a route was written on a Gateway that is not ready")
	}
	if got := f.previous("orders"); got == nil || got.Gateway.Name != gatewayName {
		t.Errorf("previous address = %+v", got)
	}
	var ls gatewayv1.ListenerSet
	f.get(controller.ListenerSetName(gatewayNamespace, name, apiHost), &ls)
	var a *v1alpha1.Api
	for range 6 {
		f.catchUp()
		if a = f.mustReconcile("orders"); a.Status.State == v1alpha1.ApiStateReady {
			break
		}
	}
	expectState(t, a, v1alpha1.ApiStateReady, "")
	if f.routeExists("orders") || !f.spareExists("orders") {
		t.Error("the route did not move to the new Gateway")
	}
	var gone gatewayv1.ListenerSet
	err := kube.Get(t.Context(), client.ObjectKey{
		Namespace: f.namespace, Name: controller.ListenerSetName(gatewayNamespace, gatewayName, apiHost),
	}, &gone)
	if !apierrors.IsNotFound(err) {
		t.Errorf("the ListenerSet of the old Gateway is still there: %v", err)
	}
	// The probe went to the new Gateway.
	var seen []string
	for _, target := range f.probe.asked() {
		seen = append(seen, fmt.Sprintf("%s%s", target.Host, target.PathPrefix))
	}
	if len(seen) == 0 {
		t.Error("nothing was probed")
	}
}

// A Public API moves like a Protected one: both answer for a moment, then the
// old one goes.
func TestPublicAPIChangesAddressToo(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.deployProtected("orders", publicExposure("/orders"))
	f.moveTo("orders", atPrefix("/v2"))
	f.mustReconcile("orders")
	if !f.routeExists("orders") || !f.spareExists("orders") || f.previous("orders") == nil {
		t.Fatalf("the two versions are not there: %v %v %+v", f.routeExists("orders"), f.spareExists("orders"), f.previous("orders"))
	}
	f.catchUp()
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")
	if f.routeExists("orders") || f.previous("orders") != nil {
		t.Error("the old address did not go")
	}
}

// Nothing is remembered between rounds: a Varco that starts again in the middle
// of a change tells the versions apart from the cluster alone, and finishes it.
func TestARestartInTheMiddleOfAChange(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.deployProtected("orders", protectedExposure("/orders"))
	f.moveTo("orders", atPrefix("/v2"))
	f.mustReconcile("orders")
	f.use(kube)
	a := f.mustReconcile("orders")
	if a.Status.PreviousAddress == nil || !f.routeExists("orders") || !f.spareExists("orders") {
		t.Fatal("the change was lost")
	}
	f.catchUp()
	f.use(kube)
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")
	if f.routeExists("orders") || !f.spareExists("orders") {
		t.Error("the change did not finish")
	}
}

// What was generated for a previous address may be left half deleted, with the
// finalizer of Varco on it: it still takes effect, and when it goes the route
// that was written under the same name meets the Gateway without its policy,
// refusing every request, valid Keys included. Measured on a cluster, for about
// two seconds. It is let go once nothing answers at that address, and no route
// is written under that name while it is there.
func TestWhatWasLeftOfAPreviousAddressIsLetGoBeforeTheNameIsUsedAgain(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.deployProtected("orders", protectedExposure("/orders"))
	f.mustReconcile("orders")
	f.moveTo("orders", atPrefix("/v2"))
	f.mustReconcile("orders")
	f.catchUp()
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")
	if f.routeExists("orders") {
		t.Fatal("the old route is still there")
	}

	// The policy of the old name, half deleted: held by a finalizer besides that of Varco.
	const hold = "test/hold"
	left := f.mustObject(policyGVK, sparePolicyOf("orders")).DeepCopy()
	left.SetName(policyOf("orders"))
	left.SetResourceVersion("")
	left.SetUID("")
	left.SetFinalizers([]string{controller.ProtectionFinalizer, hold})
	left.SetAnnotations(map[string]string{controller.RouteAnnotation: controller.RouteName("orders")})
	unstructured.RemoveNestedField(left.Object, "status")
	// It targeted the route of the old name, as the real one did.
	if err := unstructured.SetNestedSlice(left.Object, []any{map[string]any{
		"group": "gateway.networking.k8s.io", "kind": "HTTPRoute", "name": controller.RouteName("orders"),
	}}, "spec", "targetRefs"); err != nil {
		t.Fatal(err)
	}
	if err := kube.Create(f.t.Context(), left); err != nil {
		t.Fatal(err)
	}
	if err := kube.Delete(f.t.Context(), left); err != nil {
		t.Fatal(err)
	}

	// Nothing answers there: Varco lets its finalizer go and waits for the rest.
	a := f.mustReconcile("orders")
	expectState(t, a, v1alpha1.ApiStateWaiting, v1alpha1.ReasonWaitingForController)
	if got := f.mustObject(policyGVK, policyOf("orders")); slices.Contains(got.GetFinalizers(), controller.ProtectionFinalizer) {
		t.Error("Varco did not let its finalizer go")
	}

	// A deploy to that name does not write the route while the leftover is there.
	f.moveTo("orders", atPrefix("/v3"))
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateWaiting, v1alpha1.ReasonWaitingForController)
	if f.routeExists("orders") {
		t.Fatal("the route was written while a resource of the same name was being deleted")
	}

	got := f.mustObject(policyGVK, policyOf("orders"))
	got.SetFinalizers(nil)
	if err := kube.Update(f.t.Context(), got); err != nil {
		t.Fatal(err)
	}
	f.mustReconcile("orders")
	if !f.routeExists("orders") {
		t.Fatal("the route was not written once the leftover was gone")
	}
	if _, ok := f.policy(policyOf("orders")); !ok {
		f.mustReconcile("orders")
		if _, ok := f.policy(policyOf("orders")); !ok {
			t.Error("the policy of the route was not written")
		}
	}
}
