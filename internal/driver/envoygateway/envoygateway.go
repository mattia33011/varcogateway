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
//   - All the Protected APIs of a Gateway share one SecurityPolicy, which selects
//     their routes by label, asks the verifier and refuses the request if the
//     verifier does not answer. Envoy Gateway makes a filter of the listener of
//     each policy, and a listener that changes is replaced, with the connections
//     that are open on it: with one policy an API that comes or goes changes only
//     the routes. For the same reason each host has a route that never answers
//     (HoldName): it keeps in the listener every filter an API may need.
//   - Each Protected API has a ConfigMap with the hashes of its Keys, its address
//     and the value of its gate. The verifier knows the API from the host and the
//     path of the request.
//   - Its route has a gate (driver.Gate): only a request that carries a header
//     the verifier adds, with a value that is of this route alone, reaches the
//     backend. A verifier that takes one API for another opens neither. The gate
//     is also what closes a connection opened before the filter was there, which
//     meets the new route without the filter for as long as the proxy drains (60
//     seconds by default). It was seen on a cluster.
//   - A Public API has a SecurityPolicy that allows everything, to override the
//     reservation.
//
// The answers to browsers (CORS) are in the route, as the policy is not of one
// API. The rate limit is a BackendTrafficPolicy, local to each replica of the
// proxy. A host outside the cluster is a Backend, which the administrator has to
// enable in Envoy Gateway.
package envoygateway

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/driver"
	"github.com/mattia33011/varcogateway/internal/driver/keysmap"
	"github.com/mattia33011/varcogateway/internal/driver/sharedlimit"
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

	// RouteGVK is the kind of the route that holds the listener as it is.
	RouteGVK = schema.GroupVersionKind{Group: gatewayAPI, Version: "v1", Kind: routeKind}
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

	askPath = "/ask/"
	// checkPath is where the policies of 0.6.0-rc.1, one for each route, ask.
	checkPath = "/check/"
)

// ThrottleBody is what Envoy answers, with 429, to a request that the local rate
// limit refuses.
const ThrottleBody = "local_rate_limited"

// AskPath is what the proxy puts before the path of a request to ask about it.
func AskPath(gateway string) string { return askPath + gateway }

// ParseAskPath tells the Gateway and the path of the request asked about, as the
// proxy sent it, from the target of the question. The query is dropped, as it is
// when the proxy chooses a route.
func ParseAskPath(target string) (gateway, path string, ok bool) {
	rest, ok := strings.CutPrefix(target, askPath)
	if !ok {
		return "", "", false
	}
	if i := strings.IndexAny(rest, "?#"); i >= 0 {
		rest = rest[:i]
	}
	i := strings.IndexByte(rest, '/')
	if i <= 0 {
		return "", "", false
	}
	return rest[:i], rest[i:], true
}

// CheckPath is where a policy of 0.6.0-rc.1 asks about a request to its route.
// Nothing writes it any more: it is answered while an update replaces them.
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
	// port of the Service that is encrypted: whoever writes the resources sees to
	// that (driver.Capabilities.Service).
	Service string
	Port    int32
	// SharedLimit tells that the verifier has a store to count the requests in.
	SharedLimit bool
}

type envoyGateway struct{ verifier Options }

// New returns the driver.
func New(o Options) driver.Driver { return envoyGateway{verifier: o} }

func (e envoyGateway) sharesLimit() bool { return e.usesVerifier() && e.verifier.SharedLimit }

func (e envoyGateway) Capabilities() driver.Capabilities {
	return driver.Capabilities{
		Service:       e.verifier.Service,
		LastUse:       e.usesVerifier(),
		ProtectedAPIs: true, ExternalBackends: true, CORS: true,
		RefusalBody: RefusalBody, ThrottleBody: ThrottleBody, UndecidedStatus: UndecidedStatus,
		// A local limit: one counter per proxy replica, never shared.
		RateLimitUnits:      []v1alpha1.RateLimitUnit{v1alpha1.RateLimitPerSecond, v1alpha1.RateLimitPerMinute},
		RateLimitPerReplica: !e.sharesLimit(),
		RateLimitShared:     e.sharesLimit(),
		Recording:           true, RecordingCanStall: true, RecordingByPolicy: true,
		Traffic: e.traffic,

		GatewayNamespaceLabel: "gateway.envoyproxy.io/owning-gateway-namespace",
	}
}

