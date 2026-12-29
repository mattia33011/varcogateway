// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/controller"
	"github.com/mattia33011/varcogateway/internal/probe"
)

func (f *fixture) expectCondition(name, kind string, status metav1.ConditionStatus, reason string) *metav1.Condition {
	f.t.Helper()
	c := meta.FindStatusCondition(f.getAPI(name).Status.Conditions, kind)
	if c == nil || c.Status != status || c.Reason != reason {
		f.t.Fatalf("%s of %s = %+v, want %s %s", kind, name, c, status, reason)
	}
	return c
}

func (f *fixture) service(name string) {
	f.t.Helper()
	if err := kube.Create(f.t.Context(), &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Namespace: f.namespace, Name: name},
		Spec:       corev1.ServiceSpec{Ports: []corev1.ServicePort{{Name: "http", Port: 8080}}},
	}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) endpoints(service string, ready bool) *discoveryv1.EndpointSlice {
	f.t.Helper()
	port := "http"
	s := &discoveryv1.EndpointSlice{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: f.namespace, Name: service + "-1", Labels: map[string]string{discoveryv1.LabelServiceName: service},
		},
		AddressType: discoveryv1.AddressTypeIPv4,
		Ports:       []discoveryv1.EndpointPort{{Name: &port}},
		Endpoints:   []discoveryv1.Endpoint{{Addresses: []string{"10.1.2.3"}, Conditions: discoveryv1.EndpointConditions{Ready: &ready}}},
	}
	if err := kube.Create(f.t.Context(), s); err != nil {
		f.t.Fatal(err)
	}
	return s
}

func (f *fixture) certificate(found probe.CertificateResult) {
	f.probe.mu.Lock()
	defer f.probe.mu.Unlock()
	f.probe.certificate = &found
}

// An API whose backend is down stays ready, and says it in a condition, which
// follows what is deployed and never the draft.
func TestTheBackendIsToldWithoutChangingTheState(t *testing.T) {
	f := newFixture(t)
	f.service("orders")
	slice := f.endpoints("orders", false)
	expectState(t, f.deploy("orders", publicExposure("/orders")), v1alpha1.ApiStateReady, "")
	down := f.expectCondition("orders", v1alpha1.ConditionBackendReady, metav1.ConditionFalse, v1alpha1.ConditionReasonNoReadyEndpoints)

	// Another round finds the same: since when it is down is kept, and nothing is
	// written.
	before := f.getAPI("orders").ResourceVersion
	f.mustReconcile("orders")
	if a := f.getAPI("orders"); a.ResourceVersion != before {
		t.Error("the same condition was written again")
	}

	// The draft names a Service that is not there: nothing of it is said.
	a := f.getAPI("orders")
	a.Spec.Draft.Backend.Service.Name = "elsewhere"
	f.update(a)
	f.mustReconcile("orders")
	again := f.expectCondition("orders", v1alpha1.ConditionBackendReady, metav1.ConditionFalse, v1alpha1.ConditionReasonNoReadyEndpoints)
	if !again.LastTransitionTime.Equal(&down.LastTransitionTime) {
		t.Error("the time it went down changed")
	}

	slice.Endpoints[0].Conditions.Ready = new(true)
	f.update(slice)
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")
	f.expectCondition("orders", v1alpha1.ConditionBackendReady, metav1.ConditionTrue, v1alpha1.ConditionReasonEndpointsReady)
}

func TestADraftHasNoConditions(t *testing.T) {
	f := newFixture(t)
	f.api("orders", nil)
	if got := f.mustReconcile("orders").Status; len(got.Conditions) != 0 || got.Certificate != nil {
		t.Errorf("status = %+v", got)
	}
}

