// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package v1alpha1_test

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
)

const fullExposure = `
    address:
      gateway: {namespace: agentgateway-system, name: public}
      host: api.example.com
      pathPrefix: /orders
    backend:
      type: service
      service: {namespace: shop, name: orders, port: 8080}
    protection: protected
    rateLimit: {requests: 100, unit: minute}
    rewritePrefix: /
    timeoutSeconds: 30
`

func TestApiAccepted(t *testing.T) {
	tests := map[string]string{
		// Only the name is needed to save a draft.
		"empty draft": `spec: {draft: {}}`,
		"partial draft": `
spec:
  draft:
    address: {host: api.example.com}
    backend: {type: service}`,
		"complete draft": `
spec:
  draft:` + fullExposure,
		"deployed with accesses": `
spec:
  draft:` + fullExposure + `
  deployed:` + fullExposure + `
  access:
    - consumerName: billing
    - consumerName: shipping`,
		"external backend": `
spec:
  draft:
    protection: public
    backend:
      type: external
      external: {host: api.example.org, port: 443, tls: false}`,
		// Only the object matching the type is used.
		"both backend objects": `
spec:
  draft:
    backend:
      type: service
      service: {name: orders}
      external: {host: api.example.org}`,
		"encoded path": `
spec:
  draft:
    address: {pathPrefix: "/a%20b/c.d/~e"}`,
		"limits": `
spec:
  draft:
    timeoutSeconds: 99999
    rateLimit: {requests: 1, unit: second}
    backend: {type: service, service: {port: 65535}}`,
	}
	i := 0
	for name, body := range tests {
		i++
		resource := fmt.Sprintf("accepted-%d", i)
		t.Run(name, func(t *testing.T) {
			if err := create(t.Context(), t, kube, object(t, "Api", resource, body)); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestApiRejected(t *testing.T) {
	draft := func(fields string) string { return "spec: {draft: {" + fields + "}}" }
	address := func(fields string) string { return draft("address: {" + fields + "}") }
	backend := func(fields string) string { return draft("backend: {" + fields + "}") }
	service := func(fields string) string { return backend("type: service, service: {" + fields + "}") }
	external := func(fields string) string { return backend("type: external, external: {" + fields + "}") }

	tests := map[string]struct{ body, want string }{
		"no spec":          {`{}`, "spec"},
		"no draft":         {`spec: {}`, "spec.draft"},
		"unknown field":    {draft("plugins: []"), "spec.draft.plugins"},
		"protection":       {draft("protection: open"), "spec.draft.protection"},
		"empty protection": {draft(`protection: ""`), "spec.draft.protection"},

		"gateway without name":      {address("gateway: {namespace: edge}"), "spec.draft.address.gateway.name"},
		"gateway without namespace": {address("gateway: {name: public}"), "spec.draft.address.gateway.namespace"},
		"gateway namespace":         {address("gateway: {namespace: a.b, name: public}"), "spec.draft.address.gateway.namespace"},
		"gateway name":              {address("gateway: {namespace: edge, name: Public}"), "spec.draft.address.gateway.name"},

		"wildcard host":    {address(`host: "*.example.com"`), "spec.draft.address.host"},
		"uppercase host":   {address("host: API.example.com"), "spec.draft.address.host"},
		"host with scheme": {address(`host: "https://example.com"`), "spec.draft.address.host"},
		"host with port":   {address(`host: "example.com:443"`), "spec.draft.address.host"},
		"empty host":       {address(`host: ""`), "spec.draft.address.host"},
		"long host label":  {address("host: " + strings.Repeat("a", 64) + ".com"), "spec.draft.address.host"},

		"relative path":         {address("pathPrefix: orders"), "spec.draft.address.pathPrefix"},
		"empty path":            {address(`pathPrefix: ""`), "spec.draft.address.pathPrefix"},
		"path with space":       {address(`pathPrefix: "/a b"`), "spec.draft.address.pathPrefix"},
		"path with query":       {address(`pathPrefix: "/a?b"`), "spec.draft.address.pathPrefix"},
		"path with fragment":    {address(`pathPrefix: "/a#b"`), "spec.draft.address.pathPrefix"},
		"double slash":          {address("pathPrefix: /a//b"), "spec.draft.address.pathPrefix"},
		"dot segment":           {address("pathPrefix: /a/./b"), "spec.draft.address.pathPrefix"},
		"parent segment":        {address("pathPrefix: /a/../b"), "spec.draft.address.pathPrefix"},
		"trailing parent":       {address("pathPrefix: /a/.."), "spec.draft.address.pathPrefix"},
		"encoded slash":         {address(`pathPrefix: "/a%2Fb"`), "spec.draft.address.pathPrefix"},
		"encoded parent":        {address(`pathPrefix: "/a/%2e%2E/b"`), "spec.draft.address.pathPrefix"},
		"half encoded parent":   {address(`pathPrefix: "/a/.%2e"`), "spec.draft.address.pathPrefix"},
		"encoded dot":           {address(`pathPrefix: "/a/%2E/b"`), "spec.draft.address.pathPrefix"},
		"encoded NUL":           {address(`pathPrefix: "/a%00b"`), "spec.draft.address.pathPrefix"},
		"encoded backslash":     {address(`pathPrefix: "/a%5cb"`), "spec.draft.address.pathPrefix"},
		"rewrite encoded":       {draft(`rewritePrefix: "/v1/%2E%2E/admin"`), "spec.draft.rewritePrefix"},
		"long path":             {address("pathPrefix: /" + strings.Repeat("a", 1024)), "spec.draft.address.pathPrefix"},
		"relative rewrite":      {draft("rewritePrefix: v2"), "spec.draft.rewritePrefix"},
		"rewrite parent":        {draft("rewritePrefix: /../v2"), "spec.draft.rewritePrefix"},
		"backend without type":  {backend("service: {name: orders}"), "spec.draft.backend.type"},
		"backend type":          {backend("type: bucket"), "spec.draft.backend.type"},
		"service name":          {service("name: Orders"), "spec.draft.backend.service.name"},
		"service namespace":     {service("namespace: a.b"), "spec.draft.backend.service.namespace"},
		"port too low":          {service("port: 0"), "spec.draft.backend.service.port"},
		"port too high":         {service("port: 65536"), "spec.draft.backend.service.port"},
		"external host":         {external(`host: "http://example.org"`), "spec.draft.backend.external.host"},
		"external port":         {external("port: 70000"), "spec.draft.backend.external.port"},
		"timeout too low":       {draft("timeoutSeconds: 0"), "spec.draft.timeoutSeconds"},
		"timeout too high":      {draft("timeoutSeconds: 100000"), "spec.draft.timeoutSeconds"},
		"no requests":           {draft("rateLimit: {unit: second}"), "spec.draft.rateLimit.requests"},
		"zero requests":         {draft("rateLimit: {requests: 0, unit: second}"), "spec.draft.rateLimit.requests"},
		"no unit":               {draft("rateLimit: {requests: 1}"), "spec.draft.rateLimit.unit"},
		"hourly limit":          {draft("rateLimit: {requests: 1, unit: hour}"), "spec.draft.rateLimit.unit"},
		"deployed is validated": {`spec: {draft: {}, deployed: {address: {pathPrefix: orders}}}`, "spec.deployed.address.pathPrefix"},

		"access without consumer": {`spec: {draft: {}, access: [{}]}`, "spec.access[0].consumerName"},
		"access consumer name":    {`spec: {draft: {}, access: [{consumerName: Billing}]}`, "spec.access[0].consumerName"},
		"access twice":            {`spec: {draft: {}, access: [{consumerName: billing}, {consumerName: billing}]}`, "Duplicate value"},
	}
	i := 0
	for name, tt := range tests {
		i++
		resource := fmt.Sprintf("rejected-%d", i)
		t.Run(name, func(t *testing.T) {
			rejected(t, create(t.Context(), t, kube, object(t, "Api", resource, tt.body)), tt.want)
		})
	}
}

// The name of the resource is the name in the contract.
func TestResourceNames(t *testing.T) {
	bodies := map[string]string{"Api": `spec: {draft: {}}`, "Consumer": `{}`}
	for kind, body := range bodies {
		t.Run(kind, func(t *testing.T) {
			mustCreate(t.Context(), t, object(t, kind, "a", body))
			mustCreate(t.Context(), t, object(t, kind, "0-"+strings.Repeat("a", 61), body))
			for _, name := range []string{"with.dot", strings.Repeat("a", 64)} {
				rejected(t, create(t.Context(), t, kube, object(t, kind, name, body)), "at most 63")
			}
		})
	}
}

func TestApiDefaults(t *testing.T) {
	t.Run("protected unless said otherwise", func(t *testing.T) {
		api := &v1alpha1.Api{}
		api.Namespace, api.Name = namespace, "defaults"
		mustCreate(t.Context(), t, api)
		if got := api.Spec.Draft.Protection; got != v1alpha1.ProtectionProtected {
			t.Errorf("protection = %q, want %q", got, v1alpha1.ProtectionProtected)
		}
		if api.Spec.Deployed != nil {
			t.Errorf("a new API is a draft, got deployed = %+v", api.Spec.Deployed)
		}
	})

	t.Run("TLS towards external backends", func(t *testing.T) {
		u := object(t, "Api", "tls-default", `spec: {draft: {backend: {type: external, external: {}}}}`)
		mustCreate(t.Context(), t, u)
		api := &v1alpha1.Api{}
		if err := kube.Get(t.Context(), client.ObjectKeyFromObject(u), api); err != nil {
			t.Fatal(err)
		}
		if tls := api.Spec.Draft.Backend.External.TLS; tls == nil || !*tls {
			t.Errorf("tls = %v, want true", tls)
		}
	})

	// A false must not be dropped on the way out and then defaulted back to true.
	t.Run("TLS turned off through the Go types", func(t *testing.T) {
		api := &v1alpha1.Api{}
		api.Namespace, api.Name = namespace, "tls-off"
		api.Spec.Draft.Backend = &v1alpha1.Backend{
			Type:     v1alpha1.BackendTypeExternal,
			External: &v1alpha1.ExternalBackend{TLS: new(false)},
		}
		mustCreate(t.Context(), t, api)
		if tls := api.Spec.Draft.Backend.External.TLS; tls == nil || *tls {
			t.Errorf("tls = %v, want false", tls)
		}
	})
}

func TestApiStatus(t *testing.T) {
	ctx := t.Context()
	api := &v1alpha1.Api{}
	api.Namespace, api.Name = namespace, "status"
	mustCreate(ctx, t, api)

	want := v1alpha1.ApiStatus{
		ObservedGeneration: api.Generation,
		State:              v1alpha1.ApiStateError,
		Reason: &v1alpha1.Reason{
			Code:               v1alpha1.ReasonReferenceGrantMissing,
			Message:            "A ReferenceGrant is missing.",
			Field:              "backend.service.namespace",
			ReferenceGrantYAML: "kind: ReferenceGrant\n",
			Conditions: []v1alpha1.ClusterCondition{{
				Kind: "HTTPRoute", Namespace: namespace, Name: "status",
				Type: "ResolvedRefs", Status: "False", Reason: "RefNotPermitted", Message: "not permitted",
			}},
		},
		PreviousAddress: &v1alpha1.Address{
			Gateway:    &v1alpha1.GatewayRef{Namespace: "edge", Name: "public"},
			Host:       "old.example.com",
			PathPrefix: "/",
		},
		Access: []v1alpha1.AccessStatus{
			{ConsumerName: "billing", State: v1alpha1.AccessStateActive},
			{ConsumerName: "gone", State: v1alpha1.AccessStateRemoving},
		},
	}
	api.Status = *want.DeepCopy()
	if err := kube.Status().Update(ctx, api); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(api.Status, want) {
		t.Errorf("status = %+v, want %+v", api.Status, want)
	}
	if api.Generation != want.ObservedGeneration {
		t.Errorf("a status update changed the generation to %d", api.Generation)
	}

	// Accesses take effect without a deploy: the status must be seen as stale.
	api.Spec.Access = []v1alpha1.Access{{ConsumerName: "billing"}}
	if err := kube.Update(ctx, api); err != nil {
		t.Fatal(err)
	}
	if api.Generation == api.Status.ObservedGeneration {
		t.Error("a change of the accesses did not change the generation")
	}

	// Writing the resource leaves the status alone.
	api.Status.State = v1alpha1.ApiStateReady
	if err := kube.Update(ctx, api); err != nil {
		t.Fatal(err)
	}
	if api.Status.State != v1alpha1.ApiStateError {
		t.Errorf("state = %q, want it unchanged", api.Status.State)
	}

	invalid := map[string]struct {
		change func(*v1alpha1.ApiStatus)
		want   string
	}{
		"state":        {func(s *v1alpha1.ApiStatus) { s.State = "off" }, "status.state"},
		"reason code":  {func(s *v1alpha1.ApiStatus) { s.Reason.Code = "oops" }, "status.reason.code"},
		"access state": {func(s *v1alpha1.ApiStatus) { s.Access[0].State = "revoking" }, "status.access[0].state"},
		"access twice": {func(s *v1alpha1.ApiStatus) { s.Access[1].ConsumerName = "billing" }, "Duplicate value"},
	}
	for name, tt := range invalid {
		t.Run(name, func(t *testing.T) {
			changed := api.DeepCopy()
			tt.change(&changed.Status)
			rejected(t, kube.Status().Update(t.Context(), changed), tt.want)
		})
	}
}
