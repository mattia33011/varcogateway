// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller_test

import (
	"slices"
	"testing"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/controller"
)

func (f *fixture) request(name string) reconcile.Request {
	return reconcile.Request{NamespacedName: client.ObjectKey{Namespace: f.namespace, Name: name}}
}

// keyRound runs the reconciler of Keys on one.
func (f *fixture) keyRound(name string) reconcile.Result {
	f.t.Helper()
	res, err := controller.NewKeyReconciler(kube, f.options).Reconcile(f.t.Context(), f.request(name))
	if err != nil {
		f.t.Fatalf("reconcile the Key %s: %v", name, err)
	}
	return res
}

func (f *fixture) consumerRound(name string) reconcile.Result {
	f.t.Helper()
	res, err := controller.NewConsumerReconciler(kube, f.options).Reconcile(f.t.Context(), f.request(name))
	if err != nil {
		f.t.Fatalf("reconcile the Consumer %s: %v", name, err)
	}
	return res
}

// rawKey creates a Key as the panel does: without any finalizer.
func (f *fixture) rawKey(name, consumer, digit string) {
	f.t.Helper()
	k := &v1alpha1.Key{
		ObjectMeta: metav1.ObjectMeta{Namespace: f.namespace, Name: name},
		Spec:       v1alpha1.KeySpec{ConsumerName: v1alpha1.ConsumerName(consumer), Hash: hash(digit), Prefix: "vk_" + digit},
	}
	if err := kube.Create(f.t.Context(), k); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) keyExists(name string) (*v1alpha1.Key, bool) {
	f.t.Helper()
	var k v1alpha1.Key
	err := kube.Get(f.t.Context(), client.ObjectKey{Namespace: f.namespace, Name: name}, &k)
	if apierrors.IsNotFound(err) {
		return nil, false
	}
	if err != nil {
		f.t.Fatal(err)
	}
	return &k, true
}

func (f *fixture) keyState(name string) v1alpha1.KeyState {
	f.t.Helper()
	k, ok := f.keyExists(name)
	if !ok {
		f.t.Fatalf("the Key %s is gone", name)
	}
	return k.Status.State
}

func (f *fixture) accessOf(api, consumer string) (v1alpha1.AccessStatus, bool) {
	f.t.Helper()
	for _, s := range f.getAPI(api).Status.Access {
		if string(s.ConsumerName) == consumer {
			return s, true
		}
	}
	return v1alpha1.AccessStatus{}, false
}

func (f *fixture) expectAccess(api, consumer string, state v1alpha1.AccessState) v1alpha1.AccessStatus {
	f.t.Helper()
	s, ok := f.accessOf(api, consumer)
	if !ok || s.State != state {
		f.t.Fatalf("access of %s to %s = %+v (listed %v), want %s", consumer, api, s, ok, state)
	}
	return s
}

// The panel creates a Key without a finalizer. Until the controller of Keys has
// put its own, no Gateway is given the Key, so that no revocation can go unseen.
func TestAKeyIsAcceptedOnlyOnceItHoldsTheFinalizer(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.consumer("shop")
	f.rawKey("shop-key", "shop", "a")
	f.deployProtected("orders", protectedExposure("/orders"))
	f.grant("orders", "shop")
	f.mustReconcile("orders")
	if data := f.keysData("orders"); len(data) != 0 {
		t.Fatalf("a Key that nobody holds was given to the Gateway: %v", data)
	}

	f.keyRound("shop-key")
	k, _ := f.keyExists("shop-key")
	if !slices.Contains(k.Finalizers, controller.KeyFinalizer) {
		t.Fatalf("finalizers = %v", k.Finalizers)
	}
	f.mustReconcile("orders")
	if got := hashesOf(t, f.keysData("orders")); !slices.Equal(got, []string{hash("a")}) {
		t.Errorf("hashes = %v", got)
	}
}

