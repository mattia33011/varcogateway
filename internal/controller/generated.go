// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/driver"
)

// What a driver generates beside the standard resources is written by the core
// alone, and carries what the core needs to look after it:
//
//   - the label of Varco, and the owner: the Api that has the resource for its
//     route, or every Api of the host for a reservation;
//   - a finalizer, so that the garbage collector, which deletes the dependents
//     of an Api in parallel, cannot take a policy away while the route it
//     protects is still there. The controller removes it once the route is gone;
//   - for a reservation, the ListenerSet it is for, so that it is released with
//     it, and for what the Protected APIs of a Gateway share, the Gateway;
//   - the resources it cites, so that they are created before it (the core
//     writes them first) and deleted after it (see inDeletionOrder).

const (
	// ProtectionFinalizer holds a generated resource until the route it
	// protects has been removed.
	ProtectionFinalizer = "varcogateway.dev/protection"
	// ListenerSetAnnotation names the ListenerSet a reservation is for.
	ListenerSetAnnotation = "varcogateway.dev/listener-set"
	// GatewayAnnotation names the Gateway a common resource is for, as
	// namespace/name.
	GatewayAnnotation = "varcogateway.dev/gateway"
	// RouteAnnotation names the route a generated resource is for. While a deploy
	// moves an API, two routes exist, each with its own resources: this tells
	// them apart. A resource without it is for the first route, RouteName.
	RouteAnnotation = "varcogateway.dev/route"
	// ReferencesAnnotation lists, as JSON, the generated resources a generated
	// resource cites, as its driver declared. The cluster holds it, so that the
	// order of deletion needs neither the driver nor the Api: a resource is
	// deleted only once nothing that cites it is left.
	ReferencesAnnotation = "varcogateway.dev/references"
)

// scope is what a generated resource is for.
type scope int

const (
	// ofRoute is for one route: its Api is the controller owner.
	ofRoute scope = iota
	// ofHost is for a ListenerSet, shared by the Apis of the host.
	ofHost
	// ofGateway is for a Gateway, shared by the Apis of all its hosts.
	ofGateway
)

// generatedKinds are the kinds the configured drivers may generate.
func (r *reconciler) generatedKinds() []schema.GroupVersionKind {
	var kinds []schema.GroupVersionKind
	for _, d := range r.options.Drivers {
		for _, kind := range d.Kinds() {
			if !slices.Contains(kinds, kind) {
				kinds = append(kinds, kind)
			}
		}
	}
	return kinds
}

// listGenerated returns the resources of the kinds in the namespace of Varco. A
// kind the cluster does not serve has none. The routes of the APIs, which a
// driver does not generate, are left out.
func (r *reconciler) listGenerated(ctx context.Context, kinds []schema.GroupVersionKind) ([]*unstructured.Unstructured, error) {
	found, err := r.listKinds(ctx, kinds, r.options.Namespace)
	return slices.DeleteFunc(found, func(o *unstructured.Unstructured) bool {
		return o.GroupVersionKind() == routeGVK && !holdsHost(o)
	}), err
}

var routeGVK = schema.GroupVersionKind{Group: gatewayv1.GroupName, Version: "v1", Kind: "HTTPRoute"}

// holdsHost tells whether a route is one that a driver generated for a host, and
// not that of an API.
func holdsHost(o metav1.Object) bool {
	return o.GetAnnotations()[ListenerSetAnnotation] != "" && o.GetLabels()[ManagedByLabel] == ManagedBy
}

func (r *reconciler) listKinds(ctx context.Context, kinds []schema.GroupVersionKind, namespace string) ([]*unstructured.Unstructured, error) {
	var found []*unstructured.Unstructured
	for _, kind := range kinds {
		list := &unstructured.UnstructuredList{}
		list.SetGroupVersionKind(kind.GroupVersion().WithKind(kind.Kind + "List"))
		if err := r.cluster.List(ctx, list, client.InNamespace(namespace)); err != nil {
			if meta.IsNoMatchError(err) {
				continue
			}
			return nil, fmt.Errorf("list the %s resources: %w", kind.Kind, err)
		}
		for i := range list.Items {
			found = append(found, &list.Items[i])
		}
	}
	return found, nil
}

