// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/history"
)

func (c *crowd) applications(user string) []Application {
	c.t.Helper()
	var out struct{ Items []Application }
	rec := c.serve(user, "GET", "/me/applications", "", http.StatusOK, &out)
	if !strings.Contains(rec.Body.String(), `"items":[`) {
		c.t.Fatalf("items is not a list: %s", rec.Body)
	}
	return out.Items
}

func applicationNames(items []Application) []string {
	out := []string{}
	for _, a := range items {
		out = append(out, a.Name)
	}
	return out
}

func TestMyApplications(t *testing.T) {
	c := newCrowd(t, func(o *Options) { o.DefaultKeyLimit = 7 })
	web := c.consumer("web-shop", email("dana"))
	limit := int32(8)
	web.Spec.MaxKeys = &limit
	if err := c.kube.Update(t.Context(), web); err != nil {
		t.Fatal(err)
	}
	c.consumer("batch", email("dana"))
	c.consumer("erin-app", email("erin"))
	c.consumer("ops-app", "")
	going := c.consumer("going", email("dana"))
	going.SetFinalizers([]string{"example.com/hold"})
	if err := c.kube.Update(t.Context(), going); err != nil {
		t.Fatal(err)
	}
	if err := c.kube.Delete(t.Context(), going); err != nil {
		t.Fatal(err)
	}

	// Accesses: one the person sees, one that she does not, a draft.
	for _, name := range []string{"orders", "billing", "sketch"} {
		api := c.resource(name)
		api.Spec.Access = []v1alpha1.Access{{ConsumerName: "web-shop"}}
		if err := c.kube.Update(t.Context(), api); err != nil {
			t.Fatal(err)
		}
	}
	// Keys, made as the Operators do: one revoked for good, one being revoked.
	var live, revoking, revoked KeyCreated
	c.serve("olga", "POST", "/consumers/web-shop/keys", `{"note":"ci"}`, http.StatusCreated, &live)
	c.serve("olga", "POST", "/consumers/web-shop/keys", `{}`, http.StatusCreated, &revoking)
	c.serve("olga", "POST", "/consumers/web-shop/keys", `{}`, http.StatusCreated, &revoked)
	var k v1alpha1.Key
	if err := c.kube.Get(t.Context(), client.ObjectKey{Namespace: c.namespace, Name: revoking.Key.Id}, &k); err != nil {
		t.Fatal(err)
	}
	k.SetFinalizers([]string{"example.com/hold"})
	if err := c.kube.Update(t.Context(), &k); err != nil {
		t.Fatal(err)
	}
	c.serve("olga", "DELETE", "/consumers/web-shop/keys/"+revoking.Key.Id, "", http.StatusAccepted, nil)
	c.serve("olga", "DELETE", "/consumers/web-shop/keys/"+revoked.Key.Id, "", http.StatusAccepted, nil)

	got := c.applications("dana")
	if names := applicationNames(got); !slices.Equal(names, []string{"batch", "web-shop"}) {
		t.Fatalf("applications = %v", names)
	}
	batch, web2 := got[0], got[1]
	if batch.KeyLimit != 7 || batch.KeyCount != 0 || batch.Keys == nil || len(batch.Keys) != 0 || batch.Accesses == nil || len(batch.Accesses) != 0 {
		t.Errorf("batch = %+v", batch)
	}
	// The limit of the Consumer, and the Keys that count: not the one being revoked.
	if web2.KeyLimit != 8 || web2.KeyCount != 1 || len(web2.Keys) != 2 {
		t.Errorf("web-shop = %+v", web2)
	}
	status := map[string]KeyStatus{}
	for _, key := range web2.Keys {
		status[key.Id] = key.Status
	}
	if status[revoking.Key.Id] != KeyStatusRevoking || status[live.Key.Id] == KeyStatusRevoking || len(status) != 2 {
		t.Errorf("keys = %+v", web2.Keys)
	}
	// What the person has stays, whether or not she sees the API; a draft is not for her.
	names := []string{}
	for _, a := range web2.Accesses {
		names = append(names, a.ApiName)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"billing", "orders"}) {
		t.Errorf("accesses = %v", names)
	}

	// No value, no hash, nothing of who made it.
	body := c.serve("dana", "GET", "/me/applications", "", http.StatusOK, nil).Body.String()
	for _, secret := range []string{live.Value, revoking.Value, "sha256", "hash", "createdBy", "vk_" + "[redacted]"} {
		if strings.Contains(body, secret) {
			t.Errorf("the answer shows %q: %s", secret, body)
		}
	}
	if !strings.Contains(body, live.Key.Prefix) {
		t.Errorf("no prefix: %s", body)
	}

	// Each person has their own; an Operator owns none; nobody else sees them.
	if names := applicationNames(c.applications("erin")); !slices.Equal(names, []string{"erin-app"}) {
		t.Errorf("erin = %v", names)
	}
	if got := c.applications("olga"); len(got) != 0 {
		t.Errorf("olga = %+v", got)
	}
	c.refused("zed", "GET", "/me/applications", "", http.StatusForbidden, ProblemCodeForbidden)
}

