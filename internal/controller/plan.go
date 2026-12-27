// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"fmt"
	"slices"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/config"
	"github.com/mattia33011/varcogateway/internal/driver"
	"github.com/mattia33011/varcogateway/internal/gateways"
)

const (
	fieldGateway = "address.gateway"
	fieldHost    = "address.host"

	fieldExternalHost = "backend.external.host"
)

func because(code v1alpha1.ReasonCode, field, format string, args ...any) *v1alpha1.Reason {
	return &v1alpha1.Reason{Code: code, Field: field, Message: fmt.Sprintf(format, args...)}
}

// incomplete returns a reason for the first setting a deploy lacks.
func incomplete(e v1alpha1.Exposure) *v1alpha1.Reason {
	missing := func(field string) *v1alpha1.Reason {
		return because(v1alpha1.ReasonIncomplete, field, "The deploy lacks %s.", field)
	}
	switch {
	case e.Address == nil || e.Address.Gateway == nil || e.Address.Gateway.Name == "" || e.Address.Gateway.Namespace == "":
		return missing(fieldGateway)
	case e.Address.Host == "":
		return missing(fieldHost)
	case e.Address.PathPrefix == "":
		return missing("address.pathPrefix")
	case e.Backend == nil:
		return missing("backend")
	case e.Backend.Type == v1alpha1.BackendTypeExternal:
		switch {
		case e.Backend.External == nil || e.Backend.External.Host == "":
			return missing("backend.external.host")
		case e.Backend.External.Port == 0:
			return missing("backend.external.port")
		}
		return nil
	case e.Backend.Service == nil || e.Backend.Service.Name == "":
		return missing("backend.service.name")
	case e.Backend.Service.Port == 0:
		return missing("backend.service.port")
	}
	return nil
}

// plan checks the deployed exposure of an API against the configuration and
// what is available, and returns the resources it needs or why none may be
// written.
func (r *reconciler) plan(api *v1alpha1.Api) (*desired, *v1alpha1.Reason) {
	e := *api.Spec.Deployed
	if reason := incomplete(e); reason != nil {
		return nil, reason
	}
	ref, host := *e.Address.Gateway, string(e.Address.Host)

	gateway, configured := r.options.Gateways.Get(string(ref.Namespace), ref.Name)
	if !configured {
		return nil, because(v1alpha1.ReasonGatewayUnavailable, fieldGateway,
			"The Gateway %s/%s is not in the configuration of Varco.", ref.Namespace, ref.Name)
	}
	allowed := slices.IndexFunc(gateway.Hosts, func(h config.Host) bool { return h.Name == host })
	if allowed < 0 {
		return nil, because(v1alpha1.ReasonHostNotAllowed, fieldHost,
			"The host %s is not allowed on the Gateway %s/%s.", host, ref.Namespace, ref.Name)
	}

	if missing := gateway.Capabilities.Missing(e); len(missing) > 0 {
		return nil, &missing[0]
	}

	// The Service of the backend, or nothing for a host outside the cluster.
	var backend backendRef
	var external *driver.ExternalBackend
	if e.Backend.Type == v1alpha1.BackendTypeExternal {
		var reason *v1alpha1.Reason
		if external, reason = externalOf(e.Backend.External); reason != nil {
			return nil, reason
		}
	} else {
		backend = backendRef{namespace: string(e.Backend.Service.Namespace), service: e.Backend.Service.Name}
		if backend.namespace == "" {
			backend.namespace = r.options.Namespace
		}
		if !slices.Contains(r.options.BackendNamespaces, backend.namespace) {
			return nil, because(v1alpha1.ReasonBackendNamespaceNotAllowed, "backend.service.namespace",
				"Backends in the namespace %s are not allowed by the configuration.", backend.namespace)
		}
	}

	if !gateway.Available {
		return nil, unavailable(gateway)
	}

	d := &desired{
		listenerSet: buildListenerSet(r.options.Namespace, ref, host, gateway.Hosts[allowed]),
		secure:      gateway.Hosts[allowed].Protocol == config.ProtocolHTTPS, certificateSecret: gateway.Hosts[allowed].CertificateSecret,
		host:       host,
		pathPrefix: string(e.Address.PathPrefix),
		controller: gateway.ControllerName,
		gateway:    ref,
		backend:    backend,
		external:   external,
	}
	d.route = buildRoute(r.options.Namespace, RouteName(api.Name), d.listenerSet.Name, e, serviceRef(e, backend))
	d.rule = d.route.Spec.Rules[0]
	if reason := r.consultDriver(api, gateway, d); reason != nil {
		return nil, reason
	}
	return d, nil
}

