// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller_test

import (
	"strings"
	"testing"
	"time"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/driver/agentgateway"
	"github.com/mattia33011/varcogateway/internal/probe"
)

// protectedUntilProbe plays the Gateway up to the point where the statuses are
// all good, and returns what the controller says then.
func (f *fixture) protectedUntilProbe(name string, exposure *v1alpha1.Exposure) *v1alpha1.Api {
	f.t.Helper()
	f.api(name, exposure)
	host := string(exposure.Address.Host)
	f.mustReconcile(name)
	f.acceptListenerSet(host)
	f.mustReconcile(name)
	f.acceptPolicy(f.reservationName(host))
	f.mustReconcile(name)
	f.routeStatus(name, controllerName, goodRoute)
	f.acceptPolicy(policyOf(name))
	return f.mustReconcile(name)
}

// The request without a key goes to the address of the configuration, with the
// host and the path prefix of the API: nothing else of the API chooses where.
func TestTheRequestGoesToTheConfiguredAddress(t *testing.T) {
	f := newAgentgatewayFixture(t)
	expectState(t, f.protectedUntilProbe("orders", protectedExposure("/orders")), v1alpha1.ApiStateReady, "")
	asked := f.probe.asked()
	if len(asked) == 0 {
		t.Fatal("no request without a key was sent")
	}
	want := probe.Target{Address: "gateway.example.test", Host: apiHost, PathPrefix: "/orders", RefusalBody: agentgateway.RefusalBody,
		ThrottleBody: agentgateway.ThrottleBody}
	for _, got := range asked {
		if got != want {
			t.Errorf("target = %+v, want %+v", got, want)
		}
	}
}

// Ready only after a 401: until then, whatever else is good, it waits.
func TestReadyOnlyWithARefusal(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.probe.answer(noAnswer)
	a := f.protectedUntilProbe("orders", protectedExposure("/orders"))
	expectState(t, a, v1alpha1.ApiStateWaiting, v1alpha1.ReasonWaitingForController)
	if !strings.Contains(a.Status.Reason.Message, "without a key") {
		t.Errorf("message = %q", a.Status.Reason.Message)
	}
	if !f.routeExists("orders") {
		t.Error("a route that cannot be probed is protected as it stands: it stays")
	}
	if len(a.Status.Access) != 0 {
		t.Errorf("no Access was asked for: %v", a.Status.Access)
	}

	f.probe.answer(refusal)
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")
}

// An API that is ready loses it as soon as the Gateway no longer refuses, and a
// Gateway that does not answer takes the proof away without taking the route.
func TestReadyIsLostWhenTheProbeFails(t *testing.T) {
	f := newAgentgatewayFixture(t)
	expectState(t, f.protectedUntilProbe("orders", protectedExposure("/orders")), v1alpha1.ApiStateReady, "")

	f.probe.answer(noAnswer)
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateWaiting, v1alpha1.ReasonWaitingForController)
	if !f.routeExists("orders") {
		t.Fatal("the route was taken away because the Gateway did not answer")
	}
	res, err := f.reconcile("orders")
	if err != nil || res.RequeueAfter <= 0 || res.RequeueAfter > 10*time.Second {
		t.Errorf("an API that waits for the Gateway is looked at again soon: %+v %v", res, err)
	}

	f.probe.answer(refusal)
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")

	f.probe.answer(openAnswer)
	a := f.mustReconcile("orders")
	expectState(t, a, v1alpha1.ApiStateError, v1alpha1.ReasonProbeFailed)
	if f.routeExists("orders") {
		t.Error("a route that answers without a key must be taken away")
	}
}

// A route that answers without a key is taken away, and stays away: writing it
// again at every resync would open it every time. A change of the Api is what
// tries again.
func TestARouteThatAnswersWithoutAKeyIsTakenAwayAndStaysAway(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.probe.answer(openAnswer)
	a := f.protectedUntilProbe("orders", protectedExposure("/orders"))
	expectState(t, a, v1alpha1.ApiStateError, v1alpha1.ReasonProbeFailed)
	if !strings.Contains(a.Status.Reason.Message, "200") {
		t.Errorf("message = %q", a.Status.Reason.Message)
	}
	if f.routeExists("orders") {
		t.Fatal("the route answers without a key and was left")
	}
	// What protects it, and the host, are left as they are.
	if _, ok := f.policy(policyOf("orders")); !ok {
		t.Error("the policy of the route was deleted")
	}
	if len(f.listenerSets()) != 1 {
		t.Error("the ListenerSet of the host was released")
	}

	for range 3 {
		a = f.mustReconcile("orders")
		expectState(t, a, v1alpha1.ApiStateError, v1alpha1.ReasonProbeFailed)
		if f.routeExists("orders") {
			t.Fatal("the route came back while nothing changed")
		}
	}

	// The cause is gone and the operator deploys again: a new generation.
	f.probe.answer(refusal)
	a = f.getAPI("orders")
	a.Spec.Deployed.RewritePrefix = "/v2"
	a.Spec.Deployed.TimeoutSeconds = 30
	f.update(a)
	f.mustReconcile("orders")
	if !f.routeExists("orders") {
		t.Fatal("a changed Api is tried again")
	}
	f.routeStatus("orders", controllerName, goodRoute)
	f.acceptEveryPolicy()
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")
}

