// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

//go:build cluster

package main

import (
	"bytes"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/internal/authority"
	"github.com/mattia33011/varcogateway/internal/httpapi"
)

const (
	verifierSecret  = "varco-verifier-tls" //nolint:gosec // the name of a Secret
	authoritySecret = "varco-authority"
	verifierHost    = "varco-verifier.apim.svc"
)

func (e *e2e) pair(secret string) authority.Pair {
	e.t.Helper()
	var s corev1.Secret
	if err := e.kube.Get(e.t.Context(), client.ObjectKey{Namespace: e2eNamespace, Name: secret}, &s); err != nil {
		e.t.Fatal(err)
	}
	return authority.Pair{Certificate: s.Data["tls.crt"], Key: s.Data["tls.key"]}
}

// fill writes a certificate in a Secret, or empties it as the chart makes it.
func (e *e2e) fill(secret string, p authority.Pair) {
	e.t.Helper()
	var s corev1.Secret
	if err := e.kube.Get(e.t.Context(), client.ObjectKey{Namespace: e2eNamespace, Name: secret}, &s); err != nil {
		e.t.Fatal(err)
	}
	s.Data = map[string][]byte{"tls.crt": p.Certificate, "tls.key": p.Key}
	if len(p.Certificate) == 0 {
		s.Data = nil
	}
	if err := e.kube.Update(e.t.Context(), &s); err != nil {
		e.t.Fatal(err)
	}
}

// replaceVerifiers starts them again, one after the other: the proxies open new
// connections, and look at the certificate.
func (e *e2e) replaceVerifiers() {
	e.t.Helper()
	old := e.readyVerifiers()
	e.patch(schema.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"}, "varco-verifier",
		fmt.Sprintf(`{"spec":{"template":{"metadata":{"annotations":{"e2e":"%d"}}}}}`, time.Now().UnixNano()))
	e.eventually("two new verifiers", func() (bool, string) {
		now := e.readyVerifiers()
		kept := slices.ContainsFunc(now, func(p corev1.Pod) bool {
			return slices.ContainsFunc(old, func(o corev1.Pod) bool { return o.Name == p.Name })
		})
		return len(now) == 2 && !kept, fmt.Sprintf("%d ready, old ones among them: %v", len(now), kept)
	})
	// Those that stop go on for 10 seconds.
	time.Sleep(12 * time.Second)
}

// The BackendTLSPolicy is deleted, and then the authority and the certificate are
// replaced, under a Protected API that is called all the time.
func TestTheKeysAreEncryptedOnEnvoyGateway(t *testing.T) {
	e, before := newEnvoyE2E(t)
	e.deploy("orders", "protected", "/orders")
	e.awaitReady("orders")
	key := e.createKey("/api/v1/apis/orders/keys", `{"name":"web-shop"}`)
	e.awaitStatus("/orders", key.Value, http.StatusOK)
	during := func(name string, act func()) []stretch {
		n, k := e.watch(name+" without key", e2eHost, "/orders", ""), e.watch(name+" with key", e2eHost, "/orders", key.Value)
		time.Sleep(time.Second)
		act()
		time.Sleep(3 * time.Second)
		without, with := n.stop(), k.stop()
		t.Logf("%s: without a key %d (%s); with a key %d (%s)", name, total(without), summary(without), total(with), summary(with))
		never(t, name+" without key", without, http.StatusOK)
		return with
	}
	policy := func() (*gatewayv1.BackendTLSPolicy, error) {
		var p gatewayv1.BackendTLSPolicy
		return &p, e.kube.Get(t.Context(), client.ObjectKey{Namespace: e2eNamespace, Name: "varco-verifier"}, &p)
	}

	e.step("the gateway accepts the policy, and nothing is said", func() {
		e.eventually("the policy to be accepted", func() (bool, string) {
			p, err := policy()
			return err == nil && slices.ContainsFunc(p.Status.Ancestors, func(a gatewayv1.PolicyAncestorStatus) bool {
				return slices.ContainsFunc(a.Conditions, func(c metav1.Condition) bool { return c.Type == "Accepted" && c.Status == metav1.ConditionTrue })
			}), fmt.Sprintf("%v %+v", err, p.Status)
		})
		if a := e.api("orders"); a.KeyEncryption != nil && a.KeyEncryption.Problem != httpapi.KeyEncryptionProblemPolicyWasMissing {
			t.Errorf("the panel says: %+v", *a.KeyEncryption)
		}
	})
	e.step("the authority and the certificate change with no request refused", func() {
		old := e.pair(verifierSecret)
		with := during("another authority", func() {
			e.fill(authoritySecret, authority.Pair{})
			e.eventually("another certificate", func() (bool, string) {
				p := e.pair(verifierSecret)
				return !bytes.Equal(p.Certificate, old.Certificate), "the same"
			})
			// Past the time the verifiers wait before they use it.
			time.Sleep(125 * time.Second)
			e.replaceVerifiers()
		})
		if got := countOf(with, http.StatusOK); got != total(with) {
			t.Errorf("%d of %d requests with a key were not answered: %s", total(with)-got, total(with), summary(with))
		}
	})
	e.step("a policy that is deleted is made again at once, and the panel says so", func() {
		p, err := policy()
		if err != nil {
			t.Fatal(err)
		}
		with := during("the policy deleted", func() {
			start := time.Now()
			if err := e.kube.Delete(t.Context(), p); err != nil {
				t.Fatal(err)
			}
			e.eventually("another policy", func() (bool, string) {
				again, err := policy()
				return err == nil && again.UID != p.UID, fmt.Sprint(err)
			})
			t.Logf("made again %s after", time.Since(start).Round(time.Millisecond))
			time.Sleep(3 * time.Second)
		})
		if n := len(with); n == 0 || with[n-1].status != http.StatusOK {
			t.Errorf("a valid key is still refused: %s", summary(with))
		}
		e.eventually("the panel to say it", func() (bool, string) {
			a := e.api("orders")
			return a.KeyEncryption != nil && a.KeyEncryption.Problem == httpapi.KeyEncryptionProblemPolicyWasMissing, fmt.Sprintf("%+v", a.KeyEncryption)
		})
		t.Logf("the panel says: %s", e.api("orders").KeyEncryption.Message)
	})
	e.leave(before, []string{"orders"}, []string{"web-shop"})
}

