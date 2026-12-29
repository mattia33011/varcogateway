// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

// Package driver is the boundary between the core of Varco and what it needs to
// know about one implementation of the Gateway API. See
// docs/adr/0002-confine-tra-nucleo-e-driver.md.
//
// The core handles the standard resources (ListenerSet, HTTPRoute, rewrite,
// timeout, Service backends), decides the safe order, writes to the cluster and
// probes the APIs. A driver only describes: it gets values and returns values.
// It has no client, so it cannot read or write the cluster, and it is compiled
// into the binary.
package driver

import (
	"errors"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
)

// ErrUnsupported is returned for what a driver does not offer.
var ErrUnsupported = errors.New("not supported by the driver")

// Driver covers what the Gateway API does not express in a uniform way:
// protection with Keys, the opening of Public APIs, rate limits and external
// backends. Implementations are stateless and safe for concurrent use.
type Driver interface {
	// Capabilities tells what the driver offers.
	Capabilities() Capabilities

	// Kinds lists every kind of resource the driver may generate. A Gateway is
	// unavailable while the cluster does not serve all of them; they are also
	// the kinds the core has to watch and clean up in the namespace of Varco.
	Kinds() []schema.GroupVersionKind

	// Rivals lists the kinds of resources that can prevail over the ones the
	// driver generates, such as the policies of the implementation: those of
	// others, and those of Varco, which are of the same kinds. The core reads
	// them, and watches them, in the namespace of Varco and in that of every
	// Gateway, to give them to Conflicts and Enforced as they are, and looks at
	// every API again when one that is not of Varco changes. Only what the
	// driver can judge belongs here: a kind that cannot prevail is not read, and
	// the round that takes a route away reads nothing else. It is a part of
	// Kinds, and may be empty.
	Rivals() []schema.GroupVersionKind

	// Reservation returns the "deny all" resources of a host: whatever reaches
	// its ListenerSet without a policy of its own is refused. The core applies
	// them and sees them accepted before it creates any route on the host. A
	// driver without Protected APIs returns none. An HTTPRoute among them is one
	// that never answers, and holds the host for nobody.
	Reservation(host Host) ([]Resource, error)

	// Common returns the resources that the Protected APIs of a Gateway share,
	// nil for a driver that protects each route by itself. The core writes them
	// with the first host of the Gateway, whatever the protection of its APIs,
	// and removes them with the last, so that an API that comes or goes changes
	// nothing for the others. They are seen accepted, as Status judges them for
	// the host, before the route of a Protected API is written.
	Common(host Host) ([]Resource, error)

	// Generate returns what one route of an API needs beside the route itself:
	// the protection with its Keys, or the opening of a Public API, the rate
	// limit, the answers to browsers (CORS) and the external backend. It fails, rather than return less, when
	// the API needs something the driver does not offer.
	Generate(api API) (Output, error)

	// Status translates the status of a generated resource, as read from the
	// cluster, into the common form. A resource of a kind that reports no
	// status is accepted.
	Status(host Host, observed *unstructured.Unstructured) Status

	// Enforced tells whether the route of an API, as it is in the cluster,
	// refuses every request without a valid Key: because of the resources of
	// Varco, as it generates them for a Protected API and accepted by the
	// implementation as they are now, or because the route is closed by itself
	// (see Gate); and no resource of others prevails (see Conflicts). The core
	// uses it to keep such a route while a new deploy is refused, and removes any
	// other. existing is as for Conflicts. A driver without Protected APIs
	// answers false.
	Enforced(host Host, route *gatewayv1.HTTPRoute, existing []*unstructured.Unstructured) bool

	// Conflicts reports the resources of others that prevail over those of
	// Varco on this API, or may do so, or open the route to requests Varco
	// refuses: the core then removes the route, writes none while any is
	// reported, and puts the API in error naming the first. The resources of
	// Varco are never reported. What a resource says decides, not the status the
	// implementation gives it: a resource not yet accepted, or one of an older
	// generation, takes effect as soon as it is, and an implementation may say
	// nothing of two policies that tie. existing holds every resource of the
	// kinds of Rivals, those of Varco included, in the namespace of Varco and in
	// that of the Gateway. The result is
	// ordered by namespace and name, and does not depend on the order of
	// existing. A driver that cannot tell whether a resource prevails reports it:
	// a route removed for nothing is recovered by deleting the resource, a route
	// kept open is not.
	Conflicts(api API, existing []*unstructured.Unstructured) []Conflict
}

// Gateway identifies the Gateway a host is exposed on.
type Gateway struct {
	Namespace string
	Name      string
	// ControllerName is that of the GatewayClass: it tells which entries of a
	// policy status were written by the implementation.
	ControllerName gatewayv1.GatewayController
}

// Host is a host name Varco serves, with the ListenerSet the core owns for it.
type Host struct {
	// Namespace is that of Varco: the ListenerSet and every generated resource
	// are in it.
	Namespace   string
	Gateway     Gateway
	ListenerSet string
	// Listener is the name of the only listener of the ListenerSet, the one the
	// routes of Varco attach to. A policy of others that names a listener
	// (sectionName) takes effect on these routes only if it names this one;
	// empty means it is not known, and any name may be it.
	Listener string
}