func TestTheExpiryOfACertificateIsTold(t *testing.T) {
	f, clock := secureFixture(t)
	f.options.Now = clock.now
	f.use(kube)
	start := clock.now().Truncate(time.Second)
	life := probe.Validity{NotBefore: start.AddDate(0, 0, -77), NotAfter: start.AddDate(0, 0, 13)}
	f.certificate(probe.CertificateResult{Reached: true, Validity: life})

	expectState(t, f.publicUntilReady("orders", onSecureHost(publicExposure("/orders"))), v1alpha1.ApiStateReady, "")
	c := f.expectCondition("orders", v1alpha1.ConditionCertificateValid, metav1.ConditionTrue, v1alpha1.ConditionReasonExpiringSoon)
	if !strings.Contains(c.Message, "Secret certificate") || !strings.Contains(c.Message, life.NotAfter.UTC().Format("2006-01-02")) {
		t.Errorf("message = %q", c.Message)
	}
	dates := f.getAPI("orders").Status.Certificate
	if dates == nil || dates.Host != secureHost || !dates.NotAfter.Time.Equal(life.NotAfter) || !dates.NotBefore.Time.Equal(life.NotBefore) {
		t.Fatalf("dates = %+v", dates)
	}

	// The Gateway goes away: the dates stay, so that the warning does too.
	f.certificate(probe.CertificateResult{})
	clock.advance(2 * time.Minute)
	f.mustReconcile("orders")
	f.expectCondition("orders", v1alpha1.ConditionCertificateValid, metav1.ConditionUnknown, v1alpha1.ConditionReasonUnreachable)
	if got := f.getAPI("orders").Status.Certificate; got == nil || !got.NotAfter.Equal(&dates.NotAfter) {
		t.Errorf("dates = %+v", got)
	}

	// Renewed.
	life = probe.Validity{NotBefore: start, NotAfter: start.AddDate(0, 0, 90)}
	f.certificate(probe.CertificateResult{Reached: true, Validity: life})
	clock.advance(2 * time.Minute)
	f.mustReconcile("orders")
	f.expectCondition("orders", v1alpha1.ConditionCertificateValid, metav1.ConditionTrue, v1alpha1.ConditionReasonValid)
}

// The request without a key of a Protected API finds the dates too.
func TestTheCheckWithoutAKeyKeepsTheDates(t *testing.T) {
	f, clock := secureFixture(t)
	f.options.Now = clock.now
	f.use(kube)
	end := clock.now().Truncate(time.Second).AddDate(0, 2, 0)
	f.probe.answer(probe.Result{Outcome: probe.Refused, Status: 401, Validity: probe.Validity{NotBefore: clock.now(), NotAfter: end}})
	f.api("orders", onSecureHost(protectedExposure("/orders")))
	for range 6 {
		f.mustReconcile("orders")
		if len(f.listenerSets()) > 0 {
			f.acceptListenerSet(secureHost)
		}
		if f.routeExists("orders") {
			f.routeStatus("orders", controllerName, goodRoute)
		}
		f.acceptEveryPolicy()
	}
	if got := f.mustReconcile("orders").Status.Certificate; got == nil || !got.NotAfter.Time.Equal(end) {
		t.Errorf("dates = %+v", got)
	}
}

// expiringKey creates a Key that ends at a given time.
func (f *fixture) expiringKey(name, consumer, digit string, end time.Time) {
	f.t.Helper()
	k := &v1alpha1.Key{
		ObjectMeta: metav1.ObjectMeta{Namespace: f.namespace, Name: name, Finalizers: []string{controller.KeyFinalizer}},
		Spec: v1alpha1.KeySpec{
			ConsumerName: v1alpha1.ConsumerName(consumer), Hash: hash(digit), Prefix: "vk_" + digit, ExpiresAt: new(metav1.NewTime(end)),
		},
	}
	if err := kube.Create(f.t.Context(), k); err != nil {
		f.t.Fatal(err)
	}
}

