// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"slices"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/api/equality"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/config"
	"github.com/mattia33011/varcogateway/internal/driver"
)

const (
	// ManagedByLabel is the label that, with the value ManagedBy, marks the
	// generated resources.
	ManagedByLabel = "app.kubernetes.io/managed-by"
	// ManagedBy is the name of Varco as a manager of resources.
	ManagedBy = "varco"

	// namePrefix starts the name of every generated resource.
	namePrefix = "varco-"
	// listenerName is that of the only listener of a ListenerSet, whatever its
	// protocol: the routes and the policies of others name it, and a host that
	// changes protocol keeps them attached.
	listenerName = "http"
	httpPort     = 80
	httpsPort    = 443

	apiKind         = "Api"
	listenerSetKind = "ListenerSet"

	// ProtectionAnnotation is set on a route to the protection it was last
	// brought to, so that a version that still answers while the API moves is
	// known to be Protected or Public without asking the driver.
	ProtectionAnnotation = "varcogateway.dev/protection"
	// LimitAnnotation is set on a route to the rate limit it was last brought to,
	// when that is counted for all the replicas together: then it is written beside
	// the Keys, which are brought up to date without a deploy, and for a version that
	// still answers too.
	LimitAnnotation = "varcogateway.dev/shared-limit"
)

// rememberLimit sets LimitAnnotation, or takes it away.
func rememberLimit(route *gatewayv1.HTTPRoute, l *v1alpha1.RateLimit) {
	delete(route.Annotations, LimitAnnotation)
	if l != nil {
		route.Annotations[LimitAnnotation] = strconv.FormatInt(int64(l.Requests), 10) + "/" + string(l.Unit)
	}
}

// limitOf is the limit a route remembers, nil if it has none.
func limitOf(route *gatewayv1.HTTPRoute) *v1alpha1.RateLimit {
	text, unit, ok := strings.Cut(route.Annotations[LimitAnnotation], "/")
	requests, err := strconv.ParseInt(text, 10, 32)
	if !ok || err != nil || requests < 1 {
		return nil
	}
	return &v1alpha1.RateLimit{Requests: int32(requests), Unit: v1alpha1.RateLimitUnit(unit)}
}

// RouteName is the name of the HTTPRoute of an API, the first of the two it
// can have: while a deploy moves an API, the new version is written under
// SpareRouteName and the old one stays as it is (see versions.go).
func RouteName(api string) string { return namePrefix + api }

// SpareRouteName is the other name of the HTTPRoute of an API. It has a dot,
// which the name of an Api cannot have, so that it is never the name of the
// route of another Api.
func SpareRouteName(api string) string { return RouteName(api) + ".2" }

// ListenerSetName is the name of the ListenerSet of a host on a Gateway: the
// host, to recognise it, and a digest of the three values, which tells hosts of
// different Gateways apart and keeps long names short.
func ListenerSetName(gatewayNamespace, gatewayName, host string) string {
	const readable, digits = 46, 10
	digest := sha256.Sum256([]byte(gatewayNamespace + "/" + gatewayName + "/" + host))
	name := strings.ReplaceAll(host, ".", "-")
	name = strings.TrimRight(name[:min(len(name), readable)], "-")
	return namePrefix + name + "-" + hex.EncodeToString(digest[:])[:digits]
}

// desired is what a deployed API needs in the cluster. Owners and labels are
// added when it is written.
type desired struct {
	listenerSet *gatewayv1.ListenerSet
	route       *gatewayv1.HTTPRoute
	// rule is the rule of the route as the exposure asks for it, before the
	// driver has its say (see shape).
	rule       gatewayv1.HTTPRouteRule
	host       string
	pathPrefix string
	gateway    v1alpha1.GatewayRef
	// backend is the Service the route reaches, empty for a host outside the
	// cluster, which external describes.
	backend  backendRef
	external *driver.ExternalBackend
	// secure is set for a host served with HTTPS, and certificateSecret is the
	// Secret of the namespace of Varco that holds its certificate.
	secure            bool
	certificateSecret string
	// controller is the name under which the implementation of the Gateway
	// writes its verdicts.
	controller gatewayv1.GatewayController
	// driver and driverHost are those of the Gateway.
	driver     driver.Driver
	driverHost driver.Host
}

