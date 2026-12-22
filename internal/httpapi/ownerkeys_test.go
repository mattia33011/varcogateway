// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
)

// shop is a Consumer of dana, with an Access to the orders, which she sees.
func (c *crowd) shop(name string) {
	c.t.Helper()
	c.consumer(name, email("dana"))
	c.accessTo("orders", name)
}

func (c *crowd) accessTo(api, consumer string) {
	c.t.Helper()
	a := c.resource(api)
	a.Spec.Access = append(a.Spec.Access, v1alpha1.Access{ConsumerName: v1alpha1.ConsumerName(consumer)})
	if err := c.kube.Update(c.t.Context(), a); err != nil {
		c.t.Fatal(err)
	}
}

// makeKey creates a Key as a person and returns what the answer shows.
func (c *crowd) makeKey(user, consumer string) KeyCreated {
	c.t.Helper()
	var out KeyCreated
	rec := c.serve(user, "POST", "/consumers/"+consumer+"/keys", `{"note":"ci"}`, http.StatusCreated, &out)
	if rec.Header().Get("Cache-Control") != "no-store" {
		c.t.Errorf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
	return out
}

// holdKey keeps a Key in the cluster when it is revoked, as the controller
// does until the gateway stops accepting it.
func (c *crowd) holdKey(id string) {
	c.t.Helper()
	var k v1alpha1.Key
	if err := c.kube.Get(c.t.Context(), client.ObjectKey{Namespace: c.namespace, Name: id}, &k); err != nil {
		c.t.Fatal(err)
	}
	c.hold(&k)
}

func (c *crowd) limit(consumer string, maxKeys *int32) {
	c.t.Helper()
	var got v1alpha1.Consumer
	if err := c.kube.Get(c.t.Context(), client.ObjectKey{Namespace: c.namespace, Name: consumer}, &got); err != nil {
		c.t.Fatal(err)
	}
	got.Spec.MaxKeys = maxKeys
	if err := c.kube.Update(c.t.Context(), &got); err != nil {
		c.t.Fatal(err)
	}
}

func TestOwnerMakesAndRevokesKeys(t *testing.T) {
	c := newCrowd(t)
	c.shop("web-shop")

	first := c.makeKey("dana", "web-shop")
	if first.ConsumerName != "web-shop" || !keyShape.MatchString(first.Value) || first.Key.Prefix != first.Value[:8] ||
		first.Key.CreatedBy == nil || *first.Key.CreatedBy != email("dana") {
		t.Fatalf("created = %+v", first)
	}
	second := c.makeKey("dana", "web-shop")
	if second.Value == first.Value {
		t.Error("two keys with the same value")
	}

	// She lists them: prefix, state, date; never the value nor the hash.
	body := c.serve("dana", "GET", "/me/applications", "", http.StatusOK, nil).Body.String()
	for _, secret := range []string{first.Value, second.Value, "sha256", "hash"} {
		if strings.Contains(body, secret) {
			t.Errorf("the list shows %q: %s", secret, body)
		}
	}
	got := c.applications("dana")
	if len(got) != 1 || got[0].KeyCount != 2 || len(got[0].Keys) != 2 || !strings.Contains(body, first.Key.Prefix) {
		t.Fatalf("applications = %+v", got)
	}

	// She revokes: the Key is asked to go, and the controller finishes it.
	c.holdKey(first.Key.Id)
	c.serve("dana", "DELETE", "/consumers/web-shop/keys/"+first.Key.Id, "", http.StatusAccepted, nil)
	c.serve("dana", "DELETE", "/consumers/web-shop/keys/"+first.Key.Id, "", http.StatusAccepted, nil)
	var k v1alpha1.Key
	if err := c.kube.Get(t.Context(), client.ObjectKey{Namespace: c.namespace, Name: first.Key.Id}, &k); err != nil || k.DeletionTimestamp.IsZero() {
		t.Errorf("key = %+v, %v", k.ObjectMeta, err)
	}
	if got := c.applications("dana"); got[0].KeyCount != 1 || len(got[0].Keys) != 2 {
		t.Errorf("applications = %+v", got)
	}
	c.serve("dana", "DELETE", "/consumers/web-shop/keys/"+second.Key.Id, "", http.StatusAccepted, nil)
	if c.exists(&v1alpha1.Key{}, second.Key.Id) {
		t.Error("the revoked key is still there")
	}

	// The history names her, and holds no value.
	log := entries(t, c.db)
	for _, want := range []string{
		email("dana") + " key.create key name=" + first.Key.Id + " related=web-shop success",
		email("dana") + " key.revoke key name=" + first.Key.Id + " related=web-shop success",
		email("dana") + " key.revoke key name=" + second.Key.Id + " related=web-shop success",
	} {
		if !slices.Contains(log, want) {
			t.Errorf("history lacks %q: %q", want, log)
		}
	}
	for _, line := range log {
		if strings.Contains(line, first.Value) || strings.Contains(line, second.Value) {
			t.Errorf("history shows a value: %q", line)
		}
	}
}

func TestKeyLimit(t *testing.T) {
	c := newCrowd(t, func(o *Options) { o.DefaultKeyLimit = 2 })
	c.shop("web-shop")
	create := func(want int) KeyCreated {
		t.Helper()
		if want == http.StatusCreated {
			return c.makeKey("dana", "web-shop")
		}
		c.refused("dana", "POST", "/consumers/web-shop/keys", `{}`, want, ProblemCodeKeyLimitReached)
		return KeyCreated{}
	}

	// The default of the configuration, until the Consumer sets its own.
	a, b := create(http.StatusCreated), create(http.StatusCreated)
	create(http.StatusConflict)
	if got := c.applications("dana")[0]; got.KeyLimit != 2 || got.KeyCount != 2 {
		t.Errorf("application = %+v", got)
	}

	// A Key being revoked does not count: the new one is made before the old
	// one is gone.
	c.holdKey(a.Key.Id)
	c.serve("dana", "DELETE", "/consumers/web-shop/keys/"+a.Key.Id, "", http.StatusAccepted, nil)
	third := create(http.StatusCreated)
	create(http.StatusConflict)

	// A revoked one does not count either.
	c.serve("dana", "DELETE", "/consumers/web-shop/keys/"+b.Key.Id, "", http.StatusAccepted, nil)
	fourth := create(http.StatusCreated)
	create(http.StatusConflict)

	// An Operator raises it for this Consumer alone; the Consumer's limit wins
	// over the default.
	c.serve("olga", "PATCH", "/consumers/web-shop", `{"maxKeys":3}`, http.StatusOK, nil)
	create(http.StatusCreated)
	create(http.StatusConflict)

	// Lowered below what is held: nothing is revoked, nothing new is made, until
	// enough are revoked.
	c.serve("olga", "PATCH", "/consumers/web-shop", `{"maxKeys":1}`, http.StatusOK, nil)
	create(http.StatusConflict)
	c.serve("dana", "DELETE", "/consumers/web-shop/keys/"+third.Key.Id, "", http.StatusAccepted, nil)
	c.serve("dana", "DELETE", "/consumers/web-shop/keys/"+fourth.Key.Id, "", http.StatusAccepted, nil)
	create(http.StatusConflict)
	var list struct{ Items []Consumer }
	c.serve("olga", "GET", "/consumers", "", http.StatusOK, &list)
	for _, k := range list.Items[0].Keys {
		if k.Status != KeyStatusRevoking {
			c.serve("olga", "DELETE", "/consumers/web-shop/keys/"+k.Id, "", http.StatusAccepted, nil)
		}
	}
	create(http.StatusCreated)

	// Back to the default.
	c.serve("olga", "PATCH", "/consumers/web-shop", `{"maxKeys":null}`, http.StatusOK, nil)
	create(http.StatusCreated)
	create(http.StatusConflict)
}

// Counting and creating are one step: of many at the limit, the ones that fit
// succeed and the others are refused.
func TestKeyLimitHoldsForConcurrentCreations(t *testing.T) {
	c := newCrowd(t)
	c.shop("web-shop")
	c.limit("web-shop", new(int32(3)))
	c.makeKey("dana", "web-shop")

	const attempts = 12
	codes := make([]int, attempts)
	var wg sync.WaitGroup
	for i := range attempts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := httptest.NewRecorder()
			req := request("POST", BasePath+"/consumers/web-shop/keys", `{}`)
			req.Header.Set("X-User", "dana")
			c.handler.ServeHTTP(rec, req)
			codes[i] = rec.Code
		}()
	}
	wg.Wait()
	created, refused := 0, 0
	for _, code := range codes {
		switch code {
		case http.StatusCreated:
			created++
		case http.StatusConflict:
			refused++
		default:
			t.Errorf("status %d", code)
		}
	}
	if created != 2 || refused != attempts-2 {
		t.Errorf("created %d, refused %d, want 2 and %d", created, refused, attempts-2)
	}
	if got := c.applications("dana")[0]; got.KeyCount != 3 {
		t.Errorf("keys = %d", got.KeyCount)
	}
}