// listForConflicts returns what a driver judges conflicts on: every resource of
// its rivals, those of Varco among them, in the namespace of Varco and in that
// of the Gateway. Nothing else is read: this is on the way of a route that must
// be taken away.
func (r *reconciler) listForConflicts(ctx context.Context, d driver.Driver, gatewayNamespace string) ([]*unstructured.Unstructured, error) {
	found, err := r.listKinds(ctx, d.Rivals(), r.options.Namespace)
	if err != nil || gatewayNamespace == "" || gatewayNamespace == r.options.Namespace {
		return found, err
	}
	more, err := r.listKinds(ctx, d.Rivals(), gatewayNamespace)
	return append(found, more...), err
}

// foreignPolicy returns the reason a route may not be written, or must be taken
// away, for resources of others that prevail over the protection of the API as
// the driver of its Gateway sees it. Nothing of others is ever written.
func (r *reconciler) foreignPolicy(ctx context.Context, api *v1alpha1.Api, want *desired) (*v1alpha1.Reason, error) {
	existing, err := r.listForConflicts(ctx, want.driver, want.driverHost.Gateway.Namespace)
	if err != nil {
		return nil, err
	}
	found := want.driver.Conflicts(want.driverAPI(api, nil), existing)
	if len(found) == 0 {
		return nil, nil
	}
	message := found[0].Message
	if len(found) > 1 {
		message += fmt.Sprintf(" %d more prevail as well.", len(found)-1)
	}
	return because(v1alpha1.ReasonForeignPolicy, "", "%s", message), nil
}

// ownsGenerated tells whether Varco created the resource: for this Api alone if
// it is of a route, for any Api if it is shared. Names and labels can
// be copied: only an owner proves it.
func ownsGenerated(api *v1alpha1.Api, o *unstructured.Unstructured, kind scope) bool {
	if kind == ofRoute {
		owner := metav1.GetControllerOf(o)
		return owner != nil && owner.UID == api.UID && o.GetLabels()[ManagedByLabel] == ManagedBy
	}
	labelled := o.GetLabels()[ManagedByLabel] == ManagedBy
	return slices.ContainsFunc(o.GetOwnerReferences(), func(ref metav1.OwnerReference) bool {
		return ref.UID == api.UID || labelled && isAPIReference(ref)
	})
}

// wanted returns the resource as it must be written for an Api: the content of
// the driver with what the core adds. of is the name of what the scope is about:
// a route, a ListenerSet or a Gateway.
func wanted(api *v1alpha1.Api, res driver.Resource, kind scope, of string) *unstructured.Unstructured {
	o := res.Object.DeepCopy()
	o.SetLabels(managed(o.GetLabels()))
	annotations := map[string]string{}
	switch kind {
	case ofHost:
		annotations[ListenerSetAnnotation] = of
	case ofGateway:
		annotations[GatewayAnnotation] = of
	default:
		annotations[RouteAnnotation] = of
	}
	if len(res.References) > 0 {
		annotations[ReferencesAnnotation] = referencesOf(res.References)
	}
	if len(annotations) > 0 {
		o.SetAnnotations(annotations)
	}
	o.SetOwnerReferences([]metav1.OwnerReference{ownerOf(api, kind == ofRoute)})
	if o.GroupVersionKind() != routeGVK {
		// A route that holds a host protects nothing: it may go at any time, and so
		// Varco needs no permission to patch routes.
		o.SetFinalizers([]string{ProtectionFinalizer})
	}
	return o
}

// routeOf is the route a resource of an API is for: the first one for what was
// written before there were two.
func routeOf(api *v1alpha1.Api, o *unstructured.Unstructured) string {
	if name := o.GetAnnotations()[RouteAnnotation]; name != "" {
		return name
	}
	return RouteName(api.Name)
}

// referenceEntry is a citation as the annotation holds it.
type referenceEntry struct {
	Group string `json:"group"`
	Kind  string `json:"kind"`
	Name  string `json:"name"`
}

