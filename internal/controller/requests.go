// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
)

const (
	// RequestsDecider is the identity written as decidedBy when the controller
	// itself closes a request. It cannot be the identity of a person: those start
	// with the prefix of the login.
	RequestsDecider = "varco-controller"
	// apiGoneReason is the reason of the decision of a request closed because its
	// API is gone.
	apiGoneReason = "API no longer available"
)

// DefaultRequestRetention is how long a decided access request is kept.
const DefaultRequestRetention = 90 * 24 * time.Hour

// NewAccessRequestReconciler returns the reconciler of the access requests. It
// applies the approval of a request (the Consumer of the owner, then the
// Access to the Api, then the status), closes the pending requests of an API
// that is gone, tells the state of every request in its status and deletes the
// decided ones once Options.RequestRetention has passed. Only one
// reconciliation may run at a time: two approvals of the same name could race.
// The client must read from the API server, not from a cache.
func NewAccessRequestReconciler(cluster client.Client, o Options) reconcile.Reconciler {
	return reconcile.Func((&reconciler{cluster: cluster, options: withLogger(o)}).reconcileRequest)
}

func (r *reconciler) now() time.Time {
	if r.options.Now != nil {
		return r.options.Now()
	}
	return time.Now()
}

func (r *reconciler) reconcileRequest(ctx context.Context, request reconcile.Request) (reconcile.Result, error) {
	if request.Namespace != r.options.Namespace {
		return reconcile.Result{}, nil
	}
	var req v1alpha1.AccessRequest
	if err := r.cluster.Get(ctx, request.NamespacedName, &req); err != nil {
		return reconcile.Result{}, client.IgnoreNotFound(err)
	}
	if !req.DeletionTimestamp.IsZero() {
		return reconcile.Result{}, nil
	}

	if req.Spec.Decision == nil {
		gone, err := r.requestedAPIGone(ctx, &req)
		if err != nil {
			return reconcile.Result{}, err
		}
		if !gone {
			return r.reportRequest(ctx, &req, v1alpha1.AccessRequestStatus{State: v1alpha1.RequestStatePending}, reconcile.Result{})
		}
		// The decision is written with the version that was read: a person who
		// decided meanwhile wins, and the request is read again.
		req.Spec.Decision = &v1alpha1.Decision{
			Value: v1alpha1.DecisionRejected, DecidedBy: RequestsDecider, Reason: apiGoneReason,
		}
		if err := r.cluster.Update(ctx, &req); err != nil {
			if apierrors.IsNotFound(err) {
				return reconcile.Result{}, nil
			}
			return retryOnConflict(err)
		}
		r.options.Logger.InfoContext(ctx, "request closed: the API is gone", "request", req.Name, "api", req.Spec.APIName)
	}

	if req.Spec.Decision.Value == v1alpha1.DecisionApproved {
		return r.approveRequest(ctx, &req)
	}
	state := v1alpha1.RequestStateRejected
	if req.Spec.Decision.Value == v1alpha1.DecisionWithdrawn {
		state = v1alpha1.RequestStateWithdrawn
	}
	status := r.decided(&req, state, "")
	if d := req.Spec.Decision; d.DecidedBy == RequestsDecider && d.Reason == apiGoneReason {
		// Closed by the controller, in this round or one that came before it.
		status.Reason = &v1alpha1.Reason{
			Code:    v1alpha1.ReasonAPIUnavailable,
			Message: "The API was withdrawn or deleted, so the request was closed: " + apiGoneReason + ".",
		}
	}
	return r.reportRequest(ctx, &req, status, reconcile.Result{})
}

// decided is the status of a request that was decided and applied. The time of
// the decision is that of the first round that saw it so, and is kept.
func (r *reconciler) decided(req *v1alpha1.AccessRequest, state v1alpha1.RequestState, consumer v1alpha1.ConsumerName) v1alpha1.AccessRequestStatus {
	at := req.Status.DecidedAt
	if at == nil {
		at = &metav1.Time{Time: r.now()}
	}
	return v1alpha1.AccessRequestStatus{State: state, ConsumerName: consumer, DecidedAt: at}
}

