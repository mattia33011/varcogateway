// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

// Package envoygateway is the driver for Envoy Gateway.
//
// Envoy Gateway can check a Key only against its value in plain text, which
// Varco does not have, so the Keys are checked by the verifier of Varco: a small
// service that the proxy asks at every request (extAuth) and that holds only
// hashes (docs/adr/0007-verificatore-per-envoy-gateway.md).
//
//   - The ListenerSet of a host carries a SecurityPolicy that denies everything:
//     a route without a policy of its own is refused with 403.
//   - A Protected API has one SecurityPolicy on its route, which asks the verifier
//     and refuses the request if the verifier does not answer, and a ConfigMap with
//     the hashes of its Keys, which the verifier reads.
//   - Its route also has a gate (driver.Gate): only a request that carries a header
//     the verifier adds reaches the backend. A policy of Envoy Gateway becomes a
//     filter of the listener of the proxy, and the route is sent apart: a
//     connection opened before the filter was there meets the new route without
//     the filter, for as long as the proxy drains (60 seconds by default). It was
//     seen on a cluster, and it is why neither the policy nor the reservation
//     is enough.
//   - A Public API has a SecurityPolicy that allows everything, to override the
//     reservation.
//
// Envoy Gateway applies one SecurityPolicy per route, without merging, so the
// answers to browsers (CORS) are in the same policy. The rate limit is a
// BackendTrafficPolicy, local to each replica of the proxy. A host outside the
// cluster is a Backend, which the administrator has to enable in Envoy Gateway.
package envoygateway

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/driver"
	"github.com/mattia33011/varcogateway/internal/driver/keysmap"
)

const (
	// Group is that of the resources of Envoy Gateway.
	Group = "gateway.envoyproxy.io"

	gatewayAPI      = "gateway.networking.k8s.io"
	gatewayKind     = "Gateway"
	listenerSetKind = "ListenerSet"
	routeKind       = "HTTPRoute"
)

// The kinds of Envoy Gateway that the driver writes, or reads to judge them.
var (
	SecurityPolicyGVK       = gvk("SecurityPolicy")
	BackendTrafficPolicyGVK = gvk("BackendTrafficPolicy")
	BackendGVK              = gvk("Backend")
	ClientTrafficPolicyGVK  = gvk("ClientTrafficPolicy")
	EnvoyPatchPolicyGVK     = gvk("EnvoyPatchPolicy")
)

func gvk(kind string) schema.GroupVersionKind {
	return schema.GroupVersionKind{Group: Group, Version: "v1alpha1", Kind: kind}
}

// What the driver and the verifier agree on.
const (
	// PassHeader is what the verifier adds to a request with a valid Key, and
	// the only thing that opens the gate of a route.
	PassHeader = "x-varco-pass" //nolint:gosec // the name of a header, not a credential
	// RefusalBody is what the verifier answers, with 401, to a request without a
	// valid Key.
	RefusalBody = "varco: a valid key is required"
	// UndecidedPath is where a request that nobody checked ends.
	UndecidedPath = "/undecided"
	// UndecidedStatus is answered to every request while the verifier cannot say
	// whether a Key is valid.
	UndecidedStatus = 503

	checkPath = "/check/"
)

// ThrottleBody is what Envoy answers, with 429, to a request that the local rate
// limit refuses.
const ThrottleBody = "local_rate_limited"

// CheckPath is where the proxy asks about a request to a route.
func CheckPath(route, pass string) string { return checkPath + route + "/" + pass }

// ParseCheckPath is the reverse of CheckPath.
func ParseCheckPath(path string) (route, pass string, ok bool) {
	rest, ok := strings.CutPrefix(path, checkPath)
	if !ok {
		return "", "", false
	}
	route, pass, ok = strings.Cut(rest, "/")
	return route, pass, ok && route != "" && validPass(pass)
}

// Options says where the verifier is.
type Options struct {
	// Service is the name of its Service, in the namespace of Varco, and Port the
	// port of the Service.
	Service string
	Port    int32
}

