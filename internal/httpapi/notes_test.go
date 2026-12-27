// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"net/http"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
)

func condition(kind string, status metav1.ConditionStatus, reason string, ago time.Duration) metav1.Condition {
	return metav1.Condition{
		Type: kind, Status: status, Reason: reason, Message: "Seen.", LastTransitionTime: metav1.NewTime(time.Now().Add(-ago)),
	}
}

func TestBackendDown(t *testing.T) {
	p := newPanel(t)
	e := p.exposure("/orders", v1alpha1.ProtectionPublic)
	p.api("orders", v1alpha1.ApiSpec{Draft: *e, Deployed: e})
	see := func(status metav1.ConditionStatus, reason string, ago time.Duration) {
		p.observe("orders", v1alpha1.ApiStatus{State: v1alpha1.ApiStateReady, Conditions: []metav1.Condition{
			condition(v1alpha1.ConditionBackendReady, status, reason, ago),
		}})
	}

	see(metav1.ConditionFalse, v1alpha1.ConditionReasonNoReadyEndpoints, 5*time.Minute)
	got := p.list()[0]
	if d := got.BackendDown; d == nil || d.Service != "orders" || d.Namespace != p.allowed || d.Port != 8080 || d.Missing {
		t.Errorf("summary = %+v", got)
	}
	if p.get("orders").BackendDown == nil {
		t.Error("not told by the API")
	}
	see(metav1.ConditionFalse, v1alpha1.ConditionReasonServiceNotFound, 5*time.Minute)
	if d := p.get("orders").BackendDown; d == nil || !d.Missing {
		t.Errorf("down = %+v", d)
	}
	// What the controller does not confirm may be old.
	p.controller.stopped.Store(true)
	if d := p.get("orders").BackendDown; d != nil {
		t.Errorf("down = %+v", d)
	}
	p.controller.stopped.Store(false)
	// A quick restart is not told, nor what was not looked at.
	see(metav1.ConditionFalse, v1alpha1.ConditionReasonNoReadyEndpoints, 10*time.Second)
	if d := p.get("orders").BackendDown; d != nil {
		t.Errorf("down = %+v", d)
	}
	see(metav1.ConditionUnknown, v1alpha1.ConditionReasonNotChecked, time.Hour)
	if d := p.get("orders").BackendDown; d != nil {
		t.Errorf("down = %+v", d)
	}
}

func TestKeyEncryption(t *testing.T) {
	p := newPanel(t)
	e := p.exposure("/orders", v1alpha1.ProtectionProtected)
	p.api("orders", v1alpha1.ApiSpec{Draft: *e, Deployed: e})
	see := func(reason string) *KeyEncryption {
		p.observe("orders", v1alpha1.ApiStatus{State: v1alpha1.ApiStateReady, Conditions: []metav1.Condition{
			condition(v1alpha1.ConditionKeysEncrypted, metav1.ConditionTrue, reason, time.Minute),
		}})
		return p.get("orders").KeyEncryption
	}
	if k := see(v1alpha1.ConditionReasonEncrypted); k != nil {
		t.Errorf("nothing is wrong: %+v", k)
	}
	for reason, want := range map[string]KeyEncryptionProblem{
		v1alpha1.ConditionReasonPolicyWasMissing: KeyEncryptionProblemPolicyWasMissing,
		v1alpha1.ConditionReasonPolicyNotInPlace: KeyEncryptionProblemPolicyNotInPlace,
		v1alpha1.ConditionReasonInvalid:          KeyEncryptionProblemCertificateInvalid,
		v1alpha1.ConditionReasonExpiringSoon:     KeyEncryptionProblemCertificateExpiring,
	} {
		if k := see(reason); k == nil || k.Problem != want || k.Message != "Seen." {
			t.Errorf("%s: %+v", reason, k)
		}
	}
	p.controller.stopped.Store(true)
	if k := p.get("orders").KeyEncryption; k != nil {
		t.Errorf("what is not confirmed is told: %+v", k)
	}
}

