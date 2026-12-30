// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/config"
	"github.com/mattia33011/varcogateway/internal/controller"
	"github.com/mattia33011/varcogateway/internal/driver"
	"github.com/mattia33011/varcogateway/internal/driver/agentgateway"
)

var (
	policyGVK    = agentgateway.PolicyGVK
	configMapGVK = agentgateway.ConfigMapGVK
)

// withAgentgateway makes the Gateway of the fixture one of the driver of
// agentgateway.
func withAgentgateway(f *fixture) *fixture {
	f.options.Drivers[config.DriverAgentgateway] = agentgateway.New(agentgateway.Options{})
	f.gateways.list[0].Driver = config.DriverAgentgateway
	f.gateways.list[0].Capabilities = agentgateway.New(agentgateway.Options{}).Capabilities()
	f.use(kube)
	return f
}

func newAgentgatewayFixture(t *testing.T) *fixture { return withAgentgateway(newFixture(t)) }

// The policy on the Service of the verifier is of the kind of those of a route, but
// takes the place of none: what an API no longer has goes at once.
func TestWhatIsRemovedDoesNotWaitForTheCommonPolicy(t *testing.T) {
	f := newAgentgatewayFixture(t)
	d := agentgateway.New(agentgateway.Options{Service: verifierName, Port: 9443})
	f.options.Drivers[config.DriverAgentgateway] = d
	f.gateways.list[0].Capabilities = d.Capabilities()
	f.options.Handover = time.Hour
	f.use(kube)
	e := protectedExposure("/orders")
	e.CORS = &v1alpha1.CORS{AllowedOrigins: []v1alpha1.CORSOrigin{"https://app.example.com"}}
	f.api("orders", e)
	f.mustReconcile("orders")
	f.acceptListenerSet(string(e.Address.Host))
	settle := func() *v1alpha1.Api {
		for range 3 {
			f.mustReconcile("orders")
			f.acceptEveryPolicy()
			if _, there := f.object(policyGVK, policyOf("orders")); there {
				f.routeStatus("orders", controllerName, goodRoute)
			}
		}
		return f.mustReconcile("orders")
	}
	expectState(t, settle(), v1alpha1.ApiStateReady, "")
	f.mustObject(policyGVK, agentgateway.CORSName(f.route("orders").Name))
	f.mustObject(policyGVK, agentgateway.PatienceName(driver.Gateway{Namespace: gatewayNamespace, Name: gatewayName}))
	api := f.getAPI("orders")
	api.Spec.Deployed = protectedExposure("/orders")
	f.update(api)
	expectState(t, settle(), v1alpha1.ApiStateReady, "")
	if _, there := f.object(policyGVK, agentgateway.CORSName(f.route("orders").Name)); there {
		t.Error("the answers to browsers are left")
	}
}

func protectedExposure(prefix string) *v1alpha1.Exposure {
	e := publicExposure(prefix)
	e.Protection = v1alpha1.ProtectionProtected
	return e
}

func hash(digit string) string { return "sha256:" + strings.Repeat(digit, 64) }

func (f *fixture) consumer(name string) {
	f.t.Helper()
	c := &v1alpha1.Consumer{ObjectMeta: metav1.ObjectMeta{Namespace: f.namespace, Name: name}}
	if err := kube.Create(f.t.Context(), c); err != nil {
		f.t.Fatal(err)
	}
}

