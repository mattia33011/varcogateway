// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"
	"fmt"
	"slices"

	"k8s.io/apimachinery/pkg/api/equality"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/driver"
	"github.com/mattia33011/varcogateway/internal/probe"
)

// A Key and a Consumer are deleted by the panel and by nothing else, and they
// stay, with a finalizer of Varco, until the Gateway no longer accepts what they
// stand for. The panel shows them as `revoking` and `deleting` meanwhile.
//
// Only a Key that holds its finalizer is ever given to a Gateway, so a
// revocation is always seen. Deleting a Key makes the next round of every API
// that accepted it take its hash out of the Keys of the route. The finalizer is
// taken off once, for each API that accepted it:
//
//   - the resources the Gateway was given are those Varco would generate now,
//     without the Key, and the implementation has accepted them as they are;
//   - they have been left alone for the settling time, so the Gateway has
//     applied them;
//   - a request without a key to the route is refused: the Gateway answers, and
//     it enforces the protection. (Varco never holds a Key, so it cannot send
//     the revoked one: this is what can be known from outside.)
//
// An API whose route is not there accepts nothing. A Gateway that does not
// answer leaves the Key revoking, because nothing can be said of what it does.
//
// Deleting a Consumer deletes its Keys and takes it out of spec.access of every
// API, and the Consumer stays, `deleting`, until its Keys are gone and no API
// names it any more, so that a new Consumer of the same name inherits nothing.
// A Consumer being deleted is not accepted by any API from the first round,
// before any of it is done.
//
// While Varco is stopped nothing is updated: a Key revoked meanwhile is still
// accepted by the Gateway, with the Keys it was last given, until Varco runs
// again and the round of each API writes them. The same goes for a Consumer.

const (
	// KeyFinalizer holds a Key until no Gateway accepts it.
	KeyFinalizer = "varcogateway.dev/key"
	// ConsumerFinalizer holds a Consumer until its Keys are gone and no API
	// names it.
	ConsumerFinalizer = "varcogateway.dev/consumer"
)

func hasFinalizer(o client.Object, name string) bool {
	return controllerutil.ContainsFinalizer(o, name)
}

// setFinalizer adds or removes a finalizer, only if the object is still as it
// was read: a patch replaces the whole list, which others write too.
func (r *reconciler) setFinalizer(ctx context.Context, o client.Object, name string, present bool) error {
	before, _ := o.DeepCopyObject().(client.Object)
	changed := false
	if present {
		changed = controllerutil.AddFinalizer(o, name)
	} else {
		changed = controllerutil.RemoveFinalizer(o, name)
	}
	if !changed {
		return nil
	}
	patch := client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{})
	if err := r.cluster.Patch(ctx, o, patch); client.IgnoreNotFound(err) != nil {
		return fmt.Errorf("write the finalizers of %s: %w", o.GetName(), err)
	}
	return nil
}

// inEffect tells whether what the Gateway holds for every route of an API, the
// version that answers and the one being prepared, is what Varco gives it now,
// applied, and enforced. See the comment above.
func (r *reconciler) inEffect(ctx context.Context, api *v1alpha1.Api) (bool, error) {
	versions, err := r.versionsOf(ctx, api)
	if err != nil {
		return false, err
	}
	for i, route := range versions.routes {
		if route == nil {
			continue
		}
		if effective, err := r.routeInEffect(ctx, api, route, i == versions.target); err != nil || !effective {
			return false, err
		}
	}
	return true, nil
}

// routeInEffect is inEffect for one route of an API: the new version, or the
// previous one, which is held to the same rule.
func (r *reconciler) routeInEffect(ctx context.Context, api *v1alpha1.Api, route *gatewayv1.HTTPRoute, current bool) (bool, error) {
	e := api.Spec.Deployed
	switch {
	case !api.DeletionTimestamp.IsZero() || e == nil || !route.DeletionTimestamp.IsZero():
		// On its way out, and still answering.
		return false, nil
	case current && e.Protection == v1alpha1.ProtectionPublic:
		return true, nil
	case !current && route.Annotations[ProtectionAnnotation] == string(v1alpha1.ProtectionPublic):
		return true, nil
	}

	address := e.Address
	if !current {
		found, err := r.addressOf(ctx, route)
		if err != nil {
			return false, err
		}
		address = &found
	}
	keys, err := r.keysOf(ctx, api, address)
	if err != nil {
		return false, err
	}
	candidates, host, gateway, configured := r.locateAt(address)
	if !configured {
		candidates, host, gateway, configured = r.locate(api)
	}
	var made []metav1.Object
	for _, d := range candidates {
		live, err := r.holds(ctx, api, d, host, route.Name, keys)
		if err != nil {
			return false, err
		}
		if live != nil {
			made = append(made, live...)
			break
		}
	}
	if made == nil {
		return false, nil
	}
	if !r.quiet(append(made, route)) {
		return false, nil
	}
	if !configured {
		return false, nil
	}
	return r.sendTo(ctx, api, address, gateway).Outcome == probe.Refused, nil
}

// holds returns the resources of the cluster that are what a driver generates
// for a Protected route with these Keys, accepted by the implementation as they
// are; nil if they are not.
func (r *reconciler) holds(ctx context.Context, api *v1alpha1.Api, d driver.Driver, host driver.Host,
	route string, keys []driver.Key) ([]metav1.Object, error) {
	output, err := d.Generate(driver.API{
		Host: host, Name: api.Name, UID: string(api.UID), Route: route, Protection: v1alpha1.ProtectionProtected, Keys: keys,
	})
	if err != nil {
		return nil, nil //nolint:nilerr // this driver did not generate what is there
	}
	existing, err := r.listGenerated(ctx, d.Kinds())
	if err != nil {
		return nil, err
	}
	var live []metav1.Object
	for _, res := range output.Resources {
		found := slices.IndexFunc(existing, func(o *unstructured.Unstructured) bool {
			return o.GroupVersionKind() == res.Object.GroupVersionKind() && o.GetName() == res.Object.GetName()
		})
		if found < 0 {
			return nil, nil
		}
		o := existing[found]
		if !ownsGenerated(api, o, ofRoute) || !o.GetDeletionTimestamp().IsZero() ||
			!equality.Semantic.DeepEqual(populated(content(o)), populated(content(res.Object))) ||
			d.Status(host, o).Phase != driver.PhaseAccepted {
			return nil, nil
		}
		live = append(live, o)
	}
	return live, nil
}

// populated drops the fields that are empty: the cluster does not keep an empty
// `data`, such as that of the Keys of an API without Access, so what is read
// back lacks what was written.
func populated(fields map[string]any) map[string]any {
	kept := map[string]any{}
	for key, value := range fields {
		if m, ok := value.(map[string]any); ok && len(m) == 0 {
			continue
		}
		kept[key] = value
	}
	return kept
}
