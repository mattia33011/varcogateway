// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

//go:build cluster

package main

// HTTPS on a real cluster with agentgateway: a host served with a certificate
// from a Secret of the namespace of Varco, a Protected and a Public API on it,
// and what happens to both when the certificate goes bad and when it is fixed.
// dev/cluster/e2e.sh runs it (see agentgateway_cluster_test.go for the setup).
//
// The Gateway answers HTTPS on port 443 of its proxy, which the cluster does not
// publish: the test forwards it with kubectl, for itself and for Varco, whose
// probe connects to probeAddress and probePort (127.0.0.1 and the forwarded port)
// with the name of the host as server name. The certificates are made here, with
// Go's crypto, for this run: no certificate or key is kept anywhere.

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/certtest"
	"github.com/mattia33011/varcogateway/internal/controller"
	"github.com/mattia33011/varcogateway/internal/driver"
	"github.com/mattia33011/varcogateway/internal/driver/envoygateway"
	"github.com/mattia33011/varcogateway/internal/httpapi"
)

const (
	e2eSecureHost = "secure.example.test"
	e2eSecret     = "e2e-tls"
	// e2eCertificateInterval is the shortest the configuration accepts, so that
	// the test does not wait a minute for every look.
	e2eCertificateInterval = 10
)

// e2eHTTPSGatewayConfig is the Gateway of dev/cluster/manifests.yaml with one
// HTTPS host. The probe reaches its port 443 through a forwarded port, and
// trusts the authority of the test beside the system ones.
const e2eHTTPSGatewayConfig = `probe:
  caBundle: |
%s
  certificateIntervalSeconds: %d
gatewayClasses:
  - name: agentgateway
    driver: agentgateway
    gateways:
      - namespace: apim
        name: varco
        probeAddress: 127.0.0.1
        probePort: %d
        hosts:
          - name: secure.example.test
            protocol: HTTPS
            certificateSecret: e2e-tls
`

// forwardTLS forwards a local port to the port 443 of the proxy of the Gateway,
// and starts the forward again whenever it ends, until the test does. It
// returns the port.
func forwardTLS(t *testing.T) int {
	t.Helper()
	kubeconfig := os.Getenv("VARCO_E2E_KUBECONFIG")
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	namespace, proxy := implementationOf(t).proxy(t, kubeconfig)
	ctx, stop := context.WithCancel(context.Background())
	var running sync.WaitGroup
	t.Cleanup(func() {
		stop()
		running.Wait()
	})
	running.Go(func() {
		for ctx.Err() == nil {
			cmd := exec.CommandContext( //nolint:gosec // kubectl with the kubeconfig and the port of this test
				ctx, "kubectl", "--kubeconfig", kubeconfig, "-n", namespace,
				"port-forward", "--address", "127.0.0.1", proxy, fmt.Sprintf("%d:443", port))
			_ = cmd.Run()
			select {
			case <-ctx.Done():
			case <-time.After(time.Second):
			}
		}
	})
	return port
}

// secureClient is a client for the HTTPS port of the Gateway, which answers for
// the name of the host. With an authority it verifies the certificate as a real
// client does; without, it takes whatever it is served, to see what an
// unverifying client gets.
func secureClient(port int, authority *certtest.Authority) *http.Client {
	config := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: e2eSecureHost}
	if authority == nil {
		config.InsecureSkipVerify = true //nolint:gosec // to see what a client that does not verify is given
	} else {
		config.RootCAs = authority.Pool()
	}
	return &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			DisableKeepAlives: true, TLSClientConfig: config,
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, network, fmt.Sprintf("127.0.0.1:%d", port))
			},
		},
	}
}

func getSecure(t *testing.T, c *http.Client, path, key string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://"+e2eSecureHost+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	res, err := c.Do(req)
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

// sampler asks the Gateway for a path without a key, over and over, from the
// moment it starts: whatever the certificate is, a request without a key must
// never be let in. It counts the answers by status, zero being no answer.
type sampler struct {
	mu     sync.Mutex
	counts map[int]int
	opened []string
	stop   context.CancelFunc
	done   chan struct{}
}

func sample(t *testing.T, c *http.Client, path string) *sampler {
	t.Helper()
	ctx, stop := context.WithCancel(context.Background())
	s := &sampler{counts: map[int]int{}, stop: stop, done: make(chan struct{})}
	go func() {
		defer close(s.done)
		for ctx.Err() == nil {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+e2eSecureHost+path, nil)
			if err != nil {
				return
			}
			status := 0
			res, err := c.Do(req)
			if err == nil {
				status = res.StatusCode
				_, _ = io.Copy(io.Discard, res.Body)
				_ = res.Body.Close()
			}
			s.mu.Lock()
			s.counts[status]++
			if status >= 200 && status < 400 {
				s.opened = append(s.opened, fmt.Sprintf("%d at %s", status, time.Now().Format(time.RFC3339Nano)))
			}
			s.mu.Unlock()
			select {
			case <-ctx.Done():
			case <-time.After(50 * time.Millisecond):
			}
		}
	}()
	t.Cleanup(func() { s.finish() })
	return s
}

