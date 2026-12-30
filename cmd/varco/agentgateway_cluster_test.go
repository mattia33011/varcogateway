// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

//go:build cluster

package main

// The whole program on a real cluster with agentgateway, over real traffic. It
// is not part of 'make test': dev/cluster/e2e.sh creates the cluster, sets the
// environment below and runs it.
//
//	VARCO_E2E_KUBECONFIG    kubeconfig of the cluster (never the default one)
//	VARCO_E2E_GATEWAY_PORT  port on 127.0.0.1 where the Gateway answers: the
//	                        one the k3d load balancer publishes for port 80
//	VARCO_E2E_LOG_DIR       optional, where the log of Varco is written
//	VARCO_E2E_VARCO_KUBECONFIG
//	                        optional, the kubeconfig Varco itself uses, in place
//	                        of the one above, which the test keeps for reading
//	                        the cluster. dev/cluster/e2e.sh gives it the token
//	                        of the ServiceAccount that the Helm chart makes, so
//	                        that Varco runs with the permissions of the chart.
//
// Varco runs in this process, through the same run() as the binary, on a
// configuration like dev/cluster/varco-agentgateway.yaml. Its login is done with
// the OIDC provider of the tests (internal/oidctest), which the production code
// knows nothing about: Varco only sees an issuer that signs a token for
// editor@example.com, whose bindings dev/cluster/permissions.yaml installs.

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/controller"
	"github.com/mattia33011/varcogateway/internal/driver/agentgateway"
	"github.com/mattia33011/varcogateway/internal/driver/envoygateway"
	"github.com/mattia33011/varcogateway/internal/httpapi"
	"github.com/mattia33011/varcogateway/internal/oidctest"
)

const (
	e2eNamespace = "apim"
	e2eHost      = "api.example.test"
	// e2eOtherHost is a second host of the same Gateway, for the changes of host.
	e2eOtherHost = "other.example.test"
	// How long the cluster may take to show what Varco wrote.
	e2eWait = 90 * time.Second
)

// e2eGatewayConfig tells Varco about the Gateway of dev/cluster/manifests.yaml.
const e2eGatewayConfig = `gatewayClasses:
  - name: agentgateway
    driver: agentgateway
    gateways:
      - namespace: apim
        name: varco
        probeAddress: 127.0.0.1
        probePort: %s
        hosts:
          - name: api.example.test
            protocol: HTTP
          - name: other.example.test
            protocol: HTTP
`

// e2e is Varco running on the real cluster, which the test also reads directly
// to see what Varco left in it.
type e2e struct {
	// timeout is that of the APIs it deploys, in seconds: 5 when it is zero.
	timeout int
	t       *testing.T
	i       *instance
	kube    client.Client
	gateway string // address of the Gateway on this machine
	// provider is the login of the test, which can be made to sign in somebody else.
	provider *oidctest.Provider
	http     *http.Client
	// recorder is where the panel finds the recorder, for the tests that record.
	recorder string
	// on is the implementation of the Gateway of the cluster.
	on gatewayImplementation
}

func newE2E(t *testing.T) *e2e {
	t.Helper()
	return newE2EWith(t, func(port string) string { return fmt.Sprintf(e2eGatewayConfig, port) })
}

