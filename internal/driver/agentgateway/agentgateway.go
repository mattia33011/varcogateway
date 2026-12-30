// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

// Package agentgateway is the driver for agentgateway 1.8.x. It protects the
// routes with AgentgatewayPolicy resources that check the Keys of the
// Consumers, opens Public APIs with a policy of their own, and limits the
// requests of an API with a local rate limit in a policy of its own.
//
// agentgateway is open by default: a route without an effective authentication
// policy forwards every request. So the driver never leaves a route to the
// default. The host of every API has a reservation, a policy on its ListenerSet
// that accepts no Key at all, and each route replaces it with a policy of its
// own:
//
//   - a Protected API accepts only the Keys of its Consumers with an Access,
//     which are held, as hashes, in a ConfigMap that only that API selects;
//   - a Public API accepts every request, with or without a Key, through a
//     policy that selects no Key at all, so that nothing a Consumer does can
//     make it more open or more closed than it is.
//
// The rate limit of an API is a second policy on the same route, with nothing
// but the limit, so that it never touches what decides who is let in: policies
// are merged field by field, the authentication is applied before the limit, and
// a Public or Protected API is limited the same way. The counter is local: each
// replica of the proxy counts on its own.
//
// The answers to browsers (CORS) are a third policy, with nothing else, for the
// same reason. agentgateway answers a preflight before the authentication and the
// limit, and only that: the request that follows is let in, or not, as any other.
//
// The expiry of the Keys is a policy too, on every Protected API: agentgateway
// knows no expiry, but it can compare the one written beside the hash with the
// time of the request. Varco takes an expired Key away, so the policy matters
// while Varco is stopped. Until then the answer to it is 403 and not 401. It adds
// a condition and never lets in what the authentication refuses.
//
// With the verifier of Varco, which is optional here, a Protected API also tells it
// the name of the Key of each request, so that the last day it was used is known.
// Nothing depends on the answer.
//
// An API to a host outside the cluster also gets an AgentgatewayBackend with a
// static host and port, which the route reaches by reference. It holds no
// credentials; TLS is the policy tls of the backend.
//
// A route whose policy is missing, wrong or not yet in effect falls back to the
// reservation and refuses everything. The order in which these resources are
// written is decided by the core, not here.
package agentgateway

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/driver"
	"github.com/mattia33011/varcogateway/internal/driver/keysmap"
	"github.com/mattia33011/varcogateway/internal/driver/sharedlimit"
)

const (
	// Group is that of the resources of agentgateway.
	Group = "agentgateway.dev"
	// PolicyKind is the resource of agentgateway that protects, opens and limits.
	PolicyKind = "AgentgatewayPolicy"
	// BackendKind is the resource of agentgateway that names a host outside the
	// cluster.
	BackendKind = "AgentgatewayBackend"

	// KeysLabel is the label that tells a policy which ConfigMaps hold its Keys.
	// Its value is never the same for two routes, and never the NoKeys value
	// of the policies that must select nothing.
	KeysLabel = keysmap.Label
	// NoKeys is the value of KeysLabel that Varco gives to no ConfigMap.
	NoKeys = "none"

	gatewayAPI = "gateway.networking.k8s.io"
)

// PolicyGVK is the kind of the policies of agentgateway.
var PolicyGVK = schema.GroupVersionKind{Group: Group, Version: "v1alpha1", Kind: PolicyKind}

// BackendGVK is the kind of the backends of agentgateway.
var BackendGVK = schema.GroupVersionKind{Group: Group, Version: "v1alpha1", Kind: BackendKind}

// ConfigMapGVK is the kind of the ConfigMaps that hold the Keys.
var ConfigMapGVK = keysmap.GVK

// Options is what the driver needs to know of Varco.
type Options struct {
	// Service and Port are those of the verifier, which is optional: without it
	// nobody knows when a Key was last used, and nothing else changes.
	Service string
	Port    int32
	// SharedLimit tells that the verifier has a store to count the requests in.
	SharedLimit bool
}

type agentgateway struct{ verifier Options }

// New returns the driver.
func New(o Options) driver.Driver { return agentgateway{verifier: o} }