// The identity is the one of the login: an owner written with another email owns
// nothing the person sees.
func TestMyApplicationsAreLinkedToTheIdentity(t *testing.T) {
	c := newCrowd(t)
	c.consumer("old-email", "oidc:dana@old.example.com")
	c.consumer("other-prefix", "corp:dana@example.com")
	if got := c.applications("dana"); len(got) != 0 {
		t.Errorf("applications = %+v", got)
	}
}

func TestUpdateConsumer(t *testing.T) {
	c := newCrowd(t)
	c.consumer("shop", "")
	patch := func(body string) Consumer {
		t.Helper()
		var out Consumer
		c.serve("olga", "PATCH", "/consumers/shop", body, http.StatusOK, &out)
		return out
	}
	stored := func() v1alpha1.ConsumerSpec {
		t.Helper()
		var got v1alpha1.Consumer
		if err := c.kube.Get(t.Context(), client.ObjectKey{Namespace: c.namespace, Name: "shop"}, &got); err != nil {
			t.Fatal(err)
		}
		if got.Annotations[history.AnnotationLastAuthor] != email("olga") {
			t.Errorf("author = %q", got.Annotations[history.AnnotationLastAuthor])
		}
		return got.Spec
	}

	out := patch(`{"owner":"oidc:dana@example.com","maxKeys":8}`)
	if out.Owner == nil || *out.Owner != email("dana") || out.MaxKeys == nil || *out.MaxKeys != 8 {
		t.Errorf("out = %+v", out)
	}
	if s := stored(); s.Owner != email("dana") || s.MaxKeys == nil || *s.MaxKeys != 8 {
		t.Errorf("stored = %+v", s)
	}
	// She now owns it.
	if names := applicationNames(c.applications("dana")); !slices.Equal(names, []string{"shop"}) {
		t.Errorf("applications = %v", names)
	}
	// What is not sent does not change.
	if out := patch(`{}`); out.Owner == nil || out.MaxKeys == nil {
		t.Errorf("empty patch = %+v", out)
	}
	if out := patch(`{"owner":"oidc:erin@example.com"}`); *out.Owner != email("erin") || out.MaxKeys == nil || *out.MaxKeys != 8 {
		t.Errorf("owner only = %+v", out)
	}
	if out := patch(`{"maxKeys":3}`); *out.Owner != email("erin") || *out.MaxKeys != 3 {
		t.Errorf("limit only = %+v", out)
	}
	// null takes the value away; a value that was not there is not an error.
	if out := patch(`{"maxKeys":null}`); out.MaxKeys != nil || out.Owner == nil {
		t.Errorf("maxKeys null = %+v", out)
	}
	if s := stored(); s.MaxKeys != nil || s.Owner != email("erin") {
		t.Errorf("stored = %+v", s)
	}
	if out := patch(`{"owner":null,"maxKeys":null}`); out.Owner != nil || out.MaxKeys != nil {
		t.Errorf("both null = %+v", out)
	}
	if s := stored(); s.Owner != "" || s.MaxKeys != nil {
		t.Errorf("stored = %+v", s)
	}
	// The consumer, as everybody reads it, tells them too.
	var got Consumer
	c.serve("olga", "GET", "/consumers/shop", "", http.StatusOK, &got)
	if got.Owner != nil || got.MaxKeys != nil {
		t.Errorf("consumer = %+v", got)
	}

	if entries := entries(t, c.db); !slices.Contains(entries, email("olga")+" consumer.update consumer name=shop related= success") {
		t.Errorf("history = %q", entries)
	}
}

