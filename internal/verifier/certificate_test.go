// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package verifier

import (
	"log/slog"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/mattia33011/varcogateway/internal/certtest"
)

// A new certificate waits for the Gateways to be told of its authority, unless
// the one in use is of no use.
func TestANewCertificateWaits(t *testing.T) {
	root, start := certtest.NewAuthority(t, "varco"), time.Now()
	now := start
	c := NewCertificate(slog.New(slog.DiscardHandler))
	c.now = func() time.Time { return now }
	leaf := func(ends time.Duration) certtest.Leaf {
		return root.Issue(t, certtest.Options{Names: []string{served}, NotAfter: start.Add(ends)})
	}
	set := func(l certtest.Leaf) {
		t.Helper()
		if err := c.set(l.Chain, l.Key); err != nil {
			t.Fatal(err)
		}
	}
	expect := func(what string, l certtest.Leaf) {
		t.Helper()
		if got := c.get(); got == nil || !got.Leaf.Equal(l.Cert) {
			t.Errorf("%s: another certificate is in use", what)
		}
	}
	if c.Ready() {
		t.Error("ready without a certificate")
	}
	first, second, third, last := leaf(time.Hour), leaf(time.Hour), leaf(30*time.Minute), leaf(3*time.Hour)
	set(first)
	expect("the first is used at once", first)
	set(second)
	expect("the second waits", first)
	now = now.Add(SwitchAfter - time.Second)
	set(second) // seen again, it does not start to wait again
	expect("it still waits", first)
	now = now.Add(time.Second)
	expect("it has waited", second)
	if err := c.set([]byte("x"), []byte("y")); err == nil {
		t.Error("rubbish was taken")
	}
	expect("rubbish changes nothing", second)
	set(third)
	set(second)
	now = now.Add(time.Hour / 4)
	expect("a change that is undone", second)
	set(third)
	now = start.Add(time.Hour - time.Minute)
	set(last)
	expect("the third had its turn, and has expired", last)
}

func TestTheCertificateIsReadFromItsSecret(t *testing.T) {
	root := certtest.NewAuthority(t, "varco")
	client := fake.NewClientset()
	secrets := client.CoreV1().Secrets(namespace)
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "varco-verifier-tls", Namespace: namespace}}
	if _, err := secrets.Create(t.Context(), secret, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	c := NewCertificate(slog.New(slog.DiscardHandler))
	if err := c.Watch(t.Context(), client, namespace, secret.Name); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if c.Ready() {
		t.Error("an empty Secret is a certificate")
	}
	leaf := root.Issue(t, certtest.Options{Names: []string{served}})
	secret.Data = map[string][]byte{corev1.TLSCertKey: leaf.Chain, corev1.TLSPrivateKeyKey: leaf.Key}
	if _, err := secrets.Update(t.Context(), secret, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); !c.Ready(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the certificate was not read")
		}
	}
}