func (a agentgateway) usesVerifier() bool { return a.verifier.Service != "" && a.verifier.Port > 0 }

// RefusalBody is what agentgateway 1.8.1 answers, with 401 and a plain text
// content type, to a request without a Key, with a wrong one and to a policy
// with no Key at all (cmd/varco/agentgateway_foreign_cluster_test.go checks it
// on a cluster).
const RefusalBody = "authentication failed"

// ThrottleBody is what agentgateway 1.8.1 answers, with 429 and a plain text
// content type, to a request that the rate limit refuses.
const ThrottleBody = "rate limit exceeded"

func (a agentgateway) sharesLimit() bool { return a.usesVerifier() && a.verifier.SharedLimit }

func (a agentgateway) Capabilities() driver.Capabilities {
	return driver.Capabilities{
		ProtectedAPIs: true, ExternalBackends: true, RefusalBody: RefusalBody, ThrottleBody: ThrottleBody,
		// A local limit: one counter per proxy replica, never shared.
		RateLimitUnits:      []v1alpha1.RateLimitUnit{v1alpha1.RateLimitPerSecond, v1alpha1.RateLimitPerMinute},
		RateLimitPerReplica: !a.sharesLimit(),
		RateLimitShared:     a.sharesLimit(),
		Traffic:             traffic(),
		CORS:                true,
		Recording:           true,
		LastUse:             a.usesVerifier(),
	}
}

// traffic names the metrics of agentgateway 1.8.1 (telemetry/metrics.rs and
// ProxyResponseReason in proxy/mod.rs). The histogram is a classic one unless its
// configuration asks for native ones alone: there is then no latency to read.
func traffic() *driver.TrafficMetrics {
	return &driver.TrafficMetrics{
		Requests: "agentgateway_requests_total", Duration: "agentgateway_request_duration_seconds",
		RouteLabel: "route", GatewayLabel: "gateway", StatusLabel: "status", ReasonLabel: "reason",
		Answered: "Upstream", RefusedKey: []string{"APIKeyAuth", "Authorization"},
		// ExtAuth is the verifier, which counts for all the replicas.
		RefusedRateLimit: []string{"RateLimit", "ExtAuth"},
		NotReached:       []string{"UpstreamFailure", "NoHealthyBackend", "Timeout"},
	}
}

func (agentgateway) Kinds() []schema.GroupVersionKind {
	return []schema.GroupVersionKind{PolicyGVK, BackendGVK, ConfigMapGVK}
}

// PolicyName is the name of the policy of a route.
func PolicyName(route string) string { return route + "-auth" }

// LimitName is the name of the policy with the rate limit of a route.
func LimitName(route string) string { return route + "-limit" }

// CORSName is the name of the policy with the answers to browsers of a route.
func CORSName(route string) string { return route + "-cors" }

// UseName is the name of the policy that tells the verifier which Key was used.
func UseName(route string) string { return route + "-use" }

// PatienceName is the name of the policy with how long a Gateway waits for the
// verifier.
func PatienceName(g driver.Gateway) string {
	digest := sha256.Sum256([]byte(g.Namespace + "/" + g.Name))
	return "varco-" + hex.EncodeToString(digest[:])[:16] + "-verifier"
}

// ExpiryName is the name of the policy that refuses the expired Keys of a route.
func ExpiryName(route string) string { return route + "-expiry" }

// BackendName is the name of the backend of a route that goes to an external
// host.
func BackendName(route string) string { return route + "-backend" }

// KeysName is the name of the ConfigMap with the Keys of a route.
func KeysName(route string) string { return keysmap.Name(route) }

// ReservationName is the name of the reservation of a ListenerSet.
func ReservationName(listenerSet string) string { return listenerSet + "-deny" }

// Reservation is a policy on the ListenerSet of the host that selects no Key:
// in Strict mode, whatever reaches the listener without a policy of its own is
// refused with 401.
func (agentgateway) Reservation(host driver.Host) ([]driver.Resource, error) {
	if host.ListenerSet == "" {
		return nil, fmt.Errorf("the host has no ListenerSet")
	}
	policy := policy(host.Namespace, ReservationName(host.ListenerSet), "ListenerSet", host.ListenerSet, "Strict", NoKeys)
	return []driver.Resource{{Object: policy}}, nil
}

