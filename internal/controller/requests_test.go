// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller_test

import (
	"context"
	"slices"
	"testing"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/controller"
)

const (
	alice = "oidc:alice@example.com"
	bob   = "oidc:bob@example.com"
)

// accessRequest creates a request that is pending.
func (f *fixture) accessRequest(name, apiName, application, requester string) {
	f.t.Helper()
	r := &v1alpha1.AccessRequest{
		ObjectMeta: metav1.ObjectMeta{Namespace: f.namespace, Name: name},
		Spec: v1alpha1.AccessRequestSpec{
			APIName: v1alpha1.ConsumerName(apiName), Application: v1alpha1.ConsumerName(application), Requester: requester,
		},
	}
	if err := kube.Create(f.t.Context(), r); err != nil {
		f.t.Fatal(err)
	}
}

// decide writes a decision, as the panel does.
func (f *fixture) decide(name string, value v1alpha1.DecisionValue) {
	f.t.Helper()
	var r v1alpha1.AccessRequest
	f.get(name, &r)
	r.Spec.Decision = &v1alpha1.Decision{Value: value, DecidedBy: bob}
	f.update(&r)
}

func (f *fixture) requestRound(name string) reconcile.Result {
	f.t.Helper()
	res, err := controller.NewAccessRequestReconciler(kube, f.options).Reconcile(f.t.Context(), f.request(name))
	if err != nil {
		f.t.Fatalf("reconcile the request %s: %v", name, err)
	}
	return res
}

func (f *fixture) accessRequestOf(name string) *v1alpha1.AccessRequest {
	f.t.Helper()
	var r v1alpha1.AccessRequest
	f.get(name, &r)
	return &r
}

func (f *fixture) requestGone(name string) bool {
	f.t.Helper()
	var r v1alpha1.AccessRequest
	err := kube.Get(f.t.Context(), client.ObjectKey{Namespace: f.namespace, Name: name}, &r)
	if err != nil && !apierrors.IsNotFound(err) {
		f.t.Fatal(err)
	}
	return err != nil
}

func (f *fixture) consumerOf(name string) (*v1alpha1.Consumer, bool) {
	f.t.Helper()
	var c v1alpha1.Consumer
	err := kube.Get(f.t.Context(), client.ObjectKey{Namespace: f.namespace, Name: name}, &c)
	if apierrors.IsNotFound(err) {
		return nil, false
	}
	if err != nil {
		f.t.Fatal(err)
	}
	return &c, true
}

func (f *fixture) ownedConsumer(name, owner string) {
	f.t.Helper()
	c := &v1alpha1.Consumer{
		ObjectMeta: metav1.ObjectMeta{Namespace: f.namespace, Name: name},
		Spec:       v1alpha1.ConsumerSpec{Owner: owner},
	}
	if err := kube.Create(f.t.Context(), c); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) hasAccess(api, consumer string) bool {
	f.t.Helper()
	return slices.ContainsFunc(f.getAPI(api).Spec.Access, func(a v1alpha1.Access) bool { return string(a.ConsumerName) == consumer })
}

func expectRequest(t *testing.T, r *v1alpha1.AccessRequest, state v1alpha1.RequestState, code v1alpha1.ReasonCode) {
	t.Helper()
	var got v1alpha1.ReasonCode
	var message string
	if r.Status.Reason != nil {
		got, message = r.Status.Reason.Code, r.Status.Reason.Message
	}
	if r.Status.State != state || got != code {
		t.Fatalf("status of %s = %q %q (%s), want %q %q", r.Name, r.Status.State, got, message, state, code)
	}
}

func TestAPendingRequestIsPending(t *testing.T) {
	f := newFixture(t)
	f.api("payments", publicExposure("/payments"))
	f.accessRequest("r1", "payments", "billing", alice)
	f.requestRound("r1")
	expectRequest(t, f.accessRequestOf("r1"), v1alpha1.RequestStatePending, "")
	if _, ok := f.consumerOf("billing"); ok {
		t.Error("a Consumer was created for a request nobody approved")
	}
}

