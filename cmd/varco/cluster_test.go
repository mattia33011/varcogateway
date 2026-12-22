// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	authorizationv1 "k8s.io/api/authorization/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/mattia33011/varcogateway/internal/oidctest"
	"github.com/mattia33011/varcogateway/internal/permissions/permissionstest"
)

// fakeCluster is an API server that only answers SubjectAccessReviews.
func fakeCluster(t *testing.T, reviews *permissionstest.Reviews) string {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /apis/authorization.k8s.io/v1/subjectaccessreviews", func(w http.ResponseWriter, r *http.Request) {
		var review authorizationv1.SubjectAccessReview
		if err := json.NewDecoder(r.Body).Decode(&review); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		answer, err := reviews.Create(r.Context(), &review, metav1.CreateOptions{})
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(answer)
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server.URL
}

// useCluster points KUBECONFIG at an API server, so that a test never reaches
// the cluster of whoever runs it.
func useCluster(t *testing.T, address string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "kubeconfig")
	if err := os.WriteFile(path, kubeconfigFor(address), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KUBECONFIG", path)
}

func kubeconfigFor(address string) []byte {
	return fmt.Appendf(nil, `apiVersion: v1
kind: Config
current-context: test
clusters:
  - name: test
    cluster: {server: %q}
contexts:
  - name: test
    context: {cluster: test, user: test}
users:
  - name: test
    user: {}
`, address)
}

func TestPermissionsComeFromTheCluster(t *testing.T) {
	provider := oidctest.New(t)
	address := freeAddress(t)
	reviews := permissionstest.Granting(permissionstest.Read...)
	i := startOn(t, configFor(t, "http://"+address, address, provider.Issuer(), filepath.Join(t.TempDir(), "varco.db")),
		fakeCluster(t, reviews))
	i.logIn(provider)

	res := i.expect("GET", "/api/v1/me", http.StatusOK)
	if !strings.Contains(res.body, `"user":"oidc:editor@example.com"`) || !strings.Contains(res.body, `"canEnter":true`) {
		t.Errorf("me = %s", res.body)
	}
	i.expect("GET", "/api/v1/history", http.StatusOK)
	i.expect("DELETE", "/api/v1/apis/orders", http.StatusForbidden)

	// Another site cannot make the browser change anything, not even log out.
	for _, path := range []string{"/auth/logout", "/api/v1/apis/orders/withdraw"} {
		if res := i.post(path, "https://evil.example.net"); res.status != http.StatusForbidden ||
			!strings.Contains(res.body, "originRejected") {
			t.Errorf("%s: %d %s", path, res.status, res.body)
		}
	}
	i.expect("GET", "/api/v1/me", http.StatusOK)

	for _, spec := range reviews.Asked() {
		if spec.User != "oidc:editor@example.com" || !slices.Equal(spec.Groups, []string{"oidc:ops", "oidc:dev"}) ||
			spec.ResourceAttributes.Namespace != "apim" || spec.ResourceAttributes.Group != "varcogateway.dev" {
			t.Errorf("review = %+v %+v", spec, spec.ResourceAttributes)
		}
	}

	reviews.Grant()
	i.expect("GET", "/api/v1/apis", http.StatusForbidden)
}

// With the API server unreachable Varco runs and the login works, but nothing is
// allowed.
func TestRunWithUnreachableCluster(t *testing.T) {
	provider := oidctest.New(t)
	address := freeAddress(t)
	i := startOn(t, configFor(t, "http://"+address, address, provider.Issuer(), filepath.Join(t.TempDir(), "varco.db")),
		"http://127.0.0.1:1")
	i.expect("GET", "/readyz", http.StatusOK)
	i.logIn(provider)
	for _, path := range []string{"/api/v1/me", "/api/v1/apis"} {
		if res := i.expect("GET", path, http.StatusServiceUnavailable); !strings.Contains(res.body, "clusterUnavailable") {
			t.Errorf("%s: %s", path, res.body)
		}
	}
	i.expect("DELETE", "/api/v1/apis/orders", http.StatusServiceUnavailable)
}

func TestStartupNeedsAClusterConfiguration(t *testing.T) {
	t.Setenv("KUBECONFIG", filepath.Join(t.TempDir(), "missing"))
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	t.Setenv("HOME", t.TempDir())
	var logs strings.Builder
	code := run(t.Context(), []string{"-config", writeConfig(t, validConfig(t))}, &logs)
	if code != 1 || !strings.Contains(logs.String(), "connect to the cluster") {
		t.Errorf("exit code = %d, logs %s", code, &logs)
	}
}

// Outside a cluster only KUBECONFIG counts: the default kubeconfig names
// whatever cluster whoever runs Varco happens to work on.
func TestDefaultKubeconfigIsNeverUsed(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".kube"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".kube", "config"), kubeconfigFor("http://127.0.0.1:1"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("KUBECONFIG", "")
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	if config, err := clusterConfig(); err == nil {
		t.Errorf("config = %s, want an error", config.Host)
	}
}

func TestClusterConfigFromKubeconfig(t *testing.T) {
	useCluster(t, "http://127.0.0.1:1")
	config, err := clusterConfig()
	if err != nil {
		t.Fatal(err)
	}
	// The limits of client-go are too low for the reviews of one page.
	if config.Host != "http://127.0.0.1:1" || config.QPS != 20 || config.Burst != 30 {
		t.Errorf("host %s, QPS %v, burst %d", config.Host, config.QPS, config.Burst)
	}
}

func TestStartupWithABrokenKubeconfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kubeconfig")
	if err := os.WriteFile(path, []byte("clusters: ["), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KUBECONFIG", path)
	var logs strings.Builder
	code := run(t.Context(), []string{"-config", writeConfig(t, validConfig(t))}, &logs)
	if code != 1 || !strings.Contains(logs.String(), "connect to the cluster") {
		t.Errorf("exit code = %d, logs %s", code, &logs)
	}
}