func referencesOf(refs []driver.Reference) string {
	entries := make([]referenceEntry, 0, len(refs))
	for _, ref := range refs {
		entries = append(entries, referenceEntry{Group: ref.Group, Kind: ref.Kind, Name: ref.Name})
	}
	text, err := json.Marshal(entries)
	if err != nil {
		return "" // a list of strings always marshals
	}
	return string(text)
}

// cites tells whether the resource says it cites another, in the same namespace.
func cites(by, o *unstructured.Unstructured) bool {
	if by.GetNamespace() != o.GetNamespace() {
		return false
	}
	var entries []referenceEntry
	if json.Unmarshal([]byte(by.GetAnnotations()[ReferencesAnnotation]), &entries) != nil {
		return false
	}
	gk := o.GroupVersionKind().GroupKind()
	return slices.ContainsFunc(entries, func(e referenceEntry) bool {
		return e.Group == gk.Group && e.Kind == gk.Kind && e.Name == o.GetName()
	})
}

// inDeletionOrder splits resources into the order they are deleted in: those
// nothing else of the list cites go first, then those only they cited, and so
// on. A citation that goes round, which a driver may not declare, is not
// waited on forever: what is left is deleted together.
func inDeletionOrder(resources []*unstructured.Unstructured) [][]*unstructured.Unstructured {
	var layers [][]*unstructured.Unstructured
	remaining := slices.Clone(resources)
	for len(remaining) > 0 {
		var layer, rest []*unstructured.Unstructured
		for _, o := range remaining {
			if slices.ContainsFunc(remaining, func(by *unstructured.Unstructured) bool { return by != o && cites(by, o) }) {
				rest = append(rest, o)
			} else {
				layer = append(layer, o)
			}
		}
		if len(layer) == 0 {
			layer, rest = rest, nil
		}
		layers = append(layers, layer)
		remaining = rest
	}
	return layers
}

// content is what a driver describes of a resource: everything but its metadata
// and status.
func content(o *unstructured.Unstructured) map[string]any {
	result := map[string]any{}
	for key, value := range o.Object {
		switch key {
		case "apiVersion", "kind", "metadata", "status":
		default:
			result[key] = value
		}
	}
	return result
}

// revertGenerated puts back what Varco says about a resource of its own and
// tells whether anything differed. Labels and annotations of others are kept,
// and so are the owners of a shared resource.
func revertGenerated(api *v1alpha1.Api, live, want *unstructured.Unstructured, kind scope) bool {
	changed := false

	// The server drops what is empty, as the ConfigMap of an API without Keys.
	if !equality.Semantic.DeepEqual(populated(content(live)), populated(content(want))) {
		for key := range content(live) {
			delete(live.Object, key)
		}
		for key, value := range content(want) {
			live.Object[key] = value
		}
		changed = true
	}

	labels := live.GetLabels()
	if labels == nil {
		labels = map[string]string{}
	}
	for key, value := range want.GetLabels() {
		if labels[key] != value {
			labels[key], changed = value, true
		}
	}
	live.SetLabels(labels)

	annotations := live.GetAnnotations()
	for key, value := range want.GetAnnotations() {
		if annotations[key] != value {
			if annotations == nil {
				annotations = map[string]string{}
			}
			annotations[key], changed = value, true
		}
	}
	// A resource that no longer cites anything says so.
	if _, stale := annotations[ReferencesAnnotation]; stale && want.GetAnnotations()[ReferencesAnnotation] == "" {
		delete(annotations, ReferencesAnnotation)
		changed = true
	}
	live.SetAnnotations(annotations)

	owners := slices.Clone(live.GetOwnerReferences())
	owner := ownerOf(api, kind == ofRoute)
	if kind == ofRoute {
		owners = []metav1.OwnerReference{owner}
	} else if i := slices.IndexFunc(owners, func(ref metav1.OwnerReference) bool { return ref.UID == api.UID }); i >= 0 {
		owners[i] = owner
	} else {
		owners = append(owners, owner)
	}
	if !equality.Semantic.DeepEqual(live.GetOwnerReferences(), owners) {
		live.SetOwnerReferences(owners)
		changed = true
	}

	if len(want.GetFinalizers()) > 0 && controllerutil.AddFinalizer(live, ProtectionFinalizer) {
		changed = true
	}
	return changed
}