func (a agentgateway) Generate(api driver.API) (driver.Output, error) {
	if api.Route == "" {
		return driver.Output{}, fmt.Errorf("API %s has no route", api.Name)
	}
	namespace, name := api.Host.Namespace, PolicyName(api.Route)
	limit, err := limitPolicies(api)
	if err != nil {
		return driver.Output{}, err
	}
	backend, ref, err := externalBackend(api)
	if err != nil {
		return driver.Output{}, err
	}
	out, err := a.protect(api, namespace, name, append(limit, corsPolicies(api)...))
	out.Resources = append(backend, out.Resources...)
	out.BackendRef = ref
	return out, err
}

// externalBackend returns the backend of a route to a host outside the cluster
// and the reference the route uses to reach it; none for a Service. The backend
// holds no credentials: nothing is sent to the host but the request, and the
// Gateway answers for who may call. TLS is on unless the API turns it off, and
// is checked against the system's certificate authorities, with the name of the
// host: the Host header is the one of the backend too, which is what agentgateway
// does by default for a backend with a name (measured, see the tests of the
// cluster).
func externalBackend(api driver.API) ([]driver.Resource, *gatewayv1.BackendObjectReference, error) {
	e := api.External
	if e == nil {
		return nil, nil, nil
	}
	if e.Host == "" || e.Port < 1 || e.Port > 65535 {
		return nil, nil, fmt.Errorf("API %s: the external backend lacks a host or a port", api.Name)
	}
	spec := map[string]any{"static": map[string]any{"host": e.Host, "port": int64(e.Port)}}
	if e.TLS {
		spec["policies"] = map[string]any{"tls": map[string]any{}}
	}
	name := BackendName(api.Route)
	object := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": BackendGVK.GroupVersion().String(), "kind": BackendKind,
		"metadata": map[string]any{"name": name, "namespace": api.Host.Namespace},
		"spec":     spec,
	}}
	ref := &gatewayv1.BackendObjectReference{
		Group: new(gatewayv1.Group(Group)), Kind: new(gatewayv1.Kind(BackendKind)), Name: gatewayv1.ObjectName(name),
	}
	return []driver.Resource{{Object: object}}, ref, nil
}

// protect returns the policies of a route: what lets requests in, and the others.
func (a agentgateway) protect(api driver.API, namespace, name string, others []driver.Resource) (driver.Output, error) {

	// Anything but an explicit choice to be public is protected.
	if api.Protection == v1alpha1.ProtectionPublic {
		if api.RateLimit != nil && a.sharesLimit() {
			others = append(others, driver.Resource{Object: a.tellUse(namespace, api)})
		}
		// A Public API reads no Key, whoever has an Access: its policy accepts
		// every request and selects nothing.
		return driver.Output{Resources: append(
			[]driver.Resource{{Object: policy(namespace, name, "HTTPRoute", api.Route, "Permissive", NoKeys)}}, others...,
		)}, nil
	}
	if a.usesVerifier() {
		others = append(others, driver.Resource{Object: a.tellUse(namespace, api)})
	}
	keys := keysmap.Build(namespace, api.Route, api.Keys, nil)
	return driver.Output{Resources: append([]driver.Resource{
		{Object: keys},
		{
			Object:     policy(namespace, name, "HTTPRoute", api.Route, "Strict", keysmap.Selector(namespace, api.Route)),
			References: []driver.Reference{{GroupKind: ConfigMapGVK.GroupKind(), Name: keys.GetName()}},
		},
		{Object: expiryPolicy(namespace, api.Route)},
	}, others...)}, nil
}

// notExpired is true for a Key without an expiry, as those written before 0.6.0
// all are, and for one whose expiry is after the start of the request. An error,
// such as an expiry that cannot be read, counts as false: with Require it refuses.
const notExpired = "!has(apiKey." + keysmap.ExpiryField + ") || timestamp(request.startTime) < timestamp(apiKey." + keysmap.ExpiryField + ")"