func TestApprovalCreatesTheConsumerOfTheOwnerAndTheAccess(t *testing.T) {
	f := newFixture(t)
	f.api("payments", publicExposure("/payments"))
	f.accessRequest("r1", "payments", "billing", alice)
	f.decide("r1", v1alpha1.DecisionApproved)
	f.requestRound("r1")

	r := f.accessRequestOf("r1")
	expectRequest(t, r, v1alpha1.RequestStateApproved, "")
	if r.Status.ConsumerName != "billing" || r.Status.DecidedAt == nil {
		t.Errorf("status = %+v", r.Status)
	}
	c, ok := f.consumerOf("billing")
	if !ok || c.Spec.Owner != alice {
		t.Fatalf("consumer = %+v (%v)", c, ok)
	}
	if !f.hasAccess("payments", "billing") {
		t.Error("the Api does not give the Access")
	}
}

func TestApprovalReusesTheConsumerOfTheSameOwner(t *testing.T) {
	f := newFixture(t)
	f.api("payments", publicExposure("/payments"))
	f.api("orders", publicExposure("/orders"))
	f.accessRequest("r1", "payments", "billing", alice)
	f.decide("r1", v1alpha1.DecisionApproved)
	f.requestRound("r1")
	before, _ := f.consumerOf("billing")

	f.accessRequest("r2", "orders", "billing", alice)
	f.decide("r2", v1alpha1.DecisionApproved)
	f.requestRound("r2")
	expectRequest(t, f.accessRequestOf("r2"), v1alpha1.RequestStateApproved, "")
	after, _ := f.consumerOf("billing")
	if after.UID != before.UID || after.ResourceVersion != before.ResourceVersion {
		t.Error("the Consumer was written again")
	}
	if !f.hasAccess("orders", "billing") || !f.hasAccess("payments", "billing") {
		t.Error("an Access is missing")
	}
}

func TestApprovalIsRefusedWhenTheNameIsTaken(t *testing.T) {
	f := newFixture(t)
	f.api("payments", publicExposure("/payments"))
	f.ownedConsumer("owned-by-bob", bob)
	f.consumer("operators")
	f.accessRequest("other-owner", "payments", "owned-by-bob", alice)
	f.accessRequest("operator", "payments", "operators", alice)
	f.accessRequest("pending-of-bob", "payments", "contended", bob)
	f.accessRequest("alice-contends", "payments", "contended", alice)
	f.decide("other-owner", v1alpha1.DecisionApproved)
	f.decide("operator", v1alpha1.DecisionApproved)
	f.decide("alice-contends", v1alpha1.DecisionApproved)

	for _, name := range []string{"other-owner", "operator", "alice-contends"} {
		res := f.requestRound(name)
		expectRequest(t, f.accessRequestOf(name), v1alpha1.RequestStatePending, v1alpha1.ReasonNameInUse)
		if res.RequeueAfter == 0 {
			t.Errorf("%s: a refused approval is not looked at again", name)
		}
	}
	if f.hasAccess("payments", "owned-by-bob") || f.hasAccess("payments", "operators") || f.hasAccess("payments", "contended") {
		t.Error("an Access was given")
	}
	if c, _ := f.consumerOf("owned-by-bob"); c.Spec.Owner != bob {
		t.Error("the owner changed")
	}
	if c, _ := f.consumerOf("operators"); c.Spec.Owner != "" {
		t.Error("an Operator's Consumer was given an owner")
	}
	if _, ok := f.consumerOf("contended"); ok {
		t.Error("a Consumer was created for a name another person asked first")
	}

	// The name is free again once the Operator removes the Consumer.
	if err := kube.Delete(t.Context(), &v1alpha1.Consumer{ObjectMeta: metav1.ObjectMeta{Namespace: f.namespace, Name: "operators"}}); err != nil {
		t.Fatal(err)
	}
	f.requestRound("operator")
	expectRequest(t, f.accessRequestOf("operator"), v1alpha1.RequestStateApproved, "")
}

