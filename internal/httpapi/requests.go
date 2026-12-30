// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/history"
	"github.com/mattia33011/varcogateway/internal/permissions"
	"github.com/mattia33011/varcogateway/internal/session"
)

// Access requests. The panel only writes an AccessRequest: a new one, or the
// decision of an existing one, once. The controller applies the decision, so the
// state that the panel tells is always the one the controller confirmed.

// requestNamePrefix starts the generated name of every request.
const requestNamePrefix = "req-"

func noSuchRequest() error {
	return refuse(http.StatusNotFound, ProblemCodeNotFound, "There is no such request.")
}

func alreadyDecided() error {
	return refuse(http.StatusConflict, ProblemCodeAlreadyDecided, "The request has already been decided.")
}

// unchecked is the failure of a permission that could not be asked.
func unchecked(err error) error { return fmt.Errorf("%w: %w", errClusterUnavailable, err) }

func (o operations) readRequest(ctx context.Context, cluster *history.Client, id string) (*v1alpha1.AccessRequest, error) {
	var r v1alpha1.AccessRequest
	err := cluster.Get(ctx, client.ObjectKey{Namespace: o.namespace, Name: id}, &r)
	switch {
	case apierrors.IsNotFound(err):
		return nil, noSuchRequest()
	case err != nil:
		return nil, clusterFailure("read the request "+id, err)
	}
	return &r, nil
}

// readRequests lists every request, newest first.
func (o operations) readRequests(ctx context.Context, cluster *history.Client) ([]v1alpha1.AccessRequest, error) {
	var list v1alpha1.AccessRequestList
	if err := cluster.List(ctx, &list, client.InNamespace(o.namespace)); err != nil {
		return nil, clusterFailure("list the requests", err)
	}
	slices.SortFunc(list.Items, func(a, b v1alpha1.AccessRequest) int {
		if c := b.CreationTimestamp.Compare(a.CreationTimestamp.Time); c != 0 {
			return c
		}
		// The time has a resolution of one second: of two requests made in the
		// same second, the one still waiting is the newer (it was asked after
		// the decided one), whatever its generated name.
		aPending, bPending := shownState(&a) == v1alpha1.RequestStatePending, shownState(&b) == v1alpha1.RequestStatePending
		if aPending != bPending {
			if aPending {
				return -1
			}
			return 1
		}
		return strings.Compare(b.Name, a.Name)
	})
	return list.Items, nil
}

// shownState is the state of a request as the controller confirmed it. A request
// that the controller has not seen yet is pending.
func shownState(r *v1alpha1.AccessRequest) v1alpha1.RequestState {
	if r.Status.State == "" {
		return v1alpha1.RequestStatePending
	}
	return r.Status.State
}

// decidedState is the state that a request is heading for: what its decision
// says, whether or not the controller has applied it. It decides what a request
// blocks, so that a request being withdrawn does not block a new one.
func decidedState(r *v1alpha1.AccessRequest) v1alpha1.RequestState {
	if r.Spec.Decision == nil {
		return v1alpha1.RequestStatePending
	}
	switch r.Spec.Decision.Value {
	case v1alpha1.DecisionApproved:
		return v1alpha1.RequestStateApproved
	case v1alpha1.DecisionWithdrawn:
		return v1alpha1.RequestStateWithdrawn
	default:
		return v1alpha1.RequestStateRejected
	}
}

// requestView is a request as the contract tells it. consumers, when not nil, is
// the set of the Consumers that exist, to tell a receipt of a removed one.
func requestView(r *v1alpha1.AccessRequest, consumers map[string]bool) AccessRequest {
	state := shownState(r)
	out := AccessRequest{
		Id: r.Name, ApiName: string(r.Spec.APIName), Application: string(r.Spec.Application),
		Reason: optional(r.Spec.Reason), Requester: r.Spec.Requester,
		State: RequestState(state), CreatedAt: r.CreationTimestamp.UTC(),
		StatusReason: toReasonPointer(r.Status.Reason),
	}
	if at := r.Status.DecidedAt; at != nil {
		out.DecidedAt = new(at.UTC())
	}
	if d := r.Spec.Decision; d != nil {
		out.DecidedBy, out.DecisionReason = optional(d.DecidedBy), optional(d.Reason)
	}
	if consumers != nil && state == v1alpha1.RequestStateApproved {
		consumer := cmp.Or(string(r.Status.ConsumerName), string(r.Spec.Application))
		if !consumers[consumer] {
			out.ApplicationRemoved = new(true)
		}
	}
	return out
}

