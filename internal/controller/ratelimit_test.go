// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller_test

import (
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/controller"
	"github.com/mattia33011/varcogateway/internal/driver/agentgateway"
	"github.com/mattia33011/varcogateway/internal/probe"
)

func limitOf(api string) string { return controller.RouteName(api) + "-limit" }

func spareLimitOf(api string) string { return controller.SpareRouteName(api) + "-limit" }

func perSecond(n int32) *v1alpha1.RateLimit {
	return &v1alpha1.RateLimit{Requests: n, Unit: v1alpha1.RateLimitPerSecond}
}

// limited is an exposure with a limit.
func limited(e *v1alpha1.Exposure, l *v1alpha1.RateLimit) *v1alpha1.Exposure {
	e.RateLimit = l
	return e
}

// requestsOf reads the only rule of a limit policy.
func requestsOf(t *testing.T, f *fixture, name string) (int64, string) {
	t.Helper()
	p := f.mustObject(policyGVK, name)
	rules, _, _ := unstructured.NestedSlice(p.Object, "spec", "traffic", "rateLimit", "local")
	if len(rules) != 1 {
		t.Fatalf("%s has the rules %v", name, rules)
	}
	rule := rules[0].(map[string]any)
	n, _ := rule["requests"].(int64)
	unit, _ := rule["unit"].(string)
	return n, unit
}

// Protected: the limit is a policy beside the one of the Keys, written with it,
// and the policy of the Keys is the one it is without a limit.
func TestAProtectedAPIIsLimitedByAPolicyOfItsOwn(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.api("orders", limited(protectedExposure("/orders"), perSecond(5)))
	f.mustReconcile("orders")
	f.acceptListenerSet(apiHost)
	f.mustReconcile("orders")
	f.acceptPolicy(f.reservationName(apiHost))
	f.mustReconcile("orders")
	f.routeStatus("orders", controllerName, goodRoute)
	f.acceptEveryPolicy()
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")

	if n, unit := requestsOf(t, f, limitOf("orders")); n != 5 || unit != "Seconds" {
		t.Errorf("limit = %d %s", n, unit)
	}
	if mode(t, f.mustObject(policyGVK, policyOf("orders"))) != "Strict" {
		t.Error("the policy of the Keys is not Strict")
	}
	if _, ok := f.object(configMapGVK, keysOf("orders")); !ok {
		t.Error("the Keys are not there")
	}
}

// A limit that is changed, and then removed, is changed and removed in place:
// the policy of the Keys is never written for it, and nothing is left behind.
func TestChangingAndRemovingTheLimit(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.api("orders", limited(protectedExposure("/orders"), perSecond(5)))
	f.mustReconcile("orders")
	f.acceptListenerSet(apiHost)
	f.mustReconcile("orders")
	f.acceptPolicy(f.reservationName(apiHost))
	f.mustReconcile("orders")
	f.routeStatus("orders", controllerName, goodRoute)
	f.acceptEveryPolicy()
	f.mustReconcile("orders")
	f.acceptEveryPolicy()
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")
	auth := f.mustObject(policyGVK, policyOf("orders")).GetGeneration()

	f.moveTo("orders", func(e *v1alpha1.Exposure) {
		e.RateLimit = &v1alpha1.RateLimit{Requests: 90, Unit: v1alpha1.RateLimitPerMinute}
	})
	f.mustReconcile("orders")
	f.acceptEveryPolicy()
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")
	if n, unit := requestsOf(t, f, limitOf("orders")); n != 90 || unit != "Minutes" {
		t.Errorf("limit = %d %s", n, unit)
	}

	f.moveTo("orders", func(e *v1alpha1.Exposure) { e.RateLimit = nil })
	f.mustReconcile("orders")
	f.acceptEveryPolicy()
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")
	if _, ok := f.policy(limitOf("orders")); ok {
		t.Error("the limit policy was left behind")
	}
	if got := f.mustObject(policyGVK, policyOf("orders")); got.GetGeneration() != auth || mode(t, got) != "Strict" {
		t.Error("the policy of the Keys was written for a limit")
	}
}

