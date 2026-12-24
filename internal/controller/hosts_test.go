// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
)

// gatewayWith changes the Gateway for the length of a test.
func gatewayWith(t *testing.T, change func(*gatewayv1.GatewaySpec)) {
	t.Helper()
	set := func(ctx context.Context, spec gatewayv1.GatewaySpec) {
		var g gatewayv1.Gateway
		if err := kube.Get(ctx, client.ObjectKey{Namespace: gatewayNamespace, Name: gatewayName}, &g); err != nil {
			t.Fatal(err)
		}
		g.Spec = spec
		if err := kube.Update(ctx, &g); err != nil {
			t.Fatal(err)
		}
	}
	spec := plainGateway()
	change(&spec)
	set(t.Context(), spec)
	t.Cleanup(func() { set(context.Background(), plainGateway()) })
}

func onGateway() []gatewayv1.ParentReference {
	return []gatewayv1.ParentReference{{
		Namespace: new(gatewayv1.Namespace(gatewayNamespace)), Name: gatewayName,
	}}
}

func theirRoute(namespace, name string, parents []gatewayv1.ParentReference, hosts ...string) *gatewayv1.HTTPRoute {
	r := &gatewayv1.HTTPRoute{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
		Spec:       gatewayv1.HTTPRouteSpec{CommonRouteSpec: gatewayv1.CommonRouteSpec{ParentRefs: parents}},
	}
	for _, h := range hosts {
		r.Spec.Hostnames = append(r.Spec.Hostnames, gatewayv1.Hostname(h))
	}
	return r
}

func httpListener(name, host string, port gatewayv1.PortNumber) gatewayv1.Listener {
	l := gatewayv1.Listener{Name: gatewayv1.SectionName(name), Port: port, Protocol: gatewayv1.HTTPProtocolType}
	if host != "" {
		l.Hostname = new(gatewayv1.Hostname(host))
	}
	return l
}

func (f *fixture) selector() *gatewayv1.RouteNamespaces {
	return &gatewayv1.RouteNamespaces{
		From:     new(gatewayv1.NamespacesFromSelector),
		Selector: &metav1.LabelSelector{MatchLabels: map[string]string{corev1.LabelMetadataName: f.namespace}},
	}
}

// listenersFrom lets the ListenerSets of the namespace of the fixture attach.
func (f *fixture) listenersFrom(spec *gatewayv1.GatewaySpec) {
	spec.AllowedListeners = &gatewayv1.AllowedListeners{Namespaces: &gatewayv1.ListenerNamespaces{
		From: new(gatewayv1.NamespacesFromSelector), Selector: f.selector().Selector,
	}}
}

func theirListenerSet(namespace, host string, port gatewayv1.PortNumber) *gatewayv1.ListenerSet {
	entry := gatewayv1.ListenerEntry{Name: "web", Port: port, Protocol: gatewayv1.HTTPProtocolType}
	if host != "" {
		entry.Hostname = new(gatewayv1.Hostname(host))
	}
	return &gatewayv1.ListenerSet{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: "theirs"},
		Spec: gatewayv1.ListenerSetSpec{
			ParentRef: gatewayv1.ParentGatewayReference{
				Namespace: new(gatewayv1.Namespace(gatewayNamespace)), Name: gatewayName,
			},
			Listeners: []gatewayv1.ListenerEntry{entry},
		},
	}
}

func onListenerSet(namespace string) []gatewayv1.ParentReference {
	return []gatewayv1.ParentReference{{
		Kind: new(gatewayv1.Kind("ListenerSet")), Namespace: new(gatewayv1.Namespace(namespace)), Name: "theirs",
	}}
}

