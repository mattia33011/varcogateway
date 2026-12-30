// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package agentgateway

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/mattia33011/varcogateway/internal/driver"
)

var recorded = driver.Recording{
	Gateway: driver.Gateway{Namespace: "infra", Name: "public"}, Name: "varco-recording-varco-public", Namespace: "varco",
	LocalName: "varco-recording-infra.public",
	To: driver.RecorderAddress{
		Service: "varco-recorder", Port: 4318, Host: "varco-recorder.varco.svc.cluster.local", Certified: "varco-recorder.varco.svc",
		Trust: "varco-recorder-ca", Path: "/secret/v1/logs",
	},
	Routes: []driver.RecordedRoute{
		{Name: "varco-orders", Until: time.Date(2026, 12, 23, 11, 15, 0, 0, time.FixedZone("CET", 3600))},
		{Name: "varco-payments", Until: time.Date(2026, 12, 23, 10, 30, 0, 0, time.UTC)},
	},
}

func TestRecordIsAnAccessLogOfTheRecordedRoutesAlone(t *testing.T) {
	resources := agentgateway{}.Record(recorded)
	if len(resources) != 2 || resources[0].Stays || resources[1].Stays {
		t.Fatalf("resources = %+v", resources)
	}
	// The encryption is in the address itself: without it there is nowhere to send to.
	backend := resources[0].Object
	tls, _, _ := unstructured.NestedMap(backend.Object, "spec", "policies", "tls")
	if backend.GetNamespace() != "varco" || backend.GetName() != recorded.LocalName || !reflect.DeepEqual(tls, map[string]any{
		"caCertificateRefs": []any{map[string]any{"kind": "ConfigMap", "name": "varco-recorder-ca"}},
		"sni":               "varco-recorder.varco.svc", "verifySubjectAltNames": []any{"varco-recorder.varco.svc"},
	}) {
		t.Errorf("backend = %v", backend.Object)
	}
	policy := resources[1].Object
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
	if otlp["filter"] != want || otlp["path"] != recorded.To.Path || otlp["url"] != nil || otlp["protocol"] != "HTTP" {
		t.Errorf("otlp = %v", otlp)
	}
	if ref, _, _ := unstructured.NestedString(otlp, "backendRef", "name"); ref != recorded.LocalName {
		t.Errorf("it is sent to %q", ref)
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