const (
	// KeyHeader is where the verifier is told the name of the Key.
	KeyHeader = "x-varco-key"

	usePath = "/used/"
	// patience is how long a request waits for a verifier that does not answer. Then
	// it goes on, and the use is not known.
	patience = "250ms"
	// tellAgain is how long a proxy does not tell the use of the same Key again:
	// only the day matters.
	tellAgain = "10m"
)

// UsePath is where the verifier is told the use of a Key of a route.
func UsePath(route string) string { return usePath + route }

// ParseUsePath is the route of a UsePath.
func ParseUsePath(path string) (string, bool) {
	route, ok := strings.CutPrefix(path, usePath)
	return route, ok && route != "" && !strings.Contains(route, "/")
}

// tellUse returns the policy that tells the verifier the name of the Key of a
// request that was let in: agentgateway checks the Key before, and takes it away
// from the request. It asks for no permission: with the verifier gone, or with
// any error, the request goes on.
//
// Where the limit is counted for all the replicas together the verifier is asked
// that too, and then at every request: the only answer that stops one is that it is
// over the limit.
func (a agentgateway) tellUse(namespace string, api driver.API) *unstructured.Unstructured {
	route := api.Route
	name := "apiKey." + keysmap.NameField
	http := map[string]any{"path": strconv.Quote(UsePath(route))}
	ask := map[string]any{
		"backendRef":  map[string]any{"group": "", "kind": "Service", "name": a.verifier.Service, "port": int64(a.verifier.Port)},
		"failureMode": "FailOpen",
		"http":        http,
	}
	if api.Protection != v1alpha1.ProtectionPublic {
		http["addRequestHeaders"] = map[string]any{KeyHeader: name}
	}
	if api.RateLimit != nil && a.sharesLimit() {
		http["path"] = strconv.Quote(sharedlimit.Path(route, *api.RateLimit))
	} else {
		ask["cache"] = map[string]any{"key": []any{name}, "ttl": tellAgain}
	}
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": PolicyGVK.GroupVersion().String(), "kind": PolicyKind,
		"metadata": map[string]any{"name": UseName(route), "namespace": namespace},
		"spec": map[string]any{
			"targetRefs": []any{map[string]any{"group": gatewayAPI, "kind": routeKind, "name": route}},
			"traffic":    map[string]any{"extAuth": ask},
		},
	}}
}

// expiryPolicy returns the policy that refuses the expired Keys of a route.
func expiryPolicy(namespace, route string) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": PolicyGVK.GroupVersion().String(), "kind": PolicyKind,
		"metadata": map[string]any{"name": ExpiryName(route), "namespace": namespace},
		"spec": map[string]any{
			"targetRefs": []any{map[string]any{"group": gatewayAPI, "kind": routeKind, "name": route}},
			"traffic": map[string]any{"authorization": map[string]any{
				"action": "Require",
				"policy": map[string]any{"matchExpressions": []any{notExpired}},
			}},
		},
	}}
}

// limitPolicies returns the policy with the rate limit of the route, none when
// the API has no limit. It sets no burst: the limit is the number of requests
// of the unit and nothing more, and a burst is not something the contract
// has.
func limitPolicies(api driver.API) ([]driver.Resource, error) {
	l := api.RateLimit
	if l == nil {
		return nil, nil
	}
	var unit string
	switch l.Unit {
	case v1alpha1.RateLimitPerSecond:
		unit = "Seconds"
	case v1alpha1.RateLimitPerMinute:
		unit = "Minutes"
	default:
		return nil, fmt.Errorf("API %s: %w: rate limits per %q", api.Name, driver.ErrUnsupported, l.Unit)
	}
	if l.Requests < 1 {
		return nil, fmt.Errorf("API %s: a rate limit of %d requests", api.Name, l.Requests)
	}
	return []driver.Resource{{Object: &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": PolicyGVK.GroupVersion().String(), "kind": PolicyKind,
		"metadata": map[string]any{"name": LimitName(api.Route), "namespace": api.Host.Namespace},
		"spec": map[string]any{
			"targetRefs": []any{map[string]any{"group": gatewayAPI, "kind": routeKind, "name": api.Route}},
			"traffic": map[string]any{"rateLimit": map[string]any{
				"local": []any{map[string]any{"requests": int64(l.Requests), "unit": unit}},
			}},
		},
	}}}}, nil
}

