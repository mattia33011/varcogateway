// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/authority"
	"github.com/mattia33011/varcogateway/internal/certtest"
	"github.com/mattia33011/varcogateway/internal/controller"
)

const (
	verifierSecret  = "varco-verifier-tls" //nolint:gosec // the name of a Secret
	authoritySecret = "varco-ca"
	verifierTrust   = verifierName + "-ca"
)

// installVerifier makes what the chart makes, with a pod that answers encrypted.
func (f *fixture) installVerifier() {
	f.t.Helper()
	where := func(name string) metav1.ObjectMeta { return metav1.ObjectMeta{Namespace: f.namespace, Name: name} }
	slice := &discoveryv1.EndpointSlice{
		ObjectMeta: where(verifierName), AddressType: discoveryv1.AddressTypeIPv4,
		Ports:     []discoveryv1.EndpointPort{{Name: new(controller.SecurePort), Port: new(int32(9443))}},
		Endpoints: []discoveryv1.Endpoint{{Addresses: []string{"10.0.0.9"}, Conditions: discoveryv1.EndpointConditions{Ready: new(true)}}},
	}
	slice.Labels = map[string]string{discoveryv1.LabelServiceName: verifierName}
	service := &corev1.Service{ObjectMeta: where(verifierName), Spec: corev1.ServiceSpec{
		Ports: []corev1.ServicePort{{Name: "http", Port: 9090}, {Name: controller.SecurePort, Port: 9443}},
	}}
	for _, err := range []error{
		kube.Create(f.t.Context(), service), kube.Create(f.t.Context(), slice),
		kube.Create(f.t.Context(), &corev1.Secret{ObjectMeta: where(verifierSecret)}),
		kube.Create(f.t.Context(), &corev1.Secret{ObjectMeta: where(authoritySecret)}),
	} {
		if err != nil {
			f.t.Fatal(err)
		}
	}
}

func (f *fixture) secure(authority string) {
	f.options.Encryption = controller.NewEncryption(controller.Secured{
		Service: verifierName, Port: 9443, Certificate: verifierSecret, Authority: authority,
	})
	f.use(kube)
}

// encrypt is one look at the verifier.
func (f *fixture) encrypt() reconcile.Result {
	f.t.Helper()
	result, err := controller.NewEncryptionReconciler(kube, f.options).Reconcile(f.t.Context(),
		reconcile.Request{NamespacedName: types.NamespacedName{Namespace: f.namespace, Name: verifierName}})
	if err != nil {
		f.t.Fatal(err)
	}
	return result
}

func (f *fixture) pair(secret string) authority.Pair {
	f.t.Helper()
	var s corev1.Secret
	f.get(secret, &s)
	return authority.Pair{Certificate: s.Data["tls.crt"], Key: s.Data["tls.key"]}
}

func (f *fixture) trusted() []byte {
	f.t.Helper()
	var m corev1.ConfigMap
	f.get(verifierTrust, &m)
	return []byte(m.Data["ca.crt"])
}

func (f *fixture) tlsPolicy() *gatewayv1.BackendTLSPolicy {
	f.t.Helper()
	var p gatewayv1.BackendTLSPolicy
	f.get(verifierName, &p)
	return &p
}

func (f *fixture) remove(o client.Object) {
	f.t.Helper()
	if err := kube.Delete(f.t.Context(), o); err != nil {
		f.t.Fatal(err)
	}
}

// newBareEnvoyFixture has a verifier that nobody has looked at yet.
func newBareEnvoyFixture(t *testing.T) *fixture {
	f := newEnvoyFixture(t)
	f.secure(authoritySecret)
	var trust corev1.ConfigMap
	f.get(verifierTrust, &trust)
	f.remove(&trust)
	f.remove(f.tlsPolicy())
	for _, name := range []string{verifierSecret, authoritySecret} {
		var s corev1.Secret
		f.get(name, &s)
		s.Data = nil
		f.update(&s)
	}
	return f
}