// apply creates a generated resource, or puts back what differs, and returns
// what the server holds. A resource of others under the same name is left as it
// is and refused. One being deleted is released and waited for: it is written
// again once it is gone.
func (r *reconciler) apply(ctx context.Context, api *v1alpha1.Api, res driver.Resource, kind scope,
	of string, createIfMissing bool) (live *unstructured.Unstructured, refusal *outcome, err error) {
	want := wanted(api, res, kind, of)
	live = &unstructured.Unstructured{}
	live.SetGroupVersionKind(want.GroupVersionKind())
	key := client.ObjectKeyFromObject(want)
	switch err := r.cluster.Get(ctx, key, live); {
	case apierrors.IsNotFound(err):
		if !createIfMissing {
			return nil, nil, nil
		}
		if err := r.cluster.Create(ctx, want); err != nil {
			return nil, nil, fmt.Errorf("create the %s %s/%s: %w", want.GetKind(), key.Namespace, key.Name, err)
		}
		r.options.Logger.InfoContext(ctx, "resource created", "api", api.Name, "kind", want.GetKind(), "name", want.GetName())
		return want, nil, nil
	case err != nil:
		return nil, nil, fmt.Errorf("read the %s %s/%s: %w", want.GetKind(), key.Namespace, key.Name, err)
	}

	if !ownsGenerated(api, live, kind) {
		return nil, foreignGenerated(live, kind), nil
	}
	if !live.GetDeletionTimestamp().IsZero() {
		if !createIfMissing {
			return nil, nil, nil
		}
		// Someone deleted it by hand. It still takes effect until it is gone, and
		// the route it protects is there: let it go and write it again.
		if err := r.releaseGenerated(ctx, live); err != nil {
			return nil, nil, err
		}
		o := waiting("Waiting for a resource of this API to be deleted before creating it again.")
		return nil, &o, nil
	}
	if !revertGenerated(api, live, want, kind) {
		return live, nil, nil
	}
	if err := r.cluster.Update(ctx, live); err != nil {
		return nil, nil, fmt.Errorf("update the %s %s/%s: %w", live.GetKind(), key.Namespace, key.Name, err)
	}
	r.options.Logger.InfoContext(ctx, "resource updated", "api", api.Name, "kind", live.GetKind(), "name", live.GetName())
	return live, nil, nil
}

// foreignGenerated is the refusal for a resource of others in the way.
func foreignGenerated(live *unstructured.Unstructured, kind scope) *outcome {
	code, field := v1alpha1.ReasonInvalidResource, ""
	if kind == ofHost {
		code, field = v1alpha1.ReasonHostInUse, fieldHost
	}
	o := failed(because(code, field,
		"The %s %s/%s exists and Varco did not create it for this API: Varco leaves it as it is.",
		live.GetKind(), live.GetNamespace(), live.GetName()))
	return &o
}

// findForeign returns a refusal if any of the resources exists and is not
// Varco's, before anything is written.
func (r *reconciler) findForeign(ctx context.Context, api *v1alpha1.Api, resources []driver.Resource, kind scope) (*outcome, error) {
	for _, res := range resources {
		live := &unstructured.Unstructured{}
		live.SetGroupVersionKind(res.Object.GroupVersionKind())
		switch err := r.cluster.Get(ctx, client.ObjectKeyFromObject(res.Object), live); {
		case apierrors.IsNotFound(err):
		case err != nil:
			return nil, fmt.Errorf("read the %s %s: %w", res.Object.GetKind(), res.Object.GetName(), err)
		case !ownsGenerated(api, live, kind):
			return foreignGenerated(live, kind), nil
		}
	}
	return nil, nil
}