// A certificate that is not good closes the Protected APIs and opens none. Varco,
// which would replace it, is stopped: as if it had been off past the expiry.
func TestABadCertificateOnEnvoyGateway(t *testing.T) {
	e, before := newEnvoyE2E(t)
	e.deploy("orders", "protected", "/orders")
	e.awaitReady("orders")
	key := e.createKey("/api/v1/apis/orders/keys", `{"name":"web-shop"}`)
	e.awaitStatus("/orders", key.Value, http.StatusOK)
	e.i.stop()

	own, err := authority.Load(e.pair(authoritySecret), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	other, err := authority.New(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		by   *authority.Authority
		at   time.Time
		host string
	}{
		{"for another name", own, time.Now(), "varco-verifier.elsewhere.svc"},
		{"of another authority", other, time.Now(), verifierHost},
		// Last, because Varco replaces it with no wait.
		{"expired", own, time.Now().Add(-authority.CertificateLife - 2*time.Hour), verifierHost},
	} {
		e.step("a certificate "+c.name, func() {
			bad, err := c.by.Issue(c.at, c.host)
			if err != nil {
				t.Fatal(err)
			}
			n := e.watch(c.name+" without key", e2eHost, "/orders", "")
			defer func() { never(t, c.name+" without key", n.stop(), http.StatusOK) }()
			e.fill(verifierSecret, bad)
			e.replaceVerifiers()
			// Each is refused only when the proxy gives up, up to 3 seconds later.
			var asking sync.WaitGroup
			for i := range 40 {
				value := []string{key.Value, ""}[i%2]
				asking.Go(func() {
					if status, _ := e.request("/orders", value); status != http.StatusServiceUnavailable {
						t.Errorf("answered %d, with a key: %v", status, value != "")
					}
				})
			}
			asking.Wait()
		})
	}
	e.step("Varco comes back, and so do the APIs", func() {
		again, _ := newEnvoyE2E(t)
		start := time.Now()
		again.awaitStatus("/orders", key.Value, http.StatusOK)
		t.Logf("a valid key is let in %s after", time.Since(start).Round(100*time.Millisecond))
		again.awaitReady("orders")
		if a := again.api("orders"); a.KeyEncryption != nil && !strings.Contains(string(a.KeyEncryption.Problem), "WasMissing") {
			t.Errorf("the panel says: %+v", *a.KeyEncryption)
		}
		again.leave(before, []string{"orders"}, []string{"web-shop"})
	})
}