// A host that others serve on the Gateway is not taken: the API says who, and
// nothing is written. Once it is dedicated to Varco, the deploy goes ahead.
func TestHostServedByOthers(t *testing.T) {
	type setup func(*testing.T, *fixture)
	route := func(hosts ...string) setup {
		return func(t *testing.T, _ *fixture) {
			theirs(t, theirRoute(gatewayNamespace, "theirs", onGateway(), hosts...))
		}
	}
	listeners := func(l ...gatewayv1.Listener) setup {
		return func(t *testing.T, _ *fixture) {
			gatewayWith(t, func(s *gatewayv1.GatewaySpec) { s.Listeners = l })
		}
	}
	both := func(setups ...setup) setup {
		return func(t *testing.T, f *fixture) {
			for _, s := range setups {
				s(t, f)
			}
		}
	}
	plain := httpListener("http", "", 80)
	elsewhere := func(allowed func(*fixture) *gatewayv1.RouteNamespaces) setup {
		return func(t *testing.T, f *fixture) {
			l := plain
			if allowed != nil {
				l.AllowedRoutes = &gatewayv1.AllowedRoutes{Namespaces: allowed(f)}
			}
			listeners(l)(t, f)
			theirs(t, theirRoute(f.namespace, "theirs", onGateway()))
		}
	}
	set := func(host string, port gatewayv1.PortNumber, routeHosts ...string) setup {
		return func(t *testing.T, f *fixture) {
			gatewayWith(t, f.listenersFrom)
			theirs(t, theirListenerSet(f.namespace, host, port))
			if routeHosts != nil {
				theirs(t, theirRoute(f.namespace, "theirs", onListenerSet(f.namespace), routeHosts...))
			}
		}
	}

	for name, test := range map[string]struct {
		setup setup
		taken string
	}{
		"route naming the host":         {route(apiHost), "HTTPRoute infra/theirs"},
		"route without host names":      {route(), "HTTPRoute infra/theirs"},
		"route with a wildcard":         {route("*.example.test"), "HTTPRoute infra/theirs"},
		"route of another host":         {route(otherHost, "*.test.invalid"), ""},
		"listener naming the host":      {listeners(plain, httpListener("exact", apiHost, 80)), "Gateway infra/public"},
		"the same on another port":      {listeners(plain, httpListener("exact", apiHost, 8080)), "Gateway infra/public"},
		"listener of another host":      {listeners(httpListener("exact", otherHost, 80)), ""},
		"route on a listener of others": {both(listeners(httpListener("other", otherHost, 80)), route()), ""},
		"wildcard listener with a route": {
			both(listeners(httpListener("wild", "*.example.test", 80)), route()), "HTTPRoute infra/theirs"},
		"wildcard listener without routes": {listeners(httpListener("wild", "*.example.test", 80)), ""},
		"any route on another port":        {both(listeners(httpListener("alt", "", 8080)), route()), ""},
		"route naming it on another port": {
			both(listeners(httpListener("alt", "", 8080)), route(apiHost)), "HTTPRoute infra/theirs"},
		"route aimed at another listener": {
			both(listeners(plain, httpListener("alt", "", 8080)), func(t *testing.T, _ *fixture) {
				parents := onGateway()
				parents[0].SectionName = new(gatewayv1.SectionName("alt"))
				theirs(t, theirRoute(gatewayNamespace, "theirs", parents))
			}), ""},
		"route of a namespace not admitted": {elsewhere(nil), ""},
		"route of a selected namespace": {
			elsewhere(func(f *fixture) *gatewayv1.RouteNamespaces { return f.selector() }), "HTTPRoute apim-"},
		"route of any namespace": {
			elsewhere(func(*fixture) *gatewayv1.RouteNamespaces {
				return &gatewayv1.RouteNamespaces{From: new(gatewayv1.NamespacesFromAll)}
			}), "HTTPRoute apim-"},
		"gRPC route": {func(t *testing.T, _ *fixture) {
			theirs(t, &gatewayv1.GRPCRoute{
				ObjectMeta: metav1.ObjectMeta{Namespace: gatewayNamespace, Name: "grpc"},
				Spec:       gatewayv1.GRPCRouteSpec{CommonRouteSpec: gatewayv1.CommonRouteSpec{ParentRefs: onGateway()}},
			})
		}, "GRPCRoute infra/grpc"},
		"ListenerSet naming the host":      {set(apiHost, 80), "ListenerSet apim-"},
		"ListenerSet of another host":      {set(otherHost, 80, otherHost), ""},
		"catch-all ListenerSet, no routes": {set("", 80), ""},
		"route of another host on it":      {set("", 80, otherHost), ""},
		"route on a catch-all ListenerSet": {set("", 80, apiHost), "HTTPRoute apim-"},
		"ListenerSet not admitted": {func(t *testing.T, f *fixture) {
			theirs(t, theirListenerSet(f.namespace, apiHost, 80))
		}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			test.setup(t, f)
			f.api("orders", publicExposure("/orders"))
			a := f.mustReconcile("orders")
			if test.taken == "" {
				expectState(t, a, v1alpha1.ApiStateWaiting, v1alpha1.ReasonWaitingForController)
				f.listenerSet(apiHost)
				return
			}
			expectState(t, a, v1alpha1.ApiStateError, v1alpha1.ReasonHostInUse)
			if !strings.Contains(a.Status.Reason.Message, test.taken) || a.Status.Reason.Field != "address.host" {
				t.Errorf("reason = %+v", a.Status.Reason)
			}
			if len(f.routes()) != len(filterTheirs(f)) || f.listenerSetExists(apiHost) {
				t.Error("something was written")
			}
		})
	}
}