func (envoyGateway) Kinds() []schema.GroupVersionKind {
	return []schema.GroupVersionKind{
		SecurityPolicyGVK, BackendTrafficPolicyGVK, BackendGVK, keysmap.GVK, ClientTrafficPolicyGVK, EnvoyPatchPolicyGVK, RouteGVK,
	}
}

// GatewayID names a Gateway where its own name may not fit: in a label, and in
// the path of a question.
func GatewayID(g driver.Gateway) string {
	digest := sha256.Sum256([]byte(g.Namespace + "/" + g.Name))
	return hex.EncodeToString(digest[:])[:20]
}

// CommonName is the name of the SecurityPolicy of the Protected APIs of a Gateway.
func CommonName(g driver.Gateway) string { return "varco-" + GatewayID(g) + "-protected" }

// HoldName is the name of the route that holds the listener of a ListenerSet as
// it is. It has a dot, which the name of an Api cannot have.
func HoldName(listenerSet string) string { return listenerSet + ".hold" }

// PolicyName is the name of the SecurityPolicy of the route of a Public API. In
// 0.6.0-rc.1 a Protected one had it too.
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
// reaches it without a policy of its own, and, with the verifier, the route that
// holds the listener.
func (e envoyGateway) Reservation(host driver.Host) ([]driver.Resource, error) {
	if host.ListenerSet == "" {
		return nil, fmt.Errorf("the host has no ListenerSet")
	}
	resources := []driver.Resource{{Object: object(SecurityPolicyGVK, host.Namespace, ReservationName(host.ListenerSet), map[string]any{
		"targetRefs": targetRefs(listenerSetKind, host.ListenerSet), "authorization": map[string]any{"defaultAction": "Deny"},
	})}}
	if e.usesVerifier() {
		resources = append(resources, e.hold(host)...)
	}
	return resources, nil
}

func (e envoyGateway) usesVerifier() bool { return e.verifier.Service != "" && e.verifier.Port > 0 }

// hold is a route that no request finds, and its rate limit. A filter is in the
// listener while a route needs it: this one needs all those the routes of the
// APIs may (the verifier, authorization, CORS and the limit), so that the first
// API that uses one, or the last, does not replace the listener. Every field is
// stated, those the server would default included.
func (e envoyGateway) hold(host driver.Host) []driver.Resource {
	name := HoldName(host.ListenerSet)
	parent := map[string]any{"group": gatewayAPI, "kind": listenerSetKind, "name": host.ListenerSet}
	if host.Listener != "" {
		parent["sectionName"] = host.Listener
	}
	route := object(RouteGVK, host.Namespace, name, map[string]any{
		"parentRefs": []any{parent},
		"rules": []any{map[string]any{
			// Whoever writes the header finds the verifier, as at every Protected API.
			"matches": []any{map[string]any{
				"path":    map[string]any{"type": "Exact", "value": "/.varco/hold"},
				"headers": []any{map[string]any{"type": "Exact", "name": PassHeader, "value": "hold"}},
			}},
			"filters": []any{
				map[string]any{"type": "CORS", "cors": map[string]any{
					"allowOrigins": []any{"https://hold.invalid"}, "allowMethods": []any{"GET"}, "maxAge": int64(preflightAge),
				}},
				map[string]any{"type": "URLRewrite", "urlRewrite": map[string]any{
					"path": map[string]any{"type": "ReplaceFullPath", "replaceFullPath": UndecidedPath},
				}},
			},
			"backendRefs": []any{e.backendRef()},
		}},
	})
	route.SetLabels(map[string]string{driver.RouteLabel: GatewayID(host.Gateway), HoldLabel: GatewayID(host.Gateway)})
	return []driver.Resource{{Object: route}, {Object: limitOf(host.Namespace, name, 1, "Second")}}
}

