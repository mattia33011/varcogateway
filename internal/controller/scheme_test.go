// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller_test

import (
	"testing"

	corev1 "k8s.io/api/core/v1"

	"github.com/mattia33011/varcogateway/internal/controller"
)

// A Gateway that admits namespaces by label makes the controller list the
// Namespaces, so the scheme of the controller must know them. The tests of the
// controller once added the type themselves and hid its absence: the published
// 0.1.0-rc.1 could not deploy to such a Gateway.
func TestSchemeKnowsNamespaces(t *testing.T) {
	scheme, err := controller.Scheme()
	if err != nil {
		t.Fatal(err)
	}
	if !scheme.Recognizes(corev1.SchemeGroupVersion.WithKind("NamespaceList")) {
		t.Fatal("the scheme of the controller does not know NamespaceList")
	}
}
