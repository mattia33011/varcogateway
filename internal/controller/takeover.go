// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"
	"fmt"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
)

// The ListenerSet of a host takes the whole host on its port: the routes that
// answered on it through other listeners, with less precise host names, stop.
// So before creating one Varco looks for anyone else serving the host on the
// Gateway: a listener naming it, or a route that can answer on it. Only what is
// declared counts, not what the implementation has accepted so far.

// namespaces is a set of namespaces: every one, or those named.
type namespaces struct {
	every bool
	names []string
}

func (n namespaces) contains(name string) bool { return n.every || slices.Contains(n.names, name) }

// listener is one of the Gateway or of a ListenerSet attached to it.
type listener struct {
	name     gatewayv1.SectionName
	hostname string
	port     gatewayv1.PortNumber
	protocol gatewayv1.ProtocolType
	// routes are the namespaces whose routes may attach to it.
	routes namespaces
}

// parent is what routes attach to: the Gateway or one of its ListenerSets.
type parent struct {
	kind, namespace, name string
	listeners             []listener
}

// route is what an HTTPRoute and a GRPCRoute say about the hosts they serve.
type route struct {
	kind      string
	object    metav1.Object
	parents   []gatewayv1.ParentReference
	hostnames []gatewayv1.Hostname
}

// covers tells whether a host name of a listener or of a route includes host.
// A wildcard stands for one or more labels.
func covers(pattern, host string) bool {
	suffix, wildcard := strings.CutPrefix(pattern, "*")
	return pattern == host || wildcard && strings.HasSuffix(host, suffix)
}

// hostServed returns a reason if someone else serves the host on the Gateway,
// or if Varco is not allowed to find out.
func (r *reconciler) hostServed(ctx context.Context, want *desired) (*v1alpha1.Reason, error) {
	ref, host := want.gateway, want.host
	reason, err := r.othersOn(ctx, ref, host, takenPorts(want.listenerSet))
	switch {
	case apierrors.IsForbidden(err):
		r.options.Logger.WarnContext(ctx, "host not checked", "host", host, "error", err)
		return because(v1alpha1.ReasonGatewayUnavailable, fieldGateway,
			"Varco is not allowed to list what is attached to the Gateway %s/%s, and cannot tell whether others "+
				"serve %s; the log of Varco says what is missing.", ref.Namespace, ref.Name, host), nil
	case apierrors.IsNotFound(err):
		return because(v1alpha1.ReasonGatewayUnavailable, fieldGateway,
			"The Gateway %s/%s does not exist.", ref.Namespace, ref.Name), nil
	}
	return reason, err
}

// takenPorts are the ports on which a ListenerSet takes its host.
func takenPorts(ls *gatewayv1.ListenerSet) []gatewayv1.PortNumber {
	ports := make([]gatewayv1.PortNumber, len(ls.Spec.Listeners))
	for i, l := range ls.Spec.Listeners {
		ports[i] = l.Port
	}
	return ports
}

func (r *reconciler) othersOn(ctx context.Context, ref v1alpha1.GatewayRef, host string,
	taken []gatewayv1.PortNumber) (*v1alpha1.Reason, error) {
	parents, err := r.parentsOf(ctx, ref)
	if err != nil {
		return nil, err
	}
	served := func(kind, namespace, name string) *v1alpha1.Reason {
		return because(v1alpha1.ReasonHostInUse, fieldHost,
			"The %s %s/%s already serves %s on this Gateway, and would stop doing so: a host given to Varco "+
				"must be served by nothing else.", kind, namespace, name, host)
	}

	// Where routes that may answer on the host could be.
	var search namespaces
	for _, p := range parents {
		for _, l := range p.listeners {
			if l.hostname == host {
				return served(p.kind, p.namespace, p.name), nil
			}
			if carries(l, host) {
				search.every = search.every || l.routes.every
				search.names = append(search.names, l.routes.names...)
			}
		}
	}
	routes, err := r.routesIn(ctx, search)
	if err != nil {
		return nil, err
	}
	own, err := r.apis(ctx)
	if err != nil {
		return nil, err
	}
	for _, candidate := range routes {
		// A route of Varco that was changed by hand is reverted by its API.
		if r.generatedFor(candidate.object, own) {
			continue
		}
		if answers(candidate, parents, host, taken) {
			return served(candidate.kind, candidate.object.GetNamespace(), candidate.object.GetName()), nil
		}
	}
	return nil, nil
}