func TestOwnerKeysAreRefusedToOthers(t *testing.T) {
	c := newCrowd(t)
	c.shop("web-shop")
	c.consumer("ops-app", "")
	c.consumer("erin-app", email("erin"))
	c.accessTo("orders", "erin-app")
	mine := c.makeKey("dana", "web-shop")
	ops := c.makeKey("olga", "ops-app")
	hers := c.makeKey("erin", "erin-app")

	// Another Developer, a Consumer with no owner, one that does not exist: the
	// same answer, so that nothing says which exist.
	for _, user := range []string{"erin", "dana"} {
		for _, name := range []string{"web-shop", "ops-app", "nothing"} {
			if user == "dana" && name == "web-shop" {
				continue
			}
			c.refused(user, "POST", "/consumers/"+name+"/keys", `{}`, http.StatusForbidden, ProblemCodeNotOwner)
			c.refused(user, "DELETE", "/consumers/"+name+"/keys/"+mine.Key.Id, "", http.StatusForbidden, ProblemCodeNotOwner)
		}
	}
	// A Key of another Consumer is not found under one's own.
	c.refused("dana", "DELETE", "/consumers/web-shop/keys/"+hers.Key.Id, "", http.StatusNotFound, ProblemCodeNotFound)
	c.refused("dana", "DELETE", "/consumers/web-shop/keys/"+ops.Key.Id, "", http.StatusNotFound, ProblemCodeNotFound)
	c.refused("dana", "DELETE", "/consumers/web-shop/keys/nothing", "", http.StatusNotFound, ProblemCodeNotFound)

	// Operators who cannot create or revoke Keys, and who sees nothing.
	c.refused("nora", "POST", "/consumers/web-shop/keys", `{}`, http.StatusForbidden, ProblemCodeForbidden)
	c.refused("nora", "DELETE", "/consumers/web-shop/keys/"+mine.Key.Id, "", http.StatusForbidden, ProblemCodeForbidden)
	c.refused("zed", "POST", "/consumers/web-shop/keys", `{}`, http.StatusForbidden, ProblemCodeForbidden)
	c.refused("zed", "DELETE", "/consumers/web-shop/keys/"+mine.Key.Id, "", http.StatusForbidden, ProblemCodeForbidden)

	// Nothing changed.
	for _, id := range []string{mine.Key.Id, ops.Key.Id, hers.Key.Id} {
		if !c.exists(&v1alpha1.Key{}, id) {
			t.Errorf("the key %s is gone", id)
		}
	}
	var list v1alpha1.KeyList
	if err := c.kube.List(t.Context(), &list, client.InNamespace(c.namespace)); err != nil || len(list.Items) != 3 {
		t.Errorf("keys = %d, %v", len(list.Items), err)
	}
}