// buildListenerSet states every field the server would default, so that what is
// read back compares equal.
func buildListenerSet(namespace string, gateway v1alpha1.GatewayRef, host string, h config.Host) *gatewayv1.ListenerSet {
	listener := gatewayv1.ListenerEntry{
		Name:     listenerName,
		Hostname: new(gatewayv1.Hostname(host)),
		Port:     httpPort,
		Protocol: gatewayv1.HTTPProtocolType,
		AllowedRoutes: &gatewayv1.AllowedRoutes{
			Namespaces: &gatewayv1.RouteNamespaces{From: new(gatewayv1.NamespacesFromSame)},
		},
	}
	if h.Protocol == config.ProtocolHTTPS {
		// The certificate is read by the Gateway from a Secret of the namespace of
		// the ListenerSet, which is that of Varco: nothing crosses a namespace, so
		// no ReferenceGrant is involved. Varco does not read the Secret itself.
		listener.Port, listener.Protocol = httpsPort, gatewayv1.HTTPSProtocolType
		listener.TLS = &gatewayv1.ListenerTLSConfig{
			Mode: new(gatewayv1.TLSModeTerminate),
			CertificateRefs: []gatewayv1.SecretObjectReference{{
				Group: new(gatewayv1.Group("")), Kind: new(gatewayv1.Kind("Secret")),
				Name: gatewayv1.ObjectName(h.CertificateSecret),
			}},
		}
	}
	return &gatewayv1.ListenerSet{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: namespace,
			Name:      ListenerSetName(string(gateway.Namespace), gateway.Name, host),
		},
		Spec: gatewayv1.ListenerSetSpec{
			ParentRef: gatewayv1.ParentGatewayReference{
				Group:     new(gatewayv1.Group(gatewayv1.GroupName)),
				Kind:      new(gatewayv1.Kind("Gateway")),
				Namespace: new(gatewayv1.Namespace(gateway.Namespace)),
				Name:      gatewayv1.ObjectName(gateway.Name),
			},
			Listeners: []gatewayv1.ListenerEntry{listener},
		},
	}
}

// serviceRef is the reference to a Service of a route, a placeholder when the
// backend is not one: the driver names the real one (see shape).
func serviceRef(e v1alpha1.Exposure, b backendRef) gatewayv1.BackendObjectReference {
	if e.Backend.Type == v1alpha1.BackendTypeExternal {
		return gatewayv1.BackendObjectReference{}
	}
	return gatewayv1.BackendObjectReference{
		Group:     new(gatewayv1.Group("")),
		Kind:      new(gatewayv1.Kind("Service")),
		Namespace: new(gatewayv1.Namespace(b.namespace)),
		Name:      gatewayv1.ObjectName(b.service),
		Port:      new(gatewayv1.PortNumber(e.Backend.Service.Port)),
	}
}

// shape gives the route what a driver says of it: the backend it reaches, the
// host name that backend receives, its label, the answers to browsers and the gate
// that closes it. It starts every time from the rule of the exposure, so that it
// can be called again when the name of the route, and with it the output of the
// driver, changes.
func (d *desired) shape(o driver.Output) {
	rule := d.rule.DeepCopy()
	if o.BackendRef != nil {
		rule.BackendRefs[0].BackendObjectReference = *o.BackendRef
	}
	if o.BackendHost != "" {
		i := slices.IndexFunc(rule.Filters, func(f gatewayv1.HTTPRouteFilter) bool { return f.URLRewrite != nil })
		if i < 0 {
			i = len(rule.Filters)
			rule.Filters = append(rule.Filters, gatewayv1.HTTPRouteFilter{
				Type: gatewayv1.HTTPRouteFilterURLRewrite, URLRewrite: &gatewayv1.HTTPURLRewriteFilter{},
			})
		}
		rule.Filters[i].URLRewrite.Hostname = new(gatewayv1.PreciseHostname(o.BackendHost))
	}
	delete(d.route.Labels, driver.RouteLabel)
	if o.RouteLabel != "" {
		if d.route.Labels == nil {
			d.route.Labels = map[string]string{}
		}
		d.route.Labels[driver.RouteLabel] = o.RouteLabel
	}
	var browsers []gatewayv1.HTTPRouteFilter
	if o.CORS != nil {
		// On both rules of a gate: a preflight carries nothing that opens it.
		browsers = []gatewayv1.HTTPRouteFilter{{Type: gatewayv1.HTTPRouteFilterCORS, CORS: o.CORS}}
	}
	rule.Filters = append(slices.Clone(browsers), rule.Filters...)
	d.route.Spec.Rules = []gatewayv1.HTTPRouteRule{*rule}
	if o.Gate == nil {
		return
	}
	// Two rules with the same path: the one with the header is the more specific,
	// and only what checked the Key adds the header.
	refusal := gatewayv1.HTTPRouteRule{
		Matches: []gatewayv1.HTTPRouteMatch{*rule.Matches[0].DeepCopy()},
		Filters: append(slices.Clone(browsers), gatewayv1.HTTPRouteFilter{
			Type: gatewayv1.HTTPRouteFilterURLRewrite,
			URLRewrite: &gatewayv1.HTTPURLRewriteFilter{Path: &gatewayv1.HTTPPathModifier{
				Type: gatewayv1.FullPathHTTPPathModifier, ReplaceFullPath: new(o.Gate.RefusalPath),
			}},
		}),
		BackendRefs: []gatewayv1.HTTPBackendRef{{BackendRef: gatewayv1.BackendRef{
			BackendObjectReference: o.Gate.Refusal, Weight: new(int32(1)),
		}}},
	}
	rule.Matches[0].Headers = []gatewayv1.HTTPHeaderMatch{{
		Type: new(gatewayv1.HeaderMatchExact), Name: gatewayv1.HTTPHeaderName(o.Gate.Header), Value: o.Gate.Value,
	}}
	rule.Filters = append([]gatewayv1.HTTPRouteFilter{{
		Type:                  gatewayv1.HTTPRouteFilterRequestHeaderModifier,
		RequestHeaderModifier: &gatewayv1.HTTPHeaderFilter{Remove: slices.Clone(o.Gate.Remove)},
	}}, rule.Filters...)
	d.route.Spec.Rules = []gatewayv1.HTTPRouteRule{*rule, refusal}
}

