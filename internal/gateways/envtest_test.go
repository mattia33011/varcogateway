// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package gateways_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"sync"
	"testing"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	ctrllog "sigs.k8s.io/controller-runtime/pkg/log"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/internal/config"
	"github.com/mattia33011/varcogateway/internal/driver"
	"github.com/mattia33011/varcogateway/internal/driver/core"
	"github.com/mattia33011/varcogateway/internal/gateways"
	"github.com/mattia33011/varcogateway/internal/gatewaytest"
)

const (
	// varcoNamespace is where Varco would keep its resources.
	varcoNamespace = "apim"
	// otherNamespace holds Gateways outside it.
	otherNamespace = "infra"
)

// The environment shared by the tests, with the Gateway API installed.
var (
	env        *envtest.Environment
	restConfig *rest.Config
	kube       client.Client
	crdDir     string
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
	var err error
	if crdDir, err = gatewaytest.CRDDir(context.Background()); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	env = &envtest.Environment{CRDDirectoryPaths: []string{crdDir}, ErrorIfCRDPathMissing: true}
	if restConfig, err = env.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "start the test environment:", err)
		return 1
	}
	defer func() {
		if err := env.Stop(); err != nil {
			fmt.Fprintln(os.Stderr, "stop the test environment:", err)
		}
	}()
	if kube, err = newClient(restConfig); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	// Namespaces cannot be removed from the test environment: create them once.
	for _, ns := range []*corev1.Namespace{
		namespace(varcoNamespace, map[string]string{"team": "apis"}), namespace(otherNamespace, nil),
	} {
		if err := kube.Create(context.Background(), ns); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
	}
	return m.Run()
}

func newClient(cfg *rest.Config) (client.Client, error) {
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{corev1.AddToScheme, discoveryv1.AddToScheme, gatewayv1.Install} {
		if err := add(scheme); err != nil {
			return nil, err
		}
	}
	return client.New(cfg, client.Options{Scheme: scheme})
}

func namespace(name string, labels map[string]string) *corev1.Namespace {
	return &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: labels}}
}

// create stores the object and removes it when the test ends.
func create(t *testing.T, c client.Client, o client.Object) {
	t.Helper()
	if err := c.Create(t.Context(), o); err != nil {
		t.Fatalf("create %s: %v", o.GetName(), err)
	}
	t.Cleanup(func() {
		if err := c.Delete(context.Background(), o); client.IgnoreNotFound(err) != nil {
			t.Errorf("delete %s: %v", o.GetName(), err)
		}
	})
}

func accepted(status metav1.ConditionStatus) metav1.Condition {
	return metav1.Condition{
		Type: "Accepted", Status: status, Reason: "ForTheTest", Message: "set by the test",
		LastTransitionTime: metav1.Now(),
	}
}

// createClass creates a GatewayClass and answers for its controller, unless
// status is empty.
func createClass(t *testing.T, c client.Client, name string, status metav1.ConditionStatus) {
	t.Helper()
	class := &gatewayv1.GatewayClass{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec:       gatewayv1.GatewayClassSpec{ControllerName: "example.com/controller"},
	}
	create(t, c, class)
	if status == "" {
		return
	}
	class.Status.Conditions = []metav1.Condition{accepted(status)}
	if err := c.Status().Update(t.Context(), class); err != nil {
		t.Fatalf("status of %s: %v", name, err)
	}
}

// createGateway creates a Gateway and answers for its controller, unless status
// is empty.
func createGateway(t *testing.T, c client.Client, ns, name, class string,
	listeners *gatewayv1.AllowedListeners, status metav1.ConditionStatus,
) *gatewayv1.Gateway {
	t.Helper()
	gateway := &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name},
		Spec: gatewayv1.GatewaySpec{
			GatewayClassName: gatewayv1.ObjectName(class),
			Listeners:        []gatewayv1.Listener{{Name: "http", Port: 80, Protocol: gatewayv1.HTTPProtocolType}},
			AllowedListeners: listeners,
		},
	}
	create(t, c, gateway)
	if status != "" {
		gateway.Status.Conditions = []metav1.Condition{accepted(status)}
		if err := c.Status().Update(t.Context(), gateway); err != nil {
			t.Fatalf("status of %s: %v", name, err)
		}
	}
	return gateway
}

func from(from gatewayv1.FromNamespaces) *gatewayv1.AllowedListeners {
	return &gatewayv1.AllowedListeners{Namespaces: &gatewayv1.ListenerNamespaces{From: &from}}
}

func selecting(labels map[string]string) *gatewayv1.AllowedListeners {
	l := from(gatewayv1.NamespacesFromSelector)
	l.Namespaces.Selector = &metav1.LabelSelector{MatchLabels: labels}
	return l
}

func configured(class, driverName, ns, name string) []config.GatewayClass {
	return []config.GatewayClass{{
		Name: class, Driver: driverName,
		Gateways: []config.Gateway{{
			Namespace: ns, Name: name,
			Hosts: []config.Host{{Name: "api.example.com", Protocol: config.ProtocolHTTP}},
		}},
	}}
}

func drivers() map[string]driver.Driver {
	return map[string]driver.Driver{config.DriverCore: core.New()}
}

func connect(t *testing.T, cfg *rest.Config) *gateways.Cluster {
	t.Helper()
	cluster, err := gateways.Connect(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return cluster
}

func newChecker(cluster *gateways.Cluster, classes []config.GatewayClass, d map[string]driver.Driver) *gateways.Checker {
	return gateways.NewChecker(gateways.Options{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Namespace: varcoNamespace,
		Classes: classes, Drivers: d, Cluster: cluster,
	})
}

// only returns the single configured Gateway.
func only(t *testing.T, c *gateways.Checker) gateways.Gateway {
	t.Helper()
	list := c.List()
	if len(list) != 1 {
		t.Fatalf("gateways = %+v", list)
	}
	return list[0]
}

// recorder remembers the method of every request sent to the API server.
type recorder struct {
	mu      sync.Mutex
	methods []string
}

func (r *recorder) wrap(cfg *rest.Config) *rest.Config {
	cfg = rest.CopyConfig(cfg)
	cfg.Wrap(func(next http.RoundTripper) http.RoundTripper {
		return roundTrip(func(req *http.Request) (*http.Response, error) {
			r.mu.Lock()
			r.methods = append(r.methods, req.Method)
			r.mu.Unlock()
			return next.RoundTrip(req)
		})
	})
	return cfg
}

func (r *recorder) onlyReads(t *testing.T) {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.methods) == 0 {
		t.Error("no request recorded")
	}
	if slices.ContainsFunc(r.methods, func(m string) bool { return m != http.MethodGet }) {
		t.Errorf("methods = %v", r.methods)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
