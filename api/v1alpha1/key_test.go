// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package v1alpha1_test

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
)

var hash = "sha256:" + strings.Repeat("0123456789abcdef", 4)

// plainValue looks like a value of a key, which must never be stored.
const plainValue = "vk_Zm9yLXRlc3RzLW9ubHktbm90LWEtcmVhbC1rZXk"

func newKey(name string) *v1alpha1.Key {
	k := &v1alpha1.Key{Spec: v1alpha1.KeySpec{ConsumerName: "billing", Hash: hash, Prefix: "vk_Zm9y"}}
	k.Namespace, k.Name = namespace, name
	return k
}

func TestKeyAccepted(t *testing.T) {
	mustCreate(t.Context(), t, newKey("minimal"))

	full := newKey("full")
	full.Spec.Prefix = strings.Repeat("a", 12)
	// The limit counts characters, not bytes.
	full.Spec.Note = strings.Repeat("è", 200)
	full.Spec.CreatedBy = "oidc:operator@example.com"
	mustCreate(t.Context(), t, full)
}

func TestKeyRejected(t *testing.T) {
	spec := func(consumerName, hash, prefix, more string) string {
		return fmt.Sprintf("spec: {consumerName: %q, hash: %q, prefix: %q%s}", consumerName, hash, prefix, more)
	}
	tests := map[string]struct{ body, want string }{
		"no spec":             {`{}`, "spec"},
		"no consumer":         {fmt.Sprintf("spec: {hash: %q, prefix: vk_a}", hash), "spec.consumerName"},
		"no hash":             {`spec: {consumerName: billing, prefix: vk_a}`, "spec.hash"},
		"no prefix":           {fmt.Sprintf("spec: {consumerName: billing, hash: %q}", hash), "spec.prefix"},
		"consumer name":       {spec("Billing", hash, "vk_a", ""), "spec.consumerName"},
		"value as hash":       {spec("billing", plainValue, "vk_a", ""), "spec.hash"},
		"hash without scheme": {spec("billing", strings.TrimPrefix(hash, "sha256:"), "vk_a", ""), "spec.hash"},
		"short hash":          {spec("billing", hash[:len(hash)-1], "vk_a", ""), "spec.hash"},
		"long hash":           {spec("billing", hash+"0", "vk_a", ""), "spec.hash"},
		"uppercase hash":      {spec("billing", "sha256:"+strings.Repeat("A", 64), "vk_a", ""), "spec.hash"},
		"value as prefix":     {spec("billing", hash, plainValue, ""), "spec.prefix"},
		"long prefix":         {spec("billing", hash, strings.Repeat("a", 13), ""), "spec.prefix"},
		"empty prefix":        {spec("billing", hash, "", ""), "spec.prefix"},
		"prefix with space":   {spec("billing", hash, "vk a", ""), "spec.prefix"},
		"long note":           {spec("billing", hash, "vk_a", ", note: "+strings.Repeat("a", 201)), "spec.note"},
		"plain value field":   {spec("billing", hash, "vk_a", ", value: "+plainValue), "spec.value"},
		"plain key field":     {spec("billing", hash, "vk_a", ", key: "+plainValue), "spec.key"},
		"data":                {spec("billing", hash, "vk_a", "") + "\ndata: {key: " + plainValue + "}", "data"},
	}
	i := 0
	for name, tt := range tests {
		i++
		resource := fmt.Sprintf("rejected-%d", i)
		t.Run(name, func(t *testing.T) {
			rejected(t, create(t.Context(), t, kube, object(t, "Key", resource, tt.body)), tt.want)
		})
	}
}

// Even a client that does not ask for strict validation cannot store a value.
func TestKeyCannotHoldValue(t *testing.T) {
	u := object(t, "Key", "pruned", fmt.Sprintf(
		"spec: {consumerName: billing, hash: %q, prefix: vk_a, value: %s}\nvalue: %s\nstatus: {value: %s}",
		hash, plainValue, plainValue, plainValue))
	if err := create(t.Context(), t, lenient, u); err != nil {
		t.Fatal(err)
	}
	stored := &unstructured.Unstructured{}
	stored.SetGroupVersionKind(v1alpha1.GroupVersion.WithKind("Key"))
	if err := kube.Get(t.Context(), client.ObjectKeyFromObject(u), stored); err != nil {
		t.Fatal(err)
	}
	// The server also records the field managers, which name fields only.
	data, err := stored.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), plainValue) {
		t.Errorf("the value was stored: %s", data)
	}
}

