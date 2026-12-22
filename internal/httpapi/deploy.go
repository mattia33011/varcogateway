// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/history"
)

// Deploy, withdraw, discard and delete. Each one writes the Api resource and
// nothing else: what answers is generated from `spec.deployed` by the
// controller, which tells when it has caught up through the status. The answer
// of an operation is the API as it was written, so its status is the one the
// controller gave to an earlier generation, or none: a status is repeated only
// while it is current.

// DeployApi makes the draft the deployed version. It writes `spec.deployed` only
// if every preliminary check passes for the draft whose revision the person
// saw. What already answers is not touched by a deploy that is refused, and it
// goes on answering until the controller applies the new version.
//
// A deploy with nothing pending, which is how a failure is tried again, writes
// the same version and a new deploy request (an annotation, which leaves the
// generation as it is): the controller honours each request once, so a route
// it took away for answering without a key is written again and checked, and
// not by a resync alone. The status stays the one it last confirmed.
func (o operations) DeployApi(ctx context.Context, request DeployApiRequestObject) (DeployApiResponseObject, error) {
	cluster, err := o.reader()
	if err != nil {
		return nil, err
	}
	api, rest, err := o.change(ctx, cluster, request.ApiName, "deploy", func(api *v1alpha1.Api, rest around) error {
		if err := o.seenDraft(api, request.Body.DraftRevision); err != nil {
			return err
		}
		blockers := o.deployBlockers(api, rest.apis)
		if len(blockers) == 0 {
			var err error
			if blockers, err = o.serviceBlockers(ctx, cluster, api.Spec.Draft); err != nil {
				return err
			}
		}
		if len(blockers) > 0 {
			problem := NewProblem(http.StatusUnprocessableEntity, ProblemCodeDeployBlocked,
				"The API cannot be deployed: nothing was written.")
			problem.Blockers = new(toReasons(blockers))
			return &refusal{problem: problem}
		}
		api.Spec.Deployed = api.Spec.Draft.DeepCopy()
		// Also when nothing changed: this is how a retry reaches the controller.
		request, err := newDeployRequest()
		if err != nil {
			return err
		}
		if api.Annotations == nil {
			api.Annotations = map[string]string{}
		}
		api.Annotations[v1alpha1.AnnotationDeployRequest] = request
		return nil
	})
	if err != nil {
		return nil, err
	}
	return DeployApi202JSONResponse(o.detail(api, rest.apis, rest.keys)), nil
}

