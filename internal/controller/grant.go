// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"sigs.k8s.io/controller-runtime/pkg/client"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
)

// backendRef is the Service a route reaches in another namespace.
type backendRef struct{ namespace, service string }

// missingGrant returns a reason, with the manifest to apply, if the routes of
// Varco are not allowed to reach the Service in its namespace. Varco never
// writes a ReferenceGrant: it is the owner of the backend who decides.
func (r *reconciler) missingGrant(ctx context.Context, backend backendRef) (*v1alpha1.Reason, error) {
	if backend.namespace == r.options.Namespace {
		return nil, nil
	}
	var grants gatewayv1.ReferenceGrantList
	if err := r.cluster.List(ctx, &grants, client.InNamespace(backend.namespace)); err != nil {
		return nil, fmt.Errorf("list the ReferenceGrants of %s: %w", backend.namespace, err)
	}
	granted := slices.ContainsFunc(grants.Items, func(g gatewayv1.ReferenceGrant) bool {
		from := slices.ContainsFunc(g.Spec.From, func(f gatewayv1.ReferenceGrantFrom) bool {
			return f.Group == gatewayv1.GroupName && f.Kind == "HTTPRoute" && string(f.Namespace) == r.options.Namespace
		})
		return from && slices.ContainsFunc(g.Spec.To, func(to gatewayv1.ReferenceGrantTo) bool {
			return to.Group == "" && to.Kind == "Service" && (to.Name == nil || string(*to.Name) == backend.service)
		})
	})
	if granted {
		return nil, nil
	}
	reason := because(v1alpha1.ReasonReferenceGrantMissing, "backend.service.namespace",
		"No ReferenceGrant lets the routes of Varco reach the Service %s/%s: apply the one given here. "+
			"Varco does not create it.", backend.namespace, backend.service)
	reason.ReferenceGrantYAML = r.grantManifest(backend)
	return reason, nil
}

// grantManifest is the narrowest ReferenceGrant the backend needs. Namespaces
// and Services have names that need no quoting.
func (r *reconciler) grantManifest(backend backendRef) string {
	name := namePrefix + r.options.Namespace + "-" + backend.service
	return strings.Join([]string{
		"apiVersion: " + gatewayv1.GroupVersion.String(),
		"kind: ReferenceGrant",
		"metadata:",
		fmt.Sprintf("  name: %q", name),
		fmt.Sprintf("  namespace: %q", backend.namespace),
		"spec:",
		"  from:",
		"    - group: " + gatewayv1.GroupName,
		"      kind: HTTPRoute",
		fmt.Sprintf("      namespace: %q", r.options.Namespace),
		"  to:",
		`    - group: ""`,
		"      kind: Service",
		fmt.Sprintf("      name: %q", backend.service),
		"",
	}, "\n")
}
