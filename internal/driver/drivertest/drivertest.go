// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

// Package drivertest holds the tests every driver must pass. They state what
// the core relies on to keep an API from being exposed in a way it did not ask
// for.
package drivertest

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/driver"
)

// Host is the host the tests use.
func Host() driver.Host {
	return driver.Host{
		Namespace:   "apim",
		Gateway:     driver.Gateway{Namespace: "infra", Name: "public", ControllerName: "example.com/gateway"},
		ListenerSet: "varco-api-example-com-0123456789",
		Listener:    "http",
	}
}

// secretValue stands for the value of a Key. The driver is never given it, and
// no resource may contain it, but a digest of it is.
const secretValue = "this-is-the-value-of-a-key"

// Keys returns Keys of two Consumers.
func Keys() []driver.Key {
	return []driver.Key{
		{Name: "key-b", Consumer: "billing", Hash: "sha256:" + strings.Repeat("b", 64)},
		{Name: "key-a", Consumer: "shop", Hash: "sha256:" + strings.Repeat("a", 64)},
	}
}

func api(protection v1alpha1.Protection, keys []driver.Key) driver.API {
	return driver.API{
		Host: Host(), Name: "orders", UID: "0b6f1c1e-7f0a-4a52-9d4e-6f1f4c8f3a11", Route: "varco-orders", Protection: protection, Keys: keys,
		Hostname: "api.example.com", PathPrefix: "/orders",
	}
}

// routeFor is the route of an API as far as its gate goes.
func routeFor(d driver.Driver, a driver.API) *gatewayv1.HTTPRoute {
	route := &gatewayv1.HTTPRoute{}
	route.Name, route.Namespace = a.Route, a.Host.Namespace
	rule := gatewayv1.HTTPRouteRule{Matches: []gatewayv1.HTTPRouteMatch{{}}}
	if out, err := d.Generate(a); err == nil && out.Gate != nil {
		rule.Matches[0].Headers = []gatewayv1.HTTPHeaderMatch{{Name: gatewayv1.HTTPHeaderName(out.Gate.Header), Value: out.Gate.Value}}
	}
	route.Spec.Rules = []gatewayv1.HTTPRouteRule{rule}
	return route
}

// Rival is a resource of others, built for a route, that a driver is shown to
// recognise as one that prevails over the resources of Varco, or not.
type Rival struct {
	Name string
	// Object returns the resource. The driver is given it as it is, with the
	// namespace it sets: one of the namespace of Varco, or of the Gateway.
	Object func(host driver.Host, route string) *unstructured.Unstructured
	// Prevails tells whether the driver must report it.
	Prevails bool
}