func TestCertificateExpiring(t *testing.T) {
	p := newPanel(t)
	e := p.exposure("/orders", v1alpha1.ProtectionPublic)
	e.Address.Host = "secure.example.test"
	p.api("orders", v1alpha1.ApiSpec{Draft: *e, Deployed: e})
	see := func(ends time.Duration, conditions ...metav1.Condition) *CertificateExpiring {
		p.observe("orders", v1alpha1.ApiStatus{
			State: v1alpha1.ApiStateReady, Conditions: conditions,
			Certificate: &v1alpha1.CertificateDates{
				Host: "secure.example.test", NotBefore: metav1.NewTime(time.Now().Add(-80 * day)), NotAfter: metav1.NewTime(time.Now().Add(ends)),
			},
		})
		return p.get("orders").CertificateExpiring
	}
	if got := see(40 * day); got != nil {
		t.Errorf("too early: %+v", got)
	}
	if got := see(10 * day); got == nil || got.Secret != "certificate" || got.SecretNamespace != p.namespace ||
		got.Host != "secure.example.test" || got.LastCheckedAt != nil {
		t.Errorf("expiring = %+v", got)
	}
	if p.list()[0].CertificateExpiring == nil {
		t.Error("not told in the list")
	}
	if got := see(10*day, condition(v1alpha1.ConditionCertificateValid, metav1.ConditionUnknown, v1alpha1.ConditionReasonUnreachable, time.Hour)); got == nil || got.LastCheckedAt == nil {
		t.Errorf("expiring = %+v", got)
	}
	// Expired: the API is in error, which says it better.
	if got := see(-time.Hour); got != nil {
		t.Errorf("expired: %+v", got)
	}

	// The next API of that host hears of it before it is deployed, one of
	// another host does not.
	see(10 * day)
	next := p.exposure("/next", v1alpha1.ProtectionPublic)
	next.Address.Host = "secure.example.test"
	p.api("next", v1alpha1.ApiSpec{Draft: *next})
	p.api("other", v1alpha1.ApiSpec{Draft: *p.exposure("/other", v1alpha1.ProtectionPublic)})
	var notes DeployNotes
	p.call("GET", "/apis/next/deploy-notes", "", http.StatusOK, &notes)
	if notes.CertificateExpiring == nil || notes.CertificateExpiring.Host != "secure.example.test" {
		t.Errorf("notes = %+v", notes)
	}
	notes = DeployNotes{}
	p.call("GET", "/apis/other/deploy-notes", "", http.StatusOK, &notes)
	if notes.CertificateExpiring != nil {
		t.Errorf("notes = %+v", notes)
	}
}

func TestDeployNotesLookAtTheBackendNow(t *testing.T) {
	p := newPanel(t)
	p.api("orders", v1alpha1.ApiSpec{Draft: *p.exposure("/orders", v1alpha1.ProtectionPublic)})
	notes := func() DeployNotes {
		var out DeployNotes
		p.call("GET", "/apis/orders/deploy-notes", "", http.StatusOK, &out)
		return out
	}
	// A Service that does not exist is a reason not to deploy: not told here too.
	if n := notes(); n.BackendDown != nil {
		t.Errorf("notes = %+v", n.BackendDown)
	}
	p.backend(corev1.ServicePort{Name: "http", Port: 8080})
	if n := notes(); n.BackendDown == nil || n.BackendDown.Service != "orders" {
		t.Errorf("notes = %+v", n)
	}
	p.create(&discoveryv1.EndpointSlice{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: p.allowed, Name: "orders-1", Labels: map[string]string{discoveryv1.LabelServiceName: "orders"},
		},
		AddressType: discoveryv1.AddressTypeIPv4,
		Endpoints: []discoveryv1.Endpoint{{
			Addresses: []string{"10.1.2.3"}, Conditions: discoveryv1.EndpointConditions{Ready: new(true)},
		}},
		Ports: []discoveryv1.EndpointPort{{Name: new("http"), Port: new(int32(8080))}},
	})
	if n := notes(); n.BackendDown != nil {
		t.Errorf("notes = %+v", n.BackendDown)
	}
}
