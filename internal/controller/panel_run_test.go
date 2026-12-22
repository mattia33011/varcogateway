// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller_test

import (
	"testing"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/controller"
)

// What the running controller looks after is confirmed to the panel, until the
// Api is gone.
func TestRunConfirmsStatuses(t *testing.T) {
	f := newFixture(t)
	f.options.Confirmations = controller.NewConfirmations()
	confirmed := func() bool { return f.options.Confirmations.Confirmed(f.namespace, "orders") }
	f.api("orders", publicExposure("/orders"))
	if confirmed() {
		t.Fatal("confirmed before the controller runs")
	}
	start(t, restConfig, f.options)
	eventually(t, "the confirmation", confirmed)
	if err := kube.Delete(t.Context(), f.getAPI("orders")); err != nil {
		t.Fatal(err)
	}
	// The finalizer is removed once nothing of it is served any more.
	eventually(t, "the end of the confirmation", func() bool { return !confirmed() })
}

// The panel learns from the controller what it would refuse.
func TestRefusal(t *testing.T) {
	f := newFixture(t)
	if r := controller.Refusal(f.options, "orders", *publicExposure("/orders")); r != nil {
		t.Errorf("refused: %+v", r)
	}
	protected := *publicExposure("/orders")
	protected.Protection = v1alpha1.ProtectionProtected
	if r := controller.Refusal(f.options, "orders", protected); r == nil || r.Code != v1alpha1.ReasonCapabilityUnsupported {
		t.Errorf("protected: %+v", r)
	}
}