type envoyGateway struct{ verifier Options }

// New returns the driver.
func New(o Options) driver.Driver { return envoyGateway{verifier: o} }

func (envoyGateway) Capabilities() driver.Capabilities {
	return driver.Capabilities{
		ProtectedAPIs: true, ExternalBackends: true, CORS: true,
		RefusalBody: RefusalBody, ThrottleBody: ThrottleBody, UndecidedStatus: UndecidedStatus,
		// A local limit: one counter per proxy replica, never shared.
		RateLimitUnits:      []v1alpha1.RateLimitUnit{v1alpha1.RateLimitPerSecond, v1alpha1.RateLimitPerMinute},
		RateLimitPerReplica: true,
	}
}

func (envoyGateway) Kinds() []schema.GroupVersionKind {
	return []schema.GroupVersionKind{
		SecurityPolicyGVK, BackendTrafficPolicyGVK, BackendGVK, keysmap.GVK, ClientTrafficPolicyGVK, EnvoyPatchPolicyGVK,
	}
}

// PolicyName is the name of the SecurityPolicy of a route.
func PolicyName(route string) string { return route + "-auth" }

// LimitName is the name of the BackendTrafficPolicy with the rate limit of a route.
func LimitName(route string) string { return route + "-limit" }

// BackendName is the name of the Backend of a route that goes to an external host.
func BackendName(route string) string { return route + "-backend" }

// ReservationName is the name of the reservation of a ListenerSet.
func ReservationName(listenerSet string) string { return listenerSet + "-deny" }

const passLength = 40

// passOf is the value of PassHeader for a route. It must not be known to who
// calls the API, so it derives from the UID of the Api, which only the cluster
// tells.
func passOf(uid, route string) string {
	digest := sha256.Sum256([]byte("varco pass/" + uid + "/" + route))
	return hex.EncodeToString(digest[:])[:passLength]
}

func validPass(pass string) bool {
	return len(pass) == passLength && strings.Trim(pass, "0123456789abcdef") == ""
}

// Reservation is a policy on the ListenerSet of the host that denies whatever
// reaches it without a policy of its own.
func (envoyGateway) Reservation(host driver.Host) ([]driver.Resource, error) {
	if host.ListenerSet == "" {
		return nil, fmt.Errorf("the host has no ListenerSet")
	}
	return []driver.Resource{{Object: object(SecurityPolicyGVK, host.Namespace, ReservationName(host.ListenerSet), map[string]any{
		"targetRefs": targetRefs(listenerSetKind, host.ListenerSet), "authorization": map[string]any{"defaultAction": "Deny"},
	})}}, nil
}

func (e envoyGateway) Generate(api driver.API) (driver.Output, error) {
	if api.Route == "" {
		return driver.Output{}, fmt.Errorf("API %s has no route", api.Name)
	}
	var out driver.Output
	if err := addExternal(&out, api); err != nil {
		return driver.Output{}, err
	}
	// Anything but an explicit choice to be public is protected.
	if api.Protection == v1alpha1.ProtectionPublic {
		// It reads no Key, whoever has an Access.
		spec := map[string]any{
			"targetRefs": targetRefs(routeKind, api.Route), "authorization": map[string]any{"defaultAction": "Allow"},
		}
		addCORS(spec, api)
		out.Resources = append(out.Resources, driver.Resource{
			Object: object(SecurityPolicyGVK, api.Host.Namespace, PolicyName(api.Route), spec),
		})
	} else if err := e.protect(&out, api); err != nil {
		return driver.Output{}, err
	}
	if err := addLimit(&out, api); err != nil {
		return driver.Output{}, err
	}
	return out, nil
}