// The state of a Key and of an Access tell what the Gateway has, not that the
// controller has not caught up.
func TestKeyAndAccessStates(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.consumer("shop")
	f.key("shop-key", "shop", "a")
	f.key("lost-key", "ghost", "b")
	f.deployProtected("orders", protectedExposure("/orders"))
	f.grant("orders", "shop", "ghost")

	a := f.mustReconcile("orders")
	expectState(t, a, v1alpha1.ApiStateReady, "")
	f.expectAccess("orders", "shop", v1alpha1.AccessStateActive)
	missing := f.expectAccess("orders", "ghost", v1alpha1.AccessStateError)
	if missing.Reason == nil || missing.Reason.Code != v1alpha1.ReasonInvalidResource {
		t.Errorf("an Access to a Consumer that does not exist says %+v", missing.Reason)
	}
	f.keyRound("shop-key")
	if got := f.keyState("shop-key"); got != v1alpha1.KeyStateActive {
		t.Errorf("state of the Key = %q", got)
	}
	f.keyRound("lost-key")
	k, _ := f.keyExists("lost-key")
	if k.Status.State != v1alpha1.KeyStateError || k.Status.Reason == nil {
		t.Errorf("a Key of a Consumer that does not exist: %+v", k.Status)
	}
	if got := hashesOf(t, f.keysData("orders")); !slices.Equal(got, []string{hash("a")}) {
		t.Errorf("hashes = %v", got)
	}

	// The Gateway stops answering: nothing is active any more.
	f.probe.answer(noAnswer)
	f.mustReconcile("orders")
	f.expectAccess("orders", "shop", v1alpha1.AccessStateWaiting)
	f.keyRound("shop-key")
	if got := f.keyState("shop-key"); got != v1alpha1.KeyStateWaiting {
		t.Errorf("state of the Key with a Gateway that does not answer = %q", got)
	}

	// An API in error opens nothing.
	f.probe.answer(openAnswer)
	f.mustReconcile("orders")
	if s := f.expectAccess("orders", "shop", v1alpha1.AccessStateError); s.Reason == nil || s.Reason.Code != v1alpha1.ReasonProbeFailed {
		t.Errorf("reason = %+v", s.Reason)
	}
}

// A new Key is waiting until the Gateway has had time to apply it.
func TestAnAccessIsWaitingWhileTheGatewaySettles(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.options.Settle = time.Hour
	f.use(kube)
	f.consumer("shop")
	f.key("shop-key", "shop", "a")
	f.deployProtected("orders", protectedExposure("/orders"))
	f.grant("orders", "shop")
	res, err := f.reconcile("orders")
	if err != nil || res.RequeueAfter <= 0 || res.RequeueAfter > 10*time.Second {
		t.Errorf("requeue %v %v", res, err)
	}
	f.expectAccess("orders", "shop", v1alpha1.AccessStateWaiting)
	f.keyRound("shop-key")
	if got := f.keyState("shop-key"); got != v1alpha1.KeyStateWaiting {
		t.Errorf("state = %q", got)
	}

	f.options.Settle = 0
	f.use(kube)
	f.mustReconcile("orders")
	f.expectAccess("orders", "shop", v1alpha1.AccessStateActive)
	f.keyRound("shop-key")
	if got := f.keyState("shop-key"); got != v1alpha1.KeyStateActive {
		t.Errorf("state = %q", got)
	}
}

// Two Keys with the same hash: the schema does not refuse them and a Gateway
// given the same hash twice behaves in an undefined way. Only the first (oldest,
// then by name) is accepted, the other is in error and says which one is held.
func TestTwoKeysWithTheSameHashOnlyOneIsAccepted(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.consumer("shop")
	f.consumer("billing")
	f.key("a-first", "shop", "a")
	f.key("b-second", "billing", "a")
	f.deployProtected("orders", protectedExposure("/orders"))
	f.grant("orders", "shop", "billing")
	f.mustReconcile("orders")

	data := f.keysData("orders")
	if len(data) != 1 || data["a-first"] == "" {
		t.Fatalf("entries = %v", data)
	}
	f.keyRound("a-first")
	f.keyRound("b-second")
	if got := f.keyState("a-first"); got != v1alpha1.KeyStateActive {
		t.Errorf("held Key = %q", got)
	}
	loser, _ := f.keyExists("b-second")
	if loser.Status.State != v1alpha1.KeyStateError || loser.Status.Reason == nil ||
		loser.Status.Reason.Code != v1alpha1.ReasonInvalidResource {
		t.Fatalf("duplicate = %+v", loser.Status)
	}

	// The consumer of the one that is not held has an Access that opens nothing
	// for it: its Key is not in the API.
	f.deleteKey("a-first")
	f.mustReconcile("orders")
	if data := f.keysData("orders"); len(data) != 1 || data["b-second"] == "" {
		t.Errorf("after the revocation of the held Key: %v", data)
	}
	f.keyRound("b-second")
	if got := f.keyState("b-second"); got == v1alpha1.KeyStateError {
		t.Error("the Key that was not held stays in error after the other is revoked")
	}
}

