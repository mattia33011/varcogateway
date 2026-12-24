// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller_test

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
	"sigs.k8s.io/yaml"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
)

// theirs creates a resource of someone else for the length of a test.
func theirs(t *testing.T, o client.Object) {
	t.Helper()
	if err := kube.Create(t.Context(), o); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := kube.Delete(context.Background(), o); client.IgnoreNotFound(err) != nil {
			t.Error(err)
		}
	})
}

func (f *fixture) grants() []gatewayv1.ReferenceGrant {
	f.t.Helper()
	var list gatewayv1.ReferenceGrantList
	if err := kube.List(f.t.Context(), &list, client.InNamespace(backendNamespace)); err != nil {
		f.t.Fatal(err)
	}
	return list.Items
}

// A backend in another namespace needs a ReferenceGrant. Without it nothing is
// written, the manifest to apply is given, and it is never applied by Varco.
func TestMissingReferenceGrant(t *testing.T) {
	f := newFixture(t)
	if err := kube.Create(t.Context(), &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: backendNamespace},
	}); client.IgnoreAlreadyExists(err) != nil {
		t.Fatal(err)
	}
	exposure := publicExposure("/orders")
	exposure.Backend.Service.Namespace = backendNamespace
	f.api("orders", exposure)
	a := f.mustReconcile("orders")
	expectState(t, a, v1alpha1.ApiStateError, v1alpha1.ReasonReferenceGrantMissing)
	if len(f.routes()) != 0 || len(f.listenerSets()) != 0 || len(f.grants()) != 0 {
		t.Fatal("something was written")
	}

	var grant gatewayv1.ReferenceGrant
	if err := yaml.UnmarshalStrict([]byte(a.Status.Reason.ReferenceGrantYAML), &grant); err != nil {
		t.Fatalf("manifest: %v\n%s", err, a.Status.Reason.ReferenceGrantYAML)
	}
	// Grants that do not cover the backend are not enough.
	other := grant.DeepCopy()
	other.Name = "other"
	other.Spec.To[0].Name = new(gatewayv1.ObjectName("another"))
	theirs(t, other)
	stranger := grant.DeepCopy()
	stranger.Name = "stranger"
	stranger.Spec.From[0].Namespace = "elsewhere"
	theirs(t, stranger)
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateError, v1alpha1.ReasonReferenceGrantMissing)

	applied := grant.DeepCopy()
	theirs(t, applied)
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateWaiting, v1alpha1.ReasonWaitingForController)
	f.acceptListenerSet(apiHost)
	f.mustReconcile("orders")
	f.routeStatus("orders", controllerName, goodRoute)
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")

	// The verdict of the Gateway carries the manifest too.
	f.routeStatus("orders", controllerName, verdict("ResolvedRefs", "RefNotPermitted"))
	a = f.mustReconcile("orders")
	expectState(t, a, v1alpha1.ApiStateError, v1alpha1.ReasonReferenceGrantMissing)
	if a.Status.Reason.ReferenceGrantYAML == "" || len(a.Status.Reason.Conditions) == 0 {
		t.Errorf("reason = %+v", a.Status.Reason)
	}

	// Taken back: ready does not survive, the resources do.
	f.routeStatus("orders", controllerName, goodRoute)
	if err := kube.Delete(t.Context(), applied); err != nil {
		t.Fatal(err)
	}
	route := f.route("orders")
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateError, v1alpha1.ReasonReferenceGrantMissing)
	f.expectUnchanged(route)
	if len(f.grants()) != 2 {
		t.Errorf("%d grants", len(f.grants()))
	}
	f.withdraw("orders")
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateWithdrawn, "")
}
