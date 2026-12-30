// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package envoygateway

import (
	"slices"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/mattia33011/varcogateway/internal/driver"
)

// ExtensionPolicyGVK is the kind that sends the copies of the calls. The controller
// neither writes nor watches it.
var ExtensionPolicyGVK = gvk("EnvoyExtensionPolicy")

// HoldLabel marks the routes that hold the listeners of a Gateway, and says which.
const HoldLabel = "varcogateway.dev/holds"

var _ driver.Recorder = envoyGateway{}

// Record returns a policy that sends the recorder what passes, with ext_proc in
// shadow mode: the proxy waits for no answer, and a recorder that is not there
// changes nothing. Each policy is a filter of the listeners of its routes, and a
// listener that changes closes the connections that are open: hence it stays, on the
// routes that hold the listeners, and a recording only adds the routes of its API.
//
// The copies are whole, with the secrets. The end of a recording is not written in it.
func (envoyGateway) Record(r driver.Recording) []driver.RecordResource {
	refs := []any{}
	for _, route := range r.Routes {
		refs = append(refs, targetRefs(routeKind, route.Name)...)
	}
	// For a refused call only the answer passes the filter: what is known of the
	// request comes with it.
	request := []any{"request.method", "request.path", "xds.route_name"}
	response := append(slices.Clone(request), "response.code_details")
	return []driver.RecordResource{{Stays: true, Object: object(ExtensionPolicyGVK, r.Namespace, r.LocalName, map[string]any{
		"targetSelectors": []any{map[string]any{
			"group": gatewayAPI, "kind": routeKind, "matchLabels": map[string]any{HoldLabel: GatewayID(r.Gateway)},
		}},
		"targetRefs": refs,
		"extProc": []any{map[string]any{
			"backendRefs": []any{map[string]any{
				"group": "", "kind": "Service", "name": r.To.Service, "port": int64(r.To.Port), "weight": int64(1),
			}},
			"failOpen": true, "shadowMode": true, "messageTimeout": "1s",
			"processingMode": map[string]any{
				"request":  map[string]any{"body": "Streamed", "attributes": request},
				"response": map[string]any{"body": "Streamed", "attributes": response},
			},
		}},
	})}}
}

// CopiedRoute is the beginning of the name that Envoy Gateway gives to the rules of a
// route: httproute/<namespace>/<name>/rule/<number>/...
func (envoyGateway) CopiedRoute(namespace, route string) string {
	return "httproute/" + namespace + "/" + route + "/"
}

// RecordRival returns a policy of others that applies to a recorded route. Policies
// are not merged: that of Varco is of the route itself, and would switch off one of
// its listener or of the Gateway while it records; of two on the route only the older
// one is applied. The labels of the routes are not known here, so that a selector is
// taken to select them.
func (envoyGateway) RecordRival(r driver.Recording, existing []*unstructured.Unstructured) string {
	for _, o := range existing {
		if o.GetNamespace() == r.Namespace && o.GetName() == r.LocalName {
			continue
		}
		for _, t := range targetsOf(o) {
			on := o.GetNamespace() == r.Gateway.Namespace && t.is(gatewayKind, r.Gateway.Name, nil) ||
				o.GetNamespace() == r.Namespace && slices.ContainsFunc(r.Routes, func(route driver.RecordedRoute) bool {
					return t.is(listenerSetKind, route.ListenerSet, nil) || t.is(routeKind, route.Name, nil) && !t.holds()
				})
			if on {
				return o.GetNamespace() + "/" + o.GetName()
			}
		}
	}
	return ""
}

// holds tells whether a target selects the routes that hold the listeners: it is of
// Varco, for another Gateway.
func (t target) holds() bool { return t.labels[HoldLabel] != nil }
