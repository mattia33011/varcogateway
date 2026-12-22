// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"
	"fmt"
	"slices"

	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
)

// Access of a Consumer to an API is told in status.access, one entry for each
// Consumer of spec.access of a deployed Protected API, and for each Consumer
// taken out of it for as long as the Gateway may still accept its Keys.
//
//   - active: the API is ready, a request without a key was seen refused, and
//     its resources have been left alone since the last change, so the Gateway
//     has applied the Keys;
//   - waiting: the API is not ready yet, or has not settled, and the reason says
//     what for;
//   - error: the API is in error, or the Consumer does not exist: the Access
//     opens nothing, and the reason says why;
//   - removing: the Consumer is being deleted, or was taken out of spec.access
//     and the Gateway may still accept its Keys. It is dropped once the API has
//     settled without them, or once no route of the API answers.
//
// A Public API, an API that is not deployed or being deleted has no entries:
// nothing it says depends on an Access.
func (r *reconciler) accessStatus(ctx context.Context, api *v1alpha1.Api, result outcome) ([]v1alpha1.AccessStatus, error) {
	e := api.Spec.Deployed
	if !api.DeletionTimestamp.IsZero() || e == nil || e.Protection == v1alpha1.ProtectionPublic {
		return nil, nil
	}
	var consumers v1alpha1.ConsumerList
	if err := r.cluster.List(ctx, &consumers, client.InNamespace(r.options.Namespace)); err != nil {
		return nil, fmt.Errorf("list the Consumers: %w", err)
	}
	routes, err := r.ownedRoutes(ctx, api)
	if err != nil {
		return nil, err
	}
	serving := len(routes) > 0

	var out []v1alpha1.AccessStatus
	for _, access := range api.Spec.Access {
		i := slices.IndexFunc(consumers.Items, func(c v1alpha1.Consumer) bool { return c.Name == string(access.ConsumerName) })
		status := v1alpha1.AccessStatus{ConsumerName: access.ConsumerName}
		switch {
		case i < 0:
			// Its Keys are not accepted, whatever Keys name it: an Access to a
			// Consumer that does not exist opens nothing, and takes effect by
			// itself the day a Consumer of that name is created.
			status.State = v1alpha1.AccessStateError
			status.Reason = because(v1alpha1.ReasonInvalidResource, "",
				"The Consumer %s does not exist: this Access opens nothing. Create the Consumer or remove the Access.",
				access.ConsumerName)
		case !consumers.Items[i].DeletionTimestamp.IsZero():
			status.State = v1alpha1.AccessStateRemoving
		default:
			status.State, status.Reason = accessOf(result)
			// An Access that was working keeps working while the Gateway
			// applies a change of the API (a Key added, say): the Keys it had
			// are still accepted, and a request without a key is refused. Only
			// a new Access, or an API that is not ready, waits.
			// The same while a new address is prepared: the Keys the version that
			// answers has are those of the Access, and it follows them.
			if status.State == v1alpha1.AccessStateWaiting && wasActive(api, access.ConsumerName) &&
				(result.state == v1alpha1.ApiStateReady || result.previous != nil) {
				status.State, status.Reason = v1alpha1.AccessStateActive, nil
			}
		}
		out = append(out, status)
	}
	// Taken out of spec.access: the Keys may still be accepted until the
	// Gateway has settled without them.
	for _, before := range api.Status.Access {
		if slices.ContainsFunc(api.Spec.Access, func(a v1alpha1.Access) bool { return a.ConsumerName == before.ConsumerName }) {
			continue
		}
		if serving && (result.state != v1alpha1.ApiStateReady || !result.settled) {
			out = append(out, v1alpha1.AccessStatus{ConsumerName: before.ConsumerName, State: v1alpha1.AccessStateRemoving})
		}
	}
	return out, nil
}

// accessOf is the state of an Access to an existing Consumer given what the API
// is.
func accessOf(result outcome) (v1alpha1.AccessState, *v1alpha1.Reason) {
	switch {
	case result.state == v1alpha1.ApiStateReady && result.settled:
		return v1alpha1.AccessStateActive, nil
	case result.state == v1alpha1.ApiStateReady:
		return v1alpha1.AccessStateWaiting, &v1alpha1.Reason{
			Code:    v1alpha1.ReasonWaitingForController,
			Message: "Waiting for the Gateway to apply the Keys of this Consumer.",
		}
	case result.state == v1alpha1.ApiStateError:
		return v1alpha1.AccessStateError, result.reason
	}
	return v1alpha1.AccessStateWaiting, result.reason
}

// wasActive tells whether the last status of the API had the Access of a
// Consumer active.
func wasActive(api *v1alpha1.Api, consumer v1alpha1.ConsumerName) bool {
	return slices.ContainsFunc(api.Status.Access, func(a v1alpha1.AccessStatus) bool {
		return a.ConsumerName == consumer && a.State == v1alpha1.AccessStateActive
	})
}