// Public APIs are limited as well, and an API with no limit has no limit policy.
func TestAPublicAPIIsLimitedAndAPlainOneIsNot(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.api("orders", limited(publicExposure("/orders"), &v1alpha1.RateLimit{Requests: 2, Unit: v1alpha1.RateLimitPerMinute}))
	f.mustReconcile("orders")
	f.acceptListenerSet(apiHost)
	f.mustReconcile("orders")
	f.acceptPolicy(f.reservationName(apiHost))
	f.mustReconcile("orders")
	f.routeStatus("orders", controllerName, goodRoute)
	f.acceptEveryPolicy()
	f.mustReconcile("orders")
	f.acceptEveryPolicy()
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")
	if n, unit := requestsOf(t, f, limitOf("orders")); n != 2 || unit != "Minutes" {
		t.Errorf("limit = %d %s", n, unit)
	}
	if mode(t, f.mustObject(policyGVK, policyOf("orders"))) != "Permissive" {
		t.Error("the Public policy changed")
	}

	f.deployProtected("plain", protectedExposure("/plain"))
	if _, ok := f.policy(limitOf("plain")); ok {
		t.Error("an API without a limit has a limit policy")
	}
}

// During an address change each version has its own limit policy, the same
// limit, and the old one goes with its route once the new version is verified.
func TestTheLimitAppliesToBothVersionsOfAnAddressChange(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.api("orders", limited(protectedExposure("/orders"), perSecond(5)))
	f.mustReconcile("orders")
	f.acceptListenerSet(apiHost)
	f.mustReconcile("orders")
	f.acceptPolicy(f.reservationName(apiHost))
	f.mustReconcile("orders")
	f.routeStatus("orders", controllerName, goodRoute)
	f.acceptEveryPolicy()
	f.mustReconcile("orders")
	f.acceptEveryPolicy()
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")

	f.moveTo("orders", atPrefix("/v2"))
	f.mustReconcile("orders")
	if !f.routeExists("orders") || !f.spareExists("orders") {
		t.Fatal("the two versions are not there")
	}
	if n, _ := requestsOf(t, f, limitOf("orders")); n != 5 {
		t.Errorf("the old version has the limit %d", n)
	}
	if n, unit := requestsOf(t, f, spareLimitOf("orders")); n != 5 || unit != "Seconds" {
		t.Errorf("the new version has the limit %d %s", n, unit)
	}

	f.catchUp()
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")
	if _, ok := f.policy(limitOf("orders")); ok {
		t.Error("the limit policy of the old version is still there")
	}
	if _, ok := f.policy(spareLimitOf("orders")); !ok {
		t.Error("the new version lost its limit")
	}
}

// A 429 with the body of the Gateway is its rate limit refusing the request
// without a key before it could be seen refused: the API waits, the route stays,
// and nothing is concluded. Any other 429 is an answer of something else.
func TestTheLimitIsNotTakenForAnOpenRoute(t *testing.T) {
	throttled := probe.Result{Outcome: probe.Throttled, Status: 429}
	f := newAgentgatewayFixture(t)
	f.options.Settle = 0
	f.use(kube)
	f.probe.answer(throttled)
	f.protectedUntilProbe("orders", limited(protectedExposure("/orders"), perSecond(1)))
	f.acceptEveryPolicy()
	a := f.mustReconcile("orders")
	expectState(t, a, v1alpha1.ApiStateWaiting, v1alpha1.ReasonWaitingForController)
	if !f.routeExists("orders") {
		t.Fatal("the route was taken away because of the limit")
	}
	for range 3 {
		expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateWaiting, v1alpha1.ReasonWaitingForController)
	}
	if !f.routeExists("orders") {
		t.Fatal("the route was taken away because of the limit")
	}

	f.probe.answer(refusal)
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")

	// A 429 that the Gateway did not write is not its limit.
	f.probe.answer(probe.Result{Outcome: probe.Unexpected, Status: 429})
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateError, v1alpha1.ReasonProbeFailed)
	if f.routeExists("orders") {
		t.Error("a 429 of something else than the Gateway kept the route")
	}
}

func TestTheProbeKnowsTheBodyOfTheLimit(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.protectedUntilProbe("orders", protectedExposure("/orders"))
	for _, got := range f.probe.asked() {
		if got.ThrottleBody != agentgateway.ThrottleBody {
			t.Errorf("the probe does not know the body of the limit: %+v", got)
		}
	}
}