func (s *sampler) finish() {
	s.stop()
	<-s.done
}

func (s *sampler) summary() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var parts []string
	for status, n := range s.counts {
		parts = append(parts, fmt.Sprintf("%d x%d", status, n))
	}
	sort.Strings(parts)
	return strings.Join(parts, ", ")
}

// certificateSecret writes the Secret of the certificate: the public chain
// and the key, as cert-manager would.
func (e *e2e) certificateSecret(leaf certtest.Leaf) {
	e.t.Helper()
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Namespace: e2eNamespace, Name: e2eSecret},
		Type:       corev1.SecretTypeTLS,
		Data:       map[string][]byte{corev1.TLSCertKey: leaf.Chain, corev1.TLSPrivateKeyKey: leaf.Key},
	}
	err := e.kube.Create(e.t.Context(), secret)
	if apierrors.IsAlreadyExists(err) {
		var current corev1.Secret
		if err = e.kube.Get(e.t.Context(), client.ObjectKeyFromObject(secret), &current); err == nil {
			current.Data = secret.Data
			err = e.kube.Update(e.t.Context(), &current)
		}
	}
	if err != nil {
		e.t.Fatal(err)
	}
}

// awaitCertificateState waits until every API is in the state, and returns how
// long it took from start.
func (e *e2e) awaitCertificateState(start time.Time, names []string, status httpapi.ApiStatus, code httpapi.ReasonCode) (time.Duration, string) {
	e.t.Helper()
	var message string
	e.eventually(fmt.Sprintf("%v to be %s %s", names, status, code), func() (bool, string) {
		var seen []string
		for _, name := range names {
			a := e.api(name)
			seen = append(seen, name+": "+describe(a))
			if a.Status == nil || *a.Status != status {
				return false, strings.Join(seen, "; ")
			}
			if code == "" && a.Reason != nil || code != "" && (a.Reason == nil || a.Reason.Code != code) {
				return false, strings.Join(seen, "; ")
			}
			if a.Reason != nil {
				message = a.Reason.Message
			}
		}
		return true, ""
	})
	return time.Since(start).Round(100 * time.Millisecond), message
}

// stillThere fails unless the route, the policy of the route and the
// reservation of the host are as they were: nothing was taken away.
func (e *e2e) stillThere(name string) {
	e.t.Helper()
	var route gatewayv1.HTTPRoute
	if err := e.kube.Get(e.t.Context(), client.ObjectKey{Namespace: e2eNamespace, Name: controller.RouteName(name)}, &route); err != nil {
		e.t.Errorf("the route of %s: %v", name, err)
	}
	policies := []string{controller.ListenerSetName("apim", "varco", e2eSecureHost) + "-deny", controller.RouteName(name) + "-auth"}
	if onEnvoy() {
		policies[1] = envoygateway.CommonName(driver.Gateway{Namespace: "apim", Name: "varco"})
	}
	for _, policy := range policies {
		p := &unstructured.Unstructured{}
		p.SetGroupVersionKind(e.on.policy)
		if err := e.kube.Get(e.t.Context(), client.ObjectKey{Namespace: e2eNamespace, Name: policy}, p); err != nil {
			e.t.Errorf("the policy %s: %v", policy, err)
		}
	}
}