func TestApprovalIsAppliedOnceTheAPIAppears(t *testing.T) {
	f := newFixture(t)
	f.accessRequest("r1", "payments", "billing", alice)
	f.decide("r1", v1alpha1.DecisionApproved)
	f.requestRound("r1")
	expectRequest(t, f.accessRequestOf("r1"), v1alpha1.RequestStatePending, v1alpha1.ReasonAPINotRequestable)
	if _, ok := f.consumerOf("billing"); ok {
		t.Fatal("a Consumer was created without an API to give the Access on")
	}

	f.api("payments", nil)
	f.requestRound("r1")
	expectRequest(t, f.accessRequestOf("r1"), v1alpha1.RequestStatePending, v1alpha1.ReasonAPINotRequestable)

	a := f.getAPI("payments")
	d := publicExposure("/payments")
	a.Spec.Deployed = d
	f.update(a)
	f.requestRound("r1")
	r := f.accessRequestOf("r1")
	expectRequest(t, r, v1alpha1.RequestStateApproved, "")
	if r.Status.Reason != nil || !f.hasAccess("payments", "billing") {
		t.Errorf("status = %+v, access %v", r.Status, f.hasAccess("payments", "billing"))
	}
}

func TestApprovalCompletesAHalfDoneState(t *testing.T) {
	f := newFixture(t)
	f.api("payments", publicExposure("/payments"))
	// The controller stopped after the Consumer.
	f.ownedConsumer("billing", alice)
	f.accessRequest("r1", "payments", "billing", alice)
	f.decide("r1", v1alpha1.DecisionApproved)
	f.requestRound("r1")
	expectRequest(t, f.accessRequestOf("r1"), v1alpha1.RequestStateApproved, "")
	if !f.hasAccess("payments", "billing") {
		t.Error("the Access was not added")
	}
}

func TestAFailedWriteIsShownAndRetried(t *testing.T) {
	f := newFixture(t)
	f.api("payments", publicExposure("/payments"))
	f.accessRequest("r1", "payments", "billing", alice)
	f.decide("r1", v1alpha1.DecisionApproved)

	failing := true
	broken := interceptor.NewClient(kube, interceptor.Funcs{
		Patch: func(ctx context.Context, c client.WithWatch, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
			if _, ok := obj.(*v1alpha1.Api); ok && failing {
				return apierrors.NewServiceUnavailable("down")
			}
			return c.Patch(ctx, obj, patch, opts...)
		},
	})
	_, err := controller.NewAccessRequestReconciler(broken, f.options).Reconcile(t.Context(), f.request("r1"))
	if err == nil {
		t.Fatal("the failure was swallowed")
	}
	r := f.accessRequestOf("r1")
	expectRequest(t, r, v1alpha1.RequestStatePending, v1alpha1.ReasonWaitingForController)
	if c, ok := f.consumerOf("billing"); !ok || c.Spec.Owner != alice {
		t.Fatal("the Consumer is written before the Access")
	}

	failing = false
	f.requestRound("r1")
	r = f.accessRequestOf("r1")
	expectRequest(t, r, v1alpha1.RequestStateApproved, "")
	if !f.hasAccess("payments", "billing") {
		t.Error("the Access was not added on the retry")
	}
}