// key creates a Key as the controller of Keys leaves it: with its finalizer, in
// addition to those given.
func (f *fixture) key(name, consumer, digit string, finalizers ...string) {
	f.t.Helper()
	finalizers = append([]string{controller.KeyFinalizer}, finalizers...)
	k := &v1alpha1.Key{
		ObjectMeta: metav1.ObjectMeta{Namespace: f.namespace, Name: name, Finalizers: finalizers},
		Spec:       v1alpha1.KeySpec{ConsumerName: v1alpha1.ConsumerName(consumer), Hash: hash(digit), Prefix: "vk_" + digit},
	}
	if err := kube.Create(f.t.Context(), k); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) deleteKey(name string) {
	f.t.Helper()
	if err := kube.Delete(f.t.Context(), &v1alpha1.Key{ObjectMeta: metav1.ObjectMeta{Namespace: f.namespace, Name: name}}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) grant(api string, consumers ...string) {
	f.t.Helper()
	a := f.getAPI(api)
	a.Spec.Access = nil
	for _, c := range consumers {
		a.Spec.Access = append(a.Spec.Access, v1alpha1.Access{ConsumerName: v1alpha1.ConsumerName(c)})
	}
	f.update(a)
}

func (f *fixture) object(kind schema.GroupVersionKind, name string) (*unstructured.Unstructured, bool) {
	f.t.Helper()
	o := &unstructured.Unstructured{}
	o.SetGroupVersionKind(kind)
	err := kube.Get(f.t.Context(), client.ObjectKey{Namespace: f.namespace, Name: name}, o)
	if apierrors.IsNotFound(err) {
		return nil, false
	}
	if err != nil {
		f.t.Fatal(err)
	}
	return o, true
}

func (f *fixture) mustObject(kind schema.GroupVersionKind, name string) *unstructured.Unstructured {
	f.t.Helper()
	o, ok := f.object(kind, name)
	if !ok {
		f.t.Fatalf("%s %s does not exist", kind.Kind, name)
	}
	return o
}

func (f *fixture) policy(name string) (*unstructured.Unstructured, bool) {
	return f.object(policyGVK, name)
}

func (f *fixture) reservationName(host string) string {
	return controller.ListenerSetName(gatewayNamespace, gatewayName, host) + "-deny"
}

func policyOf(api string) string { return controller.RouteName(api) + "-auth" }
func keysOf(api string) string   { return controller.RouteName(api) + "-keys" }

// policyStatus plays agentgateway on a policy.
func (f *fixture) policyStatus(name string, accepted, attached string, reason string) {
	f.t.Helper()
	p := f.mustObject(policyGVK, name)
	conditions := func(kind, status, why string) map[string]any {
		return map[string]any{
			"type": kind, "status": status, "reason": why, "message": "set by the test",
			"observedGeneration": p.GetGeneration(), "lastTransitionTime": metav1.Now().UTC().Format("2006-01-02T15:04:05Z"),
		}
	}
	p.Object["status"] = map[string]any{"ancestors": []any{map[string]any{
		"ancestorRef":    map[string]any{"group": "gateway.networking.k8s.io", "kind": "Gateway", "name": gatewayName, "namespace": gatewayNamespace},
		"controllerName": string(controllerName),
		"conditions":     []any{conditions("Accepted", accepted, reason), conditions("Attached", attached, "Attached")},
	}}}
	if err := kube.Status().Update(f.t.Context(), p); err != nil {
		f.t.Fatal(err)
	}
}

// The one that refuses the expired Keys of the same route is accepted with it.
func (f *fixture) acceptPolicy(name string) {
	f.t.Helper()
	f.policyStatus(name, "True", "True", "Valid")
	if route, ok := strings.CutSuffix(name, "-auth"); ok {
		if _, exists := f.policy(agentgateway.ExpiryName(route)); exists {
			f.policyStatus(agentgateway.ExpiryName(route), "True", "True", "Valid")
		}
	}
}

// acceptEveryPolicy accepts the policies that exist: what the Gateway would do.
func (f *fixture) acceptEveryPolicy() {
	f.t.Helper()
	var list unstructured.UnstructuredList
	list.SetGroupVersionKind(policyGVK.GroupVersion().WithKind("AgentgatewayPolicyList"))
	if err := kube.List(f.t.Context(), &list, client.InNamespace(f.namespace)); err != nil {
		f.t.Fatal(err)
	}
	for _, p := range list.Items {
		f.acceptPolicy(p.GetName())
	}
	f.acceptEveryBackend()
}

// deployProtected brings a new API to ready, playing the Gateway at each step.
func (f *fixture) deployProtected(name string, exposure *v1alpha1.Exposure) *v1alpha1.Api {
	f.t.Helper()
	f.api(name, exposure)
	host := string(exposure.Address.Host)
	f.mustReconcile(name)
	f.acceptListenerSet(host)
	f.mustReconcile(name)
	f.acceptPolicy(f.reservationName(host))
	f.mustReconcile(name)
	f.routeStatus(name, controllerName, goodRoute)
	f.acceptPolicy(policyOf(name))
	a := f.mustReconcile(name)
	expectState(f.t, a, v1alpha1.ApiStateReady, "")
	return a
}

// An API that must be protected is not ready on the word of the statuses alone:
// until a request without a key has been seen refused it only waits. A public
// API has nothing to prove.
func TestProtectedWaitsForTheCheckWithoutAKey(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.probe.answer(noAnswer)
	settle := func(name string, exposure *v1alpha1.Exposure) *v1alpha1.Api {
		f.api(name, exposure)
		host := string(exposure.Address.Host)
		f.mustReconcile(name)
		f.acceptListenerSet(host)
		f.mustReconcile(name)
		f.acceptPolicy(f.reservationName(host))
		f.mustReconcile(name)
		f.routeStatus(name, controllerName, goodRoute)
		f.acceptPolicy(policyOf(name))
		return f.mustReconcile(name)
	}

	a := settle("orders", protectedExposure("/orders"))
	expectState(t, a, v1alpha1.ApiStateWaiting, v1alpha1.ReasonWaitingForController)
	if !strings.Contains(a.Status.Reason.Message, "without a key") {
		t.Errorf("message = %q", a.Status.Reason.Message)
	}
	if f.route("orders") == nil {
		t.Error("the route must be there while it waits")
	}

	asked := len(f.probe.asked())
	expectState(t, settle("shop", publicExposure("/shop")), v1alpha1.ApiStateReady, "")
	if len(f.probe.asked()) != asked {
		t.Error("a public API has no request without a key to prove")
	}
}

// keysData returns what a route accepts: the entries of its ConfigMap.
func (f *fixture) keysData(api string) map[string]string {
	f.t.Helper()
	data, _, err := unstructured.NestedStringMap(f.mustObject(configMapGVK, keysOf(api)).Object, "data")
	if err != nil {
		f.t.Fatal(err)
	}
	return data
}

func hashesOf(t *testing.T, data map[string]string) []string {
	t.Helper()
	var hashes []string
	for name, value := range data {
		if name == "_route" {
			continue // where the route answers
		}
		var entry struct {
			KeyHash string `json:"keyHash"`
		}
		if err := json.Unmarshal([]byte(value), &entry); err != nil {
			t.Fatalf("entry %s: %v", name, err)
		}
		hashes = append(hashes, entry.KeyHash)
	}
	slices.Sort(hashes)
	return hashes
}

func mode(t *testing.T, p *unstructured.Unstructured) string {
	t.Helper()
	m, _, _ := unstructured.NestedString(p.Object, "spec", "traffic", "apiKeyAuthentication", "mode")
	return m
}

// ---------------------------------------------------------------------------

// The reservation of the host is in effect before any route exists, and what a
// route needs is written before the route.
func TestReservationComesBeforeEveryRoute(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.consumer("shop")
	f.key("shop-key", "shop", "a")
	f.api("orders", protectedExposure("/orders"))
	f.grant("orders", "shop")

	// Every write of a route is checked against what the cluster holds then.
	var writes []string
	f.use(interceptor.NewClient(kube, interceptor.Funcs{
		Create: func(ctx context.Context, c client.WithWatch, o client.Object, opts ...client.CreateOption) error {
			switch o := o.(type) {
			case *gatewayv1.HTTPRoute:
				p, ok := f.policy(f.reservationName(apiHost))
				if !ok {
					t.Error("a route was created before the reservation")
				} else if conditions, _, _ := unstructured.NestedSlice(p.Object, "status", "ancestors"); len(conditions) == 0 {
					t.Error("a route was created before the reservation was accepted")
				}
				if _, ok := f.object(configMapGVK, keysOf("orders")); !ok {
					t.Error("a route was created before its Keys")
				}
				writes = append(writes, "route")
			case *unstructured.Unstructured:
				writes = append(writes, o.GetKind())
			default:
				writes = append(writes, fmt.Sprintf("%T", o))
			}
			return c.Create(ctx, o, opts...)
		},
	}))

	// Nothing but the ListenerSet while it is not accepted.
	a := f.mustReconcile("orders")
	expectState(t, a, v1alpha1.ApiStateWaiting, v1alpha1.ReasonWaitingForController)
	if _, ok := f.policy(f.reservationName(apiHost)); ok || f.routeExists("orders") {
		t.Fatal("something was written before the ListenerSet was accepted")
	}

	// Then the reservation alone, until agentgateway accepts it.
	f.acceptListenerSet(apiHost)
	a = f.mustReconcile("orders")
	expectState(t, a, v1alpha1.ApiStateWaiting, v1alpha1.ReasonWaitingForController)
	reservation := f.mustObject(policyGVK, f.reservationName(apiHost))
	if f.routeExists("orders") {
		t.Fatal("a route was written before the reservation was accepted")
	}
	if mode(t, reservation) != "Strict" {
		t.Errorf("mode = %s", mode(t, reservation))
	}
	selector, _, _ := unstructured.NestedStringMap(reservation.Object, "spec", "traffic", "apiKeyAuthentication", "configMapSelector", "matchLabels")
	if selector[agentgateway.KeysLabel] != agentgateway.NoKeys {
		t.Errorf("the reservation selects %v", selector)
	}
	if reservation.GetLabels()[controller.ManagedByLabel] != controller.ManagedBy ||
		!slices.Contains(reservation.GetFinalizers(), controller.ProtectionFinalizer) ||
		reservation.GetAnnotations()[controller.ListenerSetAnnotation] != f.listenerSet(apiHost).Name {
		t.Errorf("the reservation lacks what the core adds: %v %v %v", reservation.GetLabels(), reservation.GetFinalizers(), reservation.GetAnnotations())
	}

	// A reservation that is accepted but not about this generation is not one.
	f.acceptPolicy(f.reservationName(apiHost))
	a = f.mustReconcile("orders")
	if !f.routeExists("orders") {
		t.Fatal("the route was not written once the reservation was accepted")
	}
	expectState(t, a, v1alpha1.ApiStateWaiting, v1alpha1.ReasonWaitingForController)

	// Keys first, then the route, then the policy that cites them and that of the expiry.
	if want := []string{"ConfigMap", "route", "AgentgatewayPolicy", "AgentgatewayPolicy"}; !slices.Equal(tail(writes, 4), want) {
		t.Errorf("writes = %v, want ... %v", writes, want)
	}

	// Ready only when the route and its policy are both accepted.
	f.routeStatus("orders", controllerName, goodRoute)
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateWaiting, v1alpha1.ReasonWaitingForController)
	f.acceptPolicy(policyOf("orders"))
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")
}