func TestUpdateConsumerRefusals(t *testing.T) {
	c := newCrowd(t)
	c.consumer("shop", "")
	// Operators only: who updates consumers.
	for _, user := range []string{"dana", "nora", "zed"} {
		c.refused(user, "PATCH", "/consumers/shop", `{"maxKeys":3}`, http.StatusForbidden, ProblemCodeForbidden)
	}
	c.refused("olga", "PATCH", "/consumers/nothing", `{"maxKeys":3}`, http.StatusNotFound, ProblemCodeNotFound)
	for name, body := range map[string]string{
		"limit zero":     `{"maxKeys":0}`,
		"limit negative": `{"maxKeys":-1}`,
		"limit text":     `{"maxKeys":"many"}`,
		"limit decimal":  `{"maxKeys":1.5}`,
		"owner empty":    `{"owner":""}`,
		"owner number":   `{"owner":5}`,
		"owner too long": `{"owner":"` + strings.Repeat("a", 1025) + `"}`,
		"not an object":  `[]`,
		"huge limit":     `{"maxKeys":99999999999}`,
	} {
		t.Run(name, func(*testing.T) {
			c.refused("olga", "PATCH", "/consumers/shop", body, http.StatusUnprocessableEntity, ProblemCodeValidationFailed)
		})
	}
	// Nothing was written.
	var got v1alpha1.Consumer
	if err := c.kube.Get(t.Context(), client.ObjectKey{Namespace: c.namespace, Name: "shop"}, &got); err != nil ||
		got.Spec.Owner != "" || got.Spec.MaxKeys != nil {
		t.Errorf("consumer = %+v, %v", got.Spec, err)
	}
	// One that is being deleted is not changed.
	going := c.consumer("going", "")
	going.SetFinalizers([]string{"example.com/hold"})
	if err := c.kube.Update(t.Context(), going); err != nil {
		t.Fatal(err)
	}
	if err := c.kube.Delete(t.Context(), going); err != nil {
		t.Fatal(err)
	}
	c.refused("olga", "PATCH", "/consumers/going", `{"maxKeys":3}`, http.StatusConflict, ProblemCodeResourceDeleting)
}

// The panel never creates a Consumer for an approval, and the Operators' own
// Consumers carry no owner.
func TestConsumersCreatedByOperatorsHaveNoOwner(t *testing.T) {
	c := newCrowd(t)
	var out Consumer
	c.serve("olga", "POST", "/consumers", `{"name":"shop"}`, http.StatusCreated, &out)
	if out.Owner != nil || out.MaxKeys != nil {
		t.Errorf("consumer = %+v", out)
	}
	var stored v1alpha1.Consumer
	if err := c.kube.Get(t.Context(), client.ObjectKey{Namespace: c.namespace, Name: "shop"}, &stored); err != nil {
		t.Fatal(err)
	}
	if stored.Spec.Owner != "" || stored.Spec.MaxKeys != nil {
		t.Errorf("spec = %+v", stored.Spec)
	}
}
