// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller_test

import (
	"strings"
	"sync"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/config"
	"github.com/mattia33011/varcogateway/internal/controller"
	"github.com/mattia33011/varcogateway/internal/probe"
)

// clock is a time that only moves when a test says so.
type clock struct {
	mu sync.Mutex
	at time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(d)
}

// secureFixture is a Gateway of agentgateway with an HTTPS host, and a clock for
// how long what was found of its certificate holds.
func secureFixture(t *testing.T) (*fixture, *clock) {
	t.Helper()
	f := newAgentgatewayFixture(t)
	c := &clock{at: time.Now()}
	f.options.Certificates = controller.NewCertificateChecks(time.Minute).WithClock(c.now)
	f.use(kube)
	return f, c
}

// publicUntilReady plays the Gateway for a Public API, as far as it is written:
// every resource accepted as it appears, and what the controller says then.
func (f *fixture) publicUntilReady(name string, exposure *v1alpha1.Exposure) *v1alpha1.Api {
	f.t.Helper()
	f.api(name, exposure)
	host := string(exposure.Address.Host)
	for range 6 {
		f.mustReconcile(name)
		if len(f.listenerSets()) > 0 {
			f.acceptListenerSet(host)
		}
		if _, ok := f.policy(f.reservationName(host)); ok {
			f.acceptPolicy(f.reservationName(host))
		}
		if f.routeExists(name) {
			f.routeStatus(name, controllerName, goodRoute)
		}
		f.acceptEveryPolicy()
	}
	return f.mustReconcile(name)
}

func onSecureHost(e *v1alpha1.Exposure) *v1alpha1.Exposure {
	e.Address.Host = secureHost
	return e
}

var faults = map[string]struct {
	fault *probe.Fault
	text  []string
}{
	"expired": {&probe.Fault{Problem: probe.Expired, NotAfter: time.Date(2026, 12, 5, 11, 3, 0, 0, time.UTC)},
		[]string{"expired on 2026-12-05 11:03 UTC", "Secret certificate"}},
	"not yet valid": {&probe.Fault{Problem: probe.NotYetValid, NotBefore: time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC)},
		[]string{"not valid before 2027-01-02", "Secret certificate"}},
	"wrong name": {&probe.Fault{Problem: probe.WrongName, Names: []string{"other.example.test"}},
		[]string{"is for other.example.test, not for " + secureHost, "Secret certificate"}},
	"unknown authority": {&probe.Fault{Problem: probe.UnknownAuthority},
		[]string{"authority that Varco trusts", "probe.caBundle", "intermediate", "Secret certificate"}},
	"unusable": {&probe.Fault{Problem: probe.Unusable, Detail: "x509: odd"}, []string{"x509: odd", "Secret certificate"}},
}

// A host served with HTTPS gets a listener on 443 that terminates TLS with the
// Secret of the configuration, in the namespace of Varco, with no grant.
func TestTheListenerOfAnHTTPSHost(t *testing.T) {
	f, _ := secureFixture(t)
	f.api("orders", onSecureHost(publicExposure("/orders")))
	f.mustReconcile("orders")

	entry := f.listenerSet(secureHost).Spec.Listeners
	if len(entry) != 1 {
		t.Fatalf("listeners = %+v", entry)
	}
	l := entry[0]
	if l.Protocol != gatewayv1.HTTPSProtocolType || l.Port != 443 || l.Name != "http" || *l.Hostname != secureHost {
		t.Errorf("listener = %+v", l)
	}
	if l.TLS == nil || *l.TLS.Mode != gatewayv1.TLSModeTerminate || len(l.TLS.CertificateRefs) != 1 {
		t.Fatalf("tls = %+v", l.TLS)
	}
	ref := l.TLS.CertificateRefs[0]
	if ref.Name != "certificate" || *ref.Kind != "Secret" || ref.Namespace != nil {
		t.Errorf("the certificate is a Secret of the namespace of the ListenerSet: %+v", ref)
	}
	// An HTTP host on the same Gateway is as it was.
	f.api("plain", publicExposure("/plain"))
	f.mustReconcile("plain")
	if p := f.listenerSet(apiHost).Spec.Listeners[0]; p.Protocol != gatewayv1.HTTPProtocolType || p.Port != 80 || p.TLS != nil {
		t.Errorf("listener of the HTTP host = %+v", p)
	}
}