func TestTheCallsToTheVerifierAreEncrypted(t *testing.T) {
	f := newBareEnvoyFixture(t)
	f.encrypt()
	host := verifierName + "." + f.namespace + ".svc"
	leaf, err := authority.Check(f.pair(verifierSecret), f.trusted(), host, time.Now())
	if err != nil {
		t.Fatalf("the certificate is not good for who trusts the ConfigMap: %v", err)
	}
	if left := time.Until(leaf.NotAfter); left < 60*24*time.Hour {
		t.Errorf("it lasts %s", left)
	}
	if bytes.Contains(f.trusted(), []byte("PRIVATE")) || bytes.Contains(f.pair(verifierSecret).Key, f.pair(authoritySecret).Key) {
		t.Error("the key of the authority is given away")
	}
	p := f.tlsPolicy()
	if len(p.Spec.TargetRefs) != 1 || string(p.Spec.TargetRefs[0].Name) != verifierName || *p.Spec.TargetRefs[0].SectionName != controller.SecurePort ||
		string(p.Spec.Validation.Hostname) != host || string(p.Spec.Validation.CACertificateRefs[0].Name) != verifierTrust {
		t.Errorf("policy = %+v", p.Spec)
	}
	if len(p.OwnerReferences) != 1 || p.OwnerReferences[0].Name != verifierName {
		t.Errorf("the policy outlives the verifier: %+v", p.OwnerReferences)
	}
	// Nothing to do, nothing written.
	before := []string{p.ResourceVersion, string(f.pair(verifierSecret).Certificate)}
	f.encrypt()
	if after := []string{f.tlsPolicy().ResourceVersion, string(f.pair(verifierSecret).Certificate)}; before[0] != after[0] || before[1] != after[1] {
		t.Error("the second look wrote again")
	}
}

// The certificate is renewed with nothing said to the Gateways; a new authority
// is told to them before a certificate of it is used, and the old one stays.
func TestRenewals(t *testing.T) {
	f := newBareEnvoyFixture(t)
	now := time.Now()
	f.options.Now = func() time.Time { return now }
	f.encrypt()
	first, trusted := f.pair(verifierSecret), f.trusted()

	now = now.Add(40 * 24 * time.Hour)
	f.encrypt()
	second := f.pair(verifierSecret)
	if bytes.Equal(first.Certificate, second.Certificate) || !bytes.Equal(trusted, f.trusted()) {
		t.Fatal("the certificate was not renewed, or the Gateways were told")
	}

	now = now.Add(authority.Life - authority.Renew)
	f.encrypt()
	host := verifierName + "." + f.namespace + ".svc"
	if _, err := authority.Check(f.pair(verifierSecret), f.trusted(), host, now); err != nil {
		t.Errorf("after the authority changed: %v", err)
	}
	if !bytes.Contains(f.trusted(), trusted) || bytes.Equal(f.trusted(), trusted) {
		t.Error("the old authority is not trusted beside the new one")
	}
	now = now.Add(59 * time.Minute)
	f.encrypt()
	if !bytes.Contains(f.trusted(), trusted) {
		t.Error("the old authority went too soon")
	}
	now = now.Add(2 * time.Minute)
	f.encrypt()
	if bytes.Contains(f.trusted(), trusted) {
		t.Error("the old authority is trusted for ever")
	}
}

