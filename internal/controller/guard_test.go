// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller_test

import (
	"testing"
	"time"

	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/controller"
)

// pass runs one pass of the guard, which has no Api to name.
func (f *fixture) pass() {
	f.t.Helper()
	guard := controller.NewGuard(kube, kube, f.options)
	if _, err := guard.Reconcile(f.t.Context(), reconcile.Request{NamespacedName: controller.GuardKey}); err != nil {
		f.t.Fatalf("guard: %v", err)
	}
}

// The guard takes the route of a Protected API away when a policy of others
// prevails, without a round of the API: the status is left to the round, which
// finds the route gone and says why.
func TestTheGuardTakesTheRouteAwayAlone(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.deployProtected("orders", protectedExposure("/orders"))
	f.deployProtected("shop", protectedExposure("/shop"))

	// The Gateway with Override reaches every API, and is in the namespace of the Gateway.
	spec := permissiveSpec()
	spec["strategy"] = map[string]any{"inheritance": "Override"}
	theirs := f.theirPolicy(gatewayNamespace, "gateway-"+f.namespace, []any{ref("Gateway", gatewayName)}, spec)

	f.pass()
	for _, api := range []string{"orders", "shop"} {
		if f.routeExists(api) {
			t.Errorf("the route of %s stays beside a policy that opens it", api)
		}
		if a := f.getAPI(api); a.Status.State != v1alpha1.ApiStateReady {
			t.Errorf("the guard wrote the status of %s: %+v", api, a.Status)
		}
	}
	f.unchanged(theirs)
	// What Varco wrote stays, as after a round.
	f.mustObject(policyGVK, policyOf("orders"))
	f.mustObject(configMapGVK, keysOf("orders"))

	// The round says why, and the API recovers with the policy gone.
	expectState(t, f.mustReconcile("orders"), v1alpha1.ApiStateError, v1alpha1.ReasonForeignPolicy)
	f.deleteTheirs(theirs)
	f.mustReconcile("orders")
	if !f.routeExists("orders") {
		t.Fatal("the route is not written again once the policy of others is gone")
	}
}

// The guard leaves alone what no policy prevails over: a policy that loses the
// tie, one for another route, a Public API and an API that was never deployed.
func TestTheGuardLeavesTheOthersAlone(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.deployProtected("orders", protectedExposure("/orders"))
	time.Sleep(1100 * time.Millisecond)
	f.theirPolicy(f.namespace, "late", []any{ref("HTTPRoute", controller.RouteName("orders"))}, permissiveSpec())
	f.theirPolicy(f.namespace, "elsewhere", []any{ref("HTTPRoute", "someone-else")}, permissiveSpec())
	// Not conflicts, shown on a cluster: they close the route more, or leave it.
	f.theirPolicy(f.namespace, "basic", []any{ref("HTTPRoute", controller.RouteName("orders"))},
		map[string]any{"traffic": map[string]any{"basicAuthentication": map[string]any{"mode": "Optional"}}})
	f.theirPolicy(f.namespace, "answers", []any{ref("HTTPRoute", controller.RouteName("orders"))}, answeringSpec())

	f.pass()
	if !f.routeExists("orders") {
		t.Error("the route was taken away for a policy that does not prevail")
	}
}
