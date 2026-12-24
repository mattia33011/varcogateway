// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller_test

import (
	"testing"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
)

// Of two APIs waiting for the same address the later is in error at once, and
// stays so whoever is looked at first.
func TestLaterAPIConflicts(t *testing.T) {
	f := newFixture(t)
	// Created in the order opposite to that of their deploys.
	f.api("second", nil)
	f.api("first", publicExposure("/orders"))
	expectState(t, f.mustReconcile("first"), v1alpha1.ApiStateWaiting, v1alpha1.ReasonWaitingForController)
	second := f.getAPI("second")
	second.Spec.Deployed = publicExposure("/orders")
	f.update(second)
	expectState(t, f.mustReconcile("second"), v1alpha1.ApiStateError, v1alpha1.ReasonAddressConflict)

	f.acceptListenerSet(apiHost)
	// A restart changes nothing.
	f.use(kube)
	expectState(t, f.mustReconcile("second"), v1alpha1.ApiStateError, v1alpha1.ReasonAddressConflict)
	if f.routeExists("second") {
		t.Fatal("the later API took the address")
	}
	f.mustReconcile("first")
	f.routeStatus("first", controllerName, goodRoute)
	expectState(t, f.mustReconcile("first"), v1alpha1.ApiStateReady, "")
	expectState(t, f.mustReconcile("second"), v1alpha1.ApiStateError, v1alpha1.ReasonAddressConflict)

	// Once the address is free the other, still deployed on it, gets it.
	f.withdraw("first")
	expectState(t, f.mustReconcile("first"), v1alpha1.ApiStateWithdrawn, "")
	expectState(t, f.mustReconcile("second"), v1alpha1.ApiStateWaiting, v1alpha1.ReasonWaitingForController)
	f.route("second")
}

// An API that cannot take the address does not keep it from the next.
func TestFailedAPIStepsAside(t *testing.T) {
	f := newFixture(t)
	a := f.api("first", publicExposure("/orders"))
	f.mustReconcile("first")
	a = f.getAPI(a.Name)
	a.Spec.Deployed.Backend.Service.Namespace = "kube-system"
	f.update(a)
	expectState(t, f.mustReconcile("first"), v1alpha1.ApiStateError, v1alpha1.ReasonBackendNamespaceNotAllowed)
	f.api("second", publicExposure("/orders"))
	f.mustReconcile("second")
	f.acceptListenerSet(apiHost)
	f.mustReconcile("second")
	f.route("second")
}