// API is the desired state of one route of a deployed API, taken from
// spec.deployed and spec.access.
type API struct {
	Host Host
	// Name is that of the Api resource.
	Name string
	// UID is that of the Api resource. It is not told to who calls the API, so a
	// driver may derive from it what only the Gateway has to know (see Gate).
	UID string
	// Route is the name of the HTTPRoute the core creates. While a deploy moves
	// an API, the old and the new route exist together, each with its own
	// resources: their names must derive from Route, not from Name.
	Route string
	// Hostname and PathPrefix are the address of the route.
	Hostname   string
	PathPrefix string
	// Labels are those of the route and of the ListenerSet of the host, as the
	// core writes them. A resource of others that selects by label can be
	// recognised with them. Nil means they are not known, and a resource that
	// selects by label is taken to select this route.
	Labels     map[string]string
	Protection v1alpha1.Protection
	// Keys are those of the Consumers with an Access. With none, a Protected
	// API refuses everything.
	Keys []Key
	// RateLimit is nil when there is no limit.
	RateLimit *v1alpha1.RateLimit
	// CORS is nil when the preflight of browsers is left to the backend.
	CORS *v1alpha1.CORS
	// External is the backend outside the cluster, nil when the backend is a
	// Service, which the core handles alone.
	External *ExternalBackend
}

// Key is what a driver learns about a Key. The value is never available.
type Key struct {
	// Name is that of the Key resource.
	Name     string
	Consumer string
	// Hash is "sha256:" followed by the hex digest of the value.
	Hash string
	// ExpiresAt is when the Key stops being valid, nil if it never does. What
	// checks the Keys refuses it from then on by itself, also with Varco stopped:
	// Varco takes the Key away too, but only while it runs.
	ExpiresAt *time.Time
}

// ExternalBackend is a host outside the cluster.
type ExternalBackend struct {
	Host string
	Port int32
	TLS  bool
}

// Resource is one resource to apply.
type Resource struct {
	// Object has apiVersion, kind, name, namespace and content. The core adds
	// the owner and the managed-by label.
	Object *unstructured.Unstructured
	// References names the other generated resources that this one cites, in
	// the same namespace. The core creates a cited resource first and deletes
	// it only when nothing cites it any more. Pointing a policy at its target
	// is not citing it.
	References []Reference
	// Early is for a resource that is safe before the route is there or has
	// changed, because it does not open the route as it was. It is written first,
	// so that the route is never without it; what the implementation says of it
	// is waited for only after the route.
	Early bool
	// TakesOver is for a common resource that does the work of those of its kind
	// that a version before wrote for each route: they stay for a while beside it.
	// Without it, what a route no longer needs goes at once.
	TakesOver bool
}

// Reference names a generated resource.
type Reference struct {
	schema.GroupKind

	Name string
}

// Output is what Generate returns for a route.
type Output struct {
	Resources []Resource
	// BackendRef is what the route forwards to for an external backend; the
	// resource it names is among Resources and is therefore created before the
	// route. It is nil when API.External is.
	BackendRef *gatewayv1.BackendObjectReference
	// BackendHost, when set, is the Host header the backend receives: the route
	// says it when the implementation does not change it for a host outside the
	// cluster.
	BackendHost string
	// Gate closes the route of a Protected API by itself, nil when the
	// resources are enough.
	Gate *Gate
	// RouteLabel is the value of the label RouteLabel of the route, for a
	// resource of Common that selects the routes by it. The route has no such
	// label when it is empty.
	RouteLabel string
	// CORS are the answers to browsers, for an implementation that reads them
	// from the route: the core puts them on each of its rules. Nil when the API
	// has none, or a resource says them.
	CORS *gatewayv1.HTTPCORSFilter
}

// RouteLabel is the label by which the resources of Common select the routes.
const RouteLabel = "varcogateway.dev/protected-by"

// Gate makes a route closed by construction, for an implementation that applies
// the policy of a route and the route itself at different times: a connection
// that is open since before the policy would meet the route without it. Only a
// request that carries the header reaches the backend, and what adds the header
// is the check of the Key; any other request goes to Refusal, which lets nothing
// through. It is a property of the route, so no policy, of others or missing,
// opens it.
type Gate struct {
	// Header and Value are what the check of the Key adds to a request. The value
	// must not be known to who calls the API.
	Header, Value string
	// Refusal is the Service that answers what was not checked, always at
	// RefusalPath.
	Refusal     gatewayv1.BackendObjectReference
	RefusalPath string
	// Remove are the headers of the request the backend must not see.
	Remove []string
}

// Phase is how far the implementation got with a generated resource.
type Phase string

// The phases of a generated resource.
const (
	// PhasePending is a resource without a current verdict: no status yet, or
	// one of an older generation.
	PhasePending Phase = "pending"
	// PhaseAccepted is a resource the implementation accepted as it is now and
	// that takes effect on its target. An external backend that the implementation
	// judges only once a route uses it is accepted until then.
	PhaseAccepted Phase = "accepted"
	// PhasePartiallyValid is a resource only partly in effect.
	PhasePartiallyValid Phase = "partiallyValid"
	// PhaseRejected is a resource that is not in effect.
	PhaseRejected Phase = "rejected"
)

// Status is the state of a generated resource in the common form.
type Status struct {
	Phase Phase
	// Message is meant for people and may be empty when accepted.
	Message string
	// Hint is what a person can do about a pending resource, empty when there is
	// only to wait. The core adds it to its own words.
	Hint string
	// Conditions are those read from the resource, as details of a reason.
	Conditions []v1alpha1.ClusterCondition
}

// Conflict is a resource of others that prevails over one of Varco.
type Conflict struct {
	Kind      schema.GroupKind
	Namespace string
	Name      string
	// Message is meant for people.
	Message string
}