// preflightAge is how long, in seconds, a browser may remember the answer to a
// preflight: a change of the settings is seen by everybody after as much.
const preflightAge = 600

var (
	everyMethod = []any{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"}
	usualHeader = []any{"Authorization", "Content-Type"}
)

// corsPolicies returns the policy with the answers to browsers, none when the API
// has no such setting.
func corsPolicies(api driver.API) []driver.Resource {
	c := api.CORS
	if c == nil {
		return nil
	}
	origins, methods, headers := texts(c.AllowedOrigins), texts(c.AllowedMethods), texts(c.AllowedHeaders)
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
	return []driver.Resource{{Object: &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": PolicyGVK.GroupVersion().String(), "kind": PolicyKind,
		"metadata": map[string]any{"name": CORSName(api.Route), "namespace": api.Host.Namespace},
		"spec": map[string]any{
			"targetRefs": []any{map[string]any{"group": gatewayAPI, "kind": routeKind, "name": api.Route}},
			"traffic": map[string]any{"cors": map[string]any{
				"allowOrigins": origins, "allowMethods": methods, "allowHeaders": headers,
				"maxAge": int64(preflightAge),
			}},
		},
	}}}}
}

func texts[S ~string](values []S) []any {
	out := make([]any, len(values))
	for i, v := range values {
		out[i] = string(v)
	}
	return out
}

// policy builds the authentication policy of a target. Every field is stated,
// including those the server would default, so that what is read back compares
// equal.
func policy(namespace, name, targetKind, target, mode, selector string) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": PolicyGVK.GroupVersion().String(), "kind": PolicyKind,
		"metadata": map[string]any{"name": name, "namespace": namespace},
		"spec": map[string]any{
			"targetRefs": []any{map[string]any{"group": gatewayAPI, "kind": targetKind, "name": target}},
			"traffic": map[string]any{"apiKeyAuthentication": map[string]any{
				"mode":              mode,
				"configMapSelector": map[string]any{"matchLabels": map[string]any{KeysLabel: selector}},
			}},
		},
	}}
}

// Common is how long the Gateway waits for the verifier, if there is one. Each
// route has a policy of its own for the rest.
func (a agentgateway) Common(host driver.Host) ([]driver.Resource, error) {
	if !a.usesVerifier() {
		return nil, nil
	}
	return []driver.Resource{{Object: &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": PolicyGVK.GroupVersion().String(), "kind": PolicyKind,
		"metadata": map[string]any{"name": PatienceName(host.Gateway), "namespace": host.Namespace},
		"spec": map[string]any{
			"targetRefs": []any{map[string]any{"group": "", "kind": "Service", "name": a.verifier.Service}},
			"backend":    map[string]any{"http": map[string]any{"requestTimeout": patience}},
		},
	}}}}, nil
}

// Enforced tells whether the route has the policy of a Protected API in effect:
// exactly as Varco writes it, in Strict mode and accepted as it is now, and no
// policy of others prevails over it. Anyone can edit a policy, so what it says
// is read, not assumed.
func (a agentgateway) Enforced(host driver.Host, of *gatewayv1.HTTPRoute, existing []*unstructured.Unstructured) bool {
	route := of.Name
	// Policies of others that prevail leave nothing in force, however accepted
	// the ones of Varco are. The labels are not known: a selector may select it.
	if len(a.Conflicts(driver.API{Host: host, Route: route}, existing)) > 0 {
		return false
	}
	want := policy(host.Namespace, PolicyName(route), "HTTPRoute", route, "Strict", keysmap.Selector(host.Namespace, route))
	for _, found := range existing {
		if found.GroupVersionKind() != PolicyGVK || found.GetNamespace() != host.Namespace || found.GetName() != want.GetName() {
			continue
		}
		// A policy being deleted is still in effect until it is gone.
		return equality.Semantic.DeepEqual(found.Object["spec"], want.Object["spec"]) &&
			a.Status(host, found).Phase == driver.PhaseAccepted
	}
	return false
}
