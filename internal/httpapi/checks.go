// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"fmt"
	"slices"
	"strings"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/config"
	"github.com/mattia33011/varcogateway/internal/gateways"
)

// What is said about a draft when it is read. Nothing here writes, or keeps a
// draft from being saved.

func reason(code v1alpha1.ReasonCode, field, format string, args ...any) v1alpha1.Reason {
	return v1alpha1.Reason{Code: code, Field: field, Message: fmt.Sprintf(format, args...)}
}

func missing(field, what string) v1alpha1.Reason {
	return reason(v1alpha1.ReasonIncomplete, field, "The %s is missing.", what)
}

func allows(g gateways.Gateway, host string) bool {
	return slices.ContainsFunc(g.Hosts, func(h config.Host) bool { return h.Name == host })
}

// deployBlockers returns what is missing or prevents deploying the draft of an
// API, as far as the configuration, the Gateways and the other APIs tell.
// Whether the backend exists, and whether its namespace grants it, is not
// looked at here.
func (o operations) deployBlockers(api *v1alpha1.Api, all []v1alpha1.Api) []v1alpha1.Reason {
	e := normalized(api.Spec.Draft)
	found := slices.Concat(o.addressBlockers(e), o.backendBlockers(e))
	if g, ok := o.chosenGateway(e); ok {
		found = append(found, g.Capabilities.Missing(e)...)
	}
	found = append(found, addressConflicts(api, all, e)...)
	if len(found) > 0 {
		return found
	}
	// The controller has the last word: nothing it would refuse is said to be
	// ready for a deploy.
	if refused := o.controller.Refusal(api.Name, e); refused != nil {
		found = append(found, *refused)
	}
	return found
}

func (o operations) chosenGateway(e v1alpha1.Exposure) (gateways.Gateway, bool) {
	if e.Address == nil || e.Address.Gateway == nil {
		return gateways.Gateway{}, false
	}
	return o.gateways.Get(string(e.Address.Gateway.Namespace), e.Address.Gateway.Name)
}

func (o operations) addressBlockers(e v1alpha1.Exposure) []v1alpha1.Reason {
	a := e.Address
	if a == nil {
		return []v1alpha1.Reason{missing("address", "address")}
	}
	var found []v1alpha1.Reason
	g, configured := o.chosenGateway(e)
	switch {
	case a.Gateway == nil:
		found = append(found, missing("address.gateway", "Gateway"))
	case !configured:
		found = append(found, reason(v1alpha1.ReasonGatewayUnavailable, "address.gateway",
			"The Gateway %s/%s is not in the configuration of Varco.", a.Gateway.Namespace, a.Gateway.Name))
	case !g.Available:
		unavailable := reason(v1alpha1.ReasonGatewayUnavailable, "", "The Gateway is not available.")
		if g.Reason != nil {
			unavailable = *g.Reason.DeepCopy()
		}
		unavailable.Field = "address.gateway"
		found = append(found, unavailable)
	}

	host := string(a.Host)
	if host == "" {
		found = append(found, missing("address.host", "host"))
	} else if configured {
		if !slices.ContainsFunc(g.Hosts, func(h config.Host) bool { return h.Name == host }) {
			found = append(found, reason(v1alpha1.ReasonHostNotAllowed, "address.host",
				"The host %s is not allowed on the Gateway %s/%s.", host, g.Namespace, g.Name))
		}
	}
	if a.PathPrefix == "" {
		found = append(found, missing("address.pathPrefix", "path prefix"))
	}
	return found
}

func (o operations) backendBlockers(e v1alpha1.Exposure) []v1alpha1.Reason {
	b := e.Backend
	if b == nil {
		return []v1alpha1.Reason{missing("backend", "backend")}
	}
	var found []v1alpha1.Reason
	if b.Type == v1alpha1.BackendTypeExternal {
		if b.External == nil || b.External.Host == "" {
			found = append(found, missing("backend.external.host", "external host"))
		} else if message := v1alpha1.ExternalHostRefusal(string(b.External.Host)); message != "" {
			found = append(found, reason(v1alpha1.ReasonInvalidResource, "backend.external.host", "%s", message))
		}
		if b.External == nil || b.External.Port == 0 {
			found = append(found, missing("backend.external.port", "external port"))
		}
		return found
	}
	service := v1alpha1.ServiceBackend{}
	if b.Service != nil {
		service = *b.Service
	}
	// Without a namespace the backend is in that of Varco.
	namespace := string(service.Namespace)
	if namespace == "" {
		namespace = o.namespace
	}
	if !slices.Contains(o.backendNamespaces, namespace) {
		found = append(found, reason(v1alpha1.ReasonBackendNamespaceNotAllowed, "backend.service.namespace",
			"Backends in the namespace %s are not allowed by the configuration.", namespace))
	}
	if service.Name == "" {
		found = append(found, missing("backend.service.name", "service name"))
	}
	if service.Port == 0 {
		found = append(found, missing("backend.service.port", "service port"))
	}
	return found
}

