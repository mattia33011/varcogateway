// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	coordinationv1 "k8s.io/api/coordination/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
	"sigs.k8s.io/yaml"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/controller"
	"github.com/mattia33011/varcogateway/internal/gatewaytest"
	"github.com/mattia33011/varcogateway/internal/httpapi"
	"github.com/mattia33011/varcogateway/internal/oidctest"
)

const (
	panelGateway = `backendNamespaces: [shop]
gatewayClasses:
  - name: example
    driver: core
    gateways:
      - namespace: apim
        name: varco
        hosts:
          - name: api.example.test
            protocol: HTTP
`
	implementation = gatewayv1.GatewayController("example.com/controller")
)

// testCluster is a real API server with a Gateway of an implementation that the
// test plays, a Service, and the Roles of the chart bound to who logs in.
type testCluster struct {
	t    *testing.T
	kube client.Client
}

func newTestCluster(t *testing.T) *testCluster {
	t.Helper()
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Fatal("KUBEBUILDER_ASSETS is not set: run these tests with 'make test-go'")
	}
	gatewayCRDs, err := gatewaytest.CRDDir(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	env := &envtest.Environment{
		CRDDirectoryPaths:     []string{gatewayCRDs, "../../deploy/chart/templates/crds"},
		ErrorIfCRDPathMissing: true,
	}
	admin, err := env.Start()
	if err != nil {
		t.Fatal("start the test environment:", err)
	}
	t.Cleanup(func() {
		if err := env.Stop(); err != nil {
			t.Error("stop the test environment:", err)
		}
	})
	path := filepath.Join(t.TempDir(), "kubeconfig")
	if err := os.WriteFile(path, env.KubeConfig, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KUBECONFIG", path)

	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{
		v1alpha1.AddToScheme, corev1.AddToScheme, coordinationv1.AddToScheme, rbacv1.AddToScheme, gatewayv1.Install,
	} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	kube, err := client.New(admin, client.Options{Scheme: scheme})
	if err != nil {
		t.Fatal(err)
	}
	c := &testCluster{t: t, kube: kube}
	for _, name := range []string{"apim", "shop"} {
		c.create(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name}})
	}
	c.create(&corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Namespace: "shop", Name: "orders"},
		Spec:       corev1.ServiceSpec{Ports: []corev1.ServicePort{{Name: "http", Port: 8080}}},
	})
	for _, file := range []string{"role-read.yaml", "role-edit.yaml"} {
		data, err := os.ReadFile(filepath.Join("../../deploy/chart/templates/people", file)) //nolint:gosec // files of the repository
		if err != nil {
			t.Fatal(err)
		}
		var role rbacv1.Role
		if err := yaml.Unmarshal(data, &role); err != nil {
			t.Fatal(err)
		}
		role.Namespace = "apim"
		c.create(&role)
	}
	c.create(&rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{Namespace: "apim", Name: "editor"},
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: "varco-edit"},
		Subjects:   []rbacv1.Subject{{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "oidc:editor@example.com"}},
	})

	accepted := []metav1.Condition{{
		Type: "Accepted", Status: metav1.ConditionTrue, Reason: "Accepted", LastTransitionTime: metav1.Now(),
	}}
	class := &gatewayv1.GatewayClass{
		ObjectMeta: metav1.ObjectMeta{Name: "example"},
		Spec:       gatewayv1.GatewayClassSpec{ControllerName: implementation},
	}
	c.create(class)
	class.Status.Conditions = accepted
	c.updateStatus(class)
	from := gatewayv1.NamespacesFromSame
	gateway := &gatewayv1.Gateway{
		ObjectMeta: metav1.ObjectMeta{Namespace: "apim", Name: "varco"},
		Spec: gatewayv1.GatewaySpec{
			GatewayClassName: "example",
			Listeners:        []gatewayv1.Listener{{Name: "http", Port: 80, Protocol: gatewayv1.HTTPProtocolType}},
			AllowedListeners: &gatewayv1.AllowedListeners{Namespaces: &gatewayv1.ListenerNamespaces{From: &from}},
		},
	}
	c.create(gateway)
	gateway.Status.Conditions = accepted
	c.updateStatus(gateway)
	return c
}

func (c *testCluster) create(o client.Object) {
	c.t.Helper()
	if err := c.kube.Create(c.t.Context(), o); err != nil {
		c.t.Fatalf("create %s: %v", o.GetName(), err)
	}
}

func (c *testCluster) updateStatus(o client.Object) {
	c.t.Helper()
	if err := c.kube.Status().Update(c.t.Context(), o); err != nil {
		c.t.Fatalf("status of %s: %v", o.GetName(), err)
	}
}

func good(generation int64, kinds ...string) []metav1.Condition {
	var out []metav1.Condition
	for _, kind := range kinds {
		out = append(out, metav1.Condition{
			Type: kind, Status: metav1.ConditionTrue, Reason: kind, ObservedGeneration: generation,
			LastTransitionTime: metav1.Now(),
		})
	}
	return out
}