// Ready needs a 401 on a connection that verified, for the name of the host.
func TestAProtectedAPIOnHTTPSIsReadyAfterAVerifiedRefusal(t *testing.T) {
	f, _ := secureFixture(t)
	f.probe.answer(refusal)
	expectState(t, f.protectedUntilProbe("orders", onSecureHost(protectedExposure("/orders"))), v1alpha1.ApiStateReady, "")
	asked := f.probe.asked()
	if len(asked) == 0 {
		t.Fatal("no request without a key was sent")
	}
	for _, target := range asked {
		if !target.TLS || target.Host != secureHost || target.Address != "gateway.example.test" {
			t.Errorf("target = %+v: TLS, the name of the host, and the address of the configuration", target)
		}
	}
	if len(f.probe.handshaken()) != 0 {
		t.Error("a Protected API is looked at through its own request")
	}
}

// Every way a certificate is wrong puts a Protected API in error and nothing is
// taken away or opened; the certificate fixed, the API is ready again at the
// next round, without a deploy.
func TestACertificateProblemLeavesRouteAndPolicyAndRecovers(t *testing.T) {
	for name, tt := range faults {
		t.Run(name, func(t *testing.T) {
			f, _ := secureFixture(t)
			f.probe.answer(refusal)
			expectState(t, f.protectedUntilProbe("orders", onSecureHost(protectedExposure("/orders"))), v1alpha1.ApiStateReady, "")
			route := f.route("orders")

			// The Gateway still refuses, and still says all is well: only the
			// certificate is bad.
			f.probe.answer(probe.Result{Outcome: probe.Refused, Status: 401, Certificate: tt.fault})
			a := f.mustReconcile("orders")
			expectState(t, a, v1alpha1.ApiStateError, v1alpha1.ReasonCertificateInvalid)
			for _, want := range tt.text {
				if !strings.Contains(a.Status.Reason.Message, want) {
					t.Errorf("message %q lacks %q", a.Status.Reason.Message, want)
				}
			}
			if a.Status.Reason.Field != "address.host" {
				t.Errorf("field = %q", a.Status.Reason.Field)
			}
			if got := f.route("orders"); got.UID != route.UID {
				t.Error("the route was written again")
			}
			if _, ok := f.policy(policyOf("orders")); !ok {
				t.Error("the policy of the route was taken away")
			}
			if _, ok := f.policy(f.reservationName(secureHost)); !ok {
				t.Error("the reservation of the host was taken away")
			}

			f.probe.answer(refusal)
			expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")
		})
	}
}

// A bad certificate does not hide a route that answers: the protection is
// judged by the answer, as ever.
func TestABadCertificateDoesNotHideARouteThatAnswers(t *testing.T) {
	f, _ := secureFixture(t)
	f.probe.answer(probe.Result{Outcome: probe.Answered, Status: 200, Certificate: faults["expired"].fault})
	a := f.protectedUntilProbe("orders", onSecureHost(protectedExposure("/orders")))
	expectState(t, a, v1alpha1.ApiStateError, v1alpha1.ReasonProbeFailed)
	if f.routeExists("orders") {
		t.Error("a route that answers without a key must be taken away, whatever its certificate")
	}
}

// A bad certificate wins over a wait: the person is told what to act on.
func TestABadCertificateIsToldWhileTheGatewayStillSettles(t *testing.T) {
	f, _ := secureFixture(t)
	f.probe.answer(probe.Result{Outcome: probe.Unreachable, Certificate: faults["wrong name"].fault})
	a := f.protectedUntilProbe("orders", onSecureHost(protectedExposure("/orders")))
	expectState(t, a, v1alpha1.ApiStateError, v1alpha1.ReasonCertificateInvalid)
	if !f.routeExists("orders") {
		t.Error("the route stays")
	}
}