// protect adds the Keys, the policy that asks the verifier and the gate.
func (e envoyGateway) protect(out *driver.Output, api driver.API) error {
	switch {
	case e.verifier.Service == "" || e.verifier.Port < 1:
		return fmt.Errorf("API %s: %w: Protected APIs without the verifier", api.Name, driver.ErrUnsupported)
	case api.UID == "":
		return fmt.Errorf("API %s has no UID", api.Name)
	}
	pass := passOf(api.UID, api.Route)
	keys := keysmap.Build(api.Host.Namespace, api.Route, api.Keys)
	spec := map[string]any{"targetRefs": targetRefs(routeKind, api.Route), "extAuth": e.extAuth(api.Route, pass)}
	addCORS(spec, api)
	out.Resources = append(out.Resources, driver.Resource{Object: keys}, driver.Resource{
		Object:     object(SecurityPolicyGVK, api.Host.Namespace, PolicyName(api.Route), spec),
		References: []driver.Reference{{GroupKind: keysmap.GVK.GroupKind(), Name: keys.GetName()}},
	})
	out.Gate = &driver.Gate{
		Header: PassHeader, Value: pass, RefusalPath: UndecidedPath,
		Refusal: gatewayv1.BackendObjectReference{
			Group: new(gatewayv1.Group("")), Kind: new(gatewayv1.Kind("Service")),
			Namespace: new(gatewayv1.Namespace(api.Host.Namespace)),
			Name:      gatewayv1.ObjectName(e.verifier.Service), Port: new(e.verifier.Port),
		},
		// The Key is not told to the backend.
		Remove: []string{"authorization", PassHeader},
	}
	return nil
}

// extAuth asks the verifier. The proxy sends it no more than the Authorization
// header and the method; the path says which route is asked about. A verifier
// that does not answer is asked again, another replica if there is one, and then
// the request is refused. The route is looked for again after the answer, as the
// header it adds is what selects the rule with the backend. Every field is
// stated, those the server would default included, so that what is read back
// compares equal.
func (e envoyGateway) extAuth(route, pass string) map[string]any {
	return map[string]any{
		"failOpen": false, "statusOnError": int64(UndecidedStatus), "recomputeRoute": true, "timeout": "3s",
		"http": map[string]any{
			"backendRefs": []any{map[string]any{
				"group": "", "kind": "Service", "name": e.verifier.Service, "port": int64(e.verifier.Port),
				"weight": int64(1),
			}},
			"pathOverride":     CheckPath(route, pass),
			"headersToBackend": []any{PassHeader},
			"backendSettings": map[string]any{
				"retry":   map[string]any{"numRetries": int64(3), "retryOn": map[string]any{"triggers": []any{"5xx"}}},
				"timeout": map[string]any{"tcp": map[string]any{"connectTimeout": "500ms"}},
			},
		},
	}
}

// addExternal adds the Backend of a route to a host outside the cluster; nothing
// for a Service. It holds no credentials. TLS is checked against the system's
// certificate authorities, with the name of the host, which is also the Host
// header the backend receives: Envoy would leave it that of the API.
func addExternal(out *driver.Output, api driver.API) error {
	x := api.External
	if x == nil {
		return nil
	}
	if x.Host == "" || x.Port < 1 || x.Port > 65535 {
		return fmt.Errorf("API %s: the external backend lacks a host or a port", api.Name)
	}
	spec := map[string]any{
		"type":      "Endpoints",
		"endpoints": []any{map[string]any{"fqdn": map[string]any{"hostname": x.Host, "port": int64(x.Port)}}},
	}
	if x.TLS {
		spec["tls"] = map[string]any{
			"wellKnownCACertificates": "System", "sni": x.Host, "insecureSkipVerify": false,
		}
	}
	name := BackendName(api.Route)
	out.Resources = append(out.Resources, driver.Resource{Object: object(BackendGVK, api.Host.Namespace, name, spec)})
	out.BackendRef = &gatewayv1.BackendObjectReference{
		Group: new(gatewayv1.Group(Group)), Kind: new(gatewayv1.Kind(BackendGVK.Kind)), Name: gatewayv1.ObjectName(name),
	}
	out.BackendHost = x.Host
	return nil
}