// releaseGenerated takes the finalizer of Varco off a resource, so that its
// deletion can finish. Only when what it protects is gone.
func (r *reconciler) releaseGenerated(ctx context.Context, o *unstructured.Unstructured) error {
	before := o.DeepCopy()
	if !controllerutil.RemoveFinalizer(o, ProtectionFinalizer) {
		return nil
	}
	patch := client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{})
	if err := r.cluster.Patch(ctx, o, patch); client.IgnoreNotFound(err) != nil {
		return fmt.Errorf("release the %s %s/%s: %w", o.GetKind(), o.GetNamespace(), o.GetName(), err)
	}
	return nil
}

// deleteGenerated deletes a generated resource and lets its finalizer go. The
// caller has seen that the route it protects is gone.
func (r *reconciler) deleteGenerated(ctx context.Context, api *v1alpha1.Api, o *unstructured.Unstructured) error {
	if o.GetDeletionTimestamp().IsZero() {
		if err := r.delete(ctx, o); err != nil {
			return fmt.Errorf("delete the %s %s/%s: %w", o.GetKind(), o.GetNamespace(), o.GetName(), err)
		}
		r.options.Logger.InfoContext(ctx, "resource deleted", "api", api.Name, "kind", o.GetKind(), "name", o.GetName())
		// What was read is gone or changed; the finalizer is taken off what the
		// server holds now.
		var now unstructured.Unstructured
		now.SetGroupVersionKind(o.GroupVersionKind())
		switch err := r.cluster.Get(ctx, client.ObjectKeyFromObject(o), &now); {
		case apierrors.IsNotFound(err):
			return nil
		case err != nil:
			return fmt.Errorf("read the %s %s/%s: %w", o.GetKind(), o.GetNamespace(), o.GetName(), err)
		case now.GetUID() != o.GetUID():
			return nil
		}
		o = &now
	}
	return r.releaseGenerated(ctx, o)
}

// isReference tells whether the resource is the one a reference names.
func isReference(res driver.Resource, ref driver.Reference) bool {
	return ref.GroupKind == res.Object.GroupVersionKind().GroupKind() && ref.Name == res.Object.GetName()
}

// ordered splits resources into those other resources of the list cite, and the
// backend the route reaches, which are written first, and the rest. The route
// is written after the first group and, going to Public, before the second.
func ordered(resources []driver.Resource, backend *driver.Reference) (cited, citing []driver.Resource) {
	for _, res := range resources {
		isCited := backend != nil && isReference(res, *backend) || slices.ContainsFunc(resources, func(other driver.Resource) bool {
			return slices.ContainsFunc(other.References, func(ref driver.Reference) bool {
				return ref.GroupKind == res.Object.GroupVersionKind().GroupKind() && ref.Name == res.Object.GetName()
			})
		})
		if isCited {
			cited = append(cited, res)
		} else {
			citing = append(citing, res)
		}
	}
	return cited, citing
}

// applyEarly writes the resources that are to be there before the route, and does
// not wait for a verdict: they are written again, and judged, after it.
func (r *reconciler) applyEarly(ctx context.Context, api *v1alpha1.Api, resources []driver.Resource, route string) (*outcome, error) {
	for _, res := range resources {
		if !res.Early {
			continue
		}
		if _, refusal, err := r.apply(ctx, api, res, ofRoute, route, true); err != nil || refusal != nil {
			return refusal, err
		}
	}
	return nil, nil
}

// applyAll writes generated resources in order and tells how far the
// implementation got: nil if all are accepted as they are now.
func (r *reconciler) applyAll(ctx context.Context, api *v1alpha1.Api, d driver.Driver, host driver.Host,
	resources []driver.Resource, kind scope, of string) (*outcome, error) {
	var result *outcome
	for _, res := range resources {
		live, refusal, err := r.apply(ctx, api, res, kind, of, true)
		if err != nil {
			return nil, err
		}
		if refusal != nil {
			return refusal, nil
		}
		if verdict := resourceVerdict(d.Status(host, live), live); verdict != nil && (result == nil || result.state != v1alpha1.ApiStateError) {
			result = verdict
		}
	}
	return result, nil
}