func TestAnApprovalAppliedTwiceChangesNothing(t *testing.T) {
	f := newFixture(t)
	f.api("payments", publicExposure("/payments"))
	f.accessRequest("r1", "payments", "billing", alice)
	f.decide("r1", v1alpha1.DecisionApproved)
	f.requestRound("r1")
	r, c, a := f.accessRequestOf("r1"), mustConsumer(t, f, "billing"), f.getAPI("payments")

	// Also from the state before the status was written.
	f.requestRound("r1")
	if got := f.accessRequestOf("r1"); got.ResourceVersion != r.ResourceVersion {
		t.Error("the request was written again")
	}
	if got := mustConsumer(t, f, "billing"); got.ResourceVersion != c.ResourceVersion {
		t.Error("the Consumer was written again")
	}
	if got := f.getAPI("payments"); got.ResourceVersion != a.ResourceVersion || len(got.Spec.Access) != 1 {
		t.Errorf("the Api was written again: %+v", got.Spec.Access)
	}

	// An approval that was applied, with the status lost, is applied again as is.
	r.Status = v1alpha1.AccessRequestStatus{}
	if err := kube.Status().Update(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	f.requestRound("r1")
	if got := f.getAPI("payments"); got.ResourceVersion != a.ResourceVersion {
		t.Error("the Access was added twice")
	}
	expectRequest(t, f.accessRequestOf("r1"), v1alpha1.RequestStateApproved, "")
}

func mustConsumer(t *testing.T, f *fixture, name string) *v1alpha1.Consumer {
	t.Helper()
	c, ok := f.consumerOf(name)
	if !ok {
		t.Fatalf("no Consumer %s", name)
	}
	return c
}

func TestRejectionAndWithdrawalOnlySetTheState(t *testing.T) {
	f := newFixture(t)
	f.api("payments", publicExposure("/payments"))
	f.accessRequest("rejected", "payments", "billing", alice)
	f.accessRequest("withdrawn", "payments", "shop", alice)
	f.decide("rejected", v1alpha1.DecisionRejected)
	f.decide("withdrawn", v1alpha1.DecisionWithdrawn)
	f.requestRound("rejected")
	f.requestRound("withdrawn")

	expectRequest(t, f.accessRequestOf("rejected"), v1alpha1.RequestStateRejected, "")
	expectRequest(t, f.accessRequestOf("withdrawn"), v1alpha1.RequestStateWithdrawn, "")
	for _, name := range []string{"billing", "shop"} {
		if _, ok := f.consumerOf(name); ok {
			t.Errorf("a Consumer %s was created", name)
		}
	}
	if len(f.getAPI("payments").Spec.Access) != 0 {
		t.Error("an Access was given")
	}
}

func TestAPendingRequestOfAWithdrawnOrDeletedAPIIsClosed(t *testing.T) {
	f := newFixture(t)
	f.api("withdrawn", publicExposure("/withdrawn"))
	f.api("deleted", publicExposure("/deleted"))
	f.accessRequest("r-withdrawn", "withdrawn", "billing", alice)
	f.accessRequest("r-deleted", "deleted", "shop", alice)
	f.accessRequest("r-missing", "never-existed", "other", alice)
	f.requestRound("r-withdrawn")

	a := f.getAPI("withdrawn")
	a.Spec.Deployed = nil
	f.update(a)
	if err := kube.Delete(t.Context(), f.getAPI("deleted")); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"r-withdrawn", "r-deleted", "r-missing"} {
		f.requestRound(name)
		r := f.accessRequestOf(name)
		expectRequest(t, r, v1alpha1.RequestStateRejected, v1alpha1.ReasonAPIUnavailable)
		d := r.Spec.Decision
		if d == nil || d.Value != v1alpha1.DecisionRejected || d.DecidedBy != controller.RequestsDecider ||
			d.Reason != "API no longer available" {
			t.Errorf("%s: decision = %+v", name, d)
		}
		if got := r.Status.Reason; got == nil || got.Code != v1alpha1.ReasonAPIUnavailable || got.Message == "" {
			t.Errorf("%s: status reason = %+v, want apiUnavailable", name, got)
		}
	}
	if _, ok := f.consumerOf("billing"); ok {
		t.Error("a Consumer was created")
	}
}