func tail(list []string, n int) []string { return list[max(0, len(list)-n):] }

// A reservation that is refused leaves the host without a route.
func TestRejectedReservationWritesNoRoute(t *testing.T) {
	for name, status := range map[string]func(*fixture, string){
		"rejected":        func(f *fixture, n string) { f.policyStatus(n, "False", "False", "Invalid") },
		"partially valid": func(f *fixture, n string) { f.policyStatus(n, "True", "True", "PartiallyValid") },
		"not attached":    func(f *fixture, n string) { f.policyStatus(n, "True", "False", "Valid") },
	} {
		t.Run(name, func(t *testing.T) {
			f := newAgentgatewayFixture(t)
			f.api("orders", protectedExposure("/orders"))
			f.mustReconcile("orders")
			f.acceptListenerSet(apiHost)
			f.mustReconcile("orders")
			status(f, f.reservationName(apiHost))
			a := f.mustReconcile("orders")
			if f.routeExists("orders") {
				t.Error("a route was written on a host without a reservation in effect")
			}
			if a.Status.State == v1alpha1.ApiStateReady {
				t.Errorf("status = %+v", a.Status)
			}
		})
	}
}

// An API that is Public is also written after the reservation, and opens
// through a policy of its own.
func TestPublicAPIOpensThroughItsOwnPolicy(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.consumer("shop")
	f.key("shop-key", "shop", "a")
	f.api("orders", publicExposure("/orders"))
	f.grant("orders", "shop")
	f.mustReconcile("orders")
	f.acceptListenerSet(apiHost)
	f.mustReconcile("orders")
	if f.routeExists("orders") {
		t.Fatal("a Public route was written before the reservation was accepted")
	}
	f.acceptPolicy(f.reservationName(apiHost))
	f.mustReconcile("orders")
	f.routeStatus("orders", controllerName, goodRoute)
	f.acceptPolicy(policyOf("orders"))
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")

	p := f.mustObject(policyGVK, policyOf("orders"))
	if mode(t, p) != "Permissive" {
		t.Errorf("mode = %s", mode(t, p))
	}
	selector, _, _ := unstructured.NestedStringMap(p.Object, "spec", "traffic", "apiKeyAuthentication", "configMapSelector", "matchLabels")
	if selector[agentgateway.KeysLabel] != agentgateway.NoKeys {
		t.Errorf("a Public API selects %v", selector)
	}
	// An Access does not give a Public API Keys to select.
	if _, ok := f.object(configMapGVK, keysOf("orders")); ok {
		t.Error("a Public API has a ConfigMap of Keys")
	}
	// Nor does the reservation turn into one.
	if mode(t, f.mustObject(policyGVK, f.reservationName(apiHost))) != "Strict" {
		t.Error("the reservation was loosened")
	}
}

