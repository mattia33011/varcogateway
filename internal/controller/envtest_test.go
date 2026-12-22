// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller_test

import (
	"context"
	"fmt"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	ctrllog "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/config"
	"github.com/mattia33011/varcogateway/internal/controller"
	"github.com/mattia33011/varcogateway/internal/driver"
	"github.com/mattia33011/varcogateway/internal/driver/core"
	"github.com/mattia33011/varcogateway/internal/gateways"
	"github.com/mattia33011/varcogateway/internal/gatewaytest"
)

const (
	crdDir = "../../deploy/chart/templates/crds"

	gatewayNamespace = "infra"
	gatewayName      = "public"
	className        = "example"
	controllerName   = gatewayv1.GatewayController("example.com/gateway")

	apiHost    = "api.example.test"
	otherHost  = "other.example.test"
	secureHost = "secure.example.test"
	// backendNamespace is allowed beside that of Varco.
	backendNamespace = "shop"
)

var (
	restConfig *rest.Config
	kube       client.WithWatch
)

func TestMain(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		fmt.Fprintln(os.Stderr, "KUBEBUILDER_ASSETS is not set: run these tests with 'make test-go'")
		return 1
	}
	ctrllog.SetLogger(logr.Discard())
	gatewayCRDs, err := gatewaytest.CRDDir(context.Background())
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	agentgatewayCRDs, err := gatewaytest.AgentgatewayCRDDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	env := &envtest.Environment{CRDDirectoryPaths: []string{gatewayCRDs, agentgatewayCRDs, crdDir}, ErrorIfCRDPathMissing: true}
	if restConfig, err = env.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "start the test environment:", err)
		return 1
	}
	// The limits of client-go would only slow the tests down.
	restConfig.QPS, restConfig.Burst = 500, 1000
	defer func() {
		if err := env.Stop(); err != nil {
			fmt.Fprintln(os.Stderr, "stop the test environment:", err)
		}
	}()
	scheme, err := controller.Scheme()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if kube, err = client.NewWithWatch(restConfig, client.Options{Scheme: scheme}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if err := createGateway(context.Background()); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return m.Run()
}

// createGateway creates the Gateway the configuration of the tests names, which
// takes ListenerSets and routes of its own namespace alone.
func createGateway(ctx context.Context) error {
	namespace := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: gatewayNamespace}}
	if err := kube.Create(ctx, namespace); err != nil {
		return fmt.Errorf("create the namespace of the Gateway: %w", err)
	}
	if err := kube.Create(ctx, &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{Namespace: gatewayNamespace, Name: gatewayName},
		Spec:       plainGateway(),
	}); err != nil {
		return fmt.Errorf("create the Gateway: %w", err)
	}
	return nil
}

func plainGateway() gatewayv1.GatewaySpec {
	return gatewayv1.GatewaySpec{
		GatewayClassName: className,
		Listeners:        []gatewayv1.Listener{{Name: "http", Port: 80, Protocol: gatewayv1.HTTPProtocolType}},
	}
}

// fakeGateways stands for the checker, so that a test decides what is available.
type fakeGateways struct {
	mu        sync.Mutex
	list      []gateways.Gateway
	unchecked bool
	changed   chan struct{}
}

func (f *fakeGateways) Get(namespace, name string) (gateways.Gateway, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, g := range f.list {
		if g.Namespace == namespace && g.Name == name {
			return g, true
		}
	}
	return gateways.Gateway{}, false
}

func (f *fakeGateways) List() []gateways.Gateway {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.list)
}

func (f *fakeGateways) Checked() bool { return !f.unchecked }

func (f *fakeGateways) Changed() <-chan struct{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.changed
}

// replace changes what is known and announces it, as a check does.
func (f *fakeGateways) replace(g gateways.Gateway) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.list = []gateways.Gateway{g}
	close(f.changed)
	f.changed = make(chan struct{})
}

func availableGateway() gateways.Gateway {
	return gateways.Gateway{
		Namespace: gatewayNamespace, Name: gatewayName, Class: className, Driver: config.DriverCore,
		ControllerName: controllerName, Available: true, Capabilities: core.New().Capabilities(),
		ProbeAddress: "gateway.example.test",
		Hosts: []config.Host{
			{Name: apiHost, Protocol: config.ProtocolHTTP},
			{Name: otherHost, Protocol: config.ProtocolHTTP},
			{Name: secureHost, Protocol: config.ProtocolHTTPS, CertificateSecret: "certificate"},
		},
	}
}