// A revoked Key stays, revoking, until the Gateway no longer accepts it: the
// resources it was given are without it, applied, and the Gateway answers and
// refuses a request without a key.
func TestARevokedKeyStaysUntilTheGatewayNoLongerAcceptsIt(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.consumer("shop")
	f.key("shop-key", "shop", "a")
	f.key("shop-other", "shop", "b")
	f.deployProtected("orders", protectedExposure("/orders"))
	f.grant("orders", "shop")
	f.mustReconcile("orders")
	if got := hashesOf(t, f.keysData("orders")); len(got) != 2 {
		t.Fatalf("hashes = %v", got)
	}

	f.deleteKey("shop-key")
	// Before the API has written the Keys the Gateway still has the hash.
	f.keyRound("shop-key")
	if k, ok := f.keyExists("shop-key"); !ok || k.Status.State != v1alpha1.KeyStateRevoking {
		t.Fatalf("the Key is %+v (exists %v) while the Gateway still accepts it", k, ok)
	}

	f.mustReconcile("orders")
	if got := hashesOf(t, f.keysData("orders")); !slices.Equal(got, []string{hash("b")}) {
		t.Fatalf("hashes after the round = %v", got)
	}

	// The Gateway does not answer: nothing can be said of it.
	f.probe.answer(noAnswer)
	res := f.keyRound("shop-key")
	if _, ok := f.keyExists("shop-key"); !ok || res.RequeueAfter <= 0 {
		t.Fatalf("the Key went with a Gateway that does not answer (requeue %v)", res)
	}
	// It answers 200: nothing is enforced.
	f.probe.answer(openAnswer)
	f.keyRound("shop-key")
	if _, ok := f.keyExists("shop-key"); !ok {
		t.Fatal("the Key went with a Gateway that lets requests through")
	}

	// Still settling.
	f.probe.answer(refusal)
	f.options.Settle = time.Hour
	f.keyRound("shop-key")
	if _, ok := f.keyExists("shop-key"); !ok {
		t.Fatal("the Key went before the Gateway had time to apply the change")
	}

	f.options.Settle = 0
	f.keyRound("shop-key")
	if _, ok := f.keyExists("shop-key"); ok {
		t.Error("the Key stays although the Gateway no longer accepts it")
	}
	// The other one is untouched.
	if got := f.keyState("shop-other"); got == v1alpha1.KeyStateRevoking {
		t.Errorf("state = %q", got)
	}
}

// A Key whose Consumer has no Access anywhere is accepted by nobody: it goes at
// once. So does one whose API has no route.
func TestARevokedKeyNobodyAcceptsGoesAtOnce(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.consumer("shop")
	f.key("idle", "shop", "a")
	f.deleteKey("idle")
	f.keyRound("idle")
	if _, ok := f.keyExists("idle"); ok {
		t.Error("a Key nobody accepts was kept")
	}

	f.key("shop-key", "shop", "b")
	f.api("orders", protectedExposure("/orders"))
	f.grant("orders", "shop")
	f.deleteKey("shop-key")
	f.keyRound("shop-key")
	if _, ok := f.keyExists("shop-key"); ok {
		t.Error("a Key of an API that has no route was kept")
	}
}

// A Key held back by a route that is still there is kept while the API is going.
func TestARevokedKeyOfARouteBeingWithdrawnWaits(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.consumer("shop")
	f.key("shop-key", "shop", "a")
	f.deployProtected("orders", protectedExposure("/orders"))
	f.grant("orders", "shop")
	f.mustReconcile("orders")
	f.withdraw("orders")
	f.deleteKey("shop-key")
	f.keyRound("shop-key")
	if _, ok := f.keyExists("shop-key"); !ok {
		t.Error("the route still answers: the Key must stay")
	}
	for range 4 {
		f.mustReconcile("orders")
	}
	f.keyRound("shop-key")
	if _, ok := f.keyExists("shop-key"); ok {
		t.Error("the route is gone and so is the reason to keep the Key")
	}
}