// The controller says from when the use of a Key is known, and never touches the day
// that the verifier wrote.
func TestTheUseOfAKeyIsKnownOnlyIfEveryGatewayTellsIt(t *testing.T) {
	f := newAgentgatewayFixture(t)
	c := &clock{at: time.Date(2026, 12, 29, 23, 30, 0, 0, time.FixedZone("CET", 3600))}
	f.options.Now = c.now
	f.use(kube)
	f.consumer("shop")
	f.key("web", "shop", "a")
	f.deployProtected("orders", protectedExposure("/orders"))
	f.grant("orders", "shop")
	f.mustReconcile("orders")
	round := func() v1alpha1.KeyStatus {
		f.keyRound("web")
		var k v1alpha1.Key
		if err := kube.Get(t.Context(), client.ObjectKey{Namespace: f.namespace, Name: "web"}, &k); err != nil {
			t.Fatal(err)
		}
		return k.Status
	}
	if got := round(); got.UseKnownSince != "" || got.State != v1alpha1.KeyStateActive {
		t.Fatalf("without the verifier: %+v", got)
	}
	f.gateways.list[0].Capabilities.LastUse = true
	if got := round(); got.UseKnownSince != "2026-12-29" {
		t.Fatalf("with the verifier: %+v", got)
	}
	// As the verifier writes it.
	k := &v1alpha1.Key{ObjectMeta: metav1.ObjectMeta{Namespace: f.namespace, Name: "web"}}
	if err := kube.Status().Patch(t.Context(), k, client.RawPatch(types.MergePatchType, []byte(`{"status":{"lastUsedOn":"2027-01-02"}}`))); err != nil {
		t.Fatal(err)
	}
	c.advance(96 * time.Hour)
	if got := round(); got.UseKnownSince != "2026-12-29" || got.LastUsedOn != "2027-01-02" {
		t.Errorf("later: %+v", got)
	}
	// A Gateway that does not tell: the day stays, and is no longer the whole story.
	f.gateways.list[0].Capabilities.LastUse = false
	if got := round(); got.UseKnownSince != "" || got.LastUsedOn != "2027-01-02" {
		t.Errorf("a Gateway that does not tell: %+v", got)
	}
}

// A Key is taken from the Gateway when it expires, is called expired only once
// the Gateway no longer has it, and never comes back.
func TestAKeyExpires(t *testing.T) {
	f := newAgentgatewayFixture(t)
	c := &clock{at: time.Now().Truncate(time.Second)}
	f.options.Now = c.now
	f.use(kube)
	f.consumer("shop")
	f.expiringKey("short", "shop", "a", c.now().Add(time.Hour))
	f.key("long", "shop", "b")
	f.deployProtected("orders", protectedExposure("/orders"))
	f.grant("orders", "shop")
	f.mustReconcile("orders")

	got := hashesOf(t, f.keysData("orders"))
	slices.Sort(got)
	if !slices.Equal(got, []string{hash("a"), hash("b")}) {
		t.Fatalf("hashes = %v", got)
	}
	// The end goes with the hash, for when Varco is not there.
	ends := func(name string) string {
		var e struct{ Metadata map[string]string }
		if err := json.Unmarshal([]byte(f.keysData("orders")[name]), &e); err != nil {
			t.Fatal(err)
		}
		return e.Metadata["expiresAt"]
	}
	if ends("long") != "" || ends("short") != c.now().Add(time.Hour).UTC().Format(time.RFC3339) {
		t.Errorf("expiries = %q, %q", ends("long"), ends("short"))
	}
	// It is looked at again when it ends, not before.
	if res := f.keyRound("short"); f.keyState("short") != v1alpha1.KeyStateActive || res.RequeueAfter != time.Hour {
		t.Errorf("state = %s, again in %s", f.keyState("short"), res.RequeueAfter)
	}

	c.advance(time.Hour)
	f.keyRound("short")
	if got := f.keyState("short"); got != v1alpha1.KeyStateRevoking {
		t.Errorf("state while the Gateway still has it = %s", got)
	}
	f.mustReconcile("orders")
	if got := hashesOf(t, f.keysData("orders")); !slices.Equal(got, []string{hash("b")}) {
		t.Fatalf("hashes after the end = %v", got)
	}
	f.keyRound("short")
	if got := f.keyState("short"); got != v1alpha1.KeyStateExpired {
		t.Errorf("state = %s", got)
	}
	if res := f.keyRound("short"); res != (reconcile.Result{}) {
		t.Errorf("an expired Key is looked at again: %+v", res)
	}
	if err := kube.Get(t.Context(), client.ObjectKey{Namespace: f.namespace, Name: "short"}, &v1alpha1.Key{}); err != nil {
		t.Errorf("the expired Key must stay: %v", err)
	}
}