// A Protected API accepts the Keys of the Consumers with an Access, as hashes,
// and an Access that is removed, a Key that is revoked or a Consumer that is
// deleted stops being accepted at the next round.
func TestProtectedKeysFollowAccessKeysAndConsumers(t *testing.T) {
	f := newAgentgatewayFixture(t)
	for consumer, digit := range map[string]string{"shop": "a", "billing": "b", "stranger": "c"} {
		f.consumer(consumer)
		f.key(consumer+"-key", consumer, digit)
	}
	f.key("shop-second", "shop", "d")
	f.deployProtected("orders", protectedExposure("/orders"))
	if data := f.keysData("orders"); len(data) != 0 {
		t.Fatalf("an API without Access accepts %v", data)
	}
	if mode(t, f.mustObject(policyGVK, policyOf("orders"))) != "Strict" {
		t.Fatal("not Strict")
	}

	f.grant("orders", "shop", "billing")
	f.mustReconcile("orders")
	if got, want := hashesOf(t, f.keysData("orders")), []string{hash("a"), hash("b"), hash("d")}; !slices.Equal(got, want) {
		t.Fatalf("hashes = %v, want %v", got, want)
	}

	// Revoked.
	f.deleteKey("shop-second")
	f.mustReconcile("orders")
	if got, want := hashesOf(t, f.keysData("orders")), []string{hash("a"), hash("b")}; !slices.Equal(got, want) {
		t.Errorf("after the revocation: %v, want %v", got, want)
	}

	// A Key being deleted, held by someone else's finalizer, is not accepted.
	f.key("held", "shop", "e", "example.com/hold")
	f.mustReconcile("orders")
	if got := hashesOf(t, f.keysData("orders")); !slices.Contains(got, hash("e")) {
		t.Fatalf("hashes = %v", got)
	}
	f.deleteKey("held")
	f.mustReconcile("orders")
	if got := hashesOf(t, f.keysData("orders")); slices.Contains(got, hash("e")) {
		t.Errorf("a Key being deleted is still accepted: %v", got)
	}

	// A Consumer that is gone has no Key in effect, even if its Keys remain.
	if err := kube.Delete(t.Context(), &v1alpha1.Consumer{ObjectMeta: metav1.ObjectMeta{Namespace: f.namespace, Name: "billing"}}); err != nil {
		t.Fatal(err)
	}
	f.mustReconcile("orders")
	if got, want := hashesOf(t, f.keysData("orders")), []string{hash("a")}; !slices.Equal(got, want) {
		t.Errorf("after the Consumer was deleted: %v, want %v", got, want)
	}

	// An Access that is removed.
	f.grant("orders")
	f.mustReconcile("orders")
	if data := f.keysData("orders"); len(data) != 0 {
		t.Errorf("without Access the API accepts %v", data)
	}
	if mode(t, f.mustObject(policyGVK, policyOf("orders"))) != "Strict" {
		t.Error("an API without Access is not Strict")
	}

	// A Consumer that does not exist, or one without an Access, gives nothing.
	f.grant("orders", "ghost", "stranger")
	f.mustReconcile("orders")
	if got, want := hashesOf(t, f.keysData("orders")), []string{hash("c")}; !slices.Equal(got, want) {
		t.Errorf("hashes = %v, want %v", got, want)
	}
}