// newE2EWith is newE2E for a test that has its own Gateway and probe sections of
// the configuration, which gatewayConfig gives as YAML from the port of the
// Gateway that k3d publishes for port 80.
func newE2EWith(t *testing.T, gatewayConfig func(port string) string) *e2e {
	t.Helper()
	kubeconfig, port := os.Getenv("VARCO_E2E_KUBECONFIG"), os.Getenv("VARCO_E2E_GATEWAY_PORT")
	if kubeconfig == "" || port == "" {
		t.Fatal("VARCO_E2E_KUBECONFIG and VARCO_E2E_GATEWAY_PORT are not set: run dev/cluster/e2e.sh")
	}
	// Varco may be given less than the test has: the permissions of the chart.
	varcoKubeconfig := kubeconfig
	if own := os.Getenv("VARCO_E2E_VARCO_KUBECONFIG"); own != "" {
		varcoKubeconfig = own
	}
	t.Setenv("KUBECONFIG", varcoKubeconfig)
	restConfig, err := clientcmd.BuildConfigFromFlags("", kubeconfig)
	if err != nil {
		t.Fatal(err)
	}
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{v1alpha1.AddToScheme, corev1.AddToScheme, gatewayv1.Install} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	kube, err := client.New(restConfig, client.Options{Scheme: scheme})
	if err != nil {
		t.Fatal(err)
	}

	on := implementationOf(t)
	// The scenario lasts longer than the default life of an instance.
	instanceLifetime = 20 * time.Minute
	t.Cleanup(func() { instanceLifetime = defaultInstanceLifetime })
	provider := oidctest.New(t)
	address := freeAddress(t)
	config := configFor(t, "http://"+address, address, provider.Issuer(), filepath.Join(t.TempDir(), "varco.db")) +
		on.configure(gatewayConfig(port))
	e := &e2e{
		t: t, kube: kube, on: on, gateway: "127.0.0.1:" + port, provider: provider,
		i:    startHere(t, config),
		http: &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}},
	}
	// What a failure needs to be understood: the log of Varco, whole in a file
	// and its tail here.
	t.Cleanup(func() {
		if t.Failed() {
			e.leaveNothing()
		}
		e.i.stop()
		logs := e.i.Logs()
		if dir := os.Getenv("VARCO_E2E_LOG_DIR"); dir != "" {
			if err := os.WriteFile(filepath.Join(dir, "varco.log"), []byte(logs), 0o600); err != nil { //nolint:gosec // the directory is chosen by whoever runs the test
				t.Error(err)
			}
		}
		if t.Failed() {
			lines := strings.Split(strings.TrimSpace(logs), "\n")
			t.Logf("tail of the log of Varco:\n%s", strings.Join(lines[max(0, len(lines)-40):], "\n"))
		}
	})
	e.i.logIn(provider)
	return e
}

// leaveNothing, after a failure, deletes through Varco what the scenario
// created, so that a cluster that outlives the test is as it was. Best effort,
// and Varco must still be running for the deletions to complete.
func (e *e2e) leaveNothing() {
	// Straight at the cluster: the context of the test is already over.
	for _, name := range []string{"orders", "catalog", "guarded", "plain", "payments", "browsed", "recorded", "silent", "spread"} {
		_ = e.kube.Delete(context.Background(), &v1alpha1.Api{ObjectMeta: metav1.ObjectMeta{Namespace: e2eNamespace, Name: name}})
	}
	for _, name := range []string{"web-shop", "lab", "shoppers", "shop-web", "caller"} {
		_ = e.kube.Delete(context.Background(), &v1alpha1.Consumer{ObjectMeta: metav1.ObjectMeta{Namespace: e2eNamespace, Name: name}})
	}
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		var apis v1alpha1.ApiList
		var consumers v1alpha1.ConsumerList
		if e.kube.List(context.Background(), &apis, client.InNamespace(e2eNamespace)) == nil &&
			e.kube.List(context.Background(), &consumers, client.InNamespace(e2eNamespace)) == nil &&
			len(apis.Items)+len(consumers.Items) == 0 {
			return
		}
		time.Sleep(time.Second)
	}
}

// step runs one stage of the scenario and logs how long it took. A failure
// ends the test: the next stages depend on it, and the last stage logged is the
// one that failed.
func (e *e2e) step(name string, f func()) {
	e.t.Helper()
	e.t.Logf("=== %s", name)
	start := time.Now()
	f()
	e.t.Logf("--- %s: %s", name, time.Since(start).Round(100*time.Millisecond))
}