// implement plays the implementation of the Gateway on what the controller
// generated for the API.
func (c *testCluster) implement(api string) {
	c.t.Helper()
	var ls gatewayv1.ListenerSet
	name := controller.ListenerSetName("apim", "varco", "api.example.test")
	c.eventually("the ListenerSet", func() bool {
		return c.kube.Get(c.t.Context(), client.ObjectKey{Namespace: "apim", Name: name}, &ls) == nil
	})
	ls.Status.Conditions = good(ls.Generation, "Accepted", "Programmed")
	c.updateStatus(&ls)
	var route gatewayv1.HTTPRoute
	c.eventually("the route", func() bool {
		return c.kube.Get(c.t.Context(), client.ObjectKey{Namespace: "apim", Name: controller.RouteName(api)}, &route) == nil
	})
	route.Status.Parents = []gatewayv1.RouteParentStatus{{
		ParentRef: route.Spec.ParentRefs[0], ControllerName: implementation,
		Conditions: good(route.Generation, "Accepted", "ResolvedRefs"),
	}}
	c.updateStatus(&route)
}

func (c *testCluster) eventually(what string, done func() bool) {
	c.t.Helper()
	for deadline := time.Now().Add(15 * time.Second); !done(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			c.t.Fatalf("timed out waiting for %s", what)
		}
	}
}