func (r *reconciler) generatedFor(o metav1.Object, apis []v1alpha1.Api) bool {
	owner := metav1.GetControllerOf(o)
	return owner != nil && o.GetNamespace() == r.options.Namespace &&
		slices.ContainsFunc(apis, func(a v1alpha1.Api) bool { return a.UID == owner.UID })
}

// carries tells whether routes on a listener may answer on the host.
func carries(l listener, host string) bool {
	web := l.protocol == gatewayv1.HTTPProtocolType || l.protocol == gatewayv1.HTTPSProtocolType
	return web && (l.hostname == "" || covers(l.hostname, host))
}

// answers tells whether a route can answer on the host. On the ports Varco
// takes that is any route reaching the host, with or without naming it; on other
// ports, which Varco leaves alone, only a route that names it shows that the
// host is not dedicated.
func answers(candidate route, parents []parent, host string, taken []gatewayv1.PortNumber) bool {
	named := slices.ContainsFunc(candidate.hostnames, func(h gatewayv1.Hostname) bool { return string(h) == host })
	reached := len(candidate.hostnames) == 0 ||
		slices.ContainsFunc(candidate.hostnames, func(h gatewayv1.Hostname) bool { return covers(string(h), host) })
	for _, ref := range candidate.parents {
		for _, p := range parents {
			if !pointsTo(ref, candidate.object.GetNamespace(), p) {
				continue
			}
			for _, l := range p.listeners {
				selected := (ref.SectionName == nil || *ref.SectionName == l.name) && (ref.Port == nil || *ref.Port == l.port)
				if selected && carries(l, host) && l.routes.contains(candidate.object.GetNamespace()) &&
					(named || reached && slices.Contains(taken, l.port)) {
					return true
				}
			}
		}
	}
	return false
}

func pointsTo(ref gatewayv1.ParentReference, routeNamespace string, p parent) bool {
	group, kind, namespace := gatewayv1.GroupName, "Gateway", routeNamespace
	if ref.Group != nil {
		group = string(*ref.Group)
	}
	if ref.Kind != nil {
		kind = string(*ref.Kind)
	}
	if ref.Namespace != nil {
		namespace = string(*ref.Namespace)
	}
	return group == gatewayv1.GroupName && kind == p.kind && namespace == p.namespace && string(ref.Name) == p.name
}

// parentsOf returns the Gateway and the ListenerSets it lets attach to it.
func (r *reconciler) parentsOf(ctx context.Context, ref v1alpha1.GatewayRef) ([]parent, error) {
	var gateway gatewayv1.Gateway
	key := client.ObjectKey{Namespace: string(ref.Namespace), Name: ref.Name}
	if err := r.cluster.Get(ctx, key, &gateway); err != nil {
		return nil, fmt.Errorf("read the Gateway %s: %w", key, err)
	}
	own := parent{kind: "Gateway", namespace: gateway.Namespace, name: gateway.Name}
	for _, l := range gateway.Spec.Listeners {
		added, err := r.listener(ctx, gateway.Namespace, l.Name, l.Hostname, l.Port, l.Protocol, l.AllowedRoutes)
		if err != nil {
			return nil, err
		}
		own.listeners = append(own.listeners, added)
	}
	parents := []parent{own}

	var from *gatewayv1.FromNamespaces
	var selector *metav1.LabelSelector
	if allowed := gateway.Spec.AllowedListeners; allowed != nil && allowed.Namespaces != nil {
		from, selector = allowed.Namespaces.From, allowed.Namespaces.Selector
	}
	attachable, err := r.selected(ctx, from, gatewayv1.NamespacesFromNone, selector, gateway.Namespace)
	if err != nil {
		return nil, err
	}
	err = each(attachable, func(options ...client.ListOption) error {
		var sets gatewayv1.ListenerSetList
		if err := r.cluster.List(ctx, &sets, options...); err != nil {
			return fmt.Errorf("list the ListenerSets: %w", err)
		}
		for _, ls := range sets.Items {
			if !attachedTo(&ls, key) {
				continue
			}
			set := parent{kind: listenerSetKind, namespace: ls.Namespace, name: ls.Name}
			for _, l := range ls.Spec.Listeners {
				added, err := r.listener(ctx, ls.Namespace, l.Name, l.Hostname, l.Port, l.Protocol, l.AllowedRoutes)
				if err != nil {
					return err
				}
				set.listeners = append(set.listeners, added)
			}
			parents = append(parents, set)
		}
		return nil
	})
	return parents, err
}