// Deleting a Consumer deletes its Keys and removes it from every spec.access,
// and it stays, deleting, until nothing of it is left, so that a Consumer
// created later with the same name inherits nothing.
func TestDeletingAConsumerCleansEverythingBeforeItGoes(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.consumer("shop")
	f.consumer("billing")
	f.consumerRound("shop")
	f.key("shop-key", "shop", "a")
	f.key("billing-key", "billing", "b")
	f.deployProtected("orders", protectedExposure("/orders"))
	f.deployProtected("payments", func() *v1alpha1.Exposure {
		e := protectedExposure("/payments")
		return e
	}())
	f.grant("orders", "shop", "billing")
	f.grant("payments", "shop")
	for _, api := range []string{"orders", "payments"} {
		f.mustReconcile(api)
	}
	var c v1alpha1.Consumer
	f.get("shop", &c)
	if !slices.Contains(c.Finalizers, controller.ConsumerFinalizer) {
		t.Fatalf("finalizers = %v", c.Finalizers)
	}
	f.expectAccess("orders", "shop", v1alpha1.AccessStateActive)

	if err := kube.Delete(t.Context(), &c); err != nil {
		t.Fatal(err)
	}
	// It is not accepted from the first round, whatever else is left to do.
	f.mustReconcile("orders")
	if got := hashesOf(t, f.keysData("orders")); !slices.Equal(got, []string{hash("b")}) {
		t.Errorf("a Consumer being deleted is still accepted: %v", got)
	}
	f.expectAccess("orders", "shop", v1alpha1.AccessStateRemoving)

	res := f.consumerRound("shop")
	if res.RequeueAfter <= 0 {
		t.Error("the Consumer must be looked at again")
	}
	if k, ok := f.keyExists("shop-key"); !ok || k.DeletionTimestamp.IsZero() {
		t.Error("the Keys of the Consumer were not deleted")
	}
	if k, _ := f.keyExists("billing-key"); !k.DeletionTimestamp.IsZero() {
		t.Error("the Key of another Consumer was deleted")
	}
	for _, api := range []string{"orders", "payments"} {
		if slices.ContainsFunc(f.getAPI(api).Spec.Access, func(a v1alpha1.Access) bool { return a.ConsumerName == "shop" }) {
			t.Errorf("the Consumer is still in spec.access of %s", api)
		}
	}
	if !slices.ContainsFunc(f.getAPI("orders").Spec.Access, func(a v1alpha1.Access) bool { return a.ConsumerName == "billing" }) {
		t.Error("the Access of another Consumer was removed")
	}
	f.get("shop", &c)
	if c.DeletionTimestamp.IsZero() || !slices.Contains(c.Finalizers, controller.ConsumerFinalizer) {
		t.Fatal("the Consumer went before its Keys and Accesses")
	}

	// The APIs write the Keys and drop the entries; the Key goes.
	f.mustReconcile("orders")
	f.mustReconcile("payments")
	f.keyRound("shop-key")
	if _, ok := f.keyExists("shop-key"); ok {
		t.Error("the Key stays although the Gateway does not accept it")
	}
	for _, api := range []string{"orders", "payments"} {
		if _, listed := f.accessOf(api, "shop"); listed {
			t.Errorf("%s still reports an Access of the Consumer", api)
		}
	}
	f.consumerRound("shop")
	var gone v1alpha1.Consumer
	if err := kube.Get(t.Context(), client.ObjectKey{Namespace: f.namespace, Name: "shop"}, &gone); !apierrors.IsNotFound(err) {
		t.Fatalf("the Consumer is still there: %v", err)
	}

	// Whoever takes the name finds nothing.
	f.consumer("shop")
	f.mustReconcile("orders")
	if got := hashesOf(t, f.keysData("orders")); !slices.Equal(got, []string{hash("b")}) {
		t.Errorf("a new Consumer of the same name inherits: %v", got)
	}
}

