// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package gateways

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
)

// requestTimeout bounds every request of a check.
const requestTimeout = 10 * time.Second

// gatewayAPI is the group and version of the standard resources.
var gatewayAPI = schema.GroupVersion{Group: gatewayv1.GroupName, Version: gatewayv1.GroupVersion.Version}

// coreKinds are the standard resources Varco works with. All are in the
// standard channel since Gateway API 1.5.
var coreKinds = []string{"GatewayClass", "Gateway", "HTTPRoute", "ListenerSet", "ReferenceGrant"}

// Discovery tells which resources the cluster serves.
type Discovery interface {
	ServerResourcesForGroupVersionWithContext(ctx context.Context, groupVersion string) (*metav1.APIResourceList, error)
}

// Cluster is the read access a check needs.
type Cluster struct {
	Objects   client.Reader
	Discovery Discovery
}

// Connect prepares the access to a cluster, without contacting it.
func Connect(config *rest.Config) (*Cluster, error) {
	config = rest.CopyConfig(config)
	config.Timeout = requestTimeout
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{
		corev1.AddToScheme, discoveryv1.AddToScheme, gatewayv1.Install,
	} {
		if err := add(scheme); err != nil {
			return nil, fmt.Errorf("register resources: %w", err)
		}
	}
	// Uncached: a check reads few objects, and needs no permission to watch.
	objects, err := client.New(config, client.Options{Scheme: scheme})
	if err != nil {
		return nil, fmt.Errorf("create the client of the cluster: %w", err)
	}
	served, err := discovery.NewDiscoveryClientForConfig(config)
	if err != nil {
		return nil, fmt.Errorf("create the discovery client: %w", err)
	}
	return &Cluster{Objects: objects, Discovery: served}, nil
}

func unavailableBecause(message string, conditions ...v1alpha1.ClusterCondition) *v1alpha1.Reason {
	return &v1alpha1.Reason{Code: v1alpha1.ReasonGatewayUnavailable, Message: message, Conditions: conditions}
}

// round is one check of every Gateway. It asks only once what the cluster
// serves.
type round struct {
	options Options
	served  map[schema.GroupVersion]servedKinds
}

type servedKinds struct {
	kinds []string
	err   error
}

func newRound(o Options) *round {
	return &round{options: o, served: map[schema.GroupVersion]servedKinds{}}
}

// check returns the controller name of the class, if it was read, and the
// reason the Gateway cannot be used, nil if it can. The error is the detail of a
// failed read, meant for the logs alone.
func (r *round) check(ctx context.Context, g Gateway) (gatewayv1.GatewayController, *v1alpha1.Reason, error) {
	d, ok := r.options.Drivers[g.Driver]
	if !ok {
		return "", unavailableBecause(fmt.Sprintf("The driver %q is not part of this version of Varco.", g.Driver)), nil
	}
	if r.options.Cluster == nil {
		return "", unavailableBecause("Varco has no access to a Kubernetes cluster."), nil
	}

	standard := make([]schema.GroupVersionKind, len(coreKinds))
	for i, kind := range coreKinds {
		standard[i] = gatewayAPI.WithKind(kind)
	}
	if reason, err := r.require(ctx, standard, "Gateway API 1.5 or later, standard channel, is required."); reason != nil {
		return "", reason, err
	}
	needed := fmt.Sprintf("The driver %q requires it.", g.Driver)
	if reason, err := r.require(ctx, d.Kinds(), needed); reason != nil {
		return "", reason, err
	}

	var class gatewayv1.GatewayClass
	what := fmt.Sprintf("GatewayClass %q", g.Class)
	if reason, err := r.read(ctx, client.ObjectKey{Name: g.Class}, &class, what); reason != nil {
		return "", reason, err
	}
	controller := class.Spec.ControllerName
	if c := notAccepted(class.Status.Conditions, "GatewayClass", "", g.Class); c != nil {
		return controller, unavailableBecause(fmt.Sprintf("The %s is not accepted by its controller.", what), *c), nil
	}

	var gateway gatewayv1.Gateway
	what = fmt.Sprintf("Gateway %s/%s", g.Namespace, g.Name)
	key := client.ObjectKey{Namespace: g.Namespace, Name: g.Name}
	if reason, err := r.read(ctx, key, &gateway, what); reason != nil {
		return controller, reason, err
	}
	if used := string(gateway.Spec.GatewayClassName); used != g.Class {
		return controller, unavailableBecause(fmt.Sprintf(
			"The %s uses the GatewayClass %q, not %q as configured.", what, used, g.Class)), nil
	}
	if c := notAccepted(gateway.Status.Conditions, "Gateway", g.Namespace, g.Name); c != nil {
		return controller, unavailableBecause(fmt.Sprintf("The %s is not accepted by its controller.", what), *c), nil
	}
	reason, err := r.checkListeners(ctx, &gateway, what)
	return controller, reason, err
}