// consumerSet is the names of the Consumers that exist and are not being deleted.
func consumerSet(consumers []v1alpha1.Consumer) map[string]bool {
	out := make(map[string]bool, len(consumers))
	for i := range consumers {
		if consumers[i].DeletionTimestamp.IsZero() {
			out[consumers[i].Name] = true
		}
	}
	return out
}

// previousOutcome is how the last request of the same person for the same API
// and application ended, apart from this one.
func previousOutcome(r *v1alpha1.AccessRequest, all []v1alpha1.AccessRequest) *PreviousOutcome {
	var last *v1alpha1.AccessRequest
	for i := range all {
		other := &all[i]
		if other.Name == r.Name || other.Spec.Requester != r.Spec.Requester ||
			other.Spec.APIName != r.Spec.APIName || other.Spec.Application != r.Spec.Application ||
			shownState(other) == v1alpha1.RequestStatePending || other.Status.DecidedAt == nil {
			continue
		}
		if last == nil || other.Status.DecidedAt.After(last.Status.DecidedAt.Time) {
			last = other
		}
	}
	if last == nil {
		return nil
	}
	return &PreviousOutcome{
		State: RequestState(shownState(last)), DecidedAt: last.Status.DecidedAt.UTC(),
		DecisionReason: optional(last.Spec.Decision.Reason),
	}
}

// isOperator tells whether the person is an Operator: one who creates Keys and
// owns nothing, and does not ask for anything.
func (o operations) isOperator(ctx context.Context, who session.Identity) (bool, error) {
	operator, err := o.permissions.IsOperator(ctx, who)
	if err != nil {
		return false, unchecked(err)
	}
	return operator, nil
}

// holdsName tells whether another request keeps an application name from a
// person: one pending (when pending is set) or approved but not yet applied. An
// applied approval is held by its Consumer.
func holdsName(r *v1alpha1.AccessRequest, pending bool) bool {
	switch decidedState(r) {
	case v1alpha1.RequestStatePending:
		return pending
	case v1alpha1.RequestStateApproved:
		return r.Status.State != v1alpha1.RequestStateApproved
	}
	return false
}

// nameInUse tells whether the name of an application is not for requester: a
// Consumer of an Operator or of another owner has it, or is being deleted with
// it, or the request of another person keeps it. except is the request that
// asks.
func nameInUse(application, requester, except string, consumers []v1alpha1.Consumer, requests []v1alpha1.AccessRequest, pending bool) bool {
	for i := range consumers {
		c := &consumers[i]
		if c.Name == application && (c.Spec.Owner != requester || !c.DeletionTimestamp.IsZero()) {
			return true
		}
	}
	return slices.ContainsFunc(requests, func(r v1alpha1.AccessRequest) bool {
		return r.Name != except && string(r.Spec.Application) == application &&
			r.Spec.Requester != requester && holdsName(&r, pending)
	})
}

func nameInUseProblem() error {
	return refuse(http.StatusConflict, ProblemCodeNameInUse, "This application name is already in use.")
}

// CreateRequest asks for an application to call an API.
func (o operations) CreateRequest(ctx context.Context, request CreateRequestRequestObject) (CreateRequestResponseObject, error) {
	who := admissionFrom(ctx).who
	operator, err := o.isOperator(ctx, who)
	if err != nil {
		return nil, err
	}
	if operator {
		return nil, refuse(http.StatusForbidden, ProblemCodeForbidden,
			"An Operator creates Keys directly and owns no application.")
	}
	cluster, err := o.reader()
	if err != nil {
		return nil, err
	}
	body := request.Body
	// Seen now, by name: whoever does not see the API learns nothing of it.
	if err := o.permissions.CanSeeAPI(ctx, who, body.ApiName); err != nil {
		if errors.Is(err, permissions.ErrDenied) {
			return nil, noSuchAPI()
		}
		return nil, unchecked(err)
	}
	api, err := o.readAPI(ctx, cluster, body.ApiName)
	if err != nil {
		return nil, err
	}
	if api.Spec.Deployed == nil {
		return nil, noSuchAPI()
	}
	if why := o.notRequestable(api); why != nil {
		return nil, refuse(http.StatusConflict, ProblemCodeApiNotRequestable, why.Message)
	}

	unlock, err := o.lock(ctx, LockRequests)
	if err != nil {
		return nil, err
	}
	defer unlock()
	all, err := o.readRequests(ctx, cluster)
	if err != nil {
		return nil, err
	}
	consumers, err := o.readConsumers(ctx, cluster)
	if err != nil {
		return nil, err
	}
	pending, duplicate := 0, false
	for i := range all {
		r := &all[i]
		if r.Spec.Requester != who.User {
			continue
		}
		same := string(r.Spec.APIName) == body.ApiName && string(r.Spec.Application) == body.Application
		switch decidedState(r) {
		case v1alpha1.RequestStatePending:
			pending++
			duplicate = duplicate || same
		case v1alpha1.RequestStateApproved:
			// An approval counts for as long as the Access it gave is there.
			duplicate = duplicate || same && grantsAccess(api, body.Application)
		}
	}
	if duplicate {
		return nil, refuse(http.StatusConflict, ProblemCodeDuplicateRequest,
			"This application has already asked for this API.")
	}
	if nameInUse(body.Application, who.User, "", consumers, all, true) {
		return nil, nameInUseProblem()
	}
	if pending >= o.maxPending {
		return nil, refuse(http.StatusConflict, ProblemCodeRequestLimitReached,
			fmt.Sprintf("You have %d requests pending, which is the most allowed.", pending))
	}

	created := &v1alpha1.AccessRequest{
		ObjectMeta: metav1.ObjectMeta{Namespace: o.namespace, GenerateName: requestNamePrefix},
		Spec: v1alpha1.AccessRequestSpec{
			APIName: v1alpha1.ConsumerName(body.ApiName), Application: v1alpha1.ConsumerName(body.Application),
			Reason: value(body.Reason), Requester: who.User,
		},
	}
	switch err := cluster.Create(ctx, created); {
	case apierrors.IsInvalid(err):
		return nil, refusedByCluster(err)
	case err != nil:
		return nil, clusterFailure("create a request", err)
	}
	return CreateRequest201JSONResponse(requestView(created, nil)), nil
}

