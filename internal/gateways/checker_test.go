// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package gateways_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/config"
	"github.com/mattia33011/varcogateway/internal/driver"
	"github.com/mattia33011/varcogateway/internal/driver/core"
	"github.com/mattia33011/varcogateway/internal/gateways"
)

// needing is a driver that requires resources of its own.
type needing struct {
	driver.Driver

	kinds []schema.GroupVersionKind
}

func (n needing) Kinds() []schema.GroupVersionKind { return n.kinds }

func (needing) Capabilities() driver.Capabilities { return driver.Capabilities{ProtectedAPIs: true} }

func unavailable(t *testing.T, g gateways.Gateway, want ...string) {
	t.Helper()
	if g.Available || g.Reason == nil {
		t.Fatalf("available, want unavailable mentioning %q", want)
	}
	if g.Reason.Code != v1alpha1.ReasonGatewayUnavailable {
		t.Errorf("code = %s", g.Reason.Code)
	}
	for _, w := range want {
		if !strings.Contains(g.Reason.Message, w) {
			t.Errorf("message %q does not mention %q", g.Reason.Message, w)
		}
	}
}

func TestAvailability(t *testing.T) {
	standard := schema.GroupVersion{Group: gatewayv1.GroupName, Version: "v1"}
	httpRoute := standard.WithKind("HTTPRoute")
	notInstalled := schema.GroupVersionKind{Group: "policies.example.com", Version: "v1", Kind: "KeyPolicy"}
	// A served group version without the kind.
	notInGroup := standard.WithKind("KeyPolicy")

	type setup struct {
		// class and gateway are the statuses their controllers report; empty
		// leaves the one the API server sets.
		class, gateway metav1.ConditionStatus
		namespace      string
		listeners      *gatewayv1.AllowedListeners
		// usedClass is the class of the Gateway, when not the configured one.
		usedClass            string
		noClass, noGateway   bool
		driverName           string
		kinds                []schema.GroupVersionKind
		want                 []string // empty: available
		wantCondition        string
		wantNoControllerName bool
	}
	ready := func(change func(*setup)) setup {
		s := setup{
			class: metav1.ConditionTrue, gateway: metav1.ConditionTrue, namespace: varcoNamespace,
			listeners: from(gatewayv1.NamespacesFromSame), driverName: config.DriverCore,
		}
		change(&s)
		return s
	}

	tests := map[string]setup{
		"listeners from the same namespace": ready(func(*setup) {}),
		"listeners from all namespaces": ready(func(s *setup) {
			s.namespace, s.listeners = otherNamespace, from(gatewayv1.NamespacesFromAll)
		}),
		"listeners selected by label": ready(func(s *setup) {
			s.namespace, s.listeners = otherNamespace, selecting(map[string]string{"team": "apis"})
		}),
		"listeners not selected": ready(func(s *setup) {
			s.namespace, s.listeners = otherNamespace, selecting(map[string]string{"team": "other"})
			s.want = []string{"ListenerSet", `"apim"`}
		}),
		"listeners not allowed by default": ready(func(s *setup) {
			s.listeners = nil
			s.want = []string{"ListenerSet", "allowedListeners"}
		}),
		"listeners from none": ready(func(s *setup) {
			s.listeners = from(gatewayv1.NamespacesFromNone)
			s.want = []string{"allowedListeners"}
		}),
		"listeners from the same namespace as another Gateway": ready(func(s *setup) {
			s.namespace = otherNamespace
			s.want = []string{"ListenerSet", `"apim"`}
		}),
		"no GatewayClass": ready(func(s *setup) {
			s.noClass = true
			s.want, s.wantNoControllerName = []string{"GatewayClass", "does not exist"}, true
		}),
		"GatewayClass without a controller": ready(func(s *setup) {
			s.class = ""
			s.want, s.wantCondition = []string{"GatewayClass", "not accepted"}, "Unknown"
		}),
		"GatewayClass refused": ready(func(s *setup) {
			s.class = metav1.ConditionFalse
			s.want, s.wantCondition = []string{"GatewayClass", "not accepted"}, "False"
		}),
		"no Gateway": ready(func(s *setup) {
			s.noGateway = true
			s.want = []string{"Gateway", "does not exist"}
		}),
		"a different GatewayClass": ready(func(s *setup) {
			s.usedClass = "someone-else"
			s.want = []string{`"someone-else"`, "configured"}
		}),
		"Gateway not accepted": ready(func(s *setup) {
			s.gateway = metav1.ConditionFalse
			s.want, s.wantCondition = []string{"Gateway", "not accepted"}, "False"
		}),
		"Gateway without a controller": ready(func(s *setup) {
			s.gateway = ""
			s.want, s.wantCondition = []string{"Gateway", "not accepted"}, "Unknown"
		}),
		"driver not part of the binary": ready(func(s *setup) {
			s.driverName = config.DriverAgentgateway
			s.want, s.wantNoControllerName = []string{`"agentgateway"`, "not part of"}, true
		}),
		"resources of the driver served": ready(func(s *setup) {
			s.driverName, s.kinds = "needing", []schema.GroupVersionKind{httpRoute}
		}),
		"resources of the driver not installed": ready(func(s *setup) {
			s.driverName, s.kinds = "needing", []schema.GroupVersionKind{httpRoute, notInstalled}
			s.want, s.wantNoControllerName = []string{"KeyPolicy", "policies.example.com/v1", `"needing"`}, true
		}),
		"kind of the driver missing from a served group": ready(func(s *setup) {
			s.driverName, s.kinds = "needing", []schema.GroupVersionKind{notInGroup}
			s.want, s.wantNoControllerName = []string{"KeyPolicy"}, true
		}),
	}

	i := 0
	for name, s := range tests {
		i++
		class, gatewayName := fmt.Sprintf("class-%d", i), fmt.Sprintf("gateway-%d", i)
		t.Run(name, func(t *testing.T) {
			if !s.noClass {
				createClass(t, kube, class, s.class)
			}
			if !s.noGateway {
				used := class
				if s.usedClass != "" {
					used = s.usedClass
				}
				createGateway(t, kube, s.namespace, gatewayName, used, s.listeners, s.gateway)
			}
			d := drivers()
			d["needing"] = needing{Driver: core.New(), kinds: s.kinds}
			requests := &recorder{}
			checker := newChecker(connect(t, requests.wrap(restConfig)),
				configured(class, s.driverName, s.namespace, gatewayName), d)
			checker.Check(t.Context())

			g := only(t, checker)
			if g.Namespace != s.namespace || g.Name != gatewayName || g.Class != class || g.Driver != s.driverName ||
				len(g.Hosts) != 1 {
				t.Errorf("gateway = %+v", g)
			}
			if got, ok := checker.Get(s.namespace, gatewayName); !ok || got.Available != g.Available {
				t.Errorf("get = %+v, %v", got, ok)
			}
			if g.Capabilities.ProtectedAPIs != (s.driverName == "needing") {
				t.Errorf("capabilities = %+v", g.Capabilities)
			}
			if len(s.want) == 0 {
				if !g.Available || g.Reason != nil {
					t.Fatalf("unavailable: %+v", g.Reason)
				}
				if g.ControllerName != "example.com/controller" {
					t.Errorf("controller name = %q", g.ControllerName)
				}
			} else {
				unavailable(t, g, s.want...)
				if s.wantNoControllerName && g.ControllerName != "" {
					t.Errorf("controller name = %q", g.ControllerName)
				}
			}
			if s.wantCondition != "" {
				c := g.Reason.Conditions
				if len(c) != 1 || c[0].Type != "Accepted" || c[0].Status != s.wantCondition || c[0].Name == "" {
					t.Errorf("conditions = %+v", c)
				}
			}
			if s.driverName != config.DriverAgentgateway {
				requests.onlyReads(t)
			}
		})
	}
}