// eventually polls until observe says it is done. What the last call saw is in
// the failure.
func (e *e2e) eventually(what string, observe func() (done bool, seen string)) {
	e.t.Helper()
	var seen string
	for deadline := time.Now().Add(e2eWait); ; time.Sleep(250 * time.Millisecond) {
		var done bool
		if done, seen = observe(); done {
			return
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("timed out after %s waiting for %s; last seen: %s", e2eWait, what, seen)
		}
	}
}

// request sends one request to the Gateway for the host of the APIs, with a key
// when given. The body is returned whole.
func (e *e2e) request(path, key string) (int, string) {
	e.t.Helper()
	return e.requestAt(e2eHost, path, key)
}

// requestAt is request for another host.
func (e *e2e) requestAt(host, path, key string) (int, string) {
	e.t.Helper()
	req, err := http.NewRequestWithContext(e.t.Context(), http.MethodGet, "http://"+e.gateway+path, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	req.Host = host
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	res, err := e.http.Do(req)
	if err != nil {
		return 0, err.Error()
	}
	body, err := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if err != nil {
		return 0, err.Error()
	}
	return res.StatusCode, string(body)
}

// awaitStatus waits until the Gateway answers a request with the status.
func (e *e2e) awaitStatus(path, key string, want int) {
	e.t.Helper()
	e.eventually(fmt.Sprintf("GET %s to answer %d", path, want), func() (bool, string) {
		status, body := e.request(path, key)
		return status == want, fmt.Sprintf("%d %.200s", status, body)
	})
}

// expectStatus fails at once on any other answer.
func (e *e2e) expectStatus(path, key string, want int) {
	e.t.Helper()
	if status, body := e.request(path, key); status != want {
		e.t.Fatalf("GET %s: status %d, want %d, body %.300s", path, status, want, body)
	}
}

func (e *e2e) api(name string) httpapi.Api {
	e.t.Helper()
	return e.i.api(name)
}

// deploy creates the API, saves its draft and deploys it, as the panel does.
func (e *e2e) deploy(name, protection, prefix string) { e.deployLimited(name, protection, prefix, "") }

// deployLimited is deploy with the JSON of a rate limit, such as
// `{"requests":5,"unit":"second"}`; empty means none.
func (e *e2e) deployLimited(name, protection, prefix, limit string) {
	e.t.Helper()
	var created httpapi.Api
	e.i.sendJSON("POST", "/api/v1/apis", `{"name":"`+name+`"}`, http.StatusCreated, &created)
	e.saveAndDeploy(name, created.DraftRevision, protection, e2eHost, prefix, limit)
}

// saveAndDeploy saves the draft of an API, with the limit if any, and deploys it.
func (e *e2e) saveAndDeploy(name, revision, protection, host, prefix, limit string) {
	e.t.Helper()
	if limit != "" {
		limit = `"rateLimit":` + limit + `,`
	}
	draft := fmt.Sprintf(`{"protection":%q,
		"address":{"gateway":{"namespace":"apim","name":"varco"},"host":%q,"pathPrefix":%q},
		"backend":{"type":"service","service":{"name":"echo","port":80}},
		%s"rewritePrefix":"/","timeoutSeconds":%d}`, protection, host, prefix, limit, cmp.Or(e.timeout, 5))
	var saved httpapi.Api
	e.i.sendJSON("PUT", "/api/v1/apis/"+name+"/draft",
		`{"draftRevision":"`+revision+`","draft":`+draft+`}`, http.StatusOK, &saved)
	if len(saved.DeployBlockers) != 0 {
		e.t.Fatalf("deploy blockers: %+v", saved.DeployBlockers)
	}
	e.i.sendJSON("POST", "/api/v1/apis/"+name+"/deploy", `{"draftRevision":"`+saved.DraftRevision+`"}`,
		http.StatusAccepted, nil)
}

func (e *e2e) awaitReady(name string) {
	e.t.Helper()
	e.eventually("API "+name+" to be ready", func() (bool, string) {
		a := e.api(name)
		return a.Status != nil && *a.Status == httpapi.ApiStatusReady, describe(a)
	})
}

func describe(a httpapi.Api) string {
	status, reason := "none", ""
	if a.Status != nil {
		status = string(*a.Status)
	}
	if a.Reason != nil {
		reason = fmt.Sprintf(" %s: %s", a.Reason.Code, a.Reason.Message)
	}
	return "status " + status + reason
}

// keysOf is the number of Key resources of a consumer.
func (e *e2e) keysOf(consumer string) int {
	e.t.Helper()
	var keys v1alpha1.KeyList
	if err := e.kube.List(e.t.Context(), &keys, client.InNamespace(e2eNamespace)); err != nil {
		e.t.Fatal(err)
	}
	n := 0
	for _, k := range keys.Items {
		if string(k.Spec.ConsumerName) == consumer {
			n++
		}
	}
	return n
}

func (e *e2e) createKey(path, body string) httpapi.KeyCreated {
	e.t.Helper()
	return e.createKeyAs(e.i, path, body)
}

// createKeyAs is createKey for the person who is logged in at i.
func (e *e2e) createKeyAs(i *instance, path, body string) httpapi.KeyCreated {
	e.t.Helper()
	res := e.tryKeyAs(i, path, body)
	if res.status != http.StatusCreated {
		e.t.Fatalf("POST %s: status %d, body %s", path, res.status, res.body)
	}
	var out httpapi.KeyCreated
	if err := json.Unmarshal([]byte(res.body), &out); err != nil {
		e.t.Fatal(err)
	}
	return out
}

// tryKeyAs asks for a Key and returns the answer, whatever it is.
func (e *e2e) tryKeyAs(i *instance, path, body string) answer {
	e.t.Helper()
	req := i.newRequest(http.MethodPost, "http://"+i.address+path, "http://"+i.address)
	req.Body = io.NopCloser(strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	return i.send(req)
}

// inventory lists what Varco and its resources leave in the namespace, as
// kind/name, sorted. The ConfigMaps of Kubernetes itself are the same before
// and after, so they cancel out.
func (e *e2e) inventory() []string {
	e.t.Helper()
	ctx := e.t.Context()
	var found []string
	collect := func(list client.ObjectList, kind string) {
		if err := e.kube.List(ctx, list, client.InNamespace(e2eNamespace)); err != nil {
			e.t.Fatalf("list %s: %v", kind, err)
		}
		items, err := meta.ExtractList(list)
		if err != nil {
			e.t.Fatal(err)
		}
		for _, item := range items {
			o, err := meta.Accessor(item)
			if err != nil {
				e.t.Fatal(err)
			}
			// The authorities to trust stay with the verifier and the recorder, whatever
			// APIs there are.
			if name := o.GetName(); name != "varco-verifier-ca" && name != "varco-recorder-ca" {
				found = append(found, kind+"/"+name)
			}
		}
	}
	collect(&v1alpha1.ApiList{}, "Api")
	collect(&v1alpha1.ConsumerList{}, "Consumer")
	collect(&v1alpha1.KeyList{}, "Key")
	collect(&gatewayv1.HTTPRouteList{}, "HTTPRoute")
	collect(&gatewayv1.ListenerSetList{}, "ListenerSet")
	collect(&corev1.ConfigMapList{}, "ConfigMap")
	for _, kind := range e.on.kinds {
		list := &unstructured.UnstructuredList{}
		list.SetGroupVersionKind(kind.GroupVersion().WithKind(kind.Kind + "List"))
		collect(list, kind.Kind)
	}
	slices.Sort(found)
	return found
}

// settled is the inventory before a scenario, once nothing that the one before
// deleted is still on its way out: Varco lets a Consumer go a while after its APIs.
func (e *e2e) settled() []string {
	e.t.Helper()
	e.eventually("what was deleted before to be gone", func() (bool, string) {
		for kind, list := range map[string]client.ObjectList{
			"Api": &v1alpha1.ApiList{}, "Consumer": &v1alpha1.ConsumerList{}, "Key": &v1alpha1.KeyList{},
		} {
			if err := e.kube.List(e.t.Context(), list, client.InNamespace(e2eNamespace)); err != nil {
				return false, err.Error()
			}
			items, err := meta.ExtractList(list)
			if err != nil {
				return false, err.Error()
			}
			for _, item := range items {
				if o, err := meta.Accessor(item); err != nil || o.GetDeletionTimestamp() != nil {
					return false, fmt.Sprintf("a %s is still there", kind)
				}
			}
		}
		return true, ""
	})
	// Before its first check of the Gateway, Varco refuses a deploy.
	e.eventually("the Gateway to be available", func() (bool, string) {
		res := e.i.request("GET", "http://"+e.i.address+"/api/v1/gateways", "")
		return res.status == http.StatusOK && strings.Contains(res.body, `"available":true`), fmt.Sprintf("%d %.200s", res.status, res.body)
	})
	return e.inventory()
}

// theirPolicy applies a policy of others, which is removed at the end of the test.
func (e *e2e) theirPolicy(name string, target map[string]any, strategy bool) *unstructured.Unstructured {
	e.t.Helper()
	spec := map[string]any{
		"targetRefs": []any{target},
		"traffic": map[string]any{"apiKeyAuthentication": map[string]any{
			"mode": "Permissive",
			// The policy must name where its keys are; none match.
			"configMapSelector": map[string]any{"matchLabels": map[string]any{"e2e": "none"}},
		}},
	}
	if strategy {
		spec["strategy"] = map[string]any{"inheritance": "Override"}
	}
	p := &unstructured.Unstructured{Object: map[string]any{
		"metadata": map[string]any{"name": name, "namespace": e2eNamespace},
		"spec":     spec,
	}}
	p.SetGroupVersionKind(agentgateway.PolicyGVK)
	if onEnvoy() {
		// There a policy on the Gateway is replaced by that of the route. What can
		// let requests through is what writes the Key into them.
		p.SetGroupVersionKind(envoygateway.ClientTrafficPolicyGVK)
		p.Object["spec"] = map[string]any{
			"targetRefs": []any{target},
			"headers": map[string]any{"earlyRequestHeaders": map[string]any{
				"set": []any{map[string]any{"name": "Authorization", "value": "Bearer e2e"}},
			}},
		}
	}
	if err := e.kube.Create(e.t.Context(), p); err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { e.remove(p) })
	return p
}

// remove deletes what the test created. It also runs at the end of the test,
// when its context is already done.
func (e *e2e) remove(o client.Object) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := e.kube.Delete(ctx, o); err != nil && !apierrors.IsNotFound(err) {
		e.t.Errorf("delete %s: %v", o.GetName(), err)
	}
}