// hasAccess tells whether an API grants an application its Access.
func grantsAccess(api *v1alpha1.Api, application string) bool {
	return slices.ContainsFunc(api.Spec.Access, func(a v1alpha1.Access) bool { return string(a.ConsumerName) == application })
}

// ListRequests lists the requests of a Developer, or those that an approver can
// decide.
func (o operations) ListRequests(ctx context.Context, request ListRequestsRequestObject) (ListRequestsResponseObject, error) {
	who := admissionFrom(ctx).who
	operator, err := o.isOperator(ctx, who)
	if err != nil {
		return nil, err
	}
	cluster, err := o.reader()
	if err != nil {
		return nil, err
	}
	all, err := o.readRequests(ctx, cluster)
	if err != nil {
		return nil, err
	}
	consumers, err := o.readConsumers(ctx, cluster)
	if err != nil {
		return nil, err
	}
	known := consumerSet(consumers)
	wanted := func(r *v1alpha1.AccessRequest) bool {
		return request.Params.State == nil || RequestState(shownState(r)) == *request.Params.State
	}

	// Everybody lists their own. Whoever may create Keys, at either level, also
	// lists the requests of the APIs they may decide, and counts the others: the
	// by-name checks are only for the APIs of the requests in question, and nothing
	// of anybody else's request is shown to anyone else.
	var names []string
	for i := range all {
		if wanted(&all[i]) && all[i].Spec.Requester != who.User && !slices.Contains(names, string(all[i].Spec.APIName)) {
			names = append(names, string(all[i].Spec.APIName))
		}
	}
	approver, decidable, err := o.permissions.Deciding(ctx, who, names)
	if err != nil {
		return nil, unchecked(err)
	}
	var shown []*v1alpha1.AccessRequest
	undecidable := 0
	for i := range all {
		switch {
		case !wanted(&all[i]):
		case all[i].Spec.Requester == who.User:
			shown = append(shown, &all[i])
		case slices.Contains(decidable, string(all[i].Spec.APIName)):
			shown = append(shown, &all[i])
		case operator || approver:
			// An Operator without `create keys` counts them all; a Developer who is no
			// approver learns nothing.
			undecidable++
		}
	}
	items := make([]AccessRequest, len(shown))
	for i, r := range shown {
		items[i] = requestView(r, known)
		items[i].PreviousOutcome = previousOutcome(r, all)
	}
	return ListRequests200JSONResponse{Items: items, Undecidable: undecidable}, nil
}

// WithdrawRequest takes back a pending request, which only its requester can do.
func (o operations) WithdrawRequest(ctx context.Context, request WithdrawRequestRequestObject) (WithdrawRequestResponseObject, error) {
	who := admissionFrom(ctx).who
	cluster, err := o.reader()
	if err != nil {
		return nil, err
	}
	r, err := o.readRequest(ctx, cluster, request.RequestId)
	if err != nil {
		return nil, err
	}
	if r.Spec.Requester != who.User {
		return nil, refuse(http.StatusForbidden, ProblemCodeNotOwner, "Only who asked can withdraw a request.")
	}
	decided, err := o.decide(ctx, cluster, request.RequestId,
		v1alpha1.Decision{Value: v1alpha1.DecisionWithdrawn, DecidedBy: who.User}, nil)
	if err != nil {
		return nil, err
	}
	return WithdrawRequest202JSONResponse(requestView(decided, nil)), nil
}