func TestWithoutACluster(t *testing.T) {
	classes := configured("any", config.DriverCore, "infra", "public")
	t.Run("before the first check", func(t *testing.T) {
		unavailable(t, only(t, newChecker(connect(t, restConfig), classes, drivers())), "not been checked")
	})
	t.Run("no access configured", func(t *testing.T) {
		c := newChecker(nil, classes, drivers())
		c.Check(t.Context())
		unavailable(t, only(t, c), "no access to a Kubernetes cluster")
	})
	t.Run("nobody answers", func(t *testing.T) {
		c := newChecker(connect(t, &rest.Config{Host: "http://127.0.0.1:1"}), classes, drivers())
		c.Check(t.Context())
		g := only(t, c)
		unavailable(t, g, "could not be read")
		// Addresses and errors of the cluster stay in the logs.
		if strings.Contains(g.Reason.Message, "127.0.0.1") {
			t.Errorf("message = %q", g.Reason.Message)
		}
	})
	t.Run("unknown Gateway", func(t *testing.T) {
		if _, ok := newChecker(nil, classes, drivers()).Get("infra", "other"); ok {
			t.Error("found")
		}
	})
}

func TestWithoutPermission(t *testing.T) {
	user, err := env.AddUser(envtest.User{Name: "nobody"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	c := newChecker(connect(t, user.Config()), configured("any", config.DriverCore, "infra", "public"), drivers())
	c.Check(t.Context())
	unavailable(t, only(t, c), "not allowed", "GatewayClass")
}

// The check repeats, follows the cluster in both directions and leaves what
// exists where it is.
func TestRepeatsAndRemovesNothing(t *testing.T) {
	createClass(t, kube, "repeating", metav1.ConditionTrue)
	gateway := createGateway(t, kube, varcoNamespace, "repeating", "repeating",
		from(gatewayv1.NamespacesFromSame), metav1.ConditionTrue)

	managed := map[string]string{"app.kubernetes.io/managed-by": "varco"}
	listenerSet := &gatewayv1.ListenerSet{
		ObjectMeta: metav1.ObjectMeta{Namespace: varcoNamespace, Name: "generated", Labels: managed},
		Spec: gatewayv1.ListenerSetSpec{
			ParentRef: gatewayv1.ParentGatewayReference{Name: "repeating"},
			Listeners: []gatewayv1.ListenerEntry{{Name: "http", Port: 80, Protocol: gatewayv1.HTTPProtocolType}},
		},
	}
	route := &gatewayv1.HTTPRoute{
		ObjectMeta: metav1.ObjectMeta{Namespace: varcoNamespace, Name: "generated", Labels: managed},
	}
	create(t, kube, listenerSet)
	create(t, kube, route)

	requests := &recorder{}
	checker := gateways.NewChecker(gateways.Options{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Namespace: varcoNamespace, Interval: 20 * time.Millisecond,
		Classes: configured("repeating", config.DriverCore, varcoNamespace, "repeating"),
		Drivers: drivers(), Cluster: connect(t, requests.wrap(restConfig)),
	})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- checker.Start(ctx) }()

	waitFor(t, checker, true)
	for _, step := range []struct {
		listeners *gatewayv1.AllowedListeners
		available bool
	}{
		{from(gatewayv1.NamespacesFromNone), false},
		{from(gatewayv1.NamespacesFromSame), true},
		{from(gatewayv1.NamespacesFromNone), false},
	} {
		patch := client.MergeFrom(gateway.DeepCopy())
		gateway.Spec.AllowedListeners = step.listeners
		if err := kube.Patch(t.Context(), gateway, patch); err != nil {
			t.Fatal(err)
		}
		waitFor(t, checker, step.available)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("start returned %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the checker did not stop")
	}
	// A canceled round does not overwrite what was known.
	checker.Check(ctx)
	unavailable(t, only(t, checker), "allowedListeners")

	for _, o := range []client.Object{listenerSet, route} {
		if err := kube.Get(t.Context(), client.ObjectKeyFromObject(o), o); err != nil || o.GetDeletionTimestamp() != nil {
			t.Errorf("%T: %v, deleted at %v", o, err, o.GetDeletionTimestamp())
		}
	}
	requests.onlyReads(t)
}

func waitFor(t *testing.T, c *gateways.Checker, available bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for only(t, c).Available != available {
		if time.Now().After(deadline) {
			t.Fatalf("not available=%v: %+v", available, only(t, c).Reason)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// The Gateway API may be missing, too old or removed while Varco runs.
func TestGatewayAPIComesAndGoes(t *testing.T) {
	bare := &envtest.Environment{}
	cfg, err := bare.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := bare.Stop(); err != nil {
			t.Error(err)
		}
	})
	c, err := newClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	create(t, c, namespace(varcoNamespace, nil))
	checker := newChecker(connect(t, cfg), configured("late", config.DriverCore, varcoNamespace, "late"), drivers())
	check := func() gateways.Gateway {
		checker.Check(t.Context())
		return only(t, checker)
	}

	unavailable(t, check(), "GatewayClass", "Gateway API 1.5")

	// Before 1.5 the standard channel had no ListenerSet.
	installCRDs(t, cfg, "gatewayclasses", "gateways", "httproutes", "referencegrants")
	unavailable(t, check(), "ListenerSet", "Gateway API 1.5")

	listenerSets := installCRDs(t, cfg, "listenersets")
	unavailable(t, check(), "GatewayClass", "does not exist")
	createClass(t, c, "late", metav1.ConditionTrue)
	createGateway(t, c, varcoNamespace, "late", "late", from(gatewayv1.NamespacesFromSame), metav1.ConditionTrue)
	if g := check(); !g.Available {
		t.Fatalf("unavailable: %+v", g.Reason)
	}

	if err := envtest.UninstallCRDs(cfg, listenerSets); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(20 * time.Second)
	for check().Available {
		if time.Now().After(deadline) {
			t.Fatal("still available without ListenerSet")
		}
		time.Sleep(100 * time.Millisecond)
	}
	unavailable(t, only(t, checker), "ListenerSet")
	// The rest is still there.
	if err := c.Get(t.Context(), client.ObjectKey{Namespace: varcoNamespace, Name: "late"}, &gatewayv1.Gateway{}); err != nil {
		t.Error(err)
	}

}

func installCRDs(t *testing.T, cfg *rest.Config, plurals ...string) envtest.CRDInstallOptions {
	t.Helper()
	options := envtest.CRDInstallOptions{ErrorIfPathMissing: true}
	for _, plural := range plurals {
		options.Paths = append(options.Paths, filepath.Join(crdDir, "gateway.networking.k8s.io_"+plural+".yaml"))
	}
	if _, err := envtest.InstallCRDs(cfg, options); err != nil {
		t.Fatalf("install %v: %v", plurals, err)
	}
	return options
}
