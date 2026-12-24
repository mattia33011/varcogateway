// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/controller"
)

var errRefused = errors.New("refused by the test")

func (f *fixture) listenerSetExists(host string) bool {
	f.t.Helper()
	var ls gatewayv1.ListenerSet
	name := controller.ListenerSetName(gatewayNamespace, gatewayName, host)
	err := kube.Get(f.t.Context(), client.ObjectKey{Namespace: f.namespace, Name: name}, &ls)
	if err != nil && !apierrors.IsNotFound(err) {
		f.t.Fatal(err)
	}
	return err == nil
}

func (f *fixture) apiExists(name string) bool {
	f.t.Helper()
	var a v1alpha1.Api
	err := kube.Get(f.t.Context(), client.ObjectKey{Namespace: f.namespace, Name: name}, &a)
	if err != nil && !apierrors.IsNotFound(err) {
		f.t.Fatal(err)
	}
	return err == nil
}

func (f *fixture) withdraw(name string) {
	f.t.Helper()
	a := f.getAPI(name)
	a.Spec.Deployed = nil
	f.update(a)
}

func (f *fixture) deleteAPI(name string, options ...client.DeleteOption) {
	f.t.Helper()
	if err := kube.Delete(f.t.Context(), f.getAPI(name), options...); err != nil {
		f.t.Fatal(err)
	}
}

func finalized(a *v1alpha1.Api) bool { return slices.Contains(a.Finalizers, controller.Finalizer) }

// recording notes the writes that remove something, in order.
func recording(steps *[]string) client.Client {
	return interceptor.NewClient(kube, interceptor.Funcs{
		Delete: func(ctx context.Context, c client.WithWatch, o client.Object, opts ...client.DeleteOption) error {
			*steps = append(*steps, fmt.Sprintf("delete %T", o))
			return c.Delete(ctx, o, opts...)
		},
		Patch: func(ctx context.Context, c client.WithWatch, o client.Object, p client.Patch,
			opts ...client.PatchOption) error {
			if a, ok := o.(*v1alpha1.Api); ok && !finalized(a) {
				*steps = append(*steps, "release the Api")
			}
			return c.Patch(ctx, o, p, opts...)
		},
	})
}

var inOrder = []string{"delete *v1.HTTPRoute", "delete *v1.ListenerSet", "release the Api"}

// Nothing is generated for an Api before the finalizer that will order its
// removal is in place, and it comes back if taken away.
func TestFinalizerComesFirst(t *testing.T) {
	f := newFixture(t)
	f.api("orders", publicExposure("/orders"))
	f.use(interceptor.NewClient(kube, interceptor.Funcs{
		Patch: func(context.Context, client.WithWatch, client.Object, client.Patch, ...client.PatchOption) error {
			return errRefused
		},
	}))
	if _, err := f.reconcile("orders"); !errors.Is(err, errRefused) {
		t.Fatalf("err = %v", err)
	}
	if len(f.routes()) != 0 || len(f.listenerSets()) != 0 {
		t.Fatal("resources of an Api that nothing holds")
	}
	expectState(t, f.getAPI("orders"), v1alpha1.ApiStateWaiting, v1alpha1.ReasonWaitingForController)

	f.use(kube)
	if a := f.mustReconcile("orders"); !finalized(a) {
		t.Fatalf("finalizers = %v", a.Finalizers)
	}
	a := f.getAPI("orders")
	a.Finalizers = []string{"example.com/other"}
	f.update(a)
	if a = f.mustReconcile("orders"); !finalized(a) || !slices.Contains(a.Finalizers, "example.com/other") {
		t.Errorf("finalizers = %v", a.Finalizers)
	}
}

// A withdrawal removes the route first, then what is left on the host, and only
// then lets go of the Api.
func TestWithdrawInOrder(t *testing.T) {
	f := newFixture(t)
	f.deploy("orders", publicExposure("/orders"))
	f.withdraw("orders")
	var steps []string
	f.use(recording(&steps))
	a := f.mustReconcile("orders")
	expectState(t, a, v1alpha1.ApiStateWithdrawn, "")
	if !slices.Equal(steps, inOrder) {
		t.Errorf("steps = %q, want %q", steps, inOrder)
	}
	if f.routeExists("orders") || f.listenerSetExists(apiHost) || finalized(a) {
		t.Errorf("something is left: finalizers %v", a.Finalizers)
	}
}