// The owner needs an Access to an API that they see now.
func TestOwnerNeedsAnAccessThatTheySee(t *testing.T) {
	c := newCrowd(t)
	c.consumer("lonely", email("dana"))
	c.refused("dana", "POST", "/consumers/lonely/keys", `{}`, http.StatusForbidden, ProblemCodeForbidden)

	// An Access to an API she does not see, or to one that is not deployed.
	c.accessTo("billing", "lonely")
	c.refused("dana", "POST", "/consumers/lonely/keys", `{}`, http.StatusForbidden, ProblemCodeForbidden)
	c.accessTo("sketch", "lonely")
	c.see("dana", "sketch")
	c.refused("dana", "POST", "/consumers/lonely/keys", `{}`, http.StatusForbidden, ProblemCodeForbidden)
	var k v1alpha1.KeyList
	if err := c.kube.List(t.Context(), &k, client.InNamespace(c.namespace)); err != nil || len(k.Items) != 0 {
		t.Fatalf("keys = %d, %v", len(k.Items), err)
	}

	// Once she sees one that it has Access to.
	c.see("dana", "billing")
	made := c.makeKey("dana", "lonely")

	// Losing it takes the creation, and not what she has: she revokes her Key.
	c.people["dana"] = grants("get apis/orders")
	c.refused("dana", "POST", "/consumers/lonely/keys", `{}`, http.StatusForbidden, ProblemCodeForbidden)
	c.serve("dana", "DELETE", "/consumers/lonely/keys/"+made.Key.Id, "", http.StatusAccepted, nil)

	// Not at all, and she is out of the panel.
	c.blind("dana")
	c.refused("dana", "POST", "/consumers/lonely/keys", `{}`, http.StatusForbidden, ProblemCodeForbidden)
}

