// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package agentgateway

import (
	"slices"
	"strings"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/mattia33011/varcogateway/internal/driver"
)

var recorded = driver.Recording{
	Gateway: driver.Gateway{Namespace: "infra", Name: "public"}, Name: "varco-recording-varco-public", Namespace: "varco",
	URL: "http://varco:4318/secret/v1/logs",
	Routes: []driver.RecordedRoute{
		{Name: "varco-orders", Until: time.Date(2026, 12, 23, 11, 15, 0, 0, time.FixedZone("CET", 3600))},
		{Name: "varco-payments", Until: time.Date(2026, 12, 23, 10, 30, 0, 0, time.UTC)},
	},
}

func TestRecordIsAnAccessLogOfTheRecordedRoutesAlone(t *testing.T) {
	policy := agentgateway{}.Record(recorded)
	if policy.GetNamespace() != "infra" || policy.GetName() != recorded.Name || policy.GroupVersionKind() != PolicyGVK {
		t.Errorf("policy = %v", policy.Object["metadata"])
	}
	spec, _, _ := unstructured.NestedMap(policy.Object, "spec")
	frontend, _, _ := unstructured.NestedMap(spec, "frontend")
	accessLog, _, _ := unstructured.NestedMap(frontend, "accessLog")
	// Anything more would change how the Gateway treats the calls, or its own log.
	if len(spec) != 2 || len(frontend) != 1 || len(accessLog) != 1 {
		t.Errorf("the policy does more than sending the calls: %v", spec)
	}
	otlp, _, _ := unstructured.NestedMap(accessLog, "otlp")
	want := `proxy.route.namespace == "varco" && (` +
		`(proxy.route.name == "varco-orders" && timestamp(request.startTime) < timestamp("2026-12-23T10:15:00Z")) || ` +
		`(proxy.route.name == "varco-payments" && timestamp(request.startTime) < timestamp("2026-12-23T10:30:00Z")))`
	if otlp["filter"] != want || otlp["url"] != recorded.URL || otlp["protocol"] != "HTTP" {
		t.Errorf("otlp = %v", otlp)
	}
	var names []string
	add, _, _ := unstructured.NestedSlice(otlp, "attributes", "add")
	for _, a := range add {
		pair := a.(map[string]any)
		names = append(names, pair["name"].(string))
		// The secrets do not leave the Gateway: only the names of their headers do.
		if strings.HasSuffix(pair["name"].(string), ".headers") && !strings.Contains(pair["expression"].(string), driver.SecretNames) {
			t.Errorf("%s lets the secrets out: %s", pair["name"], pair["expression"])
		}
	}
	if !slices.Contains(names, driver.CallRequestBody) || !slices.Contains(names, driver.CallResponseHidden) {
		t.Errorf("attributes = %q", names)
	}
}

func TestRecordRival(t *testing.T) {
	policy := func(name string, target map[string]any, field string, frontend string) *unstructured.Unstructured {
		return &unstructured.Unstructured{Object: map[string]any{
			"metadata": map[string]any{"namespace": "infra", "name": name},
			"spec":     map[string]any{field: []any{target}, "frontend": map[string]any{frontend: map[string]any{"filter": "true"}}},
		}}
	}
	gateway := func(name string) map[string]any {
		return map[string]any{"group": gatewayAPI, "kind": gatewayKind, "name": name}
	}
	selector := map[string]any{"group": gatewayAPI, "kind": gatewayKind, "matchLabels": map[string]any{"a": "b"}}
	for name, tt := range map[string]struct {
		policy *unstructured.Unstructured
		want   string
	}{
		"the log of the same Gateway": {policy("logs", gateway("public"), "targetRefs", "accessLog"), "infra/logs"},
		"by selector":                 {policy("logs", selector, "targetSelectors", "accessLog"), "infra/logs"},
		"another Gateway":             {policy("logs", gateway("internal"), "targetRefs", "accessLog"), ""},
		"something else":              {policy("tls", gateway("public"), "targetRefs", "tls"), ""},
		"our own":                     {policy(recorded.Name, gateway("public"), "targetRefs", "accessLog"), ""},
	} {
		if got := (agentgateway{}).RecordRival(recorded, []*unstructured.Unstructured{tt.policy}); got != tt.want {
			t.Errorf("%s: %q, want %q", name, got, tt.want)
		}
	}
}