// addLimit adds the rate limit of the route, nothing when the API has none.
func addLimit(out *driver.Output, api driver.API) error {
	l := api.RateLimit
	if l == nil {
		return nil
	}
	var unit string
	switch l.Unit {
	case v1alpha1.RateLimitPerSecond:
		unit = "Second"
	case v1alpha1.RateLimitPerMinute:
		unit = "Minute"
	default:
		return fmt.Errorf("API %s: %w: rate limits per %q", api.Name, driver.ErrUnsupported, l.Unit)
	}
	if l.Requests < 1 {
		return fmt.Errorf("API %s: a rate limit of %d requests", api.Name, l.Requests)
	}
	out.Resources = append(out.Resources, driver.Resource{
		Object: object(BackendTrafficPolicyGVK, api.Host.Namespace, LimitName(api.Route), map[string]any{
			"targetRefs": targetRefs(routeKind, api.Route),
			"rateLimit": map[string]any{"local": map[string]any{"rules": []any{
				map[string]any{"limit": map[string]any{"requests": int64(l.Requests), "unit": unit}},
			}}},
		}),
	})
	return nil
}

var (
	everyMethod = []any{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"}
	usualHeader = []any{"Authorization", "Content-Type"}
)

// preflightAge is how long a browser may remember the answer to a preflight.
const preflightAge = "10m"

// addCORS adds the answers to browsers, nothing when the API has no such
// setting. Envoy answers a preflight before it asks the verifier, and only that.
func addCORS(spec map[string]any, api driver.API) {
	c := api.CORS
	if c == nil {
		return
	}
	methods, headers := texts(c.AllowedMethods), texts(c.AllowedHeaders)
	if len(methods) == 0 {
		methods = slices.Clone(everyMethod)
	}
	if len(headers) == 0 {
		headers = slices.Clone(usualHeader)
	}
	// Without it no page could send the Key.
	if api.Protection != v1alpha1.ProtectionPublic && !slices.ContainsFunc(headers, func(h any) bool {
		name, _ := h.(string)
		return name == "*" || strings.EqualFold(name, "Authorization")
	}) {
		headers = append(headers, "Authorization")
	}
	spec["cors"] = map[string]any{
		"allowOrigins": texts(c.AllowedOrigins), "allowMethods": methods, "allowHeaders": headers, "maxAge": preflightAge,
	}
}

func texts[S ~string](values []S) []any {
	out := make([]any, len(values))
	for i, v := range values {
		out[i] = string(v)
	}
	return out
}

func targetRefs(kind, name string) []any {
	return []any{map[string]any{"group": gatewayAPI, "kind": kind, "name": name}}
}

func object(kind schema.GroupVersionKind, namespace, name string, spec map[string]any) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": kind.GroupVersion().String(), "kind": kind.Kind,
		"metadata": map[string]any{"name": name, "namespace": namespace}, "spec": spec,
	}}
}

// Enforced tells whether the route has the policy of a Protected API in effect:
// it asks the verifier as Varco wants it, it is accepted as it is now, and no
// policy of others takes its place. A policy that waits for a replica of the
// verifier refuses every request, so it counts. The value that opens the gate
// is read, not known here: what matters is that the policy asks about this route.
func (e envoyGateway) Enforced(host driver.Host, route string, existing []*unstructured.Unstructured) bool {
	if len(e.Conflicts(driver.API{Host: host, Route: route}, existing)) > 0 {
		return false
	}
	for _, found := range existing {
		if found.GroupVersionKind() != SecurityPolicyGVK || found.GetNamespace() != host.Namespace || found.GetName() != PolicyName(route) {
			continue
		}
		spec, _, _ := unstructured.NestedMap(found.Object, "spec")
		path, _, _ := unstructured.NestedString(spec, "extAuth", "http", "pathOverride")
		asked, pass, ok := ParseCheckPath(path)
		want := map[string]any{"targetRefs": targetRefs(routeKind, route), "extAuth": e.extAuth(route, pass)}
		// The answers to browsers let nobody in.
		delete(spec, "cors")
		return ok && asked == route && equality.Semantic.DeepEqual(spec, want) &&
			(e.Status(host, found).Phase == driver.PhaseAccepted || verifierMissing(host, found))
	}
	return false
}