// Common is the policy of the Protected APIs of the Gateway, none without the
// verifier.
func (e envoyGateway) Common(host driver.Host) ([]driver.Resource, error) {
	if !e.usesVerifier() {
		return nil, nil
	}
	return []driver.Resource{{TakesOver: true, Object: object(SecurityPolicyGVK, host.Namespace, CommonName(host.Gateway), map[string]any{
		"targetSelectors": []any{map[string]any{
			"group": gatewayAPI, "kind": routeKind, "matchLabels": map[string]any{driver.RouteLabel: GatewayID(host.Gateway)},
		}},
		"extAuth": e.extAuth(GatewayID(host.Gateway)),
		// It is asked after the verifier, and takes nothing from it: a Public API
		// needs its filter, which is then always in the listener.
		"authorization": map[string]any{"defaultAction": "Allow"},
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
		if api.RateLimit != nil && e.sharesLimit() {
			spec["extAuth"] = e.askLimit(sharedlimit.Path(api.Route, *api.RateLimit))
		}
		// On a route that was Protected it opens nothing, because of the gate.
		out.Resources = append(out.Resources, driver.Resource{
			Object: object(SecurityPolicyGVK, api.Host.Namespace, PolicyName(api.Route), spec), Early: true,
		})
	} else if err := e.protect(&out, api); err != nil {
		return driver.Output{}, err
	}
	out.CORS = corsOf(api)
	if err := addLimit(&out, api); err != nil {
		return driver.Output{}, err
	}
	return out, nil
}

// protect adds the Keys, the label that the common policy selects and the gate.
func (e envoyGateway) protect(out *driver.Output, api driver.API) error {
	switch {
	case !e.usesVerifier():
		return fmt.Errorf("API %s: %w: Protected APIs without the verifier", api.Name, driver.ErrUnsupported)
	case api.UID == "":
		return fmt.Errorf("API %s has no UID", api.Name)
	case api.Hostname == "" || !strings.HasPrefix(api.PathPrefix, "/"):
		return fmt.Errorf("API %s has no address", api.Name)
	}
	pass := passOf(api.UID, api.Route)
	var limit *v1alpha1.RateLimit
	if e.sharesLimit() {
		limit = api.RateLimit
	}
	id := GatewayID(api.Host.Gateway)
	out.Resources = append(out.Resources, driver.Resource{
		Object: keysmap.Build(api.Host.Namespace, api.Route, api.Keys, &keysmap.Place{
			Gateway: id, Host: api.Hostname, PathPrefix: api.PathPrefix, Pass: pass, Limit: limit,
		}), Early: true,
	})
	out.RouteLabel = id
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

// backendRef is the Service of the verifier, as a route names it.
func (e envoyGateway) backendRef() map[string]any {
	return map[string]any{
		"group": "", "kind": "Service", "name": e.verifier.Service, "port": int64(e.verifier.Port), "weight": int64(1),
	}
}

// extAuth asks the verifier. The proxy sends it no more than the method, the
// host, the path and the Authorization header of the request. A verifier
// that does not answer is asked again, another replica if there is one, and then
// the request is refused. The route is looked for again after the answer, as the
// header it adds is what selects the rule with the backend. Every field is
// stated, those the server would default included, so that what is read back
// compares equal.
func (e envoyGateway) extAuth(gateway string) map[string]any {
	return map[string]any{
		"failOpen": false, "statusOnError": int64(UndecidedStatus), "recomputeRoute": true, "timeout": "3s",
		"http": map[string]any{
			"backendRefs":      []any{e.backendRef()},
			"path":             AskPath(gateway),
			"headersToBackend": []any{PassHeader},
			"backendSettings": map[string]any{
				"retry":   map[string]any{"numRetries": int64(3), "retryOn": map[string]any{"triggers": []any{"5xx"}}},
				"timeout": map[string]any{"tcp": map[string]any{"connectTimeout": "500ms"}},
			},
		},
	}
}

// askLimit asks the verifier whether a request to a Public API is over the limit.
// It is not asked for a Key, and with no answer the request goes on: the limit of
// each replica is left.
func (e envoyGateway) askLimit(path string) map[string]any {
	return map[string]any{
		"failOpen": true, "recomputeRoute": false, "timeout": "250ms",
		"http": map[string]any{"backendRefs": []any{e.backendRef()}, "path": path},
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
	out.Resources = append(out.Resources, driver.Resource{Object: limitOf(api.Host.Namespace, api.Route, int64(l.Requests), unit)})
	return nil
}

func limitOf(namespace, route string, requests int64, unit string) *unstructured.Unstructured {
	return object(BackendTrafficPolicyGVK, namespace, LimitName(route), map[string]any{
		"targetRefs": targetRefs(routeKind, route),
		"rateLimit": map[string]any{"local": map[string]any{"rules": []any{
			map[string]any{"limit": map[string]any{"requests": requests, "unit": unit}},
		}}},
	})
}

var (
	everyMethod = []gatewayv1.HTTPMethodWithWildcard{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"}
	usualHeader = []gatewayv1.HTTPHeaderName{"Authorization", "Content-Type"}
)

// preflightAge is how many seconds a browser may remember the answer to a
// preflight.
const preflightAge = 600

// corsOf returns the answers to browsers, nil when the API has no such setting.
// Envoy answers a preflight before it asks the verifier, and only that.
func corsOf(api driver.API) *gatewayv1.HTTPCORSFilter {
	c := api.CORS
	if c == nil {
		return nil
	}
	filter := &gatewayv1.HTTPCORSFilter{
		AllowOrigins: texts[gatewayv1.CORSOrigin](c.AllowedOrigins), MaxAge: preflightAge,
		AllowMethods: texts[gatewayv1.HTTPMethodWithWildcard](c.AllowedMethods),
		AllowHeaders: texts[gatewayv1.HTTPHeaderName](c.AllowedHeaders),
	}
	if len(filter.AllowMethods) == 0 {
		filter.AllowMethods = slices.Clone(everyMethod)
	}
	if len(filter.AllowHeaders) == 0 {
		filter.AllowHeaders = slices.Clone(usualHeader)
	}
	// Without it no page could send the Key.
	if api.Protection != v1alpha1.ProtectionPublic && !slices.ContainsFunc(filter.AllowHeaders, func(h gatewayv1.HTTPHeaderName) bool {
		return h == "*" || strings.EqualFold(string(h), "Authorization")
	}) {
		filter.AllowHeaders = append(filter.AllowHeaders, "Authorization")
	}
	return filter
}

func texts[T, S ~string](values []S) []T {
	out := make([]T, len(values))
	for i, v := range values {
		out[i] = T(v)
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

// Enforced tells whether the route is closed by its gate, which no policy opens:
// each of its rules asks for what only the verifier adds, or goes to the verifier.
// What a policy of others can still do is a conflict. The common policy is not
// looked at: without it the route refuses everybody.
func (e envoyGateway) Enforced(host driver.Host, route *gatewayv1.HTTPRoute, existing []*unstructured.Unstructured) bool {
	if !e.usesVerifier() || len(route.Spec.Rules) == 0 {
		return false
	}
	for _, rule := range route.Spec.Rules {
		if !e.toVerifier(rule) && !gated(rule) {
			return false
		}
	}
	return len(e.Conflicts(driver.API{Host: host, Route: route.Name, Labels: route.Labels}, existing)) == 0
}

// toVerifier does not look at the port, which 0.6.0-rc.1 had another of: on none the
// verifier lets a request through.
func (e envoyGateway) toVerifier(rule gatewayv1.HTTPRouteRule) bool {
	return len(rule.BackendRefs) > 0 && !slices.ContainsFunc(rule.BackendRefs, func(b gatewayv1.HTTPBackendRef) bool {
		return b.Kind != nil && *b.Kind != "Service" || string(b.Name) != e.verifier.Service
	})
}

func gated(rule gatewayv1.HTTPRouteRule) bool {
	return len(rule.Matches) > 0 && !slices.ContainsFunc(rule.Matches, func(m gatewayv1.HTTPRouteMatch) bool {
		return !slices.ContainsFunc(m.Headers, func(h gatewayv1.HTTPHeaderMatch) bool {
			return string(h.Name) == PassHeader && (h.Type == nil || *h.Type == gatewayv1.HeaderMatchExact) && validPass(h.Value)
		})
	})
}
