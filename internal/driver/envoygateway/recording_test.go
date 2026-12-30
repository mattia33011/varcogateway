// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package envoygateway

import (
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/mattia33011/varcogateway/internal/driver"
)

var recorded = driver.Recording{
	Gateway:   driver.Gateway{Namespace: "infra", Name: "public"},
	LocalName: "varco-recording-infra.public", Namespace: "varco",
	Routes: []driver.RecordedRoute{{Name: "varco-orders", ListenerSet: "ls"}, {Name: "varco-orders.2", ListenerSet: "ls"}},
	To:     driver.RecorderAddress{Service: "varco-recorder", Port: 4318},
}

func TestRecordIsAFilterThatStaysAndCannotRefuse(t *testing.T) {
	idle := recorded
	idle.Routes = nil
	for routes, r := range map[int]driver.Recording{0: idle, 2: recorded} {
		resources := envoyGateway{}.Record(r)
		if len(resources) != 1 || !resources[0].Stays {
			t.Fatalf("resources = %+v", resources)
		}
		o := resources[0].Object
		if o.GetNamespace() != "varco" || o.GetName() != recorded.LocalName || o.GroupVersionKind() != ExtensionPolicyGVK {
			t.Errorf("policy = %v", o.Object["metadata"])
		}
		refs, _, _ := unstructured.NestedSlice(o.Object, "spec", "targetRefs")
		selectors, _, _ := unstructured.NestedSlice(o.Object, "spec", "targetSelectors")
		if len(refs) != routes || len(selectors) != 1 {
			t.Errorf("it is on %v and %v", refs, selectors)
		}
		// The routes that hold the listeners, and not those that are protected.
		labels, _, _ := unstructured.NestedStringMap(selectors[0].(map[string]any), "matchLabels")
		if len(labels) != 1 || labels[HoldLabel] != GatewayID(r.Gateway) {
			t.Errorf("labels = %v", labels)
		}
		processors, _, _ := unstructured.NestedSlice(o.Object, "spec", "extProc")
		p := processors[0].(map[string]any)
		if len(processors) != 1 || p["failOpen"] != true || p["shadowMode"] != true {
			t.Errorf("the calls wait for the recorder: %v", processors)
		}
	}
}

func TestRecordRival(t *testing.T) {
	policy := func(namespace, name, field, kind, target string) *unstructured.Unstructured {
		on := map[string]any{"group": gatewayAPI, "kind": kind, "name": target}
		if field == "targetSelectors" {
			on = map[string]any{"group": gatewayAPI, "kind": kind, "matchLabels": map[string]any{"a": "b"}}
		}
		return object(ExtensionPolicyGVK, namespace, name, map[string]any{field: []any{on}})
	}
	other := recorded
	other.LocalName = "varco-recording-infra.internal"
	other.Gateway.Name = "internal"
	other.Routes = nil
	for name, tt := range map[string]struct {
		policy *unstructured.Unstructured
		want   string
	}{
		"the Gateway":             {policy("infra", "lua", "targetRefs", "Gateway", "public"), "infra/lua"},
		"another Gateway":         {policy("infra", "lua", "targetRefs", "Gateway", "internal"), ""},
		"the host":                {policy("varco", "lua", "targetRefs", "ListenerSet", "ls"), "varco/lua"},
		"another host":            {policy("varco", "lua", "targetRefs", "ListenerSet", "ls2"), ""},
		"the route":               {policy("varco", "lua", "targetRefs", "HTTPRoute", "varco-orders.2"), "varco/lua"},
		"another route":           {policy("varco", "lua", "targetRefs", "HTTPRoute", "varco-payments"), ""},
		"a route elsewhere":       {policy("infra", "lua", "targetRefs", "HTTPRoute", "varco-orders"), ""},
		"routes with a label":     {policy("varco", "lua", "targetSelectors", "HTTPRoute", ""), "varco/lua"},
		"our own":                 {policy("varco", recorded.LocalName, "targetRefs", "HTTPRoute", "varco-orders"), ""},
		"that of another Gateway": {envoyGateway{}.Record(other)[0].Object, ""},
	} {
		if got := (envoyGateway{}).RecordRival(recorded, []*unstructured.Unstructured{tt.policy}); got != tt.want {
			t.Errorf("%s: %q, want %q", name, got, tt.want)
		}
	}
}
