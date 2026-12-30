// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

//go:build cluster

package main

// The end to end tests run on more than one Gateway implementation. What differs
// between them is here; the scenarios are the same, except for those about the
// policies of others, which each implementation has of its own.
//
//	VARCO_E2E_DRIVER  the driver of the Gateway of the cluster: agentgateway, by
//	                  default, or envoy-gateway

import (
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/mattia33011/varcogateway/internal/config"
	"github.com/mattia33011/varcogateway/internal/driver/agentgateway"
	"github.com/mattia33011/varcogateway/internal/driver/envoygateway"
)

type gatewayImplementation struct {
	driver string
	// What the Gateway writes in a 401 and in a 429.
	refusalBody, throttleBody string
	// The kinds of the policy of a route, of its limit and of its external
	// backend, and all those that the driver writes.
	policy, limit, backend schema.GroupVersionKind
	kinds                  []schema.GroupVersionKind
	// tls is where a backend says that it is reached over TLS.
	tls []string
	// drains tells that a connection opened before a deploy is closed after it, and
	// that its last request may be answered 500 or 503 (docs/limits.md).
	drains bool
}

func onEnvoy() bool { return os.Getenv("VARCO_E2E_DRIVER") == config.DriverEnvoyGateway }

func implementationOf(t *testing.T) gatewayImplementation {
	t.Helper()
	switch d := os.Getenv("VARCO_E2E_DRIVER"); d {
	case "", config.DriverAgentgateway:
		return gatewayImplementation{
			driver: config.DriverAgentgateway, refusalBody: agentgateway.RefusalBody, throttleBody: agentgateway.ThrottleBody,
			policy: agentgateway.PolicyGVK, limit: agentgateway.PolicyGVK, backend: agentgateway.BackendGVK,
			kinds: []schema.GroupVersionKind{agentgateway.PolicyGVK, agentgateway.BackendGVK},
			tls:   []string{"spec", "policies", "tls"},
		}
	case config.DriverEnvoyGateway:
		return gatewayImplementation{
			driver: d, refusalBody: envoygateway.RefusalBody, throttleBody: envoygateway.ThrottleBody,
			policy: envoygateway.SecurityPolicyGVK, limit: envoygateway.BackendTrafficPolicyGVK, backend: envoygateway.BackendGVK,
			kinds: []schema.GroupVersionKind{
				envoygateway.SecurityPolicyGVK, envoygateway.BackendTrafficPolicyGVK, envoygateway.BackendGVK,
			},
			tls: []string{"spec", "tls"}, drains: true,
		}
	default:
		t.Fatalf("VARCO_E2E_DRIVER=%s is not a driver these tests know", d)
		return gatewayImplementation{}
	}
}

// envoyNamespace is where Envoy Gateway runs the proxies.
const envoyNamespace = "envoy-gateway-system"

// configure makes a configuration written for agentgateway one for this
// implementation: the class of the Gateway of the cluster is named as in
// dev/cluster/up.sh, and the verifier is what dev/cluster/e2e.sh installs.
func (i gatewayImplementation) configure(gateways string) string {
	if i.driver != config.DriverAgentgateway {
		gateways = strings.NewReplacer("name: agentgateway", "name: envoy", "driver: agentgateway", "driver: "+i.driver+"\n    proxyNamespace: "+envoyNamespace).Replace(gateways)
	}
	store := ""
	if os.Getenv("VARCO_E2E_STORE") != "" {
		store = ", sharedLimit: true, healthPort: 9090"
	}
	return gateways +
		"verifier: {service: varco-verifier, port: 9443, certificateSecret: varco-verifier-tls, authoritySecret: varco-authority" + store + "}\n"
}

// proxy is the namespace of the proxy of the Gateway, and what to forward a port to.
func (i gatewayImplementation) proxy(t *testing.T, kubeconfig string) (namespace, target string) {
	t.Helper()
	if i.driver == config.DriverAgentgateway {
		return e2eNamespace, "deployment/varco"
	}
	namespace = envoyNamespace
	out, err := exec.CommandContext( //nolint:gosec // kubectl with the kubeconfig of this test
		t.Context(), "kubectl", "--kubeconfig", kubeconfig, "-n", namespace, "get", "service", "-o", "name",
		"-l", "gateway.envoyproxy.io/owning-gateway-name=varco").Output()
	if err != nil || len(strings.Fields(string(out))) != 1 {
		t.Fatalf("the Service of the proxy: %q, %v", out, err)
	}
	return namespace, strings.TrimSpace(string(out))
}

// neverFails fails if a request to an API whose address or protection changes
// was answered with an error of the server, or not at all. A Gateway that drains
// may refuse a few on the connections it had, two or three for each: a gate that
// stays shut costs that.
func (e *e2e) neverFails(label string, runs []stretch) {
	e.t.Helper()
	for _, status := range []int{0, http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable} {
		n := countOf(runs, status)
		if e.on.drains && status >= 500 && status != http.StatusBadGateway && n <= 6 {
			if n > 0 {
				e.t.Logf("%s: %d requests refused with %d while the proxy changed listener", label, n, status)
			}
			continue
		}
		never(e.t, label, runs, status)
	}
}