// No resource that calls the verifier is written before the call is encrypted;
// what there was goes on, and a revoked Key does not wait.
func TestNothingCallsTheVerifierInClear(t *testing.T) {
	f := newBareEnvoyFixture(t)
	var slice discoveryv1.EndpointSlice
	f.get(verifierName, &slice)
	slice.Endpoints[0].Conditions.Ready = new(false)
	f.update(&slice)
	f.encrypt()
	f.api("orders", protectedExposure("/orders"))
	a := f.mustReconcile("orders")
	if a.Status.State != v1alpha1.ApiStateWaiting || !strings.Contains(a.Status.Reason.Message, "encrypted connection") {
		t.Errorf("status = %+v", a.Status)
	}
	if n := len(f.routes()) + len(f.listenerSets()); n != 0 {
		t.Errorf("%d resources written", n)
	}
	slice.Endpoints[0].Conditions.Ready = new(true)
	f.update(&slice)
	f.encrypt()
	if a := f.settle("orders"); a.Status.State != v1alpha1.ApiStateReady {
		t.Fatalf("status = %+v", a.Status)
	}
	// Once started, a verifier that is away is no reason to wait: after a restart too.
	slice.Endpoints[0].Conditions.Ready = new(false)
	f.update(&slice)
	f.secure(authoritySecret)
	f.encrypt()
	if a := f.mustReconcile("orders"); a.Status.State != v1alpha1.ApiStateReady {
		t.Errorf("status = %+v", a.Status)
	}
}

func (f *fixture) keysEncrypted(api string) metav1.Condition {
	f.t.Helper()
	c := meta.FindStatusCondition(f.mustReconcile(api).Status.Conditions, v1alpha1.ConditionKeysEncrypted)
	if c == nil {
		f.t.Fatal("no condition")
	}
	return *c
}

func TestAMissingPolicyIsMadeAgainAndTold(t *testing.T) {
	f := newEnvoyFixture(t)
	now := time.Now()
	f.options.Now = func() time.Time { return now }
	f.use(kube)
	f.api("orders", protectedExposure("/orders"))
	f.settle("orders")
	if c := f.keysEncrypted("orders"); c.Status != metav1.ConditionTrue || c.Reason != v1alpha1.ConditionReasonEncrypted {
		t.Errorf("condition = %+v", c)
	}

	f.remove(f.tlsPolicy())
	f.encrypt()
	f.tlsPolicy()
	if c := f.keysEncrypted("orders"); c.Reason != v1alpha1.ConditionReasonPolicyWasMissing || !strings.Contains(c.Message, "in clear") {
		t.Errorf("condition = %+v", c)
	}
	// It is still told by a Varco that was started again, and not for ever.
	f.secure(authoritySecret)
	f.encrypt()
	if c := f.keysEncrypted("orders"); c.Reason != v1alpha1.ConditionReasonPolicyWasMissing {
		t.Errorf("after a restart: %+v", c)
	}
	now = now.Add(8 * 24 * time.Hour)
	f.encrypt()
	if c := f.keysEncrypted("orders"); c.Reason != v1alpha1.ConditionReasonEncrypted {
		t.Errorf("after a week: %+v", c)
	}

	// Pointed elsewhere, it is as if it were missing.
	p := f.tlsPolicy()
	p.Spec.TargetRefs[0].SectionName = new(gatewayv1.SectionName("http"))
	f.update(p)
	f.encrypt()
	if c := f.keysEncrypted("orders"); c.Reason != v1alpha1.ConditionReasonPolicyWasMissing || *f.tlsPolicy().Spec.TargetRefs[0].SectionName != controller.SecurePort {
		t.Errorf("after it was changed: %+v", c)
	}
}

