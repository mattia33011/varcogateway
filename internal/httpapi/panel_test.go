// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"sync/atomic"
	"testing"

	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/config"
	"github.com/mattia33011/varcogateway/internal/driver"
	"github.com/mattia33011/varcogateway/internal/gateways"
	"github.com/mattia33011/varcogateway/internal/history"
	"github.com/mattia33011/varcogateway/internal/permissions"
	"github.com/mattia33011/varcogateway/internal/permissions/permissionstest"
)

// One API server for the tests of this package, started by the first that needs
// it and stopped at the end.
var testEnvironment struct {
	once sync.Once
	env  *envtest.Environment
	kube client.WithWatch
	err  error
}

func TestMain(m *testing.M) {
	code := m.Run()
	if testEnvironment.env != nil {
		if err := testEnvironment.env.Stop(); err != nil {
			fmt.Fprintln(os.Stderr, "stop the test environment:", err)
			code = 1
		}
	}
	os.Exit(code)
}

func testKube(t *testing.T) client.WithWatch {
	t.Helper()
	e := &testEnvironment
	e.once.Do(func() {
		scheme := runtime.NewScheme()
		for _, add := range []func(*runtime.Scheme) error{v1alpha1.AddToScheme, corev1.AddToScheme, discoveryv1.AddToScheme} {
			if e.err = add(scheme); e.err != nil {
				return
			}
		}
		env := &envtest.Environment{
			CRDDirectoryPaths:     []string{"../../deploy/chart/templates/crds"},
			ErrorIfCRDPathMissing: true,
		}
		var cfg *rest.Config
		if cfg, e.err = env.Start(); e.err != nil {
			return
		}
		e.env = env
		// The tests write more than a panel does.
		cfg.QPS, cfg.Burst = 200, 400
		e.kube, e.err = client.NewWithWatch(cfg, client.Options{Scheme: scheme})
	})
	if e.err != nil {
		t.Fatalf("start the test environment (run with 'make test-go'): %v", e.err)
	}
	return e.kube
}

// fakeGateways stands for the checker.
type fakeGateways []gateways.Gateway

func (f fakeGateways) List() []gateways.Gateway { return f }

func (f fakeGateways) Get(namespace, name string) (gateways.Gateway, bool) {
	for _, g := range f {
		if g.Namespace == namespace && g.Name == name {
			return g, true
		}
	}
	return gateways.Gateway{}, false
}

// testGateways has one Gateway of the core driver, one whose driver offers
// everything and one that is not available.
func testGateways() fakeGateways {
	return fakeGateways{
		{
			Namespace: "infra", Name: "public", Class: "plain", Driver: "core", Available: true,
			Hosts: []config.Host{
				{Name: "api.example.test", Protocol: config.ProtocolHTTP},
				{Name: "secure.example.test", Protocol: config.ProtocolHTTPS, CertificateSecret: "certificate"},
			},
			Capabilities: driver.Capabilities{RateLimitUnits: []v1alpha1.RateLimitUnit{}},
		},
		{
			Namespace: "infra", Name: "full", Class: "rich", Driver: "rich", Available: true, Replicas: 3,
			Hosts: []config.Host{{Name: "full.example.test", Protocol: config.ProtocolHTTP}},
			Capabilities: driver.Capabilities{
				ProtectedAPIs: true, ExternalBackends: true, RateLimitPerReplica: true, CORS: true,
				RateLimitUnits: []v1alpha1.RateLimitUnit{v1alpha1.RateLimitPerSecond},
			},
		},
		{
			Namespace: "infra", Name: "broken", Class: "plain", Driver: "core",
			Hosts:  []config.Host{{Name: "broken.example.test", Protocol: config.ProtocolHTTP}},
			Reason: &v1alpha1.Reason{Code: v1alpha1.ReasonGatewayUnavailable, Message: "The Gateway infra/broken does not exist."},
		},
	}
}

// fakeController confirms what a test says.
type fakeController struct {
	stopped atomic.Bool
	refusal *v1alpha1.Reason
}

func (f *fakeController) Confirmed(string, string) bool { return !f.stopped.Load() }

func (f *fakeController) Refusal(string, v1alpha1.Exposure) *v1alpha1.Reason { return f.refusal }

// panel is the handler of the contract on a namespace of its own.
type panel struct {
	t          *testing.T
	kube       client.WithWatch
	namespace  string
	allowed    string
	handler    http.Handler
	controller *fakeController
	db         *sql.DB
}

var panels atomic.Int32

