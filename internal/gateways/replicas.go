// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package gateways

import (
	"context"
	"fmt"

	discoveryv1 "k8s.io/api/discovery/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
)

// replicas counts the proxies of a Gateway that are ready, zero when it cannot be
// told. The resources generated for a Gateway carry its name in a standard label,
// and Kubernetes copies the labels of a Service to its EndpointSlices: they tell
// the replicas of a Deployment and of a DaemonSet alike, without reading Pods.
func (r *round) replicas(ctx context.Context, g Gateway) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	var list discoveryv1.EndpointSliceList
	if err := r.options.Cluster.Objects.List(ctx, &list, client.InNamespace(g.Namespace),
		client.MatchingLabels{gatewayv1.GatewayNameLabelKey: g.Name}); err != nil {
		return 0, fmt.Errorf("list the EndpointSlices of the Gateway %s/%s: %w", g.Namespace, g.Name, err)
	}
	// The same proxy is in several slices with two families of addresses, or two
	// Services.
	found := map[string]bool{}
	for _, slice := range list.Items {
		for _, e := range slice.Endpoints {
			switch {
			case e.Conditions.Ready != nil && !*e.Conditions.Ready:
			case e.TargetRef != nil:
				found[e.TargetRef.Kind+"/"+e.TargetRef.Name] = true
			case len(e.Addresses) > 0:
				found[e.Addresses[0]] = true
			}
		}
	}
	return len(found), nil
}