// sendJSON sends a change with a body, as the panel does, and decodes the
// answer.
func (i *instance) sendJSON(method, path, body string, status int, into any) {
	i.t.Helper()
	req, err := http.NewRequestWithContext(i.t.Context(), method, "http://"+i.address+path, strings.NewReader(body))
	if err != nil {
		i.t.Fatal(err)
	}
	if method != http.MethodGet {
		req.Header.Set("Origin", "http://"+i.address)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	res := i.send(req)
	if res.status != status {
		i.t.Fatalf("%s %s: status %d, want %d, body %s", method, path, res.status, status, res.body)
	}
	if into != nil {
		if err := json.Unmarshal([]byte(res.body), into); err != nil {
			i.t.Fatalf("%s %s: %v: %s", method, path, err, res.body)
		}
	}
}

func (i *instance) api(name string) httpapi.Api {
	i.t.Helper()
	var out httpapi.Api
	i.sendJSON("GET", "/api/v1/apis/"+name, "", http.StatusOK, &out)
	return out
}

// The whole program on a real API server: what the panel reads and saves, and
// the status that the controller of the same process gives it.
func TestPanelOnACluster(t *testing.T) {
	cluster := newTestCluster(t)
	provider := oidctest.New(t)
	address := freeAddress(t)
	i := startHere(t, configFor(t, "http://"+address, address, provider.Issuer(),
		filepath.Join(t.TempDir(), "varco.db"))+panelGateway)
	i.logIn(provider)

	// The bindings and the first check of the Gateway take a moment.
	cluster.eventually("the Gateway", func() bool {
		res := i.request("GET", "http://"+address+"/api/v1/gateways", "")
		return res.status == http.StatusOK && strings.Contains(res.body, `"available":true`)
	})
	services := i.expect("GET", "/api/v1/backend-services", http.StatusOK)
	if !strings.Contains(services.body, `"name":"orders","namespace":"shop"`) {
		t.Fatalf("services = %s", services.body)
	}

	var created httpapi.Api
	i.sendJSON("POST", "/api/v1/apis", `{"name":"orders"}`, http.StatusCreated, &created)
	draft := `{"protection":"public",
		"address":{"gateway":{"namespace":"apim","name":"varco"},"host":"api.example.test","pathPrefix":"/orders"},
		"backend":{"type":"service","service":{"namespace":"shop","name":"orders","port":8080}}}`
	var saved httpapi.Api
	i.sendJSON("PUT", "/api/v1/apis/orders/draft",
		`{"draftRevision":"`+created.DraftRevision+`","draft":`+draft+`}`, http.StatusOK, &saved)
	if len(saved.DeployBlockers) != 0 || saved.Status != nil || saved.Deployed {
		t.Fatalf("saved = %+v", saved)
	}
	i.sendJSON("PUT", "/api/v1/apis/orders/draft",
		`{"draftRevision":"`+created.DraftRevision+`","draft":`+draft+`}`, http.StatusConflict, nil)

	// A port that the Service does not have: the deploy is refused, and nothing
	// is written.
	var wrong httpapi.Api
	i.sendJSON("PUT", "/api/v1/apis/orders/draft", `{"draftRevision":"`+saved.DraftRevision+`","draft":`+
		strings.Replace(draft, "8080", "9999", 1)+`}`, http.StatusOK, &wrong)
	var refused httpapi.Problem
	i.sendJSON("POST", "/api/v1/apis/orders/deploy", `{"draftRevision":"`+wrong.DraftRevision+`"}`,
		http.StatusUnprocessableEntity, &refused)
	if refused.Code != httpapi.ProblemCodeDeployBlocked || refused.Blockers == nil || len(*refused.Blockers) != 1 ||
		(*refused.Blockers)[0].Code != httpapi.ReasonCodeBackendNotFound {
		t.Fatalf("refused = %+v", refused)
	}
	key := client.ObjectKey{Namespace: "apim", Name: "orders"}
	var resource v1alpha1.Api
	if err := cluster.kube.Get(t.Context(), key, &resource); err != nil || resource.Spec.Deployed != nil {
		t.Fatalf("written: %v, %+v", err, resource.Spec.Deployed)
	}
	i.sendJSON("PUT", "/api/v1/apis/orders/draft", `{"draftRevision":"`+wrong.DraftRevision+`","draft":`+draft+`}`,
		http.StatusOK, &saved)
	var deployed httpapi.Api
	i.sendJSON("POST", "/api/v1/apis/orders/deploy", `{"draftRevision":"`+saved.DraftRevision+`"}`,
		http.StatusAccepted, &deployed)
	if !deployed.Deployed || deployed.Status == nil || *deployed.Status != httpapi.ApiStatusWaiting {
		t.Fatalf("deployed = %+v", deployed)
	}
	// The backend is in another namespace: the panel says what is missing, and
	// the grant is applied by the person, never by Varco.
	cluster.eventually("the missing grant", func() bool {
		a := i.api("orders")
		return a.Reason != nil && string(a.Reason.Code) == "referenceGrantMissing"
	})
	service := gatewayv1.ObjectName("orders")
	cluster.create(&gatewayv1.ReferenceGrant{
		ObjectMeta: metav1.ObjectMeta{Namespace: "shop", Name: "varco"},
		Spec: gatewayv1.ReferenceGrantSpec{
			From: []gatewayv1.ReferenceGrantFrom{{Group: gatewayv1.GroupName, Kind: "HTTPRoute", Namespace: "apim"}},
			To:   []gatewayv1.ReferenceGrantTo{{Group: "", Kind: "Service", Name: &service}},
		},
	})
	// The controller finds a new grant at its next round, which is far off: a
	// touch of the API asks for it now.
	if err := cluster.kube.Get(t.Context(), key, &resource); err != nil {
		t.Fatal(err)
	}
	resource.Annotations = map[string]string{"example.com/touched": "grant applied"}
	if err := cluster.kube.Update(t.Context(), &resource); err != nil {
		t.Fatal(err)
	}
	cluster.implement("orders")
	ready := func() bool {
		a := i.api("orders")
		return a.Status != nil && *a.Status == httpapi.ApiStatusReady
	}
	cluster.eventually("ready", ready)
	got := i.api("orders")
	if got.Url == nil || *got.Url != "http://api.example.test/orders" || got.PendingChanges || got.Reason != nil {
		t.Errorf("deployed = %+v", got)
	}

	// A saved draft leaves the deployed version served, and the controller
	// confirms its status again.
	i.sendJSON("PUT", "/api/v1/apis/orders/draft", `{"draftRevision":"`+got.DraftRevision+`","draft":`+
		strings.Replace(draft, `"/orders"`, `"/shop"`, 1)+`}`, http.StatusOK, &saved)
	if !saved.PendingChanges || *saved.Address.PathPrefix != "/orders" {
		t.Errorf("saved = %+v", saved)
	}
	cluster.eventually("ready after the save", ready)

	list := i.expect("GET", "/api/v1/apis", http.StatusOK)
	if !strings.Contains(list.body, `"status":"ready"`) || !strings.Contains(list.body, `"pendingChanges":true`) {
		t.Errorf("list = %s", list.body)
	}
	document := i.expect("GET", "/api/v1/apis/orders/yaml", http.StatusOK)
	if !strings.Contains(document.body, "kind: Api") || !strings.Contains(document.body, "varcogateway.dev/last-author: oidc:editor@example.com") {
		t.Errorf("yaml = %s", document.body)
	}

	// Discarding the pending changes goes back to what is deployed; then the
	// withdraw removes the route and leaves the draft.
	var discarded httpapi.Api
	i.sendJSON("POST", "/api/v1/apis/orders/discard-changes", `{"draftRevision":"`+saved.DraftRevision+`"}`,
		http.StatusOK, &discarded)
	if discarded.PendingChanges || *discarded.Draft.Address.PathPrefix != "/orders" {
		t.Errorf("discarded = %+v", discarded)
	}
	cluster.eventually("ready after the discard", ready)
	var withdrawn httpapi.Api
	i.sendJSON("POST", "/api/v1/apis/orders/withdraw", "", http.StatusAccepted, &withdrawn)
	if withdrawn.Deployed || withdrawn.Status == nil || *withdrawn.Status != httpapi.ApiStatusWithdrawing {
		t.Errorf("withdrawn = %+v", withdrawn)
	}
	cluster.eventually("the withdraw", func() bool {
		var route gatewayv1.HTTPRoute
		gone := apierrors.IsNotFound(cluster.kube.Get(t.Context(),
			client.ObjectKey{Namespace: "apim", Name: controller.RouteName("orders")}, &route))
		a := i.api("orders")
		return gone && a.Status == nil && !a.Deployed && !a.PendingChanges
	})
	if strings.Contains(i.Logs(), `"level":"ERROR"`) {
		t.Errorf("logs = %s", i.Logs())
	}
}