func TestAnApprovedRequestIsLeftAsAReceipt(t *testing.T) {
	f := newFixture(t)
	f.api("payments", publicExposure("/payments"))
	f.accessRequest("r1", "payments", "billing", alice)
	f.decide("r1", v1alpha1.DecisionApproved)
	f.requestRound("r1")

	a := f.getAPI("payments")
	a.Spec.Deployed = nil
	f.update(a)
	f.requestRound("r1")
	r := f.accessRequestOf("r1")
	expectRequest(t, r, v1alpha1.RequestStateApproved, "")
	if r.Spec.Decision.Value != v1alpha1.DecisionApproved || r.Spec.Decision.DecidedBy != bob {
		t.Errorf("decision = %+v", r.Spec.Decision)
	}

	if err := kube.Delete(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	f.requestRound("r1")
	expectRequest(t, f.accessRequestOf("r1"), v1alpha1.RequestStateApproved, "")
}

func TestDeletingTheConsumerLeavesTheRequests(t *testing.T) {
	f := newFixture(t)
	f.api("payments", publicExposure("/payments"))
	f.accessRequest("r1", "payments", "billing", alice)
	f.decide("r1", v1alpha1.DecisionApproved)
	f.requestRound("r1")

	if err := kube.Delete(t.Context(), mustConsumer(t, f, "billing")); err != nil {
		t.Fatal(err)
	}
	f.requestRound("r1")
	r := f.accessRequestOf("r1")
	expectRequest(t, r, v1alpha1.RequestStateApproved, "")
	if r.Status.ConsumerName != "billing" {
		t.Errorf("status = %+v", r.Status)
	}
	if _, ok := f.consumerOf("billing"); ok {
		t.Error("the Consumer was created again for a receipt")
	}
}

func TestDecidedRequestsAreDeletedAfterTheRetention(t *testing.T) {
	f := newFixture(t)
	clock := &clock{at: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)}
	f.options.Now = clock.now
	f.options.RequestRetention = 30 * 24 * time.Hour
	f.api("payments", publicExposure("/payments"))
	f.accessRequest("approved", "payments", "billing", alice)
	f.accessRequest("rejected", "payments", "shop", alice)
	f.accessRequest("withdrawn", "payments", "other", alice)
	f.accessRequest("pending", "payments", "waiting", alice)
	f.decide("approved", v1alpha1.DecisionApproved)
	f.decide("rejected", v1alpha1.DecisionRejected)
	f.decide("withdrawn", v1alpha1.DecisionWithdrawn)

	names := []string{"approved", "rejected", "withdrawn", "pending"}
	for _, name := range names[:3] {
		res := f.requestRound(name)
		if res.RequeueAfter < 29*24*time.Hour || res.RequeueAfter > 31*24*time.Hour {
			t.Errorf("%s: run again in %v", name, res.RequeueAfter)
		}
	}
	if res := f.requestRound("pending"); res.RequeueAfter != 0 {
		t.Errorf("a pending request is looked at again in %v", res.RequeueAfter)
	}

	clock.advance(29 * 24 * time.Hour)
	for _, name := range names {
		f.requestRound(name)
		if f.requestGone(name) {
			t.Errorf("%s was deleted before the retention", name)
		}
	}
	clock.advance(2 * 24 * time.Hour)
	for _, name := range names[:3] {
		f.requestRound(name)
		if !f.requestGone(name) {
			t.Errorf("%s was not deleted after the retention", name)
		}
	}
	clock.advance(10 * 365 * 24 * time.Hour)
	f.requestRound("pending")
	if f.requestGone("pending") {
		t.Error("a pending request expired")
	}
	if !f.hasAccess("payments", "billing") {
		t.Error("the Access went with the receipt")
	}
}

func TestWithoutARetentionNothingIsDeleted(t *testing.T) {
	f := newFixture(t)
	clock := &clock{at: time.Now()}
	f.options.Now = clock.now
	f.api("payments", publicExposure("/payments"))
	f.accessRequest("r1", "payments", "billing", alice)
	f.decide("r1", v1alpha1.DecisionRejected)
	f.requestRound("r1")
	clock.advance(1000 * 24 * time.Hour)
	f.requestRound("r1")
	if f.requestGone("r1") {
		t.Error("deleted without a retention")
	}
}