// A host served with HTTPS is taken on port 443 alone: a generic route on port
// 80, such as the redirect to HTTPS, keeps answering and is not in the way,
// while one on port 443 would stop.
func TestSecureHostServedByOthers(t *testing.T) {
	plain := httpListener("http", "", 80)
	secure := httpListener("https", "", 443)
	secure.Protocol = gatewayv1.HTTPSProtocolType
	secure.TLS = &gatewayv1.ListenerTLSConfig{CertificateRefs: []gatewayv1.SecretObjectReference{{Name: "theirs"}}}
	for name, test := range map[string]struct {
		section string
		hosts   []string
		taken   bool
	}{
		"generic redirect on port 80":   {"http", nil, false},
		"wildcard on port 80":           {"http", []string{"*.example.test"}, false},
		"naming the host on port 80":    {"http", []string{secureHost}, true},
		"generic route on port 443":     {"https", nil, true},
		"wildcard on port 443":          {"https", []string{"*.example.test"}, true},
		"another host on port 443":      {"https", []string{otherHost}, false},
		"generic route on both of them": {"", nil, true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			gatewayWith(t, func(s *gatewayv1.GatewaySpec) { s.Listeners = []gatewayv1.Listener{plain, secure} })
			parents := onGateway()
			if test.section != "" {
				parents[0].SectionName = new(gatewayv1.SectionName(test.section))
			}
			theirs(t, theirRoute(gatewayNamespace, "theirs", parents, test.hosts...))
			e := publicExposure("/orders")
			e.Address.Host = secureHost
			f.api("orders", e)
			a := f.mustReconcile("orders")
			if !test.taken {
				expectState(t, a, v1alpha1.ApiStateWaiting, v1alpha1.ReasonWaitingForController)
				f.listenerSet(secureHost)
				return
			}
			expectState(t, a, v1alpha1.ApiStateError, v1alpha1.ReasonHostInUse)
			if f.listenerSetExists(secureHost) {
				t.Error("the host was taken from others")
			}
		})
	}
}

// filterTheirs returns the routes of the namespace of the fixture that others
// created.
func filterTheirs(f *fixture) []gatewayv1.HTTPRoute {
	var result []gatewayv1.HTTPRoute
	for _, r := range f.routes() {
		if r.Name == "theirs" {
			result = append(result, r)
		}
	}
	return result
}

func TestHostFreedLater(t *testing.T) {
	f := newFixture(t)
	other := theirRoute(gatewayNamespace, "theirs", onGateway())
	theirs(t, other)
	f.api("orders", publicExposure("/orders"))
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateError, v1alpha1.ReasonHostInUse)
	if err := kube.Delete(t.Context(), other); err != nil {
		t.Fatal(err)
	}
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateWaiting, v1alpha1.ReasonWaitingForController)
	f.listenerSet(apiHost)
}

// Whoever claims a host Varco already holds gets no traffic, and cannot take
// the APIs down. Should the ListenerSet be removed by hand, though, the host is
// theirs by then, and Varco does not take it back.
func TestHeldHostIsNotCheckedAgain(t *testing.T) {
	f := newFixture(t)
	f.deploy("orders", publicExposure("/orders"))
	theirs(t, theirRoute(gatewayNamespace, "theirs", onGateway(), apiHost))
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateReady, "")
	if err := kube.Delete(t.Context(), f.listenerSet(apiHost)); err != nil {
		t.Fatal(err)
	}
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateError, v1alpha1.ReasonHostInUse)
	if f.listenerSetExists(apiHost) {
		t.Error("the host was taken from others")
	}
}

// Without permission to look, the host is not taken.
func TestHostThatCannotBeChecked(t *testing.T) {
	f := newFixture(t)
	f.api("orders", publicExposure("/orders"))
	f.use(interceptor.NewClient(kube, interceptor.Funcs{
		List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
			if _, ok := list.(*gatewayv1.GRPCRouteList); ok {
				return apierrors.NewForbidden(schema.GroupResource{Resource: "grpcroutes"}, "", errors.New("no"))
			}
			return c.List(ctx, list, opts...)
		},
	}))
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateError, v1alpha1.ReasonGatewayUnavailable)
	if len(f.routes()) != 0 || len(f.listenerSets()) != 0 {
		t.Error("the host was taken unseen")
	}
}