// A Public API sends no request: its host is looked at with a handshake, once
// for the host whatever the number of its APIs, and again after the interval.
func TestPublicAPIsOnHTTPSShareOneLookPerInterval(t *testing.T) {
	f, c := secureFixture(t)
	for _, name := range []string{"orders", "catalog"} {
		f.publicUntilReady(name, onSecureHost(publicExposure("/"+name)))
	}
	if got := len(f.probe.handshaken()); got != 1 {
		t.Fatalf("handshakes = %d, want one for the host", got)
	}
	for _, name := range []string{"orders", "catalog"} {
		expectState(t, f.getAPI(name), v1alpha1.ApiStateReady, "")
	}
	if got := f.probe.asked(); len(got) != 0 {
		t.Errorf("a Public API is never called to look at it: %+v", got)
	}

	// Within the interval nothing is asked again, and an API is looked at again
	// when it ends.
	res, err := f.reconcile("orders")
	if err != nil || res.RequeueAfter <= 0 || res.RequeueAfter > time.Minute {
		t.Errorf("requeue = %+v %v", res, err)
	}
	f.mustReconcile("catalog")
	if got := len(f.probe.handshaken()); got != 1 {
		t.Errorf("handshakes = %d within the interval", got)
	}

	// The certificate expires: after the interval every API of the host is told.
	bad := probe.CertificateResult{Reached: true, Fault: faults["expired"].fault}
	f.probe.certify(&bad)
	c.advance(time.Minute + time.Second)
	for _, name := range []string{"orders", "catalog"} {
		a := f.mustReconcile(name)
		expectState(t, a, v1alpha1.ApiStateError, v1alpha1.ReasonCertificateInvalid)
		if !f.routeExists(name) {
			t.Errorf("the route of %s was taken away", name)
		}
	}
	if got := len(f.probe.handshaken()); got != 2 {
		t.Errorf("handshakes = %d, want one more for the host", got)
	}

	// Fixed: back at the next look after the interval, with no deploy.
	f.probe.certify(nil)
	c.advance(time.Minute + time.Second)
	for _, name := range []string{"orders", "catalog"} {
		expectState(t, f.mustReconcile(name), v1alpha1.ApiStateReady, "")
	}
}

// A Public API on HTTPS is not ready until its certificate has been seen: a
// host that cannot be reached waits and is looked at again soon.
func TestAPublicAPIOnHTTPSWaitsForTheCertificate(t *testing.T) {
	f, c := secureFixture(t)
	unreached := probe.CertificateResult{}
	f.probe.certify(&unreached)
	a := f.publicUntilReady("orders", onSecureHost(publicExposure("/orders")))
	expectState(t, a, v1alpha1.ApiStateWaiting, v1alpha1.ReasonWaitingForController)
	if !strings.Contains(a.Status.Reason.Message, "certificate") {
		t.Errorf("message = %q", a.Status.Reason.Message)
	}
	// Not reached is held only for a moment.
	f.probe.certify(nil)
	c.advance(5 * time.Second)
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")
}

// A Public API on HTTP is ready as it was, and nobody looks at a certificate.
func TestPublicAPIOnHTTPNeedsNoCertificate(t *testing.T) {
	f, _ := secureFixture(t)
	expectState(t, f.publicUntilReady("orders", publicExposure("/orders")), v1alpha1.ApiStateReady, "")
	if len(f.probe.handshaken()) != 0 {
		t.Error("a certificate was looked at for an HTTP host")
	}
}

// A request without a key that sees a certificate renews what is known of the
// host, so the APIs of the host that are Public are told at once.
func TestWhatARequestSawOfTheCertificateHoldsForThePublicAPIsOfTheHost(t *testing.T) {
	f, _ := secureFixture(t)
	f.publicUntilReady("open", onSecureHost(publicExposure("/open")))
	expectState(t, f.getAPI("open"), v1alpha1.ApiStateReady, "")
	f.probe.answer(probe.Result{Outcome: probe.Refused, Status: 401, Certificate: faults["wrong name"].fault})
	f.protectedUntilProbe("guarded", onSecureHost(protectedExposure("/guarded")))
	expectState(t, f.mustReconcile("guarded"), v1alpha1.ApiStateError, v1alpha1.ReasonCertificateInvalid)
	expectState(t, f.mustReconcile("open"), v1alpha1.ApiStateError, v1alpha1.ReasonCertificateInvalid)
	if got := len(f.probe.handshaken()); got != 1 {
		t.Errorf("handshakes = %d: what the request saw was enough", got)
	}
}