func newPanel(t *testing.T, change ...func(*Options)) *panel {
	t.Helper()
	kube := testKube(t)
	n := panels.Add(1)
	p := &panel{
		t: t, kube: kube, controller: &fakeController{},
		namespace: fmt.Sprintf("apim-%d", n), allowed: fmt.Sprintf("shop-%d", n),
	}
	for _, name := range []string{p.namespace, p.allowed} {
		p.create(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name}})
	}
	store, db := testHistory(t)
	p.db = db
	o := Options{
		Logger: slog.New(slog.DiscardHandler), Authenticate: somebody, History: store,
		Permissions: permissions.New(permissionstest.Granting(permissionstest.Edit...), p.namespace),
		Cluster:     history.NewClient(kube), Namespace: p.namespace,
		BackendNamespaces: []string{p.namespace, p.allowed},
		Gateways:          testGateways(), Controller: p.controller,
	}
	for _, c := range change {
		c(&o)
	}
	h, err := NewHandler(o)
	if err != nil {
		t.Fatal(err)
	}
	p.handler = h
	return p
}

func (p *panel) create(o client.Object) {
	p.t.Helper()
	if err := p.kube.Create(context.Background(), o); err != nil {
		p.t.Fatal(err)
	}
}

// resource reads an Api as the cluster holds it.
func (p *panel) resource(name string) *v1alpha1.Api {
	p.t.Helper()
	var api v1alpha1.Api
	if err := p.kube.Get(p.t.Context(), client.ObjectKey{Namespace: p.namespace, Name: name}, &api); err != nil {
		p.t.Fatal(err)
	}
	return &api
}

// api creates an Api as kubectl would.
func (p *panel) api(name string, spec v1alpha1.ApiSpec) *v1alpha1.Api {
	p.t.Helper()
	api := &v1alpha1.Api{ObjectMeta: metav1.ObjectMeta{Namespace: p.namespace, Name: name}, Spec: spec}
	p.create(api)
	return api
}

// observe writes a status about the Api as it is now, as the controller does.
func (p *panel) observe(name string, status v1alpha1.ApiStatus) {
	p.t.Helper()
	api := p.resource(name)
	status.ObservedGeneration = api.Generation
	api.Status = status
	if err := p.kube.Status().Update(p.t.Context(), api); err != nil {
		p.t.Fatal(err)
	}
}

// call serves a request, checks the answer against the contract and decodes it.
func (p *panel) call(method, path, body string, status int, into any) *httptest.ResponseRecorder {
	p.t.Helper()
	rec := httptest.NewRecorder()
	p.handler.ServeHTTP(rec, request(method, BasePath+path, body))
	if rec.Code != status {
		p.t.Fatalf("%s %s: status %d, want %d, body %s", method, path, rec.Code, status, rec.Body)
	}
	fitsContract(p.t, method, path, body, rec)
	if into != nil {
		if err := json.Unmarshal(rec.Body.Bytes(), into); err != nil {
			p.t.Fatalf("%s %s: %v: %s", method, path, err, rec.Body)
		}
	}
	return rec
}

func (p *panel) get(name string) Api {
	p.t.Helper()
	var out Api
	p.call("GET", "/apis/"+name, "", http.StatusOK, &out)
	return out
}

func (p *panel) list() []ApiSummary {
	p.t.Helper()
	var out struct{ Items []ApiSummary }
	p.call("GET", "/apis", "", http.StatusOK, &out)
	return out.Items
}

func draftBody(revision, draft string) string {
	return fmt.Sprintf(`{"draftRevision":%q,"draft":%s}`, revision, draft)
}

func (p *panel) save(name, revision, draft string) Api {
	p.t.Helper()
	var out Api
	p.call("PUT", "/apis/"+name+"/draft", draftBody(revision, draft), http.StatusOK, &out)
	return out
}

func (p *panel) refused(method, path, body string, status int, code ProblemCode) Problem {
	p.t.Helper()
	var out Problem
	p.call(method, path, body, status, &out)
	if out.Code != code {
		p.t.Fatalf("%s %s: code %s, want %s", method, path, out.Code, code)
	}
	return out
}

// exposure is a complete one to a Service of the allowed namespace.
func (p *panel) exposure(prefix string, protection v1alpha1.Protection) *v1alpha1.Exposure {
	return &v1alpha1.Exposure{
		Protection: protection,
		Address: &v1alpha1.Address{
			Gateway: &v1alpha1.GatewayRef{Namespace: "infra", Name: "public"},
			Host:    "api.example.test", PathPrefix: v1alpha1.Path(prefix),
		},
		Backend: &v1alpha1.Backend{Type: v1alpha1.BackendTypeService, Service: &v1alpha1.ServiceBackend{
			Namespace: v1alpha1.NamespaceName(p.allowed), Name: "orders", Port: 8080,
		}},
	}
}