// require returns a reason for the first kind the cluster does not serve.
func (r *round) require(ctx context.Context, kinds []schema.GroupVersionKind, why string) (*v1alpha1.Reason, error) {
	for _, kind := range kinds {
		gv := kind.GroupVersion()
		served, asked := r.served[gv]
		if !asked {
			served = r.discover(ctx, gv)
			r.served[gv] = served
		}
		if served.err != nil {
			return readFailure("resources of "+gv.String(), served.err), served.err
		}
		if !slices.Contains(served.kinds, kind.Kind) {
			return unavailableBecause(fmt.Sprintf("The cluster does not serve %s (%s). %s", kind.Kind, gv, why)), nil
		}
	}
	return nil, nil
}

func (r *round) discover(ctx context.Context, gv schema.GroupVersion) servedKinds {
	list, err := r.options.Cluster.Discovery.ServerResourcesForGroupVersionWithContext(ctx, gv.String())
	switch {
	case apierrors.IsNotFound(err):
		return servedKinds{}
	case err != nil:
		return servedKinds{err: err}
	}
	var served servedKinds
	for _, resource := range list.APIResources {
		// Subresources, such as gateways/status, do not make a kind served.
		if !strings.Contains(resource.Name, "/") {
			served.kinds = append(served.kinds, resource.Kind)
		}
	}
	return served
}

func (r *round) read(ctx context.Context, key client.ObjectKey, into client.Object, what string) (*v1alpha1.Reason, error) {
	err := r.options.Cluster.Objects.Get(ctx, key, into)
	switch {
	case err == nil:
		return nil, nil
	case apierrors.IsNotFound(err), meta.IsNoMatchError(err):
		return unavailableBecause(fmt.Sprintf("The %s does not exist.", what)), nil
	}
	return readFailure(what, err), err
}

// readFailure leaves the error out of the message: it can carry addresses of
// the cluster.
func readFailure(what string, err error) *v1alpha1.Reason {
	if apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err) {
		return unavailableBecause(fmt.Sprintf("Varco is not allowed to read the %s.", what))
	}
	return unavailableBecause(fmt.Sprintf("The %s could not be read from the cluster.", what))
}

// notAccepted returns the Accepted condition unless it is true.
func notAccepted(conditions []metav1.Condition, kind, namespace, name string) *v1alpha1.ClusterCondition {
	found := v1alpha1.ClusterCondition{
		Kind: kind, Namespace: namespace, Name: name,
		Type: string(gatewayv1.GatewayConditionAccepted), Status: string(metav1.ConditionUnknown),
	}
	if c := meta.FindStatusCondition(conditions, found.Type); c != nil {
		if c.Status == metav1.ConditionTrue {
			return nil
		}
		found.Status, found.Reason, found.Message = string(c.Status), c.Reason, c.Message
	}
	return &found
}

// checkListeners verifies that the Gateway lets the namespace of Varco attach
// ListenerSets.
func (r *round) checkListeners(ctx context.Context, gateway *gatewayv1.Gateway, what string) (*v1alpha1.Reason, error) {
	namespace := r.options.Namespace
	refused := unavailableBecause(fmt.Sprintf(
		"The %s does not allow ListenerSets from the namespace %q: see its spec.allowedListeners.", what, namespace))

	allowed := gateway.Spec.AllowedListeners
	if allowed == nil || allowed.Namespaces == nil || allowed.Namespaces.From == nil {
		return refused, nil
	}
	switch *allowed.Namespaces.From {
	case gatewayv1.NamespacesFromAll:
		return nil, nil
	case gatewayv1.NamespacesFromSame:
		if gateway.Namespace == namespace {
			return nil, nil
		}
	case gatewayv1.NamespacesFromSelector:
		selector, err := metav1.LabelSelectorAsSelector(allowed.Namespaces.Selector)
		if err != nil {
			return refused, err
		}
		var own corev1.Namespace
		what := fmt.Sprintf("Namespace %q", namespace)
		if reason, err := r.read(ctx, client.ObjectKey{Name: namespace}, &own, what); reason != nil {
			return reason, err
		}
		if selector.Matches(labels.Set(own.Labels)) {
			return nil, nil
		}
	}
	return refused, nil
}