// requestedAPIGone tells whether the API of a request is deleted or withdrawn.
func (r *reconciler) requestedAPIGone(ctx context.Context, req *v1alpha1.AccessRequest) (bool, error) {
	var api v1alpha1.Api
	found, err := r.find(ctx, string(req.Spec.APIName), &api)
	if err != nil {
		return false, err
	}
	return !available(found, &api), nil
}

func available(found bool, api *v1alpha1.Api) bool {
	return found && api.DeletionTimestamp.IsZero() && api.Spec.Deployed != nil
}

// approveRequest applies an approval that is not applied yet, in the order that
// leaves a state the next round completes: the Consumer, then the Access, then
// the status. An approval that cannot be applied is told in the status, and is
// tried again.
func (r *reconciler) approveRequest(ctx context.Context, req *v1alpha1.AccessRequest) (reconcile.Result, error) {
	// An applied approval is a receipt: what happens to the Consumer or to the
	// Api afterwards does not concern it.
	if req.Status.State == v1alpha1.RequestStateApproved {
		return r.retain(ctx, req)
	}
	refusal, err := r.applyApproval(ctx, req)
	switch {
	case err != nil && (apierrors.IsConflict(err) || apierrors.IsAlreadyExists(err)):
		// Somebody wrote first: read again.
		return reconcile.Result{RequeueAfter: lostRace}, nil
	case err != nil:
		reason := because(v1alpha1.ReasonWaitingForController, "", "The approval is not applied yet and is tried again: %v", err)
		if _, reportErr := r.reportRequest(ctx, req, v1alpha1.AccessRequestStatus{State: v1alpha1.RequestStatePending, Reason: reason}, reconcile.Result{}); reportErr != nil {
			err = errors.Join(err, reportErr)
		}
		return reconcile.Result{}, err
	case refusal != nil:
		// What may change it is watched; the round is a safety net.
		return r.reportRequest(ctx, req, v1alpha1.AccessRequestStatus{State: v1alpha1.RequestStatePending, Reason: refusal},
			reconcile.Result{RequeueAfter: resync})
	}
	status := r.decided(req, v1alpha1.RequestStateApproved, req.Spec.Application)
	return r.reportRequest(ctx, req, status, reconcile.Result{})
}

// applyApproval does the writes of an approval. A refusal is an approval that
// cannot be applied as things are; an error is any failure.
func (r *reconciler) applyApproval(ctx context.Context, req *v1alpha1.AccessRequest) (*v1alpha1.Reason, error) {
	var api v1alpha1.Api
	found, err := r.find(ctx, string(req.Spec.APIName), &api)
	if err != nil {
		return nil, err
	}
	if !available(found, &api) {
		return because(v1alpha1.ReasonAPINotRequestable, "",
			"The API %s is no longer available: it is withdrawn or deleted. The approval is applied if it is deployed again.",
			req.Spec.APIName), nil
	}

	// The name is checked again, as it may have been taken since the request.
	name := string(req.Spec.Application)
	var consumer v1alpha1.Consumer
	exists, err := r.find(ctx, name, &consumer)
	if err != nil {
		return nil, err
	}
	switch {
	case exists && !consumer.DeletionTimestamp.IsZero():
		return because(v1alpha1.ReasonInvalidResource, "",
			"The Consumer %s is being deleted. The approval is applied once it is gone.", name), nil
	case exists && consumer.Spec.Owner != req.Spec.Requester:
		return nameInUse(name), nil
	}
	var requests v1alpha1.AccessRequestList
	if err := r.cluster.List(ctx, &requests, client.InNamespace(r.options.Namespace)); err != nil {
		return nil, fmt.Errorf("list the access requests: %w", err)
	}
	if slices.ContainsFunc(requests.Items, func(other v1alpha1.AccessRequest) bool {
		return other.Name != req.Name && other.Spec.Application == req.Spec.Application &&
			other.Spec.Requester != req.Spec.Requester && other.Spec.Decision == nil && other.DeletionTimestamp.IsZero()
	}) {
		return nameInUse(name), nil
	}

	if !exists {
		consumer = v1alpha1.Consumer{
			ObjectMeta: metav1.ObjectMeta{Namespace: r.options.Namespace, Name: name},
			Spec:       v1alpha1.ConsumerSpec{Owner: req.Spec.Requester},
		}
		if err := r.cluster.Create(ctx, &consumer); err != nil {
			return nil, fmt.Errorf("create the Consumer %s: %w", name, err)
		}
		r.options.Logger.InfoContext(ctx, "consumer created by an approval", "consumer", name, "request", req.Name)
	}
	if err := r.addAccess(ctx, &api, v1alpha1.ConsumerName(name)); err != nil {
		return nil, err
	}
	return nil, nil
}

