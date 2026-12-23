// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

// Package endpoints tells whether a Service has somewhere to send a request, from
// its EndpointSlices. No request is sent: a ready endpoint that answers 500 is
// ready all the same.
package endpoints

import (
	"context"
	"slices"

	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// State is what was found.
type State int

const (
	// Unknown means that nothing can be said: the cluster could not be read.
	Unknown State = iota
	// Ready means at least one ready endpoint on the port.
	Ready
	// None means that there is none.
	None
	// NoService means that the Service, or its port, does not exist.
	NoService
	// NotChecked is a Service that only names a host elsewhere.
	NotChecked
	// Forbidden means that Varco may not read what it needs.
	Forbidden
)

// Look reads the Service and its EndpointSlices.
func Look(ctx context.Context, cluster client.Reader, namespace, name string, port int32) (State, error) {
	var service corev1.Service
	switch err := cluster.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, &service); {
	case apierrors.IsNotFound(err):
		return NoService, nil
	case apierrors.IsForbidden(err):
		return Forbidden, nil
	case err != nil:
		return Unknown, err
	case service.Spec.Type == corev1.ServiceTypeExternalName:
		return NotChecked, nil
	}
	i := slices.IndexFunc(service.Spec.Ports, func(p corev1.ServicePort) bool { return p.Port == port })
	if i < 0 {
		return NoService, nil
	}
	var list discoveryv1.EndpointSliceList
	switch err := cluster.List(ctx, &list, client.InNamespace(namespace),
		client.MatchingLabels{discoveryv1.LabelServiceName: name}); {
	case apierrors.IsForbidden(err):
		return Forbidden, nil
	case err != nil:
		return Unknown, err
	}
	for _, slice := range list.Items {
		if serves(slice, service.Spec.Ports[i].Name) && slices.ContainsFunc(slice.Endpoints, ready) {
			return Ready, nil
		}
	}
	return None, nil
}

// serves tells whether a slice is for a port, which it names as the Service
// does. A slice without ports has endpoints for none.
func serves(slice discoveryv1.EndpointSlice, port string) bool {
	return slices.ContainsFunc(slice.Ports, func(p discoveryv1.EndpointPort) bool {
		return p.Name == nil && port == "" || p.Name != nil && *p.Name == port
	})
}

// ready follows the API: an endpoint that does not say is ready.
func ready(e discoveryv1.Endpoint) bool {
	return e.Conditions.Ready == nil || *e.Conditions.Ready
}