func unavailable(g gateways.Gateway) *v1alpha1.Reason {
	reason := &v1alpha1.Reason{Code: v1alpha1.ReasonGatewayUnavailable, Message: "The Gateway is not available."}
	if g.Reason != nil {
		reason = g.Reason.DeepCopy()
	}
	reason.Field = fieldGateway
	return reason
}

// consultDriver finds the driver of the Gateway and refuses an API it cannot
// generate resources for. The Keys are not read here, so that nothing is asked
// of the cluster: an API with no Access is generated, which only checks that
// the driver offers what the API needs.
func (r *reconciler) consultDriver(api *v1alpha1.Api, gateway gateways.Gateway, d *desired) *v1alpha1.Reason {
	chosen, ok := r.options.Drivers[gateway.Driver]
	if !ok {
		return because(v1alpha1.ReasonGatewayUnavailable, fieldGateway,
			"The driver %q is not part of this version of Varco.", gateway.Driver)
	}
	d.driver, d.driverHost = chosen, driverHost(r.options.Namespace, gateway, d.listenerSet.Name)
	asked := d.driverAPI(api, nil)
	if asked.UID == "" {
		// A draft is checked on an Api that is not that of the cluster. Nothing of
		// this output is written: a deploy generates it again, with the real one.
		asked.UID = "draft"
	}
	output, err := chosen.Generate(asked)
	if err != nil {
		return because(v1alpha1.ReasonCapabilityUnsupported, fieldGateway,
			"This version of Varco cannot deploy through the driver %q: %s", gateway.Driver, err)
	}
	// The name of what the route reaches is not known until the route has its
	// name, which a deploy that moves the API changes: deploy sets it again.
	d.shape(output)
	return nil
}

// externalOf is the backend outside the cluster, or why it may not be one.
func externalOf(e *v1alpha1.ExternalBackend) (*driver.ExternalBackend, *v1alpha1.Reason) {
	if message := v1alpha1.ExternalHostRefusal(string(e.Host)); message != "" {
		return nil, because(v1alpha1.ReasonInvalidResource, fieldExternalHost, "%s", message)
	}
	// TLS is on unless the Api says it is not.
	return &driver.ExternalBackend{Host: string(e.Host), Port: int32(e.Port), TLS: e.TLS == nil || *e.TLS}, nil
}

// driverHost is the host as a driver sees it.
func driverHost(namespace string, gateway gateways.Gateway, listenerSet string) driver.Host {
	return driver.Host{
		Namespace: namespace,
		Gateway: driver.Gateway{
			Namespace: gateway.Namespace, Name: gateway.Name, ControllerName: gateway.ControllerName,
		},
		ListenerSet: listenerSet,
		Listener:    listenerName,
	}
}

// driverAPI is what the driver is given for the API of the plan.
func (d *desired) driverAPI(api *v1alpha1.Api, keys []driver.Key) driver.API {
	return driver.API{
		Host: d.driverHost, Name: api.Name, UID: string(api.UID), Route: d.route.Name, Labels: managed(nil),
		Hostname: d.host, PathPrefix: d.pathPrefix,
		Protection: api.Spec.Deployed.Protection, Keys: keys, RateLimit: api.Spec.Deployed.RateLimit,
		CORS: api.Spec.Deployed.CORS, External: d.external,
	}
}