// newDeployRequest returns a value that has never been used before.
func newDeployRequest() (string, error) {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("make a deploy request: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

// seenDraft refuses what a person may not ask for, whatever the checks say:
// the API is going away, or the draft is not the one that was seen.
func (o operations) seenDraft(api *v1alpha1.Api, revision string) error {
	switch {
	case !api.DeletionTimestamp.IsZero():
		return refuse(http.StatusConflict, ProblemCodeResourceDeleting, "The API is being deleted.")
	case fingerprint(api.Spec.Draft) != revision:
		return refuse(http.StatusConflict, ProblemCodeRevisionMismatch, "The draft has changed since it was read.")
	}
	return nil
}

// serviceBlockers checks, for a backend that is a Service, that the Service
// exists and has the chosen port: a route to a port it does not have is
// accepted by the Gateway and answers 503. The Service is read only after the
// checks of the configuration, which keep its namespace within those allowed.
// When it cannot be read the deploy is refused as the cluster being unavailable:
// the check is not skipped.
func (o operations) serviceBlockers(ctx context.Context, cluster *history.Client,
	e v1alpha1.Exposure) ([]v1alpha1.Reason, error) {
	b := normalized(e).Backend
	if b == nil || b.Type != v1alpha1.BackendTypeService || b.Service == nil {
		return nil, nil
	}
	namespace := string(b.Service.Namespace)
	if namespace == "" {
		namespace = o.namespace
	}
	var service corev1.Service
	switch err := cluster.Get(ctx, client.ObjectKey{Namespace: namespace, Name: b.Service.Name}, &service); {
	case apierrors.IsNotFound(err):
		return []v1alpha1.Reason{reason(v1alpha1.ReasonBackendNotFound, "backend.service.name",
			"The Service %s/%s does not exist.", namespace, b.Service.Name)}, nil
	case err != nil:
		return nil, clusterFailure(fmt.Sprintf("read the Service %s/%s", namespace, b.Service.Name), err)
	}
	var offered []string
	for _, p := range service.Spec.Ports {
		// A route forwards to TCP only.
		if p.Protocol != "" && p.Protocol != corev1.ProtocolTCP {
			continue
		}
		if p.Port == int32(b.Service.Port) {
			return nil, nil
		}
		offered = append(offered, strconv.Itoa(int(p.Port)))
	}
	slices.Sort(offered)
	available := "it has no TCP port"
	if len(offered) > 0 {
		available = "its TCP ports are " + strings.Join(offered, ", ")
	}
	return []v1alpha1.Reason{reason(v1alpha1.ReasonBackendNotFound, "backend.service.port",
		"The Service %s/%s has no TCP port %d: %s.", namespace, b.Service.Name, b.Service.Port, available)}, nil
}

// WithdrawApi removes `spec.deployed` and nothing else: the draft, the accesses
// and the keys stay. The controller then removes the route, and the API is
// `withdrawing` until it has.
func (o operations) WithdrawApi(ctx context.Context, request WithdrawApiRequestObject) (WithdrawApiResponseObject, error) {
	cluster, err := o.reader()
	if err != nil {
		return nil, err
	}
	api, rest, err := o.change(ctx, cluster, request.ApiName, "withdraw", func(api *v1alpha1.Api, _ around) error {
		switch {
		case !api.DeletionTimestamp.IsZero():
			return refuse(http.StatusConflict, ProblemCodeResourceDeleting, "The API is being deleted.")
		case api.Spec.Deployed == nil:
			return refuse(http.StatusConflict, ProblemCodeNotDeployed, "The API is not deployed.")
		}
		api.Spec.Deployed = nil
		return nil
	})
	if err != nil {
		return nil, err
	}
	out := o.detail(api, rest.apis, rest.keys)
	// The controller may not have looked at the API since it was deployed, so
	// that no status says that something answers: it is taken down all the same.
	if out.Status == nil {
		out.Status = new(ApiStatusWithdrawing)
		out.Reason = toReasonPointer(&v1alpha1.Reason{Code: v1alpha1.ReasonWaitingForController, Message: notLooked})
	}
	return WithdrawApi202JSONResponse(out), nil
}

// DiscardChanges resets the draft to the deployed version. Nothing else is
// written, the deployed version included.
func (o operations) DiscardChanges(ctx context.Context, request DiscardChangesRequestObject) (DiscardChangesResponseObject, error) {
	cluster, err := o.reader()
	if err != nil {
		return nil, err
	}
	api, rest, err := o.change(ctx, cluster, request.ApiName, "discard the changes of", func(api *v1alpha1.Api, _ around) error {
		if err := o.seenDraft(api, request.Body.DraftRevision); err != nil {
			return err
		}
		if api.Spec.Deployed == nil {
			return refuse(http.StatusConflict, ProblemCodeNotDeployed, "The API is not deployed: there is nothing to go back to.")
		}
		api.Spec.Draft = *api.Spec.Deployed.DeepCopy()
		return nil
	})
	if err != nil {
		return nil, err
	}
	return DiscardChanges200JSONResponse(o.detail(api, rest.apis, rest.keys)), nil
}

// DeleteApi deletes an API, deployed or not. The controller holds it with a
// finalizer until the route and what protects it are gone, in that order, and
// the API is `deleting` until then. Deleting one that is being deleted is not
// an error.
func (o operations) DeleteApi(ctx context.Context, request DeleteApiRequestObject) (DeleteApiResponseObject, error) {
	cluster, err := o.reader()
	if err != nil {
		return nil, err
	}
	api, err := o.readAPI(ctx, cluster, request.ApiName)
	if err != nil {
		return nil, err
	}
	if !api.DeletionTimestamp.IsZero() {
		return DeleteApi202Response{}, nil
	}
	// Only the API that was read: not one that took its name meanwhile.
	uid := api.UID
	switch err := cluster.Delete(ctx, api, client.Preconditions{UID: &uid}); {
	case apierrors.IsNotFound(err):
		return nil, noSuchAPI()
	case err != nil:
		return nil, clusterFailure("delete the API "+api.Name, err)
	}
	return DeleteApi202Response{}, nil
}