// Withdrawing a failed API ends it, and deploying it again starts afresh.
func TestWithdrawingEndsAProbeFailure(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.probe.answer(openAnswer)
	expectState(t, f.protectedUntilProbe("orders", protectedExposure("/orders")), v1alpha1.ApiStateError, v1alpha1.ReasonProbeFailed)
	f.withdraw("orders")
	for range 3 {
		f.mustReconcile("orders")
	}
	a := f.getAPI("orders")
	if a.Status.State != v1alpha1.ApiStateWithdrawn || len(f.listenerSets()) != 0 {
		t.Errorf("status %+v, ListenerSets %d", a.Status, len(f.listenerSets()))
	}
}

// A status other than 401 and other than a success is not proof either way at
// first, as the Gateway may not have applied the route yet: the API waits. Once
// the resources have been left alone for the settling time it is proof against.
func TestAnUnexpectedAnswerWaitsThenCounts(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.options.Settle = time.Hour
	f.use(kube)
	f.probe.answer(notFoundYet)
	a := f.protectedUntilProbe("orders", protectedExposure("/orders"))
	expectState(t, a, v1alpha1.ApiStateWaiting, v1alpha1.ReasonWaitingForController)
	if !f.routeExists("orders") {
		t.Fatal("the route was taken away on a answer that may be a delay")
	}

	f.options.Settle = 0
	f.use(kube)
	a = f.mustReconcile("orders")
	expectState(t, a, v1alpha1.ApiStateError, v1alpha1.ReasonProbeFailed)
	if f.routeExists("orders") {
		t.Error("a route that goes on answering something else than 401 was left")
	}
}

// A success while the resources are young is not a delay: the route is open.
func TestAnOpenAnswerIsNeverAWait(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.options.Settle = time.Hour
	f.use(kube)
	f.probe.answer(openAnswer)
	a := f.protectedUntilProbe("orders", protectedExposure("/orders"))
	expectState(t, a, v1alpha1.ApiStateError, v1alpha1.ReasonProbeFailed)
	if f.routeExists("orders") {
		t.Error("the route is open and was left")
	}
}

// A 401 that the Gateway did not write is a backend refusing by itself behind a
// route that is open: not a wait, and not a refusal, though the status is 401.
func TestA401OfABackendIsNeverAWaitOrARefusal(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.options.Settle = time.Hour
	f.use(kube)
	f.probe.answer(probe.Result{Outcome: probe.Unexpected, Status: 401, ForeignRefusal: true})
	a := f.protectedUntilProbe("orders", protectedExposure("/orders"))
	expectState(t, a, v1alpha1.ApiStateError, v1alpha1.ReasonProbeFailed)
	if !strings.Contains(a.Status.Reason.Message, "not the refusal of the Gateway") {
		t.Errorf("message = %q", a.Status.Reason.Message)
	}
	if f.routeExists("orders") {
		t.Error("the route is open to a backend and was left")
	}
}

// A policy that is only partly valid keeps its route only while a request
// without a key is still refused.
func TestPartiallyValidKeepsTheRouteOnlyIfRefused(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.api("orders", protectedExposure("/orders"))
	f.mustReconcile("orders")
	f.acceptListenerSet(apiHost)
	f.mustReconcile("orders")
	f.acceptPolicy(f.reservationName(apiHost))
	f.mustReconcile("orders")
	f.routeStatus("orders", controllerName, goodRoute)
	f.policyStatus(policyOf("orders"), "True", "True", "PartiallyValid")

	a := f.mustReconcile("orders")
	expectState(t, a, v1alpha1.ApiStateError, v1alpha1.ReasonPolicyPartiallyValid)
	if !f.routeExists("orders") {
		t.Fatal("a route that still refuses was taken away")
	}

	f.probe.answer(openAnswer)
	a = f.mustReconcile("orders")
	expectState(t, a, v1alpha1.ApiStateError, v1alpha1.ReasonPolicyPartiallyValid)
	if f.routeExists("orders") {
		t.Fatal("a route of a partly valid policy answers without a key and was left")
	}
	for range 2 {
		f.mustReconcile("orders")
		if f.routeExists("orders") {
			t.Fatal("the route came back while nothing changed")
		}
	}
}