// A deleted API follows the same order, and stays until it is complete.
func TestDeleteInOrder(t *testing.T) {
	f := newFixture(t)
	f.deploy("orders", publicExposure("/orders"))
	f.deleteAPI("orders")
	if !f.routeExists("orders") || !f.listenerSetExists(apiHost) {
		t.Fatal("something went before the controller acted")
	}
	var steps []string
	f.use(recording(&steps))
	if _, err := f.reconcile("orders"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(steps, inOrder) {
		t.Errorf("steps = %q, want %q", steps, inOrder)
	}
	if f.routeExists("orders") || f.listenerSetExists(apiHost) || f.apiExists("orders") {
		t.Error("something is left")
	}
}

// Each step that fails, or does not complete, holds back all those after it,
// and a restart finishes the work.
func TestRemovalStopsAtTheFirstFailure(t *testing.T) {
	failingDelete := func(kind string) client.Client {
		return interceptor.NewClient(kube, interceptor.Funcs{
			Delete: func(ctx context.Context, c client.WithWatch, o client.Object, opts ...client.DeleteOption) error {
				if fmt.Sprintf("%T", o) == kind {
					return errRefused
				}
				return c.Delete(ctx, o, opts...)
			},
		})
	}
	for name, deletion := range map[string]bool{"withdraw": false, "delete": true} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.deploy("orders", publicExposure("/orders"))
			during := v1alpha1.ApiStateWithdrawing
			if deletion {
				during = v1alpha1.ApiStateDeleting
				f.deleteAPI("orders")
			} else {
				f.withdraw("orders")
			}
			stuck := func(what string, route bool) {
				t.Helper()
				a := f.getAPI("orders")
				if a.Status.State != during || a.Status.ObservedGeneration != a.Generation {
					t.Errorf("%s: status = %+v", what, a.Status)
				}
				if f.routeExists("orders") != route || !f.listenerSetExists(apiHost) || !finalized(a) {
					t.Errorf("%s: route %v, ListenerSet %v, finalizers %v",
						what, f.routeExists("orders"), f.listenerSetExists(apiHost), a.Finalizers)
				}
			}

			f.use(failingDelete("*v1.HTTPRoute"))
			if _, err := f.reconcile("orders"); !errors.Is(err, errRefused) {
				t.Fatalf("err = %v", err)
			}
			stuck("route not deleted", true)

			// Held by something else, a route may still answer.
			f.use(kube)
			route := f.route("orders")
			route.Finalizers = []string{"example.com/hold"}
			f.update(route)
			f.mustReconcile("orders")
			f.mustReconcile("orders")
			stuck("route held", true)
			route = f.route("orders")
			route.Finalizers = nil
			f.update(route)

			f.use(failingDelete("*v1.ListenerSet"))
			if _, err := f.reconcile("orders"); !errors.Is(err, errRefused) {
				t.Fatalf("err = %v", err)
			}
			stuck("ListenerSet not deleted", false)

			f.use(kube)
			ls := f.listenerSet(apiHost)
			ls.Finalizers = []string{"example.com/hold"}
			f.update(ls)
			f.mustReconcile("orders")
			stuck("ListenerSet held", false)
			ls = f.listenerSet(apiHost)
			ls.Finalizers = nil
			f.update(ls)

			if _, err := f.reconcile("orders"); err != nil {
				t.Fatal(err)
			}
			if f.listenerSetExists(apiHost) || f.apiExists("orders") == deletion {
				t.Error("the removal did not complete")
			}
			if !deletion {
				expectState(t, f.getAPI("orders"), v1alpha1.ApiStateWithdrawn, "")
			}
		})
	}
}

// A ListenerSet stays while another API needs its host, even one in error, and
// goes with the last.
func TestHostReleasedByTheLastAPI(t *testing.T) {
	f := newFixture(t)
	f.deploy("orders", publicExposure("/orders"))
	f.deploy("users", publicExposure("/users"))
	f.withdraw("orders")
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateWithdrawn, "")
	if !f.listenerSetExists(apiHost) || !f.routeExists("users") {
		t.Fatal("the other API lost its host")
	}

	// Deployed on the host without a route: giving the host back could let
	// others answer on the address.
	waiting := publicExposure("/waiting")
	waiting.Backend.Service.Namespace = "kube-system"
	f.api("waiting", waiting)
	expectState(t, f.mustReconcile("waiting"), v1alpha1.ApiStateError, v1alpha1.ReasonBackendNamespaceNotAllowed)
	f.deleteAPI("users")
	if _, err := f.reconcile("users"); err != nil {
		t.Fatal(err)
	}
	if f.apiExists("users") || f.routeExists("users") || !f.listenerSetExists(apiHost) {
		t.Fatal("deletion of the last API with a route")
	}

	// The withdrawn API that owns the ListenerSet gives the host back when it
	// is looked at again.
	f.withdraw("waiting")
	f.mustReconcile("waiting")
	f.mustReconcile("orders")
	if f.listenerSetExists(apiHost) {
		t.Error("nobody gave the host back")
	}
}

// A route attached to the ListenerSet by someone else keeps it.
func TestHostKeptForAttachedRoutes(t *testing.T) {
	f := newFixture(t)
	f.deploy("orders", publicExposure("/orders"))
	foreign := &gatewayv1.HTTPRoute{
		ObjectMeta: metav1.ObjectMeta{Namespace: f.namespace, Name: "theirs"},
		Spec:       gatewayv1.HTTPRouteSpec{CommonRouteSpec: f.route("orders").Spec.CommonRouteSpec},
	}
	if err := kube.Create(t.Context(), foreign); err != nil {
		t.Fatal(err)
	}
	f.get("theirs", foreign)
	f.withdraw("orders")
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateWithdrawn, "")
	if !f.listenerSetExists(apiHost) {
		t.Error("the ListenerSet of an attached route went")
	}
	f.expectUnchanged(foreign)
}