// Whatever lands in a resource of Varco is the hash of a Key.
func TestNoResourceHoldsAKeyValue(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.consumer("shop")
	f.key("shop-key", "shop", "a")
	f.api("orders", protectedExposure("/orders"))
	f.grant("orders", "shop")
	a := f.deployProtected("shop", protectedExposure("/shop"))
	f.mustReconcile("orders")
	text, _ := json.Marshal([]any{f.mustObject(configMapGVK, keysOf("orders")).Object, a.Status})
	if strings.Contains(string(text), `"key":`) || !strings.Contains(string(text), hash("a")) {
		t.Errorf("resources = %s", text)
	}
}

// What was changed by hand is put back, and nothing of others is touched.
func TestGeneratedResourcesAreRevertedAndForeignOnesLeftAlone(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.consumer("shop")
	f.key("shop-key", "shop", "a")
	f.api("orders", protectedExposure("/orders"))
	f.grant("orders", "shop")
	f.mustReconcile("orders")
	f.acceptListenerSet(apiHost)
	f.mustReconcile("orders")
	f.acceptPolicy(f.reservationName(apiHost))
	f.mustReconcile("orders")
	f.routeStatus("orders", controllerName, goodRoute)
	f.acceptPolicy(policyOf("orders"))
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")

	// The policy is opened by hand.
	p := f.mustObject(policyGVK, policyOf("orders"))
	_ = unstructured.SetNestedField(p.Object, "Permissive", "spec", "traffic", "apiKeyAuthentication", "mode")
	_ = unstructured.SetNestedField(p.Object, map[string]any{"allow": true}, "spec", "traffic", "authorization")
	if err := kube.Update(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	f.mustReconcile("orders")
	p = f.mustObject(policyGVK, policyOf("orders"))
	if _, found, _ := unstructured.NestedMap(p.Object, "spec", "traffic", "authorization"); found || mode(t, p) != "Strict" {
		t.Errorf("the policy was not reverted: %v", p.Object["spec"])
	}
	// The keys are rewritten by hand.
	cm := f.mustObject(configMapGVK, keysOf("orders"))
	_ = unstructured.SetNestedField(cm.Object, map[string]any{"mine": `{"keyHash":"` + hash("f") + `"}`}, "data")
	if err := kube.Update(t.Context(), cm); err != nil {
		t.Fatal(err)
	}
	f.mustReconcile("orders")
	if got, want := hashesOf(t, f.keysData("orders")), []string{hash("a")}; !slices.Equal(got, want) {
		t.Errorf("hashes = %v, want %v", got, want)
	}
	// The reservation is loosened by hand.
	r := f.mustObject(policyGVK, f.reservationName(apiHost))
	_ = unstructured.SetNestedField(r.Object, "Permissive", "spec", "traffic", "apiKeyAuthentication", "mode")
	if err := kube.Update(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	f.mustReconcile("orders")
	if mode(t, f.mustObject(policyGVK, f.reservationName(apiHost))) != "Strict" {
		t.Error("the reservation was not reverted")
	}

	// Nothing changes when nothing differs, restart included.
	before := []string{
		f.mustObject(policyGVK, policyOf("orders")).GetResourceVersion(),
		f.mustObject(configMapGVK, keysOf("orders")).GetResourceVersion(),
		f.mustObject(policyGVK, f.reservationName(apiHost)).GetResourceVersion(),
		f.route("orders").ResourceVersion, f.listenerSet(apiHost).ResourceVersion,
	}
	f.use(kube)
	f.mustReconcile("orders")
	after := []string{
		f.mustObject(policyGVK, policyOf("orders")).GetResourceVersion(),
		f.mustObject(configMapGVK, keysOf("orders")).GetResourceVersion(),
		f.mustObject(policyGVK, f.reservationName(apiHost)).GetResourceVersion(),
		f.route("orders").ResourceVersion, f.listenerSet(apiHost).ResourceVersion,
	}
	if !slices.Equal(before, after) {
		t.Errorf("a round with nothing to do wrote: %v -> %v", before, after)
	}
}

// Resources of others under the names Varco uses are never changed or deleted.
func TestForeignGeneratedResourcesAreNeverTouched(t *testing.T) {
	foreign := func(kind schema.GroupVersionKind, name string, owners ...metav1.OwnerReference) *unstructured.Unstructured {
		o := &unstructured.Unstructured{Object: map[string]any{}}
		o.SetGroupVersionKind(kind)
		o.SetName(name)
		o.SetOwnerReferences(owners)
		if kind == configMapGVK {
			o.Object["data"] = map[string]any{"theirs": "x"}
		} else {
			o.Object["spec"] = map[string]any{"targetRefs": []any{}, "traffic": map[string]any{"theirs": true}}
		}
		return o
	}
	for name, test := range map[string]struct {
		kind  schema.GroupVersionKind
		named func(*fixture) string
	}{
		"keys":        {configMapGVK, func(*fixture) string { return keysOf("orders") }},
		"policy":      {policyGVK, func(*fixture) string { return policyOf("orders") }},
		"reservation": {policyGVK, func(f *fixture) string { return f.reservationName(apiHost) }},
	} {
		for label, owners := range map[string][]metav1.OwnerReference{
			"plain": nil,
			"owned by an Api of the same name that is gone": {
				{APIVersion: "varcogateway.dev/v1alpha1", Kind: "Api", Name: "orders", UID: "1234", Controller: new(true)},
			},
		} {
			t.Run(name+" "+label, func(t *testing.T) {
				f := newAgentgatewayFixture(t)
				o := foreign(test.kind, test.named(f), owners...)
				o.SetNamespace(f.namespace)
				if err := kube.Create(t.Context(), o); err != nil {
					t.Fatal(err)
				}
				created := f.mustObject(test.kind, o.GetName())
				f.api("orders", protectedExposure("/orders"))
				a := f.mustReconcile("orders")
				if a.Status.State != v1alpha1.ApiStateError {
					t.Errorf("status = %+v", a.Status)
				}
				if len(f.listenerSets()) != 0 {
					t.Error("something was written although a resource of others is in the way")
				}
				if f.routeExists("orders") {
					t.Error("a route was written although a resource of others is in the way")
				}
				now := f.mustObject(test.kind, test.named(f))
				if now.GetResourceVersion() != created.GetResourceVersion() {
					t.Error("a resource of others was written")
				}
				if len(now.GetFinalizers()) != 0 || now.GetLabels()[controller.ManagedByLabel] != "" {
					t.Errorf("a resource of others was marked: %v %v", now.GetFinalizers(), now.GetLabels())
				}
			})
		}
	}
}

// A limit that is counted for all the replicas is written beside the Keys: a change
// of the Keys leaves it there, and a Key is told active, and revoked, with it too.
func TestTheKeysChangeUnderASharedLimit(t *testing.T) {
	f := newAgentgatewayFixture(t)
	d := agentgateway.New(agentgateway.Options{Service: verifierName, Port: 9443, SharedLimit: true})
	f.options.Drivers[config.DriverAgentgateway] = d
	f.gateways.list[0].Capabilities = d.Capabilities()
	f.use(kube)
	f.consumer("shop")
	f.key("web", "shop", "a")
	e := protectedExposure("/orders")
	e.RateLimit = &v1alpha1.RateLimit{Requests: 5, Unit: v1alpha1.RateLimitPerMinute}
	f.api("orders", e)
	settle := func() {
		for range 4 {
			f.mustReconcile("orders")
			f.acceptEveryPolicy()
			if _, there := f.object(policyGVK, policyOf("orders")); there {
				f.routeStatus("orders", controllerName, goodRoute)
			}
		}
	}
	f.mustReconcile("orders")
	f.acceptListenerSet(string(e.Address.Host))
	settle()
	f.grant("orders", "shop")
	settle()
	limited := func(when string) {
		t.Helper()
		o := f.mustObject(policyGVK, agentgateway.UseName(f.route("orders").Name))
		if path, _, _ := unstructured.NestedString(o.Object, "spec", "traffic", "extAuth", "http", "path"); path != `"/limit/varco-orders/5/minute"` {
			t.Errorf("%s: asks at %s", when, path)
		}
	}
	limited("granted")
	f.keyRound("web")
	var k v1alpha1.Key
	if err := kube.Get(t.Context(), client.ObjectKey{Namespace: f.namespace, Name: "web"}, &k); err != nil {
		t.Fatal(err)
	}
	if k.Status.State != v1alpha1.KeyStateActive {
		t.Errorf("the Key is %s", k.Status.State)
	}
	f.deleteKey("web")
	settle()
	for range 3 {
		f.keyRound("web")
	}
	limited("revoked")
	if err := kube.Get(t.Context(), client.ObjectKey{Namespace: f.namespace, Name: "web"}, &k); err == nil {
		t.Errorf("the Key is still there, %s", k.Status.State)
	}
}