// resourceVerdict translates the status of a generated resource, nil if it is
// accepted.
func resourceVerdict(s driver.Status, o *unstructured.Unstructured) *outcome {
	switch s.Phase {
	case driver.PhaseAccepted:
		return nil
	case driver.PhaseRejected:
		reason := because(v1alpha1.ReasonPolicyRejected, "", "%s", firstNonEmpty(s.Message, "The Gateway rejects a resource of this API."))
		reason.Conditions = s.Conditions
		o := failed(reason)
		return &o
	case driver.PhasePartiallyValid:
		reason := because(v1alpha1.ReasonPolicyPartiallyValid, "", "%s", firstNonEmpty(s.Message, "The Gateway applies only part of a resource of this API."))
		reason.Conditions = s.Conditions
		o := failed(reason)
		return &o
	}
	message := fmt.Sprintf("Waiting for the Gateway to accept the %s %s.", o.GetKind(), o.GetName())
	if s.Hint != "" {
		message += " " + s.Hint
	}
	w := waiting(message, s.Conditions...)
	return &w
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// pruneGenerated deletes the resources of one route of the Api that the driver
// no longer generates, such as the Keys of an API that became public. What
// another resource still cites is left for a later round. The other route of
// the Api, if there is one, is not touched.
//
// common is what the routes share, nil if this one was not closed. What of it
// takes over a policy that a version before wrote for this route alone is told by
// the driver (TakesOver). Such a policy stays until the common one
// has been there for Handover, and it is told: the older one is in effect
// meanwhile, and what checks the Keys may be updated after this process.
func (r *reconciler) pruneGenerated(ctx context.Context, api *v1alpha1.Api, route string, keep, common []driver.Resource) (held bool, err error) {
	existing, err := r.listGenerated(ctx, r.generatedKinds())
	if err != nil {
		return false, err
	}
	young := func(kind schema.GroupVersionKind) bool {
		return slices.ContainsFunc(common, func(res driver.Resource) bool {
			return res.TakesOver && res.Object.GroupVersionKind() == kind && slices.ContainsFunc(existing, func(o *unstructured.Unstructured) bool {
				return o.GroupVersionKind() == kind && o.GetName() == res.Object.GetName() &&
					time.Since(o.GetCreationTimestamp().Time) < r.options.Handover
			})
		})
	}
	var owned, stale []*unstructured.Unstructured
	for _, o := range existing {
		if !ownsGenerated(api, o, ofRoute) || o.GetAnnotations()[ListenerSetAnnotation] != "" || routeOf(api, o) != route {
			continue
		}
		owned = append(owned, o)
		if !slices.ContainsFunc(keep, func(res driver.Resource) bool {
			return res.Object.GroupVersionKind() == o.GroupVersionKind() && res.Object.GetName() == o.GetName()
		}) {
			if o.GetDeletionTimestamp().IsZero() && young(o.GroupVersionKind()) {
				held = true
				continue
			}
			stale = append(stale, o)
		}
	}
	for _, layer := range inDeletionOrder(stale) {
		for _, o := range layer {
			if slices.ContainsFunc(owned, func(by *unstructured.Unstructured) bool {
				return by != o && cites(by, o) && !slices.Contains(stale, by)
			}) {
				continue
			}
			if err := r.deleteGenerated(ctx, api, o); err != nil {
				return held, err
			}
		}
		// The next layer is cited by this one: it waits until this one is gone.
		for _, o := range layer {
			if gone, err := r.gone(ctx, o); err != nil || !gone {
				return held, err
			}
		}
	}
	return held, nil
}

// releaseLeftovers lets the resources generated for a route that are being
// deleted go, and tells whether any was there.
func (r *reconciler) releaseLeftovers(ctx context.Context, api *v1alpha1.Api, route string) (bool, error) {
	existing, err := r.listGenerated(ctx, r.generatedKinds())
	if err != nil {
		return false, err
	}
	pending := false
	for _, o := range existing {
		if !ownsGenerated(api, o, ofRoute) || routeOf(api, o) != route || o.GetDeletionTimestamp().IsZero() {
			continue
		}
		if err := r.releaseGenerated(ctx, o); err != nil {
			return false, err
		}
		pending = true
	}
	return pending, nil
}