// Run checks a driver against the contract. A driver with Protected APIs must
// give rivals: at least one that prevails, which is what it takes a route away
// for, and one that does not, which is what it must leave alone.
func Run(t *testing.T, d driver.Driver, rivals ...Rival) {
	t.Helper()
	c := d.Capabilities()
	kinds := d.Kinds()

	t.Run("every resource is of a declared kind and in the namespace of Varco", func(t *testing.T) {
		for _, a := range apis() {
			out, err := d.Generate(a)
			if err != nil {
				continue
			}
			reservation, err := d.Reservation(a.Host)
			if err != nil {
				t.Fatal(err)
			}
			common, err := d.Common(a.Host)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range slices.Concat(reservation, common, out.Resources) {
				o := r.Object
				if !slices.Contains(kinds, o.GroupVersionKind()) {
					t.Errorf("%s is not among the kinds %v", o.GroupVersionKind(), kinds)
				}
				if o.GetNamespace() != a.Host.Namespace || o.GetName() == "" {
					t.Errorf("%s %q is in the namespace %q", o.GetKind(), o.GetName(), o.GetNamespace())
				}
				// The core adds both, but for the labels by which resources of Varco
				// select routes.
				foreign := slices.ContainsFunc(slices.Collect(maps.Keys(o.GetLabels())), func(name string) bool {
					return !strings.HasPrefix(name, "varcogateway.dev/")
				})
				if len(o.GetOwnerReferences()) != 0 || foreign {
					t.Errorf("%s %s carries owners or labels", o.GetKind(), o.GetName())
				}
			}
		}
	})

	t.Run("a rate limit is generated exactly for the units the capabilities list", func(t *testing.T) {
		for _, unit := range []v1alpha1.RateLimitUnit{v1alpha1.RateLimitPerSecond, v1alpha1.RateLimitPerMinute} {
			a := api(v1alpha1.ProtectionPublic, nil)
			a.RateLimit = &v1alpha1.RateLimit{Requests: 3, Unit: unit}
			_, err := d.Generate(a)
			if offered := slices.Contains(c.RateLimitUnits, unit); offered != (err == nil) {
				t.Errorf("per %s: offered = %v, error = %v", unit, offered, err)
			}
			if len(c.RateLimitUnits) == 0 && c.RateLimitPerReplica {
				t.Error("rate limits are counted per replica, but none is offered")
			}
		}
	})

	t.Run("the answers to browsers are generated exactly when the capabilities offer them", func(t *testing.T) {
		for _, protection := range []v1alpha1.Protection{v1alpha1.ProtectionPublic, v1alpha1.ProtectionProtected} {
			a := api(protection, Keys())
			if protection != v1alpha1.ProtectionPublic && !c.ProtectedAPIs {
				continue
			}
			a.CORS = &v1alpha1.CORS{AllowedOrigins: []v1alpha1.CORSOrigin{"https://app.example.com"}}
			if _, err := d.Generate(a); c.CORS != (err == nil) {
				t.Errorf("%s: offered = %v, error = %v", protection, c.CORS, err)
			}
		}
	})

	t.Run("an external backend is generated exactly when the capabilities offer it", func(t *testing.T) {
		for _, tls := range []bool{true, false} {
			for _, protection := range []v1alpha1.Protection{v1alpha1.ProtectionPublic, v1alpha1.ProtectionProtected} {
				a := api(protection, Keys())
				a.External = &driver.ExternalBackend{Host: "partner.example.com", Port: 8443, TLS: tls}
				out, err := d.Generate(a)
				if c.ExternalBackends != (err == nil) {
					t.Fatalf("offered = %v, error = %v", c.ExternalBackends, err)
				}
				if err != nil {
					continue
				}
				// The route is written with what it reaches in the cluster before it
				// is: the core relies on the reference being one of the resources.
				ref := out.BackendRef
				if ref == nil || ref.Group == nil || ref.Kind == nil || ref.Namespace != nil || ref.Port != nil ||
					!slices.ContainsFunc(out.Resources, func(r driver.Resource) bool {
						return string(*ref.Group) == r.Object.GroupVersionKind().Group &&
							string(*ref.Kind) == r.Object.GetKind() && string(ref.Name) == r.Object.GetName()
					}) {
					t.Errorf("the backend reference %+v is not one of the resources", ref)
				}
			}
		}
		out, err := d.Generate(api(v1alpha1.ProtectionPublic, nil))
		if err == nil && out.BackendRef != nil {
			t.Error("a Service backend has a reference")
		}
	})

	t.Run("generating is deterministic and leaves its input alone", func(t *testing.T) {
		for _, a := range apis() {
			before, _ := json.Marshal(a)
			first, err1 := d.Generate(a)
			second, err2 := d.Generate(a)
			after, _ := json.Marshal(a)
			if string(before) != string(after) {
				t.Errorf("the API was changed")
			}
			if (err1 == nil) != (err2 == nil) || !equality.Semantic.DeepEqual(first, second) {
				t.Errorf("two calls differ")
			}
		}
	})

	t.Run("references name resources of the same output", func(t *testing.T) {
		for _, a := range apis() {
			out, err := d.Generate(a)
			if err != nil {
				continue
			}
			for _, r := range out.Resources {
				for _, ref := range r.References {
					if !slices.ContainsFunc(out.Resources, func(o driver.Resource) bool {
						return o.Object.GroupVersionKind().GroupKind() == ref.GroupKind && o.Object.GetName() == ref.Name
					}) {
						t.Errorf("%s cites %v %s, which is not generated", r.Object.GetName(), ref.GroupKind, ref.Name)
					}
				}
			}
		}
	})

	t.Run("references form no cycle", func(t *testing.T) {
		for _, a := range apis() {
			out, err := d.Generate(a)
			if err != nil {
				continue
			}
			// A resource that cites is created after, and deleted before, what it
			// cites: a cycle would make that impossible.
			if cycle := citationCycle(out.Resources); cycle != "" {
				t.Errorf("%s cites itself, through others", cycle)
			}
		}
	})

	t.Run("an unset protection is a protected one", func(t *testing.T) {
		unset, errUnset := d.Generate(api("", Keys()))
		protected, errProtected := d.Generate(api(v1alpha1.ProtectionProtected, Keys()))
		if (errUnset == nil) != (errProtected == nil) || !equality.Semantic.DeepEqual(unset, protected) {
			t.Errorf("unset: %+v, %v; protected: %+v, %v", unset, errUnset, protected, errProtected)
		}
	})

	t.Run("a protected API is offered only if it can be refused every request", func(t *testing.T) {
		out, err := d.Generate(api(v1alpha1.ProtectionProtected, Keys()))
		if !c.ProtectedAPIs {
			if !errors.Is(err, driver.ErrUnsupported) {
				t.Fatalf("a driver without protected APIs generated %+v, %v", out, err)
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		if len(out.Resources) == 0 {
			t.Error("a protected API needs resources of its own")
		}
		reservation, err := d.Reservation(Host())
		if err != nil || len(reservation) == 0 {
			t.Errorf("protected APIs need a reservation: %v, %v", reservation, err)
		}
		// With no Access it refuses everything: it still has resources.
		if none, err := d.Generate(api(v1alpha1.ProtectionProtected, nil)); err != nil || len(none.Resources) == 0 {
			t.Errorf("a protected API without Keys = %+v, %v", none, err)
		}
	})

	t.Run("the expiry of a Key goes with it", func(t *testing.T) {
		if !c.ProtectedAPIs {
			t.Skip("no protected APIs")
		}
		end := time.Date(2030, 1, 2, 4, 4, 5, 0, time.FixedZone("CET", 3600))
		keys := Keys()
		keys[0].ExpiresAt = &end
		with, err1 := d.Generate(api(v1alpha1.ProtectionProtected, keys))
		without, err2 := d.Generate(api(v1alpha1.ProtectionProtected, Keys()))
		if err1 != nil || err2 != nil || len(with.Resources) != len(without.Resources) {
			t.Fatalf("with = %+v, %v; without = %+v, %v", with, err1, without, err2)
		}
		// Only what holds the Keys changes: a new Key must not touch the policies.
		changed := 0
		for i := range with.Resources {
			if equality.Semantic.DeepEqual(with.Resources[i], without.Resources[i]) {
				continue
			}
			changed++
			text, _ := json.Marshal(with.Resources[i].Object)
			if strings.Count(string(text), "2030-01-02T03:04:05Z") != 1 {
				t.Errorf("the expiry is not in %s", text)
			}
		}
		if changed != 1 {
			t.Errorf("%d resources depend on the expiry, want 1", changed)
		}
	})

	t.Run("a driver without protected APIs reserves nothing", func(t *testing.T) {
		if c.ProtectedAPIs {
			t.Skip("it has them")
		}
		if r, err := d.Reservation(Host()); err != nil || len(r) != 0 {
			t.Errorf("reservation = %v, %v", r, err)
		}
	})

	t.Run("a Public API does not depend on Keys", func(t *testing.T) {
		with, err1 := d.Generate(api(v1alpha1.ProtectionPublic, Keys()))
		without, err2 := d.Generate(api(v1alpha1.ProtectionPublic, nil))
		if (err1 == nil) != (err2 == nil) || !equality.Semantic.DeepEqual(with, without) {
			t.Errorf("a Consumer changes a Public API: %+v / %+v", with, without)
		}
	})

	t.Run("names derive from the route, not from the API", func(t *testing.T) {
		first, second := api(v1alpha1.ProtectionProtected, Keys()), api(v1alpha1.ProtectionProtected, Keys())
		second.Route = "varco-orders-2"
		a, errA := d.Generate(first)
		b, errB := d.Generate(second)
		if errA != nil || errB != nil {
			return
		}
		for _, x := range a.Resources {
			for _, y := range b.Resources {
				if x.Object.GroupVersionKind() == y.Object.GroupVersionKind() && x.Object.GetName() == y.Object.GetName() {
					t.Errorf("two routes share the %s %s", x.Object.GetKind(), x.Object.GetName())
				}
			}
		}
	})

	t.Run("what the APIs of a Gateway share is the same for each of its hosts", func(t *testing.T) {
		other := Host()
		other.ListenerSet = "varco-another-example-com-0123456789"
		a, errA := d.Common(Host())
		b, errB := d.Common(other)
		if errA != nil || errB != nil || !equality.Semantic.DeepEqual(a, b) {
			t.Errorf("%+v, %v; %+v, %v", a, errA, b, errB)
		}
		other.Gateway.Name = "another"
		if c, err := d.Common(other); err != nil || len(a) > 0 && c[0].Object.GetName() == a[0].Object.GetName() {
			t.Errorf("two Gateways share %+v, %v", c, err)
		}
	})

	t.Run("a gate is complete, closes only Protected APIs and does not follow the Keys", func(t *testing.T) {
		for _, a := range apis() {
			out, err := d.Generate(a)
			if err != nil || out.Gate == nil {
				continue
			}
			g := out.Gate
			if a.Protection == v1alpha1.ProtectionPublic {
				t.Fatalf("a Public API has a gate: %+v", g)
			}
			if g.Header == "" || len(g.Value) < 32 || g.Refusal.Name == "" || g.Refusal.Port == nil || !strings.HasPrefix(g.RefusalPath, "/") {
				t.Errorf("the gate is not complete: %+v", g)
			}
			if !slices.ContainsFunc(g.Remove, func(h string) bool { return strings.EqualFold(h, g.Header) }) {
				t.Error("the backend is told what opens the gate")
			}
			if c.UndecidedStatus == 0 {
				t.Error("a driver with a gate says how it answers when it cannot check a Key")
			}
			a.Keys = nil
			if none, err := d.Generate(a); err != nil || !equality.Semantic.DeepEqual(none.Gate, g) {
				t.Errorf("the gate changes with the Keys: %+v, %v", none.Gate, err)
			}
			// Neither the name of an API nor that of its route tells the value.
			a.UID = "another"
			if other, err := d.Generate(a); err != nil || other.Gate == nil || other.Gate.Value == g.Value {
				t.Errorf("an API made again with the same name has the same gate: %+v, %v", other.Gate, err)
			}
			a.UID = ""
			if out, err := d.Generate(a); err == nil {
				t.Errorf("a gate that can be guessed was generated: %+v", out.Gate)
			}
		}
	})

	t.Run("no resource holds the value of a Key", func(t *testing.T) {
		for _, a := range apis() {
			out, err := d.Generate(a)
			if err != nil {
				continue
			}
			text, _ := json.Marshal(out)
			if strings.Contains(string(text), secretValue) {
				t.Errorf("a resource holds the value of a Key")
			}
		}
	})

	t.Run("a resource that reports nothing is never accepted by a driver that generates policies", func(t *testing.T) {
		if len(kinds) == 0 {
			t.Skip("it generates nothing")
		}
		// The external backend of a route opens nothing by itself, and there are
		// implementations that judge it only once the route uses it.
		backends := map[string]bool{}
		for _, a := range apis() {
			if out, err := d.Generate(a); err == nil && out.BackendRef != nil && out.BackendRef.Kind != nil {
				backends[string(*out.BackendRef.Kind)] = true
			}
		}
		for _, kind := range kinds {
			if kind.Kind == "ConfigMap" || backends[kind.Kind] {
				continue
			}
			empty := &unstructured.Unstructured{}
			empty.SetGroupVersionKind(kind)
			if s := d.Status(Host(), empty); s.Phase == driver.PhaseAccepted {
				t.Errorf("a %s without status is %+v", kind.Kind, s)
			}
		}
	})

	t.Run("nothing is enforced by what is not there", func(t *testing.T) {
		if d.Enforced(Host(), routeFor(d, api(v1alpha1.ProtectionPublic, nil)), nil) {
			t.Error("an empty cluster enforces a route")
		}
	})

	runConflicts(t, d, rivals)
}

// citationCycle returns the name of a resource that, directly or not, cites
// itself.
func citationCycle(resources []driver.Resource) string {
	key := func(kind schema.GroupKind, name string) string { return kind.String() + "/" + name }
	cites := map[string][]string{}
	for _, r := range resources {
		from := key(r.Object.GroupVersionKind().GroupKind(), r.Object.GetName())
		for _, ref := range r.References {
			cites[from] = append(cites[from], key(ref.GroupKind, ref.Name))
		}
	}
	var visit func(name string, path []string) string
	visit = func(name string, path []string) string {
		if slices.Contains(path, name) {
			return name
		}
		for _, next := range cites[name] {
			if found := visit(next, append(path, name)); found != "" {
				return found
			}
		}
		return ""
	}
	for name := range cites {
		if found := visit(name, nil); found != "" {
			return found
		}
	}
	return ""
}

func apis() []driver.API {
	list := []driver.API{
		api(v1alpha1.ProtectionPublic, nil), api(v1alpha1.ProtectionPublic, Keys()),
		api(v1alpha1.ProtectionProtected, nil), api(v1alpha1.ProtectionProtected, Keys()), api("", Keys()),
	}
	external := api(v1alpha1.ProtectionProtected, Keys())
	external.External = &driver.ExternalBackend{Host: "partner.example.com", Port: 443, TLS: true}
	list = append(list, external)
	// A driver that offers no rate limit refuses these, and is skipped.
	for _, unit := range []v1alpha1.RateLimitUnit{v1alpha1.RateLimitPerSecond, v1alpha1.RateLimitPerMinute} {
		for _, protection := range []v1alpha1.Protection{v1alpha1.ProtectionPublic, v1alpha1.ProtectionProtected} {
			limited := api(protection, Keys())
			limited.RateLimit = &v1alpha1.RateLimit{Requests: 7, Unit: unit}
			list = append(list, limited)
		}
	}
	browsed := api(v1alpha1.ProtectionProtected, Keys())
	browsed.CORS = &v1alpha1.CORS{AllowedOrigins: []v1alpha1.CORSOrigin{"*"}}
	list = append(list, browsed)
	return list
}

// own returns every resource Varco writes for an API, the reservation of its
// host included.
func own(t *testing.T, d driver.Driver, a driver.API) []*unstructured.Unstructured {
	t.Helper()
	out, err := d.Generate(a)
	if err != nil {
		return nil
	}
	reservation, err := d.Reservation(a.Host)
	if err != nil {
		t.Fatal(err)
	}
	var objects []*unstructured.Unstructured
	common, err := d.Common(a.Host)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range slices.Concat(reservation, common, out.Resources) {
		objects = append(objects, r.Object.DeepCopy())
	}
	return objects
}

func runConflicts(t *testing.T, d driver.Driver, rivals []Rival) {
	t.Helper()
	kinds := d.Kinds()

	t.Run("rivals are among the kinds of the driver", func(t *testing.T) {
		for _, kind := range d.Rivals() {
			if !slices.Contains(kinds, kind) {
				t.Errorf("%s is read for conflicts but is not a kind of the driver", kind)
			}
		}
	})

	t.Run("there is no conflict in an empty cluster, nor with the resources of Varco", func(t *testing.T) {
		for _, a := range apis() {
			if got := d.Conflicts(a, nil); len(got) != 0 {
				t.Errorf("conflicts in an empty cluster: %+v", got)
			}
			if got := d.Conflicts(a, own(t, d, a)); len(got) != 0 {
				t.Errorf("the resources of Varco conflict: %+v", got)
			}
		}
	})

	if !d.Capabilities().ProtectedAPIs {
		t.Run("a driver without protected APIs has no rival", func(t *testing.T) {
			if len(d.Rivals()) != 0 || len(rivals) != 0 {
				t.Errorf("rivals = %v, %d examples", d.Rivals(), len(rivals))
			}
		})
		return
	}

	t.Run("a driver that protects shows what prevails and what does not", func(t *testing.T) {
		prevailing, harmless := 0, 0
		for _, r := range rivals {
			if r.Prevails {
				prevailing++
			} else {
				harmless++
			}
		}
		if prevailing == 0 || harmless == 0 {
			t.Fatalf("%d rivals that prevail, %d that do not: the contract needs both", prevailing, harmless)
		}
	})

	for _, r := range rivals {
		t.Run("rival: "+r.Name, func(t *testing.T) {
			for _, a := range apis() {
				rival := r.Object(a.Host, a.Route)
				existing := append(own(t, d, a), rival)
				before, _ := json.Marshal(existing)
				got := d.Conflicts(a, existing)
				after, _ := json.Marshal(existing)
				if string(before) != string(after) {
					t.Fatal("the resources were changed")
				}
				if !r.Prevails {
					if len(got) != 0 {
						t.Errorf("reported %+v", got)
					}
					continue
				}
				if len(got) != 1 || got[0].Name != rival.GetName() || got[0].Namespace != rival.GetNamespace() ||
					got[0].Kind != rival.GroupVersionKind().GroupKind() {
					t.Fatalf("conflicts = %+v, want only %s/%s", got, rival.GetNamespace(), rival.GetName())
				}
				if !strings.Contains(got[0].Message, rival.GetName()) {
					t.Errorf("the message does not name the resource: %q", got[0].Message)
				}
				if d.Enforced(a.Host, routeFor(d, a), existing) {
					t.Error("a route is enforced although a resource of others prevails")
				}
				// What came first in the cluster does not matter.
				slices.Reverse(existing)
				if again := d.Conflicts(a, existing); len(again) != 1 || again[0] != got[0] {
					t.Errorf("the order of the resources changes the result: %+v", again)
				}
			}
		})
	}
}
