// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package v1alpha1_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
)

// The resources must be able to represent what the contract says, with the same
// words. These tests fail when one of the two changes alone.

func contractSchema(t *testing.T) func(name string, path ...string) *openapi3.Schema {
	t.Helper()
	doc, err := openapi3.NewLoader().LoadFromFile("../openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	return func(name string, path ...string) *openapi3.Schema {
		t.Helper()
		ref, ok := doc.Components.Schemas[name]
		if !ok {
			t.Fatalf("the contract has no schema %s", name)
		}
		s := ref.Value
		for _, property := range path {
			child, ok := s.Properties[property]
			if !ok {
				t.Fatalf("the contract has no property %s in %s", property, name)
			}
			s = child.Value
		}
		return s
	}
}

func resourceSchema(t *testing.T) func(plural string, path ...string) apiextensionsv1.JSONSchemaProps {
	t.Helper()
	return func(plural string, path ...string) apiextensionsv1.JSONSchemaProps {
		t.Helper()
		definition := &apiextensionsv1.CustomResourceDefinition{}
		if err := kube.Get(t.Context(), client.ObjectKey{Name: plural + ".varcogateway.dev"}, definition); err != nil {
			t.Fatal(err)
		}
		s := *definition.Spec.Versions[0].Schema.OpenAPIV3Schema
		for _, property := range path {
			if property == "[]" {
				s = *s.Items.Schema
				continue
			}
			child, ok := s.Properties[property]
			if !ok {
				t.Fatalf("%s has no property %s in %v", plural, property, path)
			}
			s = child
		}
		return s
	}
}

func contractEnum(s *openapi3.Schema) []string {
	var out []string
	for _, v := range s.Enum {
		out = append(out, fmt.Sprint(v))
	}
	slices.Sort(out)
	return out
}

func resourceEnum(t *testing.T, s apiextensionsv1.JSONSchemaProps) []string {
	t.Helper()
	var out []string
	for _, v := range s.Enum {
		var value string
		if err := json.Unmarshal(v.Raw, &value); err != nil {
			t.Fatal(err)
		}
		out = append(out, value)
	}
	slices.Sort(out)
	return out
}

func TestContractEnums(t *testing.T) {
	contract, resource := contractSchema(t), resourceSchema(t)
	tests := map[string]struct {
		contract *openapi3.Schema
		resource apiextensionsv1.JSONSchemaProps
	}{
		"protection":    {contract("Protection"), resource("apis", "spec", "draft", "protection")},
		"backend type":  {contract("Backend", "type"), resource("apis", "spec", "draft", "backend", "type")},
		"limit unit":    {contract("RateLimitUnit"), resource("apis", "spec", "draft", "rateLimit", "unit")},
		"CORS methods":  {contract("Cors", "allowedMethods").Items.Value, *resource("apis", "spec", "draft", "cors", "allowedMethods").Items.Schema},
		"API state":     {contract("ApiStatus"), resource("apis", "status", "state")},
		"access state":  {contract("AccessStatus"), resource("apis", "status", "access", "[]", "state")},
		"key state":     {contract("Key", "status"), resource("keys", "status", "state")},
		"API reason":    {contract("ReasonCode"), resource("apis", "status", "reason", "code")},
		"access reason": {contract("ReasonCode"), resource("apis", "status", "access", "[]", "reason", "code")},
		"key reason":    {contract("ReasonCode"), resource("keys", "status", "reason", "code")},
		"request state": {contract("RequestState"), resource("accessrequests", "status", "state")},
		"request reason": {
			contract("ReasonCode"), resource("accessrequests", "status", "reason", "code"),
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			want, got := contractEnum(tt.contract), resourceEnum(t, tt.resource)
			if name == "API state" {
				// The contract has no status for an API that exposes nothing.
				got = slices.DeleteFunc(got, func(s string) bool { return !v1alpha1.ApiState(s).Exposes() })
			}
			if len(want) == 0 || !slices.Equal(got, want) {
				t.Errorf("resource allows %v, contract %v", got, want)
			}
		})
	}
}

func TestContractFields(t *testing.T) {
	contract, resource := contractSchema(t), resourceSchema(t)
	tests := map[string]struct {
		contract *openapi3.Schema
		resource apiextensionsv1.JSONSchemaProps
	}{
		"exposure":          {contract("ApiSpec"), resource("apis", "spec", "draft")},
		"deployed exposure": {contract("ApiSpec"), resource("apis", "spec", "deployed")},
		"address":           {contract("Address"), resource("apis", "spec", "draft", "address")},
		"previous address":  {contract("Address"), resource("apis", "status", "previousAddress")},
		"gateway":           {contract("GatewayRef"), resource("apis", "spec", "draft", "address", "gateway")},
		"backend":           {contract("Backend"), resource("apis", "spec", "draft", "backend")},
		"service":           {contract("Backend", "service"), resource("apis", "spec", "draft", "backend", "service")},
		"external":          {contract("Backend", "external"), resource("apis", "spec", "draft", "backend", "external")},
		"rate limit":        {contract("RateLimit"), resource("apis", "spec", "draft", "rateLimit")},
		"CORS":              {contract("Cors"), resource("apis", "spec", "draft", "cors")},
		"reason":            {contract("Reason"), resource("apis", "status", "reason")},
		"cluster condition": {contract("ClusterCondition"), resource("apis", "status", "reason", "conditions", "[]")},
		"request reason":    {contract("Reason"), resource("accessrequests", "status", "reason")},
		"request condition": {contract("ClusterCondition"), resource("accessrequests", "status", "reason", "conditions", "[]")},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			want := slices.Sorted(maps.Keys(tt.contract.Properties))
			got := slices.Sorted(maps.Keys(tt.resource.Properties))
			if !slices.Equal(got, want) {
				t.Errorf("resource has %v, contract %v", got, want)
			}
		})
	}
}