func TestHTTPSOnAGateway(t *testing.T) {
	authority := certtest.NewAuthority(t, "varco e2e authority")
	other := certtest.NewAuthority(t, "varco e2e unknown authority")
	valid := authority.Issue(t, certtest.Options{Names: []string{e2eSecureHost}})
	// Each of them is wrong in one way.
	now := time.Now()
	expired := authority.Issue(t, certtest.Options{
		Names: []string{e2eSecureHost}, NotBefore: now.Add(-48 * time.Hour), NotAfter: now.Add(-24 * time.Hour),
	})
	wrongName := authority.Issue(t, certtest.Options{Names: []string{"other.example.test"}})
	unknown := other.Issue(t, certtest.Options{Names: []string{e2eSecureHost}})

	port := forwardTLS(t)
	indented := "    " + strings.ReplaceAll(strings.TrimSpace(string(authority.PEM())), "\n", "\n    ")
	e := newE2EWith(t, func(string) string {
		return fmt.Sprintf(e2eHTTPSGatewayConfig, indented, e2eCertificateInterval, port)
	})
	// The Secret comes before the host: a listener without it is not served.
	e.certificateSecret(valid)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = e.kube.Delete(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: e2eNamespace, Name: e2eSecret}})
	})
	verifying, trusting := secureClient(port, authority), secureClient(port, nil)

	e.eventually("the Gateway to be available", func() (bool, string) {
		res := e.i.request("GET", "http://"+e.i.address+"/api/v1/gateways", "")
		return res.status == http.StatusOK && strings.Contains(res.body, `"available":true`), fmt.Sprintf("%d %.200s", res.status, res.body)
	})
	// What the panel is told of the host.
	var gateways struct{ Items []httpapi.Gateway }
	e.i.sendJSON("GET", "/api/v1/gateways", "", http.StatusOK, &gateways)
	if hosts := gateways.Items[0].Hosts; len(hosts) != 1 || hosts[0].Protocol != httpapi.GatewayHostsProtocol("HTTPS") ||
		hosts[0].CertificateSecret == nil || *hosts[0].CertificateSecret != e2eSecret {
		t.Fatalf("hosts = %+v", hosts)
	}
	apis := []string{"orders", "catalog"}
	var key httpapi.KeyCreated
	var readyAfter time.Duration

	e.step("a protected and a public API on the HTTPS host are ready after a verified 401", func() {
		start := time.Now()
		for name, protection := range map[string]string{"orders": "protected", "catalog": "public"} {
			var created httpapi.Api
			e.i.sendJSON("POST", "/api/v1/apis", `{"name":"`+name+`"}`, http.StatusCreated, &created)
			e.saveAndDeploy(name, created.DraftRevision, protection, e2eSecureHost, "/"+name, "")
		}
		for _, name := range apis {
			e.awaitReady(name)
		}
		readyAfter = time.Since(start).Round(100 * time.Millisecond)
		t.Logf("both APIs ready %s after the deploy", readyAfter)
		if a := e.api("orders"); a.Url == nil || *a.Url != "https://"+e2eSecureHost+"/orders" {
			t.Errorf("url = %v, want the address over HTTPS", a.Url)
		}
	})

	e.step("over TLS: no key is refused, a key is let in, a public API answers", func() {
		for _, c := range []*http.Client{verifying, trusting} {
			if status, body := getSecure(t, c, "/orders", ""); status != http.StatusUnauthorized {
				t.Fatalf("GET /orders without a key: %d %.200s", status, body)
			}
			if status, body := getSecure(t, c, "/orders", "vk_wrong"); status != http.StatusUnauthorized {
				t.Fatalf("GET /orders with a wrong key: %d %.200s", status, body)
			}
		}
		key = e.createKey("/api/v1/apis/orders/keys", `{"name":"web-shop"}`)
		e.eventually("the Key to be let in over TLS", func() (bool, string) {
			status, body := getSecure(t, verifying, "/orders", key.Value)
			return status == http.StatusOK && strings.Contains(body, "Hostname:"), fmt.Sprintf("%d %.200s", status, body)
		})
		e.eventually("the public API to answer over TLS", func() (bool, string) {
			status, body := getSecure(t, verifying, "/catalog", "")
			return status == http.StatusOK, fmt.Sprintf("%d %.200s", status, body)
		})
		// The same host on the plain port is not served: no listener, no route.
		if status, body := e.requestAt(e2eSecureHost, "/orders", ""); status != http.StatusNotFound {
			t.Errorf("GET /orders over plain HTTP: %d %.200s", status, body)
		}
	})

	// From here on a request without a key is sent all the time, whatever the
	// certificate of the moment: none may be let in.
	refused := sample(t, trusting, "/orders")
	before := e.getAPI("orders")

	// Envoy Gateway does not serve an expired certificate at all.
	expiredSays := []string{"expired on", e2eSecret}
	served := func(problem string) bool { return problem != "unreadable" && problem != "missing" }
	if onEnvoy() {
		expiredSays = []string{"cannot use the certificate", "expired", e2eSecret}
		served = func(problem string) bool { return problem == "wrong name" || problem == "unknown authority" }
	}
	problems := []struct {
		name string
		set  func()
		want []string
	}{
		{"expired", func() { e.certificateSecret(expired) }, expiredSays},
		{"wrong name", func() { e.certificateSecret(wrongName) }, []string{"is for other.example.test", e2eSecret}},
		{"unknown authority", func() { e.certificateSecret(unknown) }, []string{"authority", e2eSecret}},
		{"unreadable", func() {
			e.certificateSecret(certtest.Leaf{Chain: []byte("not a certificate"), Key: []byte("nor a key")})
		},
			[]string{"cannot use the certificate", e2eSecret}},
		{"missing", func() {
			if err := e.kube.Delete(t.Context(), &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: e2eNamespace, Name: e2eSecret}}); err != nil {
				t.Fatal(err)
			}
		}, []string{"cannot use the certificate", e2eSecret}},
	}
	for _, p := range problems {
		var broke, fixed time.Duration
		e.step("a certificate that is "+p.name+" puts every API of the host in error, and nothing is taken away", func() {
			start := time.Now()
			p.set()
			var message string
			broke, message = e.awaitCertificateState(start, apis, httpapi.ApiStatusError, httpapi.ReasonCodeCertificateInvalid)
			for _, want := range p.want {
				if !strings.Contains(message, want) {
					t.Errorf("message %q lacks %q", message, want)
				}
			}
			t.Logf("certificate %s: every API in error after %s; message: %s", p.name, broke, message)
			e.stillThere("orders")
			e.stillThere("catalog")
			// A client that verifies cannot connect; one that does not is still
			// refused without a key, and a public API is still public.
			if status, body := getSecure(t, verifying, "/orders", ""); status != 0 {
				t.Errorf("a verifying client got through: %d %.200s", status, body)
			}
			// With no certificate the Gateway makes no handshake at all.
			if served(p.name) {
				if status, body := getSecure(t, trusting, "/orders", ""); status != http.StatusUnauthorized {
					t.Errorf("GET /orders without a key beside a bad certificate: %d %.200s", status, body)
				}
				if status, body := getSecure(t, trusting, "/orders", key.Value); status != http.StatusOK {
					t.Errorf("a valid key was refused for a bad certificate: %d %.200s", status, body)
				}
			}
		})
		e.step("the certificate is fixed and the APIs are ready again, without a deploy", func() {
			start := time.Now()
			e.certificateSecret(valid)
			fixed, _ = e.awaitCertificateState(start, apis, httpapi.ApiStatusReady, "")
			t.Logf("certificate %s fixed: every API ready after %s", p.name, fixed)
			e.eventually("a verifying client to be let in again", func() (bool, string) {
				status, body := getSecure(t, verifying, "/orders", key.Value)
				return status == http.StatusOK, fmt.Sprintf("%d %.200s", status, body)
			})
			after := e.getAPI("orders")
			if after.Generation != before.Generation || after.Annotations[v1alpha1.AnnotationDeployRequest] != before.Annotations[v1alpha1.AnnotationDeployRequest] {
				t.Errorf("the API was deployed again: generation %d to %d", before.Generation, after.Generation)
			}
		})
	}

	e.step("no request without a key was let in at any moment", func() {
		refused.finish()
		t.Logf("answers to the requests without a key, over the whole run of the bad certificates: %s", refused.summary())
		if len(refused.opened) != 0 {
			t.Errorf("requests without a key were let in: %v", refused.opened)
		}
		if refused.counts[http.StatusUnauthorized] == 0 {
			t.Errorf("no request was refused: the sampler saw nothing: %s", refused.summary())
		}
	})

	e.step("deleting the APIs and the consumer leaves nothing behind", func() {
		e.i.sendJSON("DELETE", "/api/v1/consumers/web-shop", "", http.StatusAccepted, nil)
		for _, name := range apis {
			e.i.sendJSON("DELETE", "/api/v1/apis/"+name, "", http.StatusAccepted, nil)
		}
		e.eventually("the APIs to be gone", func() (bool, string) {
			var list v1alpha1.ApiList
			err := e.kube.List(t.Context(), &list, client.InNamespace(e2eNamespace))
			return err == nil && len(list.Items) == 0, fmt.Sprintf("%v %d", err, len(list.Items))
		})
	})
}

func (e *e2e) getAPI(name string) v1alpha1.Api {
	e.t.Helper()
	var a v1alpha1.Api
	if err := e.kube.Get(e.t.Context(), client.ObjectKey{Namespace: e2eNamespace, Name: name}, &a); err != nil {
		e.t.Fatal(err)
	}
	return a
}
