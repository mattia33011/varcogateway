// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"cmp"
	"context"
	"slices"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/mattia33011/varcogateway/internal/gateways"
)

// ListGateways tells which Gateways the configuration allows, and what the last
// check found.
func (o operations) ListGateways(context.Context, ListGatewaysRequestObject) (ListGatewaysResponseObject, error) {
	items := []Gateway{}
	for _, g := range o.gateways.List() {
		items = append(items, toGateway(g))
	}
	return ListGateways200JSONResponse{Items: items}, nil
}

func toGateway(g gateways.Gateway) Gateway {
	out := Gateway{
		Namespace: g.Namespace, Name: g.Name, GatewayClass: g.Class, Driver: g.Driver,
		Available: g.Available, UnavailableReason: toReasonPointer(g.Reason), Environment: optional(g.Environment),
		SharedLimitCounting: g.Counting,
		Capabilities: Capabilities{
			ProtectedApis:       g.Capabilities.ProtectedAPIs,
			ExternalBackends:    g.Capabilities.ExternalBackends,
			RateLimitUnits:      []RateLimitUnit{},
			RateLimitPerReplica: g.Capabilities.RateLimitPerReplica,
			RateLimitShared:     g.Capabilities.RateLimitShared,
			TrafficMetrics:      g.Capabilities.Traffic != nil,
			Cors:                g.Capabilities.CORS,
		},
	}
	for _, u := range g.Capabilities.RateLimitUnits {
		out.Capabilities.RateLimitUnits = append(out.Capabilities.RateLimitUnits, RateLimitUnit(u))
	}
	if g.Replicas > 0 {
		out.Replicas = &g.Replicas
	}
	// The generated type declares the items as an anonymous struct.
	out.Hosts = make([]struct {
		CertificateSecret *string              `json:"certificateSecret,omitempty"`
		Name              string               `json:"name"`
		Protocol          GatewayHostsProtocol `json:"protocol"`
	}, len(g.Hosts))
	for i, h := range g.Hosts {
		out.Hosts[i].Name, out.Hosts[i].Protocol = h.Name, GatewayHostsProtocol(h.Protocol)
		out.Hosts[i].CertificateSecret = optional(h.CertificateSecret)
	}
	return out
}

// ListBackendServices lists the Services of the allowed namespaces, as
// suggestions: a backend needs not be one of them to be saved.
func (o operations) ListBackendServices(ctx context.Context, _ ListBackendServicesRequestObject) (ListBackendServicesResponseObject, error) {
	cluster, err := o.reader()
	if err != nil {
		return nil, err
	}
	items := []BackendService{}
	for _, namespace := range o.backendNamespaces {
		var list corev1.ServiceList
		if err := cluster.List(ctx, &list, client.InNamespace(namespace)); err != nil {
			return nil, clusterFailure("list the services of the namespace "+namespace, err)
		}
		for _, s := range list.Items {
			if item, ok := toBackendService(s); ok {
				items = append(items, item)
			}
		}
	}
	slices.SortFunc(items, func(a, b BackendService) int {
		return cmp.Or(cmp.Compare(a.Namespace, b.Namespace), cmp.Compare(a.Name, b.Name))
	})
	return ListBackendServices200JSONResponse{Items: items}, nil
}

// toBackendService keeps the ports a route can forward to, those of TCP. A
// Service without any cannot be a backend.
func toBackendService(s corev1.Service) (BackendService, bool) {
	out := BackendService{Namespace: s.Namespace, Name: s.Name}
	for _, p := range s.Spec.Ports {
		if p.Protocol != "" && p.Protocol != corev1.ProtocolTCP {
			continue
		}
		out.Ports = append(out.Ports, struct {
			Name *string `json:"name,omitempty"`
			Port Port    `json:"port"`
		}{Name: optional(p.Name), Port: int(p.Port)})
	}
	return out, len(out.Ports) > 0
}