// A certificate that the Gateway cannot read is told from the status of the
// ListenerSet, before anything is probed, and nothing is taken away.
func TestAnUnreadableCertificateSecretIsTold(t *testing.T) {
	f, _ := secureFixture(t)
	f.probe.answer(refusal)
	expectState(t, f.protectedUntilProbe("orders", onSecureHost(protectedExposure("/orders"))), v1alpha1.ApiStateReady, "")

	ls := f.listenerSet(secureHost)
	ls.Status.Listeners = []gatewayv1.ListenerEntryStatus{{
		Name: "http",
		Conditions: []metav1.Condition{
			condition("ResolvedRefs", metav1.ConditionFalse, "InvalidCertificateRef", ls.Generation),
			condition("Accepted", metav1.ConditionTrue, "Accepted", ls.Generation),
		},
	}}
	if err := kube.Status().Update(t.Context(), ls); err != nil {
		t.Fatal(err)
	}
	a := f.mustReconcile("orders")
	expectState(t, a, v1alpha1.ApiStateError, v1alpha1.ReasonCertificateInvalid)
	if !strings.Contains(a.Status.Reason.Message, "Secret certificate") {
		t.Errorf("message = %q", a.Status.Reason.Message)
	}
	if !f.routeExists("orders") {
		t.Error("the route was taken away")
	}
	if _, ok := f.policy(policyOf("orders")); !ok {
		t.Error("the policy was taken away")
	}

	ls = f.listenerSet(secureHost)
	ls.Status.Listeners = nil
	if err := kube.Status().Update(t.Context(), ls); err != nil {
		t.Fatal(err)
	}
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")
}

// A change of the Secret in the configuration is written to the ListenerSet in
// place: the route and the policies stay, and so does the reservation.
func TestAnotherCertificateSecretIsWrittenInPlace(t *testing.T) {
	f, _ := secureFixture(t)
	f.probe.answer(refusal)
	expectState(t, f.protectedUntilProbe("orders", onSecureHost(protectedExposure("/orders"))), v1alpha1.ApiStateReady, "")
	route := f.route("orders")

	g := f.gateways.list[0]
	g.Hosts = append([]config.Host(nil), g.Hosts...)
	for i := range g.Hosts {
		if g.Hosts[i].Name == secureHost {
			g.Hosts[i].CertificateSecret = "renewed"
		}
	}
	f.gateways.replace(g)
	f.mustReconcile("orders")

	if got := f.listenerSet(secureHost).Spec.Listeners[0].TLS.CertificateRefs[0].Name; got != "renewed" {
		t.Errorf("certificate = %q", got)
	}
	if got := f.route("orders"); got.UID != route.UID {
		t.Error("the route was written again")
	}
	if _, ok := f.policy(policyOf("orders")); !ok {
		t.Error("the policy was taken away")
	}
	if _, ok := f.policy(f.reservationName(secureHost)); !ok {
		t.Error("the reservation was taken away")
	}
}

// An API that moves from an HTTP host to an HTTPS one is a change of host like
// any other: the new version is prepared beside the old one, which keeps
// answering until the new one is verified, certificate included.
func TestMovingToAnHTTPSHostKeepsTheOldAddressUntilTheCertificateIsGood(t *testing.T) {
	f, c := secureFixture(t)
	f.deployProtected("orders", protectedExposure("/orders"))
	f.moveTo("orders", atHost(secureHost))
	f.mustReconcile("orders")
	f.acceptListenerSet(secureHost)
	f.mustReconcile("orders")
	f.acceptPolicy(f.reservationName(secureHost))

	// The request without a key is refused, but the certificate of the new host
	// is expired: the new version is not verified, and the old one answers.
	f.probe.answer(probe.Result{Outcome: probe.Refused, Status: 401, Certificate: faults["expired"].fault})
	f.mustReconcile("orders")
	f.catchUp()
	a := f.mustReconcile("orders")
	expectState(t, a, v1alpha1.ApiStateError, v1alpha1.ReasonCertificateInvalid)
	if !f.routeExists("orders") || !f.spareExists("orders") || !f.listenerSetExists(apiHost) {
		t.Fatal("the old address was given back before the new one was verified")
	}
	if got := a.Status.PreviousAddress; got == nil || got.Host != apiHost {
		t.Errorf("previous address = %+v", got)
	}

	// Fixed: the new version is verified and the old one goes.
	f.probe.answer(refusal)
	c.advance(time.Minute + time.Second)
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")
	if f.listenerSetExists(apiHost) {
		t.Error("the old host is still held")
	}
	if got := f.listenerSet(secureHost).Spec.Listeners[0]; got.Protocol != gatewayv1.HTTPSProtocolType {
		t.Errorf("listener = %+v", got)
	}
	f.neverOpen("orders")
}