func nameInUse(name string) *v1alpha1.Reason {
	return because(v1alpha1.ReasonNameInUse, "",
		"The name %s is already in use by another owner, by a Consumer of an Operator or by a pending request of another person.", name)
}

// addAccess adds a Consumer to spec.access of an API, only if the API is still
// as it was read: the panel and Varco write the same list.
func (r *reconciler) addAccess(ctx context.Context, api *v1alpha1.Api, consumer v1alpha1.ConsumerName) error {
	if slices.ContainsFunc(api.Spec.Access, func(a v1alpha1.Access) bool { return a.ConsumerName == consumer }) {
		return nil
	}
	before := api.DeepCopy()
	api.Spec.Access = append(api.Spec.Access, v1alpha1.Access{ConsumerName: consumer})
	patch := client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{})
	if err := r.cluster.Patch(ctx, api, patch); err != nil {
		return fmt.Errorf("give the Consumer %s the Access to the API %s: %w", consumer, api.Name, err)
	}
	r.options.Logger.InfoContext(ctx, "access added by an approval", "api", api.Name, "consumer", consumer)
	return nil
}

// reportRequest writes the status of a request if it differs, then applies the
// retention to a request that is decided and applied.
func (r *reconciler) reportRequest(ctx context.Context, req *v1alpha1.AccessRequest, status v1alpha1.AccessRequestStatus, result reconcile.Result) (reconcile.Result, error) {
	if !equality.Semantic.DeepEqual(req.Status, status) {
		req.Status = status
		if err := r.cluster.Status().Update(ctx, req); err != nil {
			if apierrors.IsNotFound(err) {
				return reconcile.Result{}, nil
			}
			return retryOnConflict(err)
		}
	}
	if status.DecidedAt != nil {
		return r.retain(ctx, req)
	}
	return result, nil
}

// retain deletes a decided request once the retention has passed since the
// decision, and otherwise asks to be run again then. Without a retention
// nothing is deleted.
func (r *reconciler) retain(ctx context.Context, req *v1alpha1.AccessRequest) (reconcile.Result, error) {
	if r.options.RequestRetention <= 0 || req.Status.DecidedAt == nil {
		return reconcile.Result{}, nil
	}
	left := req.Status.DecidedAt.Add(r.options.RequestRetention).Sub(r.now())
	if left > 0 {
		return reconcile.Result{RequeueAfter: left + lostRace}, nil
	}
	uid := req.UID
	if err := r.cluster.Delete(ctx, req, client.Preconditions{UID: &uid}); client.IgnoreNotFound(err) != nil {
		return reconcile.Result{}, fmt.Errorf("delete the access request %s: %w", req.Name, err)
	}
	r.options.Logger.InfoContext(ctx, "decided request deleted after its retention", "request", req.Name)
	return reconcile.Result{}, nil
}