// place is where an API answers: a Gateway, a host and a path prefix.
type place struct {
	gateway v1alpha1.GatewayRef
	host    v1alpha1.Hostname
	// prefix has no trailing slash, which changes nothing in how it matches:
	// the root is empty.
	prefix string
}

func placeOf(a *v1alpha1.Address) (place, bool) {
	if a == nil || a.Gateway == nil || a.Host == "" || a.PathPrefix == "" {
		return place{}, false
	}
	return place{*a.Gateway, a.Host, strings.TrimSuffix(string(a.PathPrefix), "/")}, true
}

// holds tells whether a deployed API takes a place: with its deployed address,
// and with the previous one while that still answers. A draft takes nothing.
func holds(api *v1alpha1.Api, p place) bool {
	if api.Spec.Deployed != nil {
		if held, ok := placeOf(api.Spec.Deployed.Address); ok && held == p {
			return true
		}
	}
	held, ok := placeOf(api.Status.PreviousAddress)
	return ok && held == p
}

// addressConflicts returns the other APIs holding the address of an exposure.
func addressConflicts(api *v1alpha1.Api, all []v1alpha1.Api, e v1alpha1.Exposure) []v1alpha1.Reason {
	wanted, ok := placeOf(e.Address)
	if !ok {
		return nil
	}
	// Whoever holds an address keeps it, unless the controller says that
	// somebody else holds it before.
	if holds(api, wanted) && (api.Status.Reason == nil || api.Status.Reason.Code != v1alpha1.ReasonAddressConflict) {
		return nil
	}
	var found []v1alpha1.Reason
	for i := range all {
		if other := &all[i]; other.Name != api.Name && holds(other, wanted) {
			found = append(found, reason(v1alpha1.ReasonAddressConflict, "address.pathPrefix",
				"The API %s already uses %s%s on this Gateway.", other.Name, e.Address.Host, e.Address.PathPrefix))
		}
	}
	return found
}

// publicSubpaths warns a Protected exposure about deployed Public APIs below
// its path, which answer there without a Key: the longest prefix wins.
func publicSubpaths(api *v1alpha1.Api, all []v1alpha1.Api, e v1alpha1.Exposure) []v1alpha1.Reason {
	above, ok := placeOf(e.Address)
	if !ok || protectionOf(e) == Public {
		return nil
	}
	var found []v1alpha1.Reason
	for i := range all {
		other := &all[i]
		if other.Name == api.Name || other.Spec.Deployed == nil || protectionOf(*other.Spec.Deployed) != Public {
			continue
		}
		below, ok := placeOf(other.Spec.Deployed.Address)
		if ok && below.gateway == above.gateway && below.host == above.host &&
			strings.HasPrefix(below.prefix, above.prefix+"/") {
			found = append(found, reason(v1alpha1.ReasonPublicSubpath, "address.pathPrefix",
				"The public API %s answers without a key on %s, below this path.",
				other.Name, other.Spec.Deployed.Address.PathPrefix))
		}
	}
	return found
}

// warnings returns what the operator should know about the settings of an API
// beside its state: they never keep a draft from being saved.
func warnings(api *v1alpha1.Api, all []v1alpha1.Api) []v1alpha1.Reason {
	draft := api.Spec.Draft
	found := slices.Concat(addressConflicts(api, all, draft), publicSubpaths(api, all, draft))
	if deployed := api.Spec.Deployed; deployed != nil {
		for _, r := range publicSubpaths(api, all, *deployed) {
			if !slices.ContainsFunc(found, func(f v1alpha1.Reason) bool { return f.Message == r.Message }) {
				found = append(found, r)
			}
		}
	}
	return found
}