func target(kind, name string) map[string]any {
	return map[string]any{"group": "gateway.networking.k8s.io", "kind": kind, "name": name}
}

func TestProtectedAPIsOnAGateway(t *testing.T) {
	e := newE2E(t)

	// The permissions of the person and the first check of the Gateway.
	e.eventually("the Gateway to be available", func() (bool, string) {
		res := e.i.request("GET", "http://"+e.i.address+"/api/v1/gateways", "")
		return res.status == http.StatusOK && strings.Contains(res.body, `"available":true`), fmt.Sprintf("%d %.200s", res.status, res.body)
	})
	before := e.settled()
	t.Logf("resources before: %v", before)

	var first, second httpapi.KeyCreated
	e.step("deploy a protected API", func() {
		e.deploy("orders", "protected", "/orders")
		// Ready needs the probe to see a 401 from the Gateway, through the port
		// that k3d publishes.
		e.awaitReady("orders")
		if a := e.api("orders"); a.Url == nil || *a.Url != "http://"+e2eHost+"/orders" {
			t.Errorf("url = %v", a.Url)
		}
	})

	e.step("a request without a key or with a wrong one is refused", func() {
		e.expectStatus("/orders", "", http.StatusUnauthorized)
		e.expectStatus("/orders", "vk_wrong", http.StatusUnauthorized)
	})

	e.step("a valid key lets the request through, and is not forwarded", func() {
		first = e.createKey("/api/v1/apis/orders/keys", `{"name":"web-shop"}`)
		// The key reaches the proxy through a ConfigMap: it takes a moment.
		e.awaitStatus("/orders", first.Value, http.StatusOK)
		status, body := e.request("/orders", first.Value)
		if status != http.StatusOK || !strings.Contains(body, "Hostname:") {
			t.Fatalf("the backend did not answer: %d %.300s", status, body)
		}
		if strings.Contains(strings.ToLower(body), "authorization") || strings.Contains(body, first.Value) {
			t.Fatalf("the key reached the backend: %s", body)
		}
		e.eventually("the access to be active", func() (bool, string) {
			a := e.api("orders")
			return len(a.Access) == 1 && a.Access[0].Status == httpapi.AccessStatusActive, fmt.Sprintf("%+v", a.Access)
		})
	})

	e.step("a public API is ready and answers without a key", func() {
		e.deploy("catalog", "public", "/catalog")
		e.awaitReady("catalog")
		e.awaitStatus("/catalog", "", http.StatusOK)
		// The protected one is not opened by the public one beside it.
		e.expectStatus("/orders", "", http.StatusUnauthorized)
	})

	e.step("a revoked key stops working and its Key is gone", func() {
		second = e.createKey("/api/v1/consumers/web-shop/keys", `{"note":"second"}`)
		e.awaitStatus("/orders", second.Value, http.StatusOK)
		e.i.sendJSON("DELETE", "/api/v1/consumers/web-shop/keys/"+first.Key.Id, "", http.StatusAccepted, nil)
		e.awaitStatus("/orders", first.Value, http.StatusUnauthorized)
		e.expectStatus("/orders", second.Value, http.StatusOK)
		e.eventually("the revoked Key to be removed", func() (bool, string) {
			var consumer httpapi.Consumer
			e.i.sendJSON("GET", "/api/v1/consumers/web-shop", "", http.StatusOK, &consumer)
			return e.keysOf("web-shop") == 1 && len(consumer.Keys) == 1 && consumer.Keys[0].Id == second.Key.Id,
				fmt.Sprintf("%d Key resources, consumer %+v", e.keysOf("web-shop"), consumer.Keys)
		})
	})

	e.step("deleting a consumer removes its keys and its access", func() {
		e.i.sendJSON("DELETE", "/api/v1/consumers/web-shop", "", http.StatusAccepted, nil)
		e.awaitStatus("/orders", second.Value, http.StatusUnauthorized)
		e.eventually("the consumer to be gone", func() (bool, string) {
			var consumer v1alpha1.Consumer
			err := e.kube.Get(t.Context(), client.ObjectKey{Namespace: e2eNamespace, Name: "web-shop"}, &consumer)
			a := e.api("orders")
			return apierrors.IsNotFound(err) && e.keysOf("web-shop") == 0 && len(a.Access) == 0,
				fmt.Sprintf("consumer error %v, %d Key resources, access %+v", err, e.keysOf("web-shop"), a.Access)
		})
		e.expectStatus("/orders", "", http.StatusUnauthorized)
	})

	e.step("a withdrawn API is not found, and the others are not touched", func() {
		e.i.sendJSON("POST", "/api/v1/apis/orders/withdraw", "", http.StatusAccepted, nil)
		e.awaitStatus("/orders", "", http.StatusNotFound)
		e.expectStatus("/catalog", "", http.StatusOK)
		e.eventually("the withdraw to end", func() (bool, string) {
			a := e.api("orders")
			return !a.Deployed && a.Status == nil, describe(a)
		})
	})

	e.step("deleting the APIs leaves nothing behind", func() {
		for _, name := range []string{"orders", "catalog"} {
			e.i.sendJSON("DELETE", "/api/v1/apis/"+name, "", http.StatusAccepted, nil)
		}
		var after []string
		e.eventually("the cluster to be as it was", func() (bool, string) {
			after = e.inventory()
			return slices.Equal(before, after), fmt.Sprintf("before %v, now %v", before, after)
		})
		e.awaitStatus("/catalog", "", http.StatusNotFound)
		e.awaitStatus("/orders", "", http.StatusNotFound)
	})

	e.step("a policy of others that opens the Gateway keeps the API closed", func() {
		// Created before the deploy, on the whole Gateway, overriding what is
		// below: the worst case. The route must never be written.
		theirs := e.theirPolicy("e2e-open-gateway", target("Gateway", "varco"), true)
		e.deploy("guarded", "protected", "/guarded")
		e.eventually("the API to be in error for the foreign policy", func() (bool, string) {
			a := e.api("guarded")
			return a.Status != nil && *a.Status == httpapi.ApiStatusError && a.Reason != nil &&
				a.Reason.Code == httpapi.ReasonCodeForeignPolicy, describe(a)
		})
		if msg := e.api("guarded").Reason.Message; !strings.Contains(msg, "e2e-open-gateway") {
			t.Errorf("the message does not name the policy: %q", msg)
		}
		// Not a single 200 in a few seconds of requests.
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			if status, body := e.request("/guarded", ""); status != http.StatusNotFound {
				t.Fatalf("GET /guarded beside a foreign policy: status %d, want 404, body %.300s", status, body)
			}
		}
		var route gatewayv1.HTTPRoute
		err := e.kube.Get(t.Context(), client.ObjectKey{Namespace: e2eNamespace, Name: controller.RouteName("guarded")}, &route)
		if !apierrors.IsNotFound(err) {
			t.Errorf("a route was written beside the foreign policy: %v", err)
		}

		// The policy of others is gone: the API recovers.
		e.remove(theirs)
		e.awaitReady("guarded")
		e.awaitStatus("/guarded", "", http.StatusUnauthorized)
	})

	e.step("a policy of others created after the deploy takes the route away", func() {
		// Over the Gateway with Override, as above, but with the route in service.
		// A policy on the route that is newer than the one of Varco would only
		// tie, and lose: that case is in the unit tests, not here.
		theirs := e.theirPolicy("e2e-open-after", target("Gateway", "varco"), true)
		// Between the policy and the removal of the route the proxy may let a
		// request through (docs: dev/cluster/README.md). It is counted, not asserted.
		open := 0
		e.eventually("the API to be in error for the foreign policy", func() (bool, string) {
			if status, _ := e.request("/guarded", ""); status == http.StatusOK {
				open++
			}
			a := e.api("guarded")
			return a.Status != nil && *a.Status == httpapi.ApiStatusError && a.Reason != nil &&
				a.Reason.Code == httpapi.ReasonCodeForeignPolicy, describe(a)
		})
		e.awaitStatus("/guarded", "", http.StatusNotFound)
		for range 20 {
			e.expectStatus("/guarded", "", http.StatusNotFound)
			time.Sleep(50 * time.Millisecond)
		}
		t.Logf("requests without a key answered 200 while the route was being taken away: %d", open)
		e.remove(theirs)
		e.awaitReady("guarded")
		e.i.sendJSON("DELETE", "/api/v1/apis/guarded", "", http.StatusAccepted, nil)
		e.eventually("the cluster to be as it was", func() (bool, string) {
			after := e.inventory()
			return slices.Equal(before, after), fmt.Sprintf("before %v, now %v", before, after)
		})
	})

	if strings.Contains(e.i.Logs(), `"level":"ERROR"`) {
		t.Errorf("errors in the log of Varco")
	}
}