func TestContractLimits(t *testing.T) {
	contract, resource := contractSchema(t), resourceSchema(t)

	note := resource("keys", "spec", "note").MaxLength
	// The note is declared in the request of createKey.
	if note == nil || *note != 200 {
		t.Errorf("maxLength of the note = %v, want 200", note)
	}

	name := contract("Name")
	for _, s := range []apiextensionsv1.JSONSchemaProps{
		resource("apis", "spec", "access", "[]", "consumerName"),
		resource("keys", "spec", "consumerName"),
	} {
		if s.Pattern != name.Pattern || s.MaxLength == nil || name.MaxLength == nil || uint64(*s.MaxLength) != *name.MaxLength { //nolint:gosec // small and positive
			t.Errorf("consumer name: pattern %q and maxLength %v differ from the contract", s.Pattern, s.MaxLength)
		}
	}

	port := contract("Port")
	for _, backend := range []string{"service", "external"} {
		s := resource("apis", "spec", "draft", "backend", backend, "port")
		if s.Minimum == nil || s.Maximum == nil || *s.Minimum != *port.Min || *s.Maximum != *port.Max {
			t.Errorf("%s port: limits differ from the contract", backend)
		}
	}
}

// What a request or a Consumer may hold is limited alike in the contract and in
// the resources.
func TestContractLimitsOfRequests(t *testing.T) {
	contract, resource := contractSchema(t), resourceSchema(t)

	// The reason of the requester and that of who decides.
	for name, tt := range map[string]struct {
		contract *openapi3.Schema
		resource apiextensionsv1.JSONSchemaProps
	}{
		"request":          {contract("CreateRequest", "reason"), resource("accessrequests", "spec", "reason")},
		"request as read":  {contract("AccessRequest", "reason"), resource("accessrequests", "spec", "reason")},
		"decision":         {contract("DecisionRequest", "reason"), resource("accessrequests", "spec", "decision", "reason")},
		"decision as read": {contract("AccessRequest", "decisionReason"), resource("accessrequests", "spec", "decision", "reason")},
	} {
		if tt.resource.MaxLength == nil || tt.contract.MaxLength == nil || uint64(*tt.resource.MaxLength) != *tt.contract.MaxLength { //nolint:gosec // small and positive
			t.Errorf("%s reason: maxLength %v, contract %v", name, tt.resource.MaxLength, tt.contract.MaxLength)
		}
	}

	// The application is the name of a Consumer, as is the API.
	name := contract("Name")
	for _, s := range []apiextensionsv1.JSONSchemaProps{
		resource("accessrequests", "spec", "apiName"),
		resource("accessrequests", "spec", "application"),
	} {
		if s.Pattern != name.Pattern || s.MaxLength == nil || name.MaxLength == nil || uint64(*s.MaxLength) != *name.MaxLength { //nolint:gosec // small and positive
			t.Errorf("name: pattern %q and maxLength %v differ from the contract", s.Pattern, s.MaxLength)
		}
	}

	// The owner and the Key limit of a Consumer.
	owner := resource("consumers", "spec", "owner")
	for _, c := range []*openapi3.Schema{contract("ConsumerUpdate", "owner")} {
		if owner.MaxLength == nil || c.MaxLength == nil || uint64(*owner.MaxLength) != *c.MaxLength || owner.MinLength == nil || int64(c.MinLength) != *owner.MinLength { //nolint:gosec // small and positive
			t.Errorf("owner: length %v..%v differs from the contract", owner.MinLength, owner.MaxLength)
		}
	}
	maxKeys := resource("consumers", "spec", "maxKeys")
	for _, c := range []*openapi3.Schema{contract("ConsumerUpdate", "maxKeys"), contract("Consumer", "maxKeys")} {
		if maxKeys.Minimum == nil || c.Min == nil || *maxKeys.Minimum != *c.Min {
			t.Errorf("maxKeys: minimum %v differs from the contract", maxKeys.Minimum)
		}
	}
}

// The Consumer of the contract shows what its resource records.
func TestContractConsumerFields(t *testing.T) {
	contract, resource := contractSchema(t), resourceSchema(t)
	for _, property := range slices.Sorted(maps.Keys(resource("consumers", "spec").Properties)) {
		if _, ok := contract("Consumer").Properties[property]; !ok {
			t.Errorf("the contract has no property %s in Consumer, which the resource records", property)
		}
	}
}
