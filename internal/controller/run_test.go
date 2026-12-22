// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller_test

import (
	"context"
	"testing"
	"time"

	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/controller"
)

// start runs the controller until the test ends.
func start(t *testing.T, cluster *rest.Config, o controller.Options) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		controller.Run(ctx, cluster, o, 100*time.Millisecond)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(40 * time.Second):
			t.Error("the controller did not stop")
		}
	})
}

// eventually waits much less than the resync period: what it sees happened
// because something was watched.
func eventually(t *testing.T, what string, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !done() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// The running controller reacts to the Apis, to the resources it generated and
// to the Gateways.
func TestRun(t *testing.T) {
	f := newFixture(t)
	available := f.gateways.list[0]
	f.gateways.list[0].Available = false
	start(t, restConfig, f.options)
	f.api("orders", publicExposure("/orders"))

	state := func(want v1alpha1.ApiState) func() bool {
		return func() bool {
			a := f.getAPI("orders")
			return a.Status.State == want && a.Status.ObservedGeneration == a.Generation
		}
	}
	eventually(t, "the error of the unavailable Gateway", state(v1alpha1.ApiStateError))

	f.gateways.replace(available)
	exists := func(o client.Object, name string) func() bool {
		return func() bool {
			return kube.Get(t.Context(), client.ObjectKey{Namespace: f.namespace, Name: name}, o) == nil
		}
	}
	ls := controller.ListenerSetName(gatewayNamespace, gatewayName, apiHost)
	eventually(t, "the ListenerSet", exists(&gatewayv1.ListenerSet{}, ls))
	f.acceptListenerSet(apiHost)
	eventually(t, "the route", exists(&gatewayv1.HTTPRoute{}, controller.RouteName("orders")))
	f.routeStatus("orders", controllerName, goodRoute)
	eventually(t, "ready", state(v1alpha1.ApiStateReady))

	before := f.route("orders").UID
	if err := kube.Delete(t.Context(), f.route("orders")); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the route again", func() bool {
		var r gatewayv1.HTTPRoute
		return exists(&r, controller.RouteName("orders"))() && r.UID != before
	})
}

// A cluster that cannot be reached delays the controller and nothing else, and
// stopping it is prompt.
func TestRunWithoutACluster(t *testing.T) {
	f := newFixture(t)
	for name, cluster := range map[string]*rest.Config{
		"unreachable":            {Host: "http://127.0.0.1:1"},
		"unusable configuration": {Host: "://"},
	} {
		t.Run(name, func(t *testing.T) {
			start(t, cluster, f.options)
			time.Sleep(500 * time.Millisecond)
		})
	}
}