// The fields of a Key are listed here on purpose: a new one must be a decision,
// and no schema may keep fields that it does not name.
func TestKeySchemaIsClosed(t *testing.T) {
	definition := &apiextensionsv1.CustomResourceDefinition{}
	if err := kube.Get(t.Context(), client.ObjectKey{Name: "keys." + v1alpha1.GroupVersion.Group}, definition); err != nil {
		t.Fatal(err)
	}
	root := definition.Spec.Versions[0].Schema.OpenAPIV3Schema
	spec := root.Properties["spec"]
	got := slices.Sorted(maps.Keys(spec.Properties))
	if want := []string{"consumerName", "createdBy", "environment", "expiresAt", "hash", "note", "prefix", "replaces"}; !slices.Equal(got, want) {
		t.Errorf("fields of the spec = %v, want %v", got, want)
	}
	var walk func(path string, s apiextensionsv1.JSONSchemaProps)
	walk = func(path string, s apiextensionsv1.JSONSchemaProps) {
		if s.XPreserveUnknownFields != nil && *s.XPreserveUnknownFields || s.AdditionalProperties != nil {
			t.Errorf("%s keeps fields that the schema does not name", path)
		}
		for name, child := range s.Properties {
			walk(path+"."+name, child)
		}
	}
	walk("key", *root)
}

func TestKeyIsImmutable(t *testing.T) {
	ctx := t.Context()
	bare := newKey("immutable-bare")
	mustCreate(ctx, t, bare)
	full := newKey("immutable-full")
	full.Spec.Note, full.Spec.CreatedBy = "ci", "oidc:operator@example.com"
	mustCreate(ctx, t, full)

	changes := map[string]struct {
		key    *v1alpha1.Key
		change func(*v1alpha1.KeySpec)
	}{
		"consumer":       {bare, func(s *v1alpha1.KeySpec) { s.ConsumerName = "shipping" }},
		"hash":           {bare, func(s *v1alpha1.KeySpec) { s.Hash = "sha256:" + strings.Repeat("f", 64) }},
		"prefix":         {bare, func(s *v1alpha1.KeySpec) { s.Prefix = "vk_other" }},
		"added note":     {bare, func(s *v1alpha1.KeySpec) { s.Note = "new" }},
		"added author":   {bare, func(s *v1alpha1.KeySpec) { s.CreatedBy = "someone" }},
		"changed note":   {full, func(s *v1alpha1.KeySpec) { s.Note = "new" }},
		"removed note":   {full, func(s *v1alpha1.KeySpec) { s.Note = "" }},
		"changed author": {full, func(s *v1alpha1.KeySpec) { s.CreatedBy = "someone" }},
		"removed author": {full, func(s *v1alpha1.KeySpec) { s.CreatedBy = "" }},
		"added origin":   {bare, func(s *v1alpha1.KeySpec) { s.Replaces = "old" }},
	}
	for name, tt := range changes {
		t.Run(name, func(t *testing.T) {
			changed := tt.key.DeepCopy()
			tt.change(&changed.Spec)
			rejected(t, kube.Update(t.Context(), changed), "a key cannot be changed")
		})
	}

	// The controller still has to manage metadata and status.
	full.Labels = map[string]string{"app.kubernetes.io/managed-by": "varco"}
	full.Finalizers = []string{v1alpha1.GroupVersion.Group + "/test"}
	if err := kube.Update(ctx, full); err != nil {
		t.Fatal(err)
	}
	full.Finalizers = nil
	if err := kube.Update(ctx, full); err != nil {
		t.Fatal(err)
	}
}

func TestKeyStatus(t *testing.T) {
	ctx := t.Context()
	key := newKey("status")
	mustCreate(ctx, t, key)

	for _, state := range []v1alpha1.KeyState{
		v1alpha1.KeyStateWaiting, v1alpha1.KeyStateActive, v1alpha1.KeyStateError, v1alpha1.KeyStateRevoking,
	} {
		key.Status = v1alpha1.KeyStatus{
			State:  state,
			Reason: &v1alpha1.Reason{Code: v1alpha1.ReasonNoDeployedAPI, Message: "No deployed API."},
		}
		if err := kube.Status().Update(ctx, key); err != nil {
			t.Fatalf("state %q: %v", state, err)
		}
	}

	key.Status.State = "removing"
	rejected(t, kube.Status().Update(ctx, key), "status.state")
	key.Status.State = v1alpha1.KeyStateError
	key.Status.Reason.Message = ""
	rejected(t, kube.Status().Update(ctx, key), "status.reason.message")
}

// The expiry of a Key is a promise to whoever trusts it: it can only come
// sooner, whoever writes.
func TestKeyExpiryOnlyComesSooner(t *testing.T) {
	at := func(days int) *metav1.Time {
		return new(metav1.NewTime(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, days)))
	}
	k := newKey("expiring")
	k.Spec.Replaces = "older"
	mustCreate(t.Context(), t, k)
	for _, step := range []struct {
		name string
		to   *metav1.Time
		ok   bool
	}{
		{"added", at(90), true}, {"the same", at(90), true}, {"later", at(91), false},
		{"taken away", nil, false}, {"sooner", at(30), true}, {"back", at(90), false},
	} {
		changed := k.DeepCopy()
		changed.Spec.ExpiresAt = step.to
		err := kube.Update(t.Context(), changed)
		if !step.ok {
			rejected(t, err, "can only be brought forward")
			continue
		}
		if err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		k = changed
	}
}