func TestOwnerCannotMakeKeysForAConsumerBeingDeleted(t *testing.T) {
	c := newCrowd(t)
	c.shop("going")
	var going v1alpha1.Consumer
	c.exists(&going, "going")
	c.hold(&going)
	if err := c.kube.Delete(t.Context(), &going); err != nil {
		t.Fatal(err)
	}
	c.refused("dana", "POST", "/consumers/going/keys", `{}`, http.StatusConflict, ProblemCodeResourceDeleting)
}

// What Operators do does not change, but for the limit of a Consumer that has an
// owner, which holds for whoever makes the Key.
func TestOperatorsKeepMakingAndRevokingKeys(t *testing.T) {
	c := newCrowd(t, func(o *Options) { o.DefaultKeyLimit = 2 })
	c.consumer("ops-app", "")
	for range 4 {
		c.makeKey("olga", "ops-app")
	}
	c.refused("olga", "POST", "/consumers/nothing/keys", `{}`, http.StatusNotFound, ProblemCodeNotFound)

	c.shop("web-shop")
	c.makeKey("olga", "web-shop")
	c.makeKey("dana", "web-shop")
	c.refused("olga", "POST", "/consumers/web-shop/keys", `{}`, http.StatusConflict, ProblemCodeKeyLimitReached)
	// An approver with the permission to create Keys is an Operator here too.
	c.refused("pat", "POST", "/consumers/web-shop/keys", `{}`, http.StatusConflict, ProblemCodeKeyLimitReached)

	// An Operator revokes any Key, the owner's too.
	var list struct{ Items []Consumer }
	c.serve("olga", "GET", "/consumers/web-shop", "", http.StatusOK, nil)
	c.serve("olga", "GET", "/consumers", "", http.StatusOK, &list)
	for _, consumer := range list.Items {
		for _, k := range consumer.Keys {
			c.serve("olga", "DELETE", "/consumers/"+consumer.Name+"/keys/"+k.Id, "", http.StatusAccepted, nil)
		}
	}
	var keys v1alpha1.KeyList
	if err := c.kube.List(t.Context(), &keys, client.InNamespace(c.namespace)); err != nil || len(keys.Items) != 0 {
		t.Errorf("keys = %d, %v", len(keys.Items), err)
	}
	// Whoever of them only reads cannot.
	c.refused("nora", "POST", "/consumers/ops-app/keys", `{}`, http.StatusForbidden, ProblemCodeForbidden)
}

// A value is shown once, and nothing else holds it: not the Key, not what a
// refusal says.
func TestOwnerKeyValuesAreNotKept(t *testing.T) {
	c := newCrowd(t, func(o *Options) { o.DefaultKeyLimit = 1 })
	c.shop("web-shop")
	made := c.makeKey("dana", "web-shop")
	var stored v1alpha1.Key
	if err := c.kube.Get(t.Context(), client.ObjectKey{Namespace: c.namespace, Name: made.Key.Id}, &stored); err != nil {
		t.Fatal(err)
	}
	if stored.Spec.Hash == "" || strings.Contains(stored.Spec.Hash+stored.Spec.Prefix+stored.Spec.Note, made.Value) {
		t.Errorf("stored = %+v", stored.Spec)
	}
	for _, rec := range []*httptest.ResponseRecorder{
		c.serve("dana", "POST", "/consumers/web-shop/keys", `{}`, http.StatusConflict, nil),
		c.serve("erin", "POST", "/consumers/web-shop/keys", `{}`, http.StatusForbidden, nil),
		c.serve("dana", "GET", "/me/applications", "", http.StatusOK, nil),
	} {
		body := rec.Body.String()
		if strings.Contains(body, made.Value) || strings.Contains(body, stored.Spec.Hash) || strings.Contains(body, "vk_") && !strings.Contains(body, made.Key.Prefix) {
			t.Errorf("an answer shows what it should not: %s", body)
		}
	}
}
