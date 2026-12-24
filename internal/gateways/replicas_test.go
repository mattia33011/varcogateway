// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package gateways_test

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/internal/driver"
	"github.com/mattia33011/varcogateway/internal/driver/core"
)

// counting is a driver whose limits are counted by each replica.
type counting struct{ driver.Driver }

func (counting) Capabilities() driver.Capabilities {
	return driver.Capabilities{RateLimitPerReplica: true}
}

func endpointSlice(ns, name, gateway string, family discoveryv1.AddressType, endpoints ...discoveryv1.Endpoint) *discoveryv1.EndpointSlice {
	return &discoveryv1.EndpointSlice{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: ns, Name: name, Labels: map[string]string{gatewayv1.GatewayNameLabelKey: gateway},
		},
		AddressType: family, Endpoints: endpoints,
	}
}

func proxy(address, pod string, ready *bool) discoveryv1.Endpoint {
	e := discoveryv1.Endpoint{Addresses: []string{address}, Conditions: discoveryv1.EndpointConditions{Ready: ready}}
	if pod != "" {
		e.TargetRef = &corev1.ObjectReference{Kind: "Pod", Name: pod}
	}
	return e
}

func TestReplicas(t *testing.T) {
	createClass(t, kube, "counted", metav1.ConditionTrue)
	createGateway(t, kube, varcoNamespace, "counted", "counted", from(gatewayv1.NamespacesFromSame), metav1.ConditionTrue)
	classes := configured("counted", "counting", varcoNamespace, "counted")
	drivers := map[string]driver.Driver{"counting": counting{core.New()}}
	checker := newChecker(connect(t, restConfig), classes, drivers)
	expect := func(what string, want int) {
		t.Helper()
		checker.Check(t.Context())
		if g := only(t, checker); !g.Available || g.Replicas != want {
			t.Errorf("%s: available %v, replicas %d, want %d", what, g.Available, g.Replicas, want)
		}
	}

	expect("no EndpointSlice", 0)
	create(t, kube, endpointSlice(varcoNamespace, "counted-v4", "counted", discoveryv1.AddressTypeIPv4,
		proxy("10.0.0.1", "a", new(true)), proxy("10.0.0.2", "b", nil), proxy("10.0.0.3", "c", new(false)),
		proxy("10.0.0.4", "", new(true))))
	// The same proxy on its other address, one of another Gateway, and one of
	// a Gateway with the same name elsewhere.
	create(t, kube, endpointSlice(varcoNamespace, "counted-v6", "counted", discoveryv1.AddressTypeIPv6,
		proxy("fd00::1", "a", new(true))))
	create(t, kube, endpointSlice(varcoNamespace, "other", "other", discoveryv1.AddressTypeIPv4, proxy("10.0.0.5", "d", nil)))
	create(t, kube, endpointSlice(otherNamespace, "counted-v4", "counted", discoveryv1.AddressTypeIPv4, proxy("10.0.0.6", "e", nil)))
	expect("two pods and an address", 3)

	// It is not counted when no limit depends on it.
	plain := newChecker(connect(t, restConfig), configured("counted", "core", varcoNamespace, "counted"),
		map[string]driver.Driver{"core": core.New()})
	plain.Check(t.Context())
	if g := only(t, plain); !g.Available || g.Replicas != 0 {
		t.Errorf("without limits per replica: available %v, replicas %d", g.Available, g.Replicas)
	}
}
