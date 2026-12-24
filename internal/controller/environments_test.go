// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller_test

import (
	"maps"
	"slices"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/controller"
)

func (f *fixture) keyOf(environment, name, consumer, digit string) {
	f.t.Helper()
	k := &v1alpha1.Key{
		ObjectMeta: metav1.ObjectMeta{Namespace: f.namespace, Name: name, Finalizers: []string{controller.KeyFinalizer}},
		Spec: v1alpha1.KeySpec{
			ConsumerName: v1alpha1.ConsumerName(consumer), Hash: hash(digit), Prefix: "vk_" + digit,
			Environment: v1alpha1.EnvironmentName(environment),
		},
	}
	if err := kube.Create(f.t.Context(), k); err != nil {
		f.t.Fatal(err)
	}
}

// opens returns which Keys, by the digit of their hash, a route is given.
func (f *fixture) opens(configMap string) string {
	f.t.Helper()
	o, ok := f.object(configMapGVK, configMap)
	if !ok {
		f.t.Fatalf("%s is not there", configMap)
	}
	data, _ := o.Object["data"].(map[string]any)
	var found []string
	for _, value := range slices.Collect(maps.Values(data)) {
		text, _ := value.(string)
		for _, digit := range []string{"a", "b", "c"} {
			if strings.Contains(text, strings.Repeat(digit, 64)) {
				found = append(found, digit)
			}
		}
	}
	slices.Sort(found)
	return strings.Join(found, "")
}

// While an API moves to a Gateway of another environment both routes answer, and
// neither is ever given a Key of the other environment.
func TestAKeyOpensOnlyItsEnvironment(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.gateways.list[0].Environment = "staging"
	name := "production-" + f.namespace
	if err := kube.Create(t.Context(), &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{Namespace: gatewayNamespace, Name: name}, Spec: plainGateway(),
	}); err != nil {
		t.Fatal(err)
	}
	production := f.gateways.list[0]
	production.Name, production.Environment = name, "production"
	f.gateways.list = append(f.gateways.list, production)
	f.consumer("shop")
	f.keyOf("staging", "staging-key", "shop", "a")
	f.keyOf("production", "production-key", "shop", "b")
	f.keyOf("", "every-key", "shop", "c")
	f.keyOf("moon", "moon-key", "shop", "d")

	f.deployProtected("orders", protectedExposure("/orders"))
	f.grant("orders", "shop")
	f.mustReconcile("orders")
	if got := f.opens(keysOf("orders")); got != "ac" {
		t.Errorf("staging opens to %q", got)
	}

	f.moveTo("orders", func(e *v1alpha1.Exposure) { e.Address.Gateway.Name = name })
	// The host is prepared on the new Gateway; its route is not accepted, so
	// both stay.
	for i := 0; i < 6 && !f.spareExists("orders"); i++ {
		f.mustReconcile("orders")
		for _, ls := range f.listenerSets() {
			ls.Status.Conditions = goodListenerSet(ls.Generation)
			if err := kube.Status().Update(t.Context(), &ls); err != nil {
				t.Fatal(err)
			}
		}
		f.acceptEveryPolicy()
	}
	f.mustReconcile("orders")
	if got := f.opens(keysOf("orders")); got != "ac" {
		t.Errorf("staging opens to %q while the API moves", got)
	}
	if got := f.opens(spareKeysOf("orders")); got != "bc" {
		t.Errorf("production opens to %q", got)
	}

	// A Key of an environment that is not there is no silent success.
	keys := controller.NewKeyReconciler(kube, f.options)
	if _, err := keys.Reconcile(t.Context(), reconcile.Request{
		NamespacedName: client.ObjectKey{Namespace: f.namespace, Name: "moon-key"},
	}); err != nil {
		t.Fatal(err)
	}
	var moon v1alpha1.Key
	f.get("moon-key", &moon)
	if moon.Status.State != v1alpha1.KeyStateError || moon.Status.Reason == nil {
		t.Errorf("status = %+v", moon.Status)
	}
}