// Two decisions at once: the write of the second one finds the request changed
// and fails, so the first wins.
func TestOfTwoDecisionsAtOnceTheFirstWins(t *testing.T) {
	f := newFixture(t)
	f.api("payments", publicExposure("/payments"))
	f.accessRequest("r1", "payments", "billing", alice)

	first, second := f.accessRequestOf("r1"), f.accessRequestOf("r1")
	first.Spec.Decision = &v1alpha1.Decision{Value: v1alpha1.DecisionApproved, DecidedBy: bob}
	second.Spec.Decision = &v1alpha1.Decision{Value: v1alpha1.DecisionRejected, DecidedBy: "oidc:carol@example.com"}
	if err := kube.Update(t.Context(), first); err != nil {
		t.Fatal(err)
	}
	if err := kube.Update(t.Context(), second); !apierrors.IsConflict(err) {
		t.Fatalf("the second decision: %v", err)
	}
	f.requestRound("r1")
	expectRequest(t, f.accessRequestOf("r1"), v1alpha1.RequestStateApproved, "")
}

// The controller closing a request of a withdrawn API meets a person who
// decided at the same moment: it reads again and the person wins.
func TestTheControllerYieldsToADecisionThatArrivedFirst(t *testing.T) {
	f := newFixture(t)
	f.api("payments", nil)
	f.accessRequest("r1", "payments", "billing", alice)

	racing := interceptor.NewClient(kube, interceptor.Funcs{
		Update: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
			if _, ok := obj.(*v1alpha1.AccessRequest); ok {
				// The person decides just before the write of the controller.
				f.decide("r1", v1alpha1.DecisionWithdrawn)
			}
			return c.Update(ctx, obj, opts...)
		},
	})
	res, err := controller.NewAccessRequestReconciler(racing, f.options).Reconcile(t.Context(), f.request("r1"))
	if err != nil || res.RequeueAfter == 0 {
		t.Fatalf("result = %+v, error = %v", res, err)
	}
	if d := f.accessRequestOf("r1").Spec.Decision; d == nil || d.Value != v1alpha1.DecisionWithdrawn || d.DecidedBy != bob {
		t.Fatalf("decision = %+v", d)
	}
	f.requestRound("r1")
	expectRequest(t, f.accessRequestOf("r1"), v1alpha1.RequestStateWithdrawn, "")
}

func TestRequestsOfOtherNamespacesAndMissingOnesAreIgnored(t *testing.T) {
	f := newFixture(t)
	if res, err := controller.NewAccessRequestReconciler(kube, f.options).Reconcile(t.Context(), f.request("nothing")); err != nil || res != (reconcile.Result{}) {
		t.Errorf("result = %+v, error = %v", res, err)
	}
	other := reconcile.Request{NamespacedName: client.ObjectKey{Namespace: "elsewhere", Name: "r"}}
	if res, err := controller.NewAccessRequestReconciler(kube, f.options).Reconcile(t.Context(), other); err != nil || res != (reconcile.Result{}) {
		t.Errorf("result = %+v, error = %v", res, err)
	}
}

// The running controller applies a request that waited for its API, and closes
// the pending ones of an API that is withdrawn, from the events alone.
func TestRunAppliesAndClosesRequests(t *testing.T) {
	f := newFixture(t)
	start(t, restConfig, f.options)
	f.accessRequest("approved", "payments", "billing", alice)
	f.decide("approved", v1alpha1.DecisionApproved)
	eventually(t, "the approval waiting for its API", func() bool {
		r := f.accessRequestOf("approved")
		return r.Status.Reason != nil && r.Status.Reason.Code == v1alpha1.ReasonAPINotRequestable
	})

	f.api("payments", publicExposure("/payments"))
	eventually(t, "the approval applied", func() bool {
		return f.accessRequestOf("approved").Status.State == v1alpha1.RequestStateApproved && f.hasAccess("payments", "billing")
	})

	f.accessRequest("waiting", "payments", "shop", bob)
	eventually(t, "the request pending", func() bool { return f.accessRequestOf("waiting").Status.State == v1alpha1.RequestStatePending })
	a := f.getAPI("payments")
	a.Spec.Deployed = nil
	f.update(a)
	eventually(t, "the request closed", func() bool { return f.accessRequestOf("waiting").Status.State == v1alpha1.RequestStateRejected })
	if f.accessRequestOf("approved").Status.State != v1alpha1.RequestStateApproved {
		t.Error("the receipt changed")
	}
}