// buildRoute returns the route of a complete exposure.
func buildRoute(namespace, name, listenerSet string, e v1alpha1.Exposure, backend gatewayv1.BackendObjectReference) *gatewayv1.HTTPRoute {
	rule := gatewayv1.HTTPRouteRule{
		Matches: []gatewayv1.HTTPRouteMatch{{Path: &gatewayv1.HTTPPathMatch{
			Type:  new(gatewayv1.PathMatchPathPrefix),
			Value: new(string(e.Address.PathPrefix)),
		}}},
		BackendRefs: []gatewayv1.HTTPBackendRef{{BackendRef: gatewayv1.BackendRef{
			BackendObjectReference: backend,
			Weight:                 new(int32(1)),
		}}},
	}
	if e.RewritePrefix != "" {
		rule.Filters = []gatewayv1.HTTPRouteFilter{{
			Type: gatewayv1.HTTPRouteFilterURLRewrite,
			URLRewrite: &gatewayv1.HTTPURLRewriteFilter{Path: &gatewayv1.HTTPPathModifier{
				Type:               gatewayv1.PrefixMatchHTTPPathModifier,
				ReplacePrefixMatch: new(string(e.RewritePrefix)),
			}},
		}}
	}
	if e.TimeoutSeconds > 0 {
		timeout := gatewayv1.Duration(strconv.Itoa(int(e.TimeoutSeconds)) + "s")
		rule.Timeouts = &gatewayv1.HTTPRouteTimeouts{Request: &timeout}
	}
	return &gatewayv1.HTTPRoute{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: namespace, Name: name,
			Annotations: map[string]string{ProtectionAnnotation: string(protectionOf(e))},
		},
		Spec: gatewayv1.HTTPRouteSpec{
			CommonRouteSpec: gatewayv1.CommonRouteSpec{ParentRefs: []gatewayv1.ParentReference{{
				Group:       new(gatewayv1.Group(gatewayv1.GroupName)),
				Kind:        new(gatewayv1.Kind(listenerSetKind)),
				Name:        gatewayv1.ObjectName(listenerSet),
				SectionName: new(gatewayv1.SectionName(listenerName)),
			}}},
			Hostnames: []gatewayv1.Hostname{gatewayv1.Hostname(e.Address.Host)},
			Rules:     []gatewayv1.HTTPRouteRule{rule},
		},
	}
}

func ownerOf(api *v1alpha1.Api, controller bool) metav1.OwnerReference {
	ref := metav1.OwnerReference{
		APIVersion: v1alpha1.GroupVersion.String(), Kind: apiKind, Name: api.Name, UID: api.UID,
	}
	if controller {
		ref.Controller = new(true)
	}
	return ref
}

// ownsRoute tells whether Varco created the route for this very Api. Names and
// labels can be copied: only the UID of the controlling owner proves it.
func ownsRoute(api *v1alpha1.Api, route *gatewayv1.HTTPRoute) bool {
	owner := metav1.GetControllerOf(route)
	return owner != nil && owner.UID == api.UID
}

// ownsListenerSet tells whether Varco created the ListenerSet, for this Api or
// for another one of the same host.
func ownsListenerSet(api *v1alpha1.Api, ls *gatewayv1.ListenerSet) bool {
	labelled := ls.Labels[ManagedByLabel] == ManagedBy
	return slices.ContainsFunc(ls.OwnerReferences, func(ref metav1.OwnerReference) bool {
		return ref.UID == api.UID || labelled && isAPIReference(ref)
	})
}