// fixture is a Varco namespace of its own with a reconciler on it.
type fixture struct {
	t          *testing.T
	namespace  string
	gateways   *fakeGateways
	probe      *fakeProbe
	options    controller.Options
	reconciler reconcile.Reconciler
}

var fixtures atomic.Int32

func newFixture(t *testing.T) *fixture {
	t.Helper()
	// Namespaces cannot be removed from the test environment: one per test.
	namespace := fmt.Sprintf("apim-%d", fixtures.Add(1))
	if err := kube.Create(t.Context(), &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: namespace}}); err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, namespace: namespace, probe: &fakeProbe{result: refusal}, gateways: &fakeGateways{
		list: []gateways.Gateway{availableGateway()}, changed: make(chan struct{}),
	}}
	f.options = controller.Options{
		Namespace:         namespace,
		BackendNamespaces: []string{namespace, backendNamespace},
		Gateways:          f.gateways,
		Drivers:           map[string]driver.Driver{config.DriverCore: core.New()},
		// Most tests are about what comes before the check without a key: the
		// Gateway refuses it, as it must.
		Probe:   f.probe,
		Changes: controller.NewChanges(),
	}
	f.use(kube)
	return f
}

// use builds the reconciler again on a client, as a restart would.
func (f *fixture) use(c client.Client) {
	f.reconciler = controller.NewReconciler(c, f.options)
}

func publicExposure(prefix string) *v1alpha1.Exposure {
	return &v1alpha1.Exposure{
		Address: &v1alpha1.Address{
			Gateway:    &v1alpha1.GatewayRef{Namespace: gatewayNamespace, Name: gatewayName},
			Host:       apiHost,
			PathPrefix: v1alpha1.Path(prefix),
		},
		Backend: &v1alpha1.Backend{
			Type:    v1alpha1.BackendTypeService,
			Service: &v1alpha1.ServiceBackend{Name: "orders", Port: 8080},
		},
		Protection: v1alpha1.ProtectionPublic,
	}
}

// api creates an Api; a nil deployed makes it a draft.
func (f *fixture) api(name string, deployed *v1alpha1.Exposure) *v1alpha1.Api {
	f.t.Helper()
	draft := publicExposure("/draft")
	a := &v1alpha1.Api{
		ObjectMeta: metav1.ObjectMeta{Namespace: f.namespace, Name: name},
		Spec:       v1alpha1.ApiSpec{Draft: *draft, Deployed: deployed},
	}
	if err := kube.Create(f.t.Context(), a); err != nil {
		f.t.Fatal(err)
	}
	return a
}

func (f *fixture) reconcile(name string) (reconcile.Result, error) {
	f.t.Helper()
	return f.reconciler.Reconcile(f.t.Context(), reconcile.Request{
		NamespacedName: client.ObjectKey{Namespace: f.namespace, Name: name},
	})
}

func (f *fixture) mustReconcile(name string) *v1alpha1.Api {
	f.t.Helper()
	if _, err := f.reconcile(name); err != nil {
		f.t.Fatalf("reconcile %s: %v", name, err)
	}
	return f.getAPI(name)
}

func (f *fixture) getAPI(name string) *v1alpha1.Api {
	f.t.Helper()
	var a v1alpha1.Api
	f.get(name, &a)
	return &a
}

func (f *fixture) get(name string, into client.Object) {
	f.t.Helper()
	if err := kube.Get(f.t.Context(), client.ObjectKey{Namespace: f.namespace, Name: name}, into); err != nil {
		f.t.Fatalf("get %T %s: %v", into, name, err)
	}
}

func (f *fixture) update(o client.Object) {
	f.t.Helper()
	if err := kube.Update(f.t.Context(), o); err != nil {
		f.t.Fatalf("update %s: %v", o.GetName(), err)
	}
}

func (f *fixture) routes() []gatewayv1.HTTPRoute {
	f.t.Helper()
	var list gatewayv1.HTTPRouteList
	if err := kube.List(f.t.Context(), &list, client.InNamespace(f.namespace)); err != nil {
		f.t.Fatal(err)
	}
	return list.Items
}

func (f *fixture) listenerSets() []gatewayv1.ListenerSet {
	f.t.Helper()
	var list gatewayv1.ListenerSetList
	if err := kube.List(f.t.Context(), &list, client.InNamespace(f.namespace)); err != nil {
		f.t.Fatal(err)
	}
	return list.Items
}