// ApproveRequest records the approval of a request, which the controller applies.
func (o operations) ApproveRequest(ctx context.Context, request ApproveRequestRequestObject) (ApproveRequestResponseObject, error) {
	decided, err := o.judge(ctx, request.RequestId, v1alpha1.DecisionApproved, request.Body)
	if err != nil {
		return nil, err
	}
	return ApproveRequest202JSONResponse(requestView(decided, nil)), nil
}

// RejectRequest records the rejection of a request, which the controller applies.
func (o operations) RejectRequest(ctx context.Context, request RejectRequestRequestObject) (RejectRequestResponseObject, error) {
	decided, err := o.judge(ctx, request.RequestId, v1alpha1.DecisionRejected, request.Body)
	if err != nil {
		return nil, err
	}
	return RejectRequest202JSONResponse(requestView(decided, nil)), nil
}

// judge decides a request as an approver, who has the permissions for its API
// now, whatever they had when they listed it.
func (o operations) judge(ctx context.Context, id string, verdict v1alpha1.DecisionValue, body *DecisionRequest) (*v1alpha1.AccessRequest, error) {
	who := admissionFrom(ctx).who
	cluster, err := o.reader()
	if err != nil {
		return nil, err
	}
	r, err := o.readRequest(ctx, cluster, id)
	if err != nil {
		return nil, err
	}
	if err := o.permissions.AuthorizeDecision(ctx, who, string(r.Spec.APIName)); err != nil {
		if errors.Is(err, permissions.ErrDenied) {
			return nil, refuse(http.StatusForbidden, ProblemCodeForbidden, "You cannot decide the requests of this API.")
		}
		return nil, unchecked(err)
	}
	// Whoever decides their own request would give themselves what they ask for.
	if r.Spec.Requester == who.User {
		return nil, refuse(http.StatusForbidden, ProblemCodeForbidden,
			"You cannot decide your own request: withdraw it instead.")
	}
	d := v1alpha1.Decision{Value: verdict, DecidedBy: who.User}
	if body != nil {
		d.Reason = value(body.Reason)
	}
	if verdict != v1alpha1.DecisionApproved {
		return o.decide(ctx, cluster, id, d, nil)
	}
	// What the approval would create is checked as it is decided, with nobody
	// else asking at the same time.
	unlock, err := o.lock(ctx, LockRequests)
	if err != nil {
		return nil, err
	}
	defer unlock()
	return o.decide(ctx, cluster, id, d, func(r *v1alpha1.AccessRequest) error {
		consumers, err := o.readConsumers(ctx, cluster)
		if err != nil {
			return err
		}
		all, err := o.readRequests(ctx, cluster)
		if err != nil {
			return err
		}
		if nameInUse(string(r.Spec.Application), r.Spec.Requester, r.Name, consumers, all, false) {
			return nameInUseProblem()
		}
		return nil
	})
}

// decide writes the decision of a request that has none, and returns the
// request as written. The version that was read makes the write fail if the
// request changed meanwhile, as it does every time the controller writes its
// status: it is then read and judged again, so that the first decision wins and
// the others find the request decided. check runs on what was read.
func (o operations) decide(ctx context.Context, cluster *history.Client, id string, d v1alpha1.Decision,
	check func(*v1alpha1.AccessRequest) error) (*v1alpha1.AccessRequest, error) {
	for attempt := 1; ; attempt++ {
		r, err := o.readRequest(ctx, cluster, id)
		if err != nil {
			return nil, err
		}
		if r.Spec.Decision != nil {
			return nil, alreadyDecided()
		}
		if check != nil {
			if err := check(r); err != nil {
				return nil, err
			}
		}
		r.Spec.Decision = &d
		switch err := cluster.Update(ctx, r); {
		case err == nil:
			return r, nil
		case apierrors.IsNotFound(err):
			return nil, noSuchRequest()
		case apierrors.IsInvalid(err):
			// Another decision written in between is refused as invalid too.
			if again, readErr := o.readRequest(ctx, cluster, id); readErr == nil && again.Spec.Decision != nil {
				return nil, alreadyDecided()
			}
			return nil, refusedByCluster(err)
		case !apierrors.IsConflict(err) || attempt == writeAttempts:
			return nil, clusterFailure("decide the request "+id, err)
		}
		select {
		case <-ctx.Done():
			return nil, clusterFailure("decide the request "+id, ctx.Err())
		case <-time.After(time.Duration(attempt) * writePause):
		}
	}
}