func isAPIReference(ref metav1.OwnerReference) bool {
	group, _, _ := strings.Cut(ref.APIVersion, "/")
	return group == v1alpha1.GroupVersion.Group && ref.Kind == apiKind
}

// managed returns the labels with that of Varco.
func managed(labels map[string]string) map[string]string {
	result := maps.Clone(labels)
	if result == nil {
		result = map[string]string{}
	}
	result[ManagedByLabel] = ManagedBy
	return result
}

// revertRoute puts back what Varco says about a route of its own and tells
// whether anything differed. Labels and annotations of others are kept.
func revertRoute(api *v1alpha1.Api, route, want *gatewayv1.HTTPRoute) bool {
	owners := []metav1.OwnerReference{ownerOf(api, true)}
	protection, label := want.Annotations[ProtectionAnnotation], want.Labels[driver.RouteLabel]
	if route.Labels[ManagedByLabel] == ManagedBy && equality.Semantic.DeepEqual(route.OwnerReferences, owners) &&
		equality.Semantic.DeepEqual(route.Spec, want.Spec) && route.Annotations[ProtectionAnnotation] == protection &&
		route.Annotations[LimitAnnotation] == want.Annotations[LimitAnnotation] &&
		route.Labels[driver.RouteLabel] == label {
		return false
	}
	route.Labels, route.OwnerReferences, route.Spec = managed(route.Labels), owners, want.Spec
	delete(route.Labels, driver.RouteLabel)
	if label != "" {
		route.Labels[driver.RouteLabel] = label
	}
	if route.Annotations == nil {
		route.Annotations = map[string]string{}
	}
	route.Annotations[ProtectionAnnotation] = protection
	rememberLimit(route, limitOf(want))
	return true
}

// revertListenerSet is revertRoute for a ListenerSet, which keeps its other
// owners.
func revertListenerSet(api *v1alpha1.Api, ls, want *gatewayv1.ListenerSet) bool {
	owner := ownerOf(api, false)
	owners := slices.Clone(ls.OwnerReferences)
	if i := slices.IndexFunc(owners, func(ref metav1.OwnerReference) bool { return ref.UID == api.UID }); i >= 0 {
		owners[i] = owner
	} else {
		owners = append(owners, owner)
	}
	if ls.Labels[ManagedByLabel] == ManagedBy && equality.Semantic.DeepEqual(ls.OwnerReferences, owners) &&
		equality.Semantic.DeepEqual(ls.Spec, want.Spec) {
		return false
	}
	ls.Labels, ls.OwnerReferences, ls.Spec = managed(ls.Labels), owners, want.Spec
	return true
}

// claims tells whether a route takes the path prefix on a ListenerSet.
func claims(route *gatewayv1.HTTPRoute, listenerSet, pathPrefix string) bool {
	attached := slices.ContainsFunc(route.Spec.ParentRefs, func(ref gatewayv1.ParentReference) bool {
		return refersTo(ref, route.Namespace, listenerSet)
	})
	if !attached {
		return false
	}
	for _, rule := range route.Spec.Rules {
		for _, match := range rule.Matches {
			p := match.Path
			if p != nil && p.Value != nil && (p.Type == nil || *p.Type == gatewayv1.PathMatchPathPrefix) &&
				samePrefix(*p.Value, pathPrefix) {
				return true
			}
		}
	}
	return false
}

// refersTo tells whether a parent reference of a route names the ListenerSet of
// its namespace.
func refersTo(ref gatewayv1.ParentReference, routeNamespace, listenerSet string) bool {
	return ref.Kind != nil && *ref.Kind == listenerSetKind &&
		ref.Group != nil && *ref.Group == gatewayv1.GroupName &&
		(ref.Namespace == nil || string(*ref.Namespace) == routeNamespace) &&
		string(ref.Name) == listenerSet
}

// samePrefix compares path prefixes as the Gateway API matches them: a trailing
// slash changes nothing.
func samePrefix(a, b string) bool {
	return strings.TrimSuffix(a, "/") == strings.TrimSuffix(b, "/")
}

// older tells whether the Gateway API gives precedence to a over b, which claim
// the same address.
func older(a, b *gatewayv1.HTTPRoute) bool {
	if !a.CreationTimestamp.Equal(&b.CreationTimestamp) {
		return a.CreationTimestamp.Before(&b.CreationTimestamp)
	}
	return a.Name < b.Name
}

// protectionOf is the protection of an exposure: anything but an explicit
// choice to be public is protected.
func protectionOf(e v1alpha1.Exposure) v1alpha1.Protection {
	if e.Protection == v1alpha1.ProtectionPublic {
		return v1alpha1.ProtectionPublic
	}
	return v1alpha1.ProtectionProtected
}