func TestAPolicyThatIsNotInEffectIsTold(t *testing.T) {
	f := newEnvoyFixture(t)
	f.api("orders", protectedExposure("/orders"))
	f.settle("orders")
	p := f.tlsPolicy()
	p.Status.Ancestors = []gatewayv1.PolicyAncestorStatus{{
		AncestorRef: gatewayv1.ParentReference{Name: gatewayName}, ControllerName: controllerName,
		Conditions: []metav1.Condition{{Type: "Accepted", Status: metav1.ConditionFalse, Reason: "NoValidCACertificate", Message: "no authority",
			ObservedGeneration: p.Generation, LastTransitionTime: metav1.Now()}},
	}}
	if err := kube.Status().Update(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	f.encrypt()
	if c := f.keysEncrypted("orders"); c.Status != metav1.ConditionFalse || !strings.Contains(c.Message, "no authority") {
		t.Errorf("refused by the Gateway: %+v", c)
	}

	// One of others that comes first by name, of the same second as that of Varco.
	theirs := p.DeepCopy()
	theirs.ObjectMeta = metav1.ObjectMeta{Namespace: f.namespace, Name: "a-policy"}
	if err := kube.Create(t.Context(), theirs); err != nil {
		t.Fatal(err)
	}
	f.remove(f.tlsPolicy())
	f.encrypt()
	if c := f.keysEncrypted("orders"); c.Reason != v1alpha1.ConditionReasonPolicyNotInPlace || !strings.Contains(c.Message, "a-policy") {
		t.Errorf("with one of others: %+v", c)
	}
}

// The Operator can give the certificate: Varco reads it, tells who to trust and
// says what is wrong with it, and writes no Secret.
func TestTheCertificateOfTheOperator(t *testing.T) {
	f := newBareEnvoyFixture(t)
	f.secure("")
	f.api("orders", protectedExposure("/orders"))
	f.encrypt()
	if a := f.mustReconcile("orders"); a.Status.State != v1alpha1.ApiStateWaiting || !strings.Contains(a.Status.Reason.Message, verifierSecret) {
		t.Errorf("without a certificate: %+v", a.Status)
	}
	host := verifierName + "." + f.namespace + ".svc"
	root, next := certtest.NewAuthority(t, "first"), certtest.NewAuthority(t, "second")
	give := func(a *certtest.Authority, o certtest.Options) {
		t.Helper()
		leaf := a.Issue(t, o)
		var s corev1.Secret
		f.get(verifierSecret, &s)
		s.Data = map[string][]byte{"tls.crt": leaf.Chain, "tls.key": leaf.Key, "ca.crt": a.PEM()}
		f.update(&s)
		f.encrypt()
	}
	give(root, certtest.Options{Names: []string{host}})
	if a := f.settle("orders"); a.Status.State != v1alpha1.ApiStateReady || !bytes.Equal(f.trusted(), root.PEM()) {
		t.Fatalf("status = %+v", a.Status)
	}
	give(next, certtest.Options{Names: []string{host}})
	if got := f.trusted(); !bytes.Contains(got, root.PEM()) || !bytes.Contains(got, next.PEM()) {
		t.Error("with another authority, both are to be trusted for a while")
	}
	for what, c := range map[string]struct {
		options certtest.Options
		reason  string
	}{
		"another name":    {certtest.Options{Names: []string{"x"}}, v1alpha1.ConditionReasonInvalid},
		"expired":         {certtest.Options{Names: []string{host}, NotAfter: time.Now().Add(-time.Minute)}, v1alpha1.ConditionReasonInvalid},
		"about to expire": {certtest.Options{Names: []string{host}, NotBefore: time.Now().Add(-24 * time.Hour), NotAfter: time.Now().Add(time.Hour)}, v1alpha1.ConditionReasonExpiringSoon},
	} {
		give(next, c.options)
		if got := f.keysEncrypted("orders"); got.Reason != c.reason || !strings.Contains(got.Message, verifierSecret) {
			t.Errorf("%s: %+v", what, got)
		}
	}
	if s := f.pair(authoritySecret); len(s.Certificate) != 0 {
		t.Error("Varco made an authority that nobody asked for")
	}
}

// The recorder answers only Varco: it finds in its Secret the authority of who may ask.
func TestAServiceThatAnswersOnlyVarco(t *testing.T) {
	f := newBareEnvoyFixture(t)
	now := time.Now()
	f.options.Now = func() time.Time { return now }
	service := controller.Secured{
		Service: verifierName, Port: 9443, Certificate: verifierSecret, Authority: authoritySecret, Sent: "Copies", Callers: true,
	}
	lost := 0
	use := func(s controller.Secured) {
		f.options.Encryption = controller.NewEncryption(s)
		f.options.Encryption.WhenLost(verifierName, func(context.Context) { lost++ })
		f.use(kube)
	}
	inPlace := func(s controller.Secured) bool {
		ok, err := s.InPlace(t.Context(), kube, f.namespace)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	callers := func() []byte {
		var secret corev1.Secret
		f.get(verifierSecret, &secret)
		return secret.Data["ca.crt"]
	}
	use(service)
	if inPlace(service) {
		t.Error("in place before anybody looked")
	}
	f.encrypt()
	now = now.Add(time.Minute)
	f.encrypt()
	if !inPlace(service) || !bytes.Equal(callers(), f.pair(authoritySecret).Certificate) || lost != 0 {
		t.Errorf("in place %v, lost %d, callers = %s", inPlace(service), lost, callers())
	}
	kept := f.pair(verifierSecret)

	// With another authority both are trusted for a while.
	var secret corev1.Secret
	f.get(authoritySecret, &secret)
	secret.Data = nil
	f.update(&secret)
	f.encrypt()
	if !bytes.Equal(callers(), f.trusted()) || bytes.Count(callers(), []byte("BEGIN")) != 2 || bytes.Equal(f.pair(verifierSecret).Certificate, kept.Certificate) {
		t.Errorf("callers = %s", callers())
	}
	kept = f.pair(verifierSecret)
	now = now.Add(2 * time.Hour)
	f.encrypt()
	f.encrypt()
	if bytes.Count(callers(), []byte("BEGIN")) != 1 || !bytes.Equal(f.pair(verifierSecret).Certificate, kept.Certificate) {
		t.Errorf("after a while: %s", callers())
	}

	f.remove(f.tlsPolicy())
	if inPlace(service) {
		t.Error("in place without the policy")
	}
	f.encrypt()
	if lost != 1 || !inPlace(service) {
		t.Errorf("lost %d, in place %v", lost, inPlace(service))
	}

	// For a Gateway that is told of the encryption elsewhere.
	f.remove(f.tlsPolicy())
	service.NoPolicy = true
	use(service)
	f.encrypt()
	var policies gatewayv1.BackendTLSPolicyList
	if err := kube.List(t.Context(), &policies, client.InNamespace(f.namespace)); err != nil || len(policies.Items) != 0 {
		t.Errorf("policies = %v, %v", policies.Items, err)
	}
	if lost != 1 || !inPlace(service) {
		t.Errorf("lost %d, in place %v", lost, inPlace(service))
	}
}

// refusing answers as an API server that gives no permission on a resource.
type refusing struct {
	http.RoundTripper
	resource string
}

func (r refusing) RoundTrip(req *http.Request) (*http.Response, error) {
	if !strings.Contains(req.URL.Path, "/"+r.resource) {
		return r.RoundTripper.RoundTrip(req)
	}
	return &http.Response{
		StatusCode: http.StatusForbidden, Request: req, Header: http.Header{"Content-Type": {"application/json"}},
		Body: io.NopCloser(strings.NewReader(`{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Forbidden","code":403}`)),
	}, nil
}

// The chart gives no permission on the BackendTLSPolicies where no service needs one: a
// recorder with agentgateway alone.
func TestACertificateWithoutPermissionOnThePolicies(t *testing.T) {
	f := newBareEnvoyFixture(t)
	f.options.Encryption = controller.NewEncryption(controller.Secured{
		Service: verifierName, Port: 9443, Certificate: verifierSecret, Authority: authoritySecret, Callers: true, NoPolicy: true,
	})
	limited := rest.CopyConfig(restConfig)
	limited.Wrap(func(next http.RoundTripper) http.RoundTripper { return refusing{next, "backendtlspolicies"} })
	start(t, limited, f.options)
	eventually(t, "the certificate", func() bool { return len(f.pair(verifierSecret).Certificate) > 0 })
}