// The Access of a Consumer taken out of spec.access is removing until the
// Gateway has settled without it, and then it is gone.
func TestARemovedAccessIsRemovingUntilTheGatewayHasSettled(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.consumer("shop")
	f.key("shop-key", "shop", "a")
	f.deployProtected("orders", protectedExposure("/orders"))
	f.grant("orders", "shop")
	f.mustReconcile("orders")
	f.expectAccess("orders", "shop", v1alpha1.AccessStateActive)

	f.options.Settle = time.Hour
	f.use(kube)
	f.grant("orders")
	f.mustReconcile("orders")
	f.expectAccess("orders", "shop", v1alpha1.AccessStateRemoving)
	if data := f.keysData("orders"); len(data) != 0 {
		t.Errorf("the Keys of a removed Access are still given: %v", data)
	}

	f.options.Settle = 0
	f.use(kube)
	f.mustReconcile("orders")
	if _, listed := f.accessOf("orders", "shop"); listed {
		t.Error("the Access is still reported")
	}
}

// A Key whose revocation is asked while Varco is stopped stays accepted until
// the first round, and is closed by it, before anything else.
func TestAKeyDeletedWhileVarcoWasStoppedIsClosedByTheFirstRound(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.consumer("shop")
	f.key("shop-key", "shop", "a")
	f.deployProtected("orders", protectedExposure("/orders"))
	f.grant("orders", "shop")
	f.mustReconcile("orders")
	f.deleteKey("shop-key")

	// A new process knows nothing.
	f.use(kube)
	f.mustReconcile("orders")
	if data := f.keysData("orders"); len(data) != 0 {
		t.Errorf("the Gateway keeps a revoked Key after the first round: %v", data)
	}
	f.keyRound("shop-key")
	if _, ok := f.keyExists("shop-key"); ok {
		t.Error("the Key stays")
	}
}

// The last Key taken out of the Keys of a route leaves the ConfigMap with no
// data, and the cluster does not refresh the time of its managed fields for
// that: the settling time is counted from when the version was first seen.
func TestTheSettlingTimeCountsFromTheLastVersionOfTheKeys(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.consumer("shop")
	f.key("shop-key", "shop", "a")
	f.deployProtected("orders", protectedExposure("/orders"))
	f.grant("orders", "shop")
	f.mustReconcile("orders")
	// Old enough for anything made so far.
	f.options.Settle = 1500 * time.Millisecond
	f.use(kube)
	time.Sleep(2 * time.Second)

	f.deleteKey("shop-key")
	f.mustReconcile("orders")
	f.keyRound("shop-key")
	if _, ok := f.keyExists("shop-key"); !ok {
		t.Fatal("the Key went at once, before the Gateway had time to apply the change")
	}
	time.Sleep(2 * time.Second)
	f.keyRound("shop-key")
	if _, ok := f.keyExists("shop-key"); ok {
		t.Error("the Key stays after the settling time")
	}
}

// A Key and an Access that work keep working while the Gateway applies a Key
// that was added: only the new Key waits.
func TestWorkingKeysStayActiveWhileAnotherKeyIsApplied(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.use(kube)
	f.consumer("shop")
	f.consumer("billing")
	f.key("shop-key", "shop", "a")
	f.key("billing-key", "billing", "b")
	f.deployProtected("orders", protectedExposure("/orders"))
	f.grant("orders", "shop", "billing")
	f.mustReconcile("orders")
	f.keyRound("shop-key")
	f.keyRound("billing-key")
	if got := f.keyState("shop-key"); got != v1alpha1.KeyStateActive {
		t.Fatalf("state = %q", got)
	}

	// Another Key is added, and the Gateway needs time to apply it.
	f.options.Settle = time.Hour
	f.use(kube)
	f.key("shop-new", "shop", "c")
	f.mustReconcile("orders")
	f.expectAccess("orders", "billing", v1alpha1.AccessStateActive)
	f.expectAccess("orders", "shop", v1alpha1.AccessStateActive)
	f.keyRound("shop-key")
	f.keyRound("billing-key")
	f.keyRound("shop-new")
	for _, name := range []string{"shop-key", "billing-key"} {
		if got := f.keyState(name); got != v1alpha1.KeyStateActive {
			t.Errorf("state of %s = %q while another Key is applied", name, got)
		}
	}
	if got := f.keyState("shop-new"); got != v1alpha1.KeyStateWaiting {
		t.Errorf("state of the new Key = %q", got)
	}

	f.options.Settle = 0
	f.use(kube)
	f.mustReconcile("orders")
	f.keyRound("shop-new")
	if got := f.keyState("shop-new"); got != v1alpha1.KeyStateActive {
		t.Errorf("state of the new Key once settled = %q", got)
	}
}