func attachedTo(ls *gatewayv1.ListenerSet, gateway client.ObjectKey) bool {
	ref, namespace := ls.Spec.ParentRef, ls.Namespace
	if ref.Namespace != nil {
		namespace = string(*ref.Namespace)
	}
	return (ref.Group == nil || *ref.Group == gatewayv1.GroupName) && (ref.Kind == nil || *ref.Kind == "Gateway") &&
		namespace == gateway.Namespace && string(ref.Name) == gateway.Name
}

func (r *reconciler) listener(ctx context.Context, namespace string, name gatewayv1.SectionName,
	hostname *gatewayv1.Hostname, port gatewayv1.PortNumber, protocol gatewayv1.ProtocolType,
	allowed *gatewayv1.AllowedRoutes) (listener, error) {
	l := listener{name: name, port: port, protocol: protocol}
	if hostname != nil {
		l.hostname = string(*hostname)
	}
	var from *gatewayv1.FromNamespaces
	var selector *metav1.LabelSelector
	if allowed != nil && allowed.Namespaces != nil {
		from, selector = allowed.Namespaces.From, allowed.Namespaces.Selector
	}
	var err error
	l.routes, err = r.selected(ctx, from, gatewayv1.NamespacesFromSame, selector, namespace)
	return l, err
}

// selected resolves which namespaces a Gateway or ListenerSet lets attach.
func (r *reconciler) selected(ctx context.Context, from *gatewayv1.FromNamespaces, unset gatewayv1.FromNamespaces,
	selector *metav1.LabelSelector, own string) (namespaces, error) {
	chosen := unset
	if from != nil {
		chosen = *from
	}
	switch chosen {
	case gatewayv1.NamespacesFromAll:
		return namespaces{every: true}, nil
	case gatewayv1.NamespacesFromSame:
		return namespaces{names: []string{own}}, nil
	case gatewayv1.NamespacesFromSelector:
		matching, err := metav1.LabelSelectorAsSelector(selector)
		if err != nil {
			// An unreadable selector selects nothing for the implementation too.
			return namespaces{}, nil //nolint:nilerr // see above
		}
		var list corev1.NamespaceList
		if err := r.cluster.List(ctx, &list, client.MatchingLabelsSelector{Selector: matching}); err != nil {
			return namespaces{}, fmt.Errorf("list the namespaces: %w", err)
		}
		var result namespaces
		for _, namespace := range list.Items {
			result.names = append(result.names, namespace.Name)
		}
		return result, nil
	}
	return namespaces{}, nil
}

// each lists in every namespace of the set: at once if it is the whole cluster,
// otherwise one at a time, which needs permissions in those alone.
func each(set namespaces, list func(...client.ListOption) error) error {
	if set.every {
		return list()
	}
	names := slices.Clone(set.names)
	slices.Sort(names)
	for _, name := range slices.Compact(names) {
		if err := list(client.InNamespace(name)); err != nil {
			return err
		}
	}
	return nil
}

// routesIn returns the HTTP and gRPC routes of the namespaces.
func (r *reconciler) routesIn(ctx context.Context, set namespaces) ([]route, error) {
	var routes []route
	err := each(set, func(options ...client.ListOption) error {
		var web gatewayv1.HTTPRouteList
		if err := r.cluster.List(ctx, &web, options...); err != nil {
			return fmt.Errorf("list the routes: %w", err)
		}
		for _, o := range web.Items {
			routes = append(routes, route{"HTTPRoute", &o, o.Spec.ParentRefs, o.Spec.Hostnames})
		}
		var grpc gatewayv1.GRPCRouteList
		// A cluster without the definition has no such route.
		if err := r.cluster.List(ctx, &grpc, options...); err != nil && !meta.IsNoMatchError(err) {
			return fmt.Errorf("list the gRPC routes: %w", err)
		}
		for _, o := range grpc.Items {
			routes = append(routes, route{"GRPCRoute", &o, o.Spec.ParentRefs, o.Spec.Hostnames})
		}
		return nil
	})
	return routes, err
}