// Nothing is known of a route of a partly valid policy that cannot be probed:
// it is taken away.
func TestPartiallyValidWithoutAnAnswerIsTakenAway(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.probe.answer(noAnswer)
	f.api("orders", protectedExposure("/orders"))
	f.mustReconcile("orders")
	f.acceptListenerSet(apiHost)
	f.mustReconcile("orders")
	f.acceptPolicy(f.reservationName(apiHost))
	f.mustReconcile("orders")
	f.routeStatus("orders", controllerName, goodRoute)
	f.policyStatus(policyOf("orders"), "True", "True", "PartiallyValid")
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateError, v1alpha1.ReasonPolicyPartiallyValid)
	if f.routeExists("orders") {
		t.Error("a route that cannot be shown to refuse was left")
	}
}

// A public API is never probed, and a protected one is probed each round, so a
// route that became open is found at the next one.
func TestEveryRoundProbesAProtectedAPI(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.protectedUntilProbe("orders", protectedExposure("/orders"))
	before := len(f.probe.asked())
	f.mustReconcile("orders")
	f.mustReconcile("orders")
	if got := len(f.probe.asked()) - before; got != 2 {
		t.Errorf("%d requests in two rounds", got)
	}
}

// Without a prober, nothing can be proven: a protected API only waits.
func TestWithoutAProberAProtectedAPIWaits(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.options.Probe = nil
	f.use(kube)
	a := f.protectedUntilProbe("orders", protectedExposure("/orders"))
	expectState(t, a, v1alpha1.ApiStateWaiting, v1alpha1.ReasonWaitingForController)
}

// A Gateway without an address to probe gives no proof.
func TestWithoutAProbeAddressAProtectedAPIWaits(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.gateways.list[0].ProbeAddress = ""
	a := f.protectedUntilProbe("orders", protectedExposure("/orders"))
	expectState(t, a, v1alpha1.ApiStateWaiting, v1alpha1.ReasonWaitingForController)
	if n := len(f.probe.asked()); n != 0 {
		t.Errorf("%d requests were sent without an address", n)
	}
}

// ask is what the deploy of the panel writes: a new request, the same version.
func (f *fixture) ask(name, request string) {
	f.t.Helper()
	a := f.getAPI(name)
	if a.Annotations == nil {
		a.Annotations = map[string]string{}
	}
	a.Annotations[v1alpha1.AnnotationDeployRequest] = request
	f.update(a)
}

// A person who retries the deploy of an API in probeFailed gets the route
// written again and probed, once per request: no resync, and no restart of the
// controller, writes it without one.
func TestARetryWritesTheRouteAgainOncePerRequest(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.probe.answer(openAnswer)
	expectState(t, f.protectedUntilProbe("orders", protectedExposure("/orders")), v1alpha1.ApiStateError, v1alpha1.ReasonProbeFailed)

	// Resyncs, and a restart of the controller: the route stays away.
	for range 3 {
		f.mustReconcile("orders")
		f.use(kube)
		a := f.mustReconcile("orders")
		expectState(t, a, v1alpha1.ApiStateError, v1alpha1.ReasonProbeFailed)
		if f.routeExists("orders") {
			t.Fatal("the route came back without a request")
		}
	}

	// The request: the route is written and probed, still open, so it is taken
	// away again in the same round, and the request is recorded as honoured.
	f.ask("orders", "one")
	a := f.mustReconcile("orders")
	if !f.routeExists("orders") {
		t.Fatal("a request did not write the route")
	}
	expectState(t, a, v1alpha1.ApiStateWaiting, v1alpha1.ReasonWaitingForController)
	f.routeStatus("orders", controllerName, goodRoute)
	f.acceptEveryPolicy()
	a = f.mustReconcile("orders")
	expectState(t, a, v1alpha1.ApiStateError, v1alpha1.ReasonProbeFailed)
	if f.routeExists("orders") {
		t.Error("the route answers without a key and was left")
	}
	if a.Status.ObservedDeployRequest != "one" {
		t.Errorf("observed request = %q", a.Status.ObservedDeployRequest)
	}
	asked := len(f.probe.asked())
	if asked == 0 {
		t.Error("the route was not probed")
	}

	// The same request is not honoured again, by a resync or after a restart.
	for range 3 {
		f.use(kube)
		f.mustReconcile("orders")
		if f.routeExists("orders") {
			t.Fatal("a request already honoured wrote the route again")
		}
	}
	if len(f.probe.asked()) != asked {
		t.Error("a route that was not written was probed")
	}

	// An identical deploy asked again with the cause gone: the route is written,
	// and the probe now refuses it.
	f.probe.answer(refusal)
	f.ask("orders", "two")
	f.mustReconcile("orders")
	if !f.routeExists("orders") {
		t.Fatal("a new request did not write the route")
	}
	f.routeStatus("orders", controllerName, goodRoute)
	f.acceptEveryPolicy()
	a = f.mustReconcile("orders")
	expectState(t, a, v1alpha1.ApiStateReady, "")
	if a.Status.ObservedDeployRequest != "two" {
		t.Errorf("observed request = %q", a.Status.ObservedDeployRequest)
	}
}
