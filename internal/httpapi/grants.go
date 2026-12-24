// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/history"
)

// Accesses are the list `spec.access` of an Api, which takes effect without a
// deploy: they are written like any other change of an Api.

// errUnchanged stops a change that finds nothing to write.
var errUnchanged = errors.New("nothing to change")

func hasAccess(api *v1alpha1.Api, consumer string) int {
	return slices.IndexFunc(api.Spec.Access, func(a v1alpha1.Access) bool { return string(a.ConsumerName) == consumer })
}

// GrantAccess allows a Consumer to call an API. Granting what is granted is not
// an error.
func (o operations) GrantAccess(ctx context.Context, request GrantAccessRequestObject) (GrantAccessResponseObject, error) {
	cluster, err := o.reader()
	if err != nil {
		return nil, err
	}
	c, err := o.readConsumer(ctx, cluster, request.ConsumerName)
	if err != nil {
		return nil, err
	}
	if !c.DeletionTimestamp.IsZero() {
		return nil, refuse(http.StatusConflict, ProblemCodeResourceDeleting, "The consumer is being deleted.")
	}
	err = o.grant(ctx, cluster, request.ApiName, c.Name)
	if err != nil && !errors.Is(err, errUnchanged) {
		return nil, err
	}
	return GrantAccess202Response{}, nil
}

func (o operations) grant(ctx context.Context, cluster *history.Client, api, consumer string) error {
	_, _, err := o.change(ctx, cluster, api, "grant access to", func(api *v1alpha1.Api, _ around) error {
		switch {
		case !api.DeletionTimestamp.IsZero():
			return refuse(http.StatusConflict, ProblemCodeResourceDeleting, "The API is being deleted.")
		case hasAccess(api, consumer) >= 0:
			return errUnchanged
		}
		api.Spec.Access = append(api.Spec.Access, v1alpha1.Access{ConsumerName: v1alpha1.ConsumerName(consumer)})
		return nil
	})
	return err
}

// RemoveAccess takes an access away. It stays listed, `removing`, for as long as
// the controller reports it applied: that is read from its status, not
// supposed. Removing what is being removed is not an error.
func (o operations) RemoveAccess(ctx context.Context, request RemoveAccessRequestObject) (RemoveAccessResponseObject, error) {
	cluster, err := o.reader()
	if err != nil {
		return nil, err
	}
	_, _, err = o.change(ctx, cluster, request.ApiName, "remove an access of", func(api *v1alpha1.Api, _ around) error {
		i := hasAccess(api, request.ConsumerName)
		if i < 0 {
			if slices.ContainsFunc(api.Status.Access, func(s v1alpha1.AccessStatus) bool {
				return string(s.ConsumerName) == request.ConsumerName
			}) {
				return errUnchanged
			}
			return refuse(http.StatusNotFound, ProblemCodeNotFound, "This consumer has no access to the API.")
		}
		api.Spec.Access = slices.Delete(api.Spec.Access, i, i+1)
		return nil
	})
	if err != nil && !errors.Is(err, errUnchanged) {
		return nil, err
	}
	return RemoveAccess202Response{}, nil
}

// undoTimeout bounds the removal of what a failed request had created, which
// does not depend on the request still being there.
const undoTimeout = 15 * time.Second

// AddKeyToApi creates a Consumer, its first Key and the Access to an API, in this
// order, so that nothing may be accepted before the Key exists: the Access is
// last. If a step fails, what the request created is removed, and nothing else;
// that is the Key and the Consumer, found by the identity of the resources
// written. The answer is the one of the failed step.
//
// A process that dies between the steps leaves a Consumer, or a Consumer and a
// Key, with no Access to anything: they accept nothing, and nobody has seen the
// value. The history entries of the change stay unconfirmed. The Consumer holds
// its name: the person removes it, or revokes the Key and grants access.
func (o operations) AddKeyToApi(ctx context.Context, request AddKeyToApiRequestObject) (AddKeyToApiResponseObject, error) {
	cluster, err := o.reader()
	if err != nil {
		return nil, err
	}
	rest, err := o.surroundings(ctx, cluster)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(rest.apis, func(a v1alpha1.Api) bool { return a.Name == request.ApiName })
	switch {
	case i < 0:
		return nil, noSuchAPI()
	case !rest.apis[i].DeletionTimestamp.IsZero():
		return nil, refuse(http.StatusConflict, ProblemCodeResourceDeleting, "The API is being deleted.")
	}

	if err := o.checkLifetime(request.Body.ExpiresAt); err != nil {
		return nil, err
	}
	environment := o.environmentOf(shownExposure(&rest.apis[i]))
	if environment == "" && len(o.environments) > 0 {
		return nil, refuse(http.StatusUnprocessableEntity, ProblemCodeValidationFailed,
			"Choose the Gateway of this API first: the key is for its environment.",
			FieldError{Field: "name", Message: "The API has no Gateway yet, so the key would have no environment."})
	}
	consumer, err := o.claimConsumer(ctx, cluster, request.Body.Name, rest)
	if err != nil {
		return nil, err
	}
	key, value, err := o.issue(ctx, cluster, consumer.Name, newKey{
		expiresAt: request.Body.ExpiresAt, environment: v1alpha1.EnvironmentName(environment),
	})
	if err != nil {
		o.undo(ctx, cluster, consumer)
		return nil, err
	}
	if err := o.grant(ctx, cluster, request.ApiName, consumer.Name); err != nil && !errors.Is(err, errUnchanged) {
		o.undo(ctx, cluster, key, consumer)
		return nil, err
	}
	return AddKeyToApi201JSONResponse{o.keyCreated(consumer.Name, key, value)}, nil
}

// undo removes what a request has created, each exactly as it was written. It
// cannot fail the request, which already has its error: what stays is logged by
// name, for the person to remove.
func (o operations) undo(ctx context.Context, cluster *history.Client, created ...client.Object) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), undoTimeout)
	defer cancel()
	for _, obj := range created {
		uid := obj.GetUID()
		switch err := cluster.Delete(ctx, obj, client.Preconditions{UID: &uid}); {
		case err == nil, apierrors.IsNotFound(err):
		default:
			o.logger.ErrorContext(ctx, "a failed add key could not remove what it had created",
				"kind", fmt.Sprintf("%T", obj), "name", obj.GetName(), "error", err)
		}
	}
}