func (f *fixture) listenerSet(host string) *gatewayv1.ListenerSet {
	f.t.Helper()
	var ls gatewayv1.ListenerSet
	f.get(controller.ListenerSetName(gatewayNamespace, gatewayName, host), &ls)
	return &ls
}

func (f *fixture) route(api string) *gatewayv1.HTTPRoute {
	f.t.Helper()
	var r gatewayv1.HTTPRoute
	f.get(controller.RouteName(api), &r)
	return &r
}

func (f *fixture) routeExists(api string) bool {
	f.t.Helper()
	var r gatewayv1.HTTPRoute
	err := kube.Get(f.t.Context(), client.ObjectKey{Namespace: f.namespace, Name: controller.RouteName(api)}, &r)
	if err != nil && !apierrors.IsNotFound(err) {
		f.t.Fatal(err)
	}
	return err == nil
}

func condition(kind string, status metav1.ConditionStatus, reason string, generation int64) metav1.Condition {
	return metav1.Condition{
		Type: kind, Status: status, Reason: reason, Message: "set by the test",
		ObservedGeneration: generation, LastTransitionTime: metav1.Now(),
	}
}

// listenerSetStatus plays the implementation on a ListenerSet.
func (f *fixture) listenerSetStatus(host string, conditions func(generation int64) []metav1.Condition) {
	f.t.Helper()
	ls := f.listenerSet(host)
	ls.Status.Conditions = conditions(ls.Generation)
	if err := kube.Status().Update(f.t.Context(), ls); err != nil {
		f.t.Fatal(err)
	}
}

func goodListenerSet(generation int64) []metav1.Condition {
	return []metav1.Condition{
		condition("Accepted", metav1.ConditionTrue, "Accepted", generation),
		condition("Programmed", metav1.ConditionTrue, "Programmed", generation),
	}
}

func (f *fixture) acceptListenerSet(host string) {
	f.t.Helper()
	f.listenerSetStatus(host, goodListenerSet)
}

// routeStatus plays the implementation on the route of an API.
func (f *fixture) routeStatus(api string, writer gatewayv1.GatewayController,
	conditions func(generation int64) []metav1.Condition) {
	f.t.Helper()
	f.routeStatusOf(controller.RouteName(api), writer, conditions)
}

// routeStatusOf plays the implementation on a route by its name.
func (f *fixture) routeStatusOf(name string, writer gatewayv1.GatewayController,
	conditions func(generation int64) []metav1.Condition) {
	f.t.Helper()
	var r gatewayv1.HTTPRoute
	f.get(name, &r)
	r.Status.Parents = []gatewayv1.RouteParentStatus{{
		ParentRef: r.Spec.ParentRefs[0], ControllerName: writer, Conditions: conditions(r.Generation),
	}}
	if err := kube.Status().Update(f.t.Context(), &r); err != nil {
		f.t.Fatal(err)
	}
}

func goodRoute(generation int64) []metav1.Condition {
	return []metav1.Condition{
		condition("Accepted", metav1.ConditionTrue, "Accepted", generation),
		condition("ResolvedRefs", metav1.ConditionTrue, "ResolvedRefs", generation),
	}
}

// deploy brings a new public API to ready.
func (f *fixture) deploy(name string, exposure *v1alpha1.Exposure) *v1alpha1.Api {
	f.t.Helper()
	f.api(name, exposure)
	f.mustReconcile(name)
	f.acceptListenerSet(string(exposure.Address.Host))
	f.mustReconcile(name)
	f.routeStatus(name, controllerName, goodRoute)
	a := f.mustReconcile(name)
	expectState(f.t, a, v1alpha1.ApiStateReady, "")
	return a
}

func expectState(t *testing.T, a *v1alpha1.Api, state v1alpha1.ApiState, code v1alpha1.ReasonCode) {
	t.Helper()
	var got v1alpha1.ReasonCode
	var message string
	if a.Status.Reason != nil {
		got, message = a.Status.Reason.Code, a.Status.Reason.Message
	}
	if a.Status.State != state || got != code {
		t.Fatalf("status of %s = %q %q (%s), want %q %q", a.Name, a.Status.State, got, message, state, code)
	}
	if a.Status.ObservedGeneration != a.Generation {
		t.Errorf("observedGeneration = %d, generation %d", a.Status.ObservedGeneration, a.Generation)
	}
}