// Moving to another host gives the old one back, once the new route has been
// verified and the old one is gone.
func TestMoveReleasesTheOldHost(t *testing.T) {
	f := newFixture(t)
	a := f.deploy("orders", publicExposure("/orders"))
	a.Spec.Deployed.Address.Host = otherHost
	f.update(a)
	f.mustReconcile("orders")
	if !f.listenerSetExists(apiHost) {
		t.Fatal("the old host went while the route was on it")
	}
	f.acceptListenerSet(otherHost)
	f.mustReconcile("orders")
	if !f.listenerSetExists(apiHost) {
		t.Fatal("the old host went before the new route was verified")
	}
	f.routeStatusOf(controller.SpareRouteName("orders"), controllerName, goodRoute)
	f.mustReconcile("orders")
	if f.listenerSetExists(apiHost) || !f.listenerSetExists(otherHost) {
		t.Error("the old host is still held")
	}
	if f.routeExists("orders") {
		t.Error("the old route is still there")
	}
}

// An orphaning deletion takes the proof of ownership away. The route is not
// touched, and the API does not pretend to be gone while it may answer.
func TestOrphanedRouteHoldsTheDeletion(t *testing.T) {
	f := newFixture(t)
	f.deploy("orders", publicExposure("/orders"))
	// What the garbage collector does before an orphaned owner goes.
	route := f.route("orders")
	route.OwnerReferences = nil
	f.update(route)
	ls := f.listenerSet(apiHost)
	ls.OwnerReferences = nil
	f.update(ls)
	f.deleteAPI("orders")

	a := f.mustReconcile("orders")
	expectState(t, a, v1alpha1.ApiStateDeleting, v1alpha1.ReasonInvalidResource)
	f.expectUnchanged(route)
	f.expectUnchanged(ls)

	if err := kube.Delete(t.Context(), route); err != nil {
		t.Fatal(err)
	}
	if _, err := f.reconcile("orders"); err != nil {
		t.Fatal(err)
	}
	if f.apiExists("orders") {
		t.Error("the API is still there")
	}
	f.expectUnchanged(ls)
}

// A foreground deletion lets the garbage collector delete the generated
// resources while the API exists: whatever goes first, the rest follows.
func TestForegroundDeletion(t *testing.T) {
	f := newFixture(t)
	f.deploy("orders", publicExposure("/orders"))
	f.deleteAPI("orders", client.PropagationPolicy(metav1.DeletePropagationForeground))
	if err := kube.Delete(t.Context(), f.listenerSet(apiHost)); err != nil {
		t.Fatal(err)
	}
	a := f.mustReconcile("orders")
	if f.routeExists("orders") || f.listenerSetExists(apiHost) || finalized(a) {
		t.Errorf("left: finalizers %v", a.Finalizers)
	}
	f.mustReconcile("orders")
	if len(f.routes()) != 0 || len(f.listenerSets()) != 0 {
		t.Error("resources came back for a deleted API")
	}
}

// What the configuration no longer allows keeps its resources, is in error, and
// can still be withdrawn or deleted.
func TestRemovedFromTheConfiguration(t *testing.T) {
	for name, test := range map[string]struct {
		remove func(*fixture)
		code   v1alpha1.ReasonCode
	}{
		"host": {func(f *fixture) {
			g := availableGateway()
			g.Hosts = g.Hosts[1:]
			f.gateways.replace(g)
		}, v1alpha1.ReasonHostNotAllowed},
		"gateway": {func(f *fixture) { f.gateways.list = nil }, v1alpha1.ReasonGatewayUnavailable},
		"backend namespace": {func(f *fixture) {
			f.options.BackendNamespaces = []string{backendNamespace}
			f.use(kube)
		}, v1alpha1.ReasonBackendNamespaceNotAllowed},
	} {
		for _, deletion := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, deletion %v", name, deletion), func(t *testing.T) {
				f := newFixture(t)
				f.deploy("orders", publicExposure("/orders"))
				route, ls := f.route("orders"), f.listenerSet(apiHost)
				test.remove(f)
				expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateError, test.code)
				f.expectUnchanged(route)
				f.expectUnchanged(ls)
				if deletion {
					f.deleteAPI("orders")
				} else {
					f.withdraw("orders")
				}
				if _, err := f.reconcile("orders"); err != nil {
					t.Fatal(err)
				}
				if f.routeExists("orders") || f.listenerSetExists(apiHost) || f.apiExists("orders") == deletion {
					t.Error("the removal did not complete")
				}
			})
		}
	}
}
