// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/updates"
)

const day = 24 * time.Hour

// in is a time from now, as a browser writes it, to the second.
func in(d time.Duration) string { return time.Now().Add(d).UTC().Format(time.RFC3339) }

func (c *crowd) keyResource(id string) *v1alpha1.Key {
	c.t.Helper()
	var k v1alpha1.Key
	if err := c.kube.Get(c.t.Context(), client.ObjectKey{Namespace: c.namespace, Name: id}, &k); err != nil {
		c.t.Fatal(err)
	}
	return &k
}

func (c *crowd) ownKey(id string) DeveloperKey {
	c.t.Helper()
	for _, a := range c.applications("dana") {
		for _, k := range a.Keys {
			if k.Id == id {
				return k
			}
		}
	}
	c.t.Fatalf("no key %s", id)
	return DeveloperKey{}
}

func TestKeyWithExpiry(t *testing.T) {
	c := newCrowd(t)
	c.shop("web-shop")
	const path = "/consumers/web-shop/keys"
	var got KeyCreated
	c.serve("dana", "POST", path, `{"expiresAt":"`+in(90*day)+`"}`, http.StatusCreated, &got)
	if got.Key.ExpiresAt == nil || got.Key.ExpiringSoon != nil {
		t.Fatalf("created = %+v", got.Key)
	}
	if k := c.keyResource(got.Key.Id); k.Spec.ExpiresAt == nil || !k.Spec.ExpiresAt.UTC().Equal(*got.Key.ExpiresAt) {
		t.Errorf("spec = %+v", k.Spec)
	}
	c.refused("dana", "POST", path, `{"expiresAt":"`+in(-time.Minute)+`"}`, http.StatusUnprocessableEntity, ProblemCodeValidationFailed)

	// Only brought forward.
	one := path + "/" + got.Key.Id
	c.refused("dana", "PATCH", one, `{"expiresAt":"`+in(91*day)+`"}`, http.StatusUnprocessableEntity, ProblemCodeValidationFailed)
	c.refused("dana", "PATCH", one, `{"expiresAt":"`+in(-day)+`"}`, http.StatusUnprocessableEntity, ProblemCodeValidationFailed)
	var changed Key
	c.serve("dana", "PATCH", one, `{"expiresAt":"`+in(day)+`"}`, http.StatusOK, &changed)
	// Not about to expire: all of its new life is ahead.
	if changed.ExpiresAt == nil || changed.ExpiresAt.After(time.Now().Add(day)) || changed.ExpiringSoon != nil || changed.Id != got.Key.Id {
		t.Errorf("changed = %+v", changed)
	}
	c.serve("olga", "PATCH", one, `{"expiresAt":"`+in(time.Hour)+`"}`, http.StatusOK, nil)
	c.refused("dana", "PATCH", path+"/key-none", `{"expiresAt":"`+in(time.Hour)+`"}`, http.StatusNotFound, ProblemCodeNotFound)

	// Not for someone else who sees the same API.
	c.refused("erin", "PATCH", one, `{"expiresAt":"`+in(time.Minute)+`"}`, http.StatusForbidden, ProblemCodeNotOwner)
	c.refused("erin", "POST", one+"/replace", `{}`, http.StatusForbidden, ProblemCodeNotOwner)
}

func TestLongestLifeOfAKey(t *testing.T) {
	c := newCrowd(t, func(o *Options) {
		o.KeyMaxLifetimeDays = 30
		o.Updates = updates.Known(updates.Release{Version: "9.0.0"})
	})
	c.shop("web-shop")
	const path = "/consumers/web-shop/keys"
	var first KeyCreated
	c.serve("dana", "POST", path, `{"expiresAt":"`+in(30*day)+`"}`, http.StatusCreated, &first)
	for _, body := range []string{`{}`, `{"expiresAt":"` + in(31*day) + `"}`} {
		c.refused("dana", "POST", path, body, http.StatusUnprocessableEntity, ProblemCodeValidationFailed)
		c.refused("dana", "POST", path+"/"+first.Key.Id+"/replace", body, http.StatusUnprocessableEntity, ProblemCodeValidationFailed)
	}
	c.refused("olga", "POST", "/apis/orders/keys", `{"name":"partner"}`, http.StatusUnprocessableEntity, ProblemCodeValidationFailed)
	if c.exists(&v1alpha1.Consumer{}, "partner") {
		t.Error("a consumer was made for a key that was refused")
	}
	var who Me
	c.serve("dana", "GET", "/me", "", http.StatusOK, &who)
	if who.Update != nil {
		t.Error("a Developer is told about an update")
	}
	if who.KeyMaxLifetimeDays == nil || *who.KeyMaxLifetimeDays != 30 {
		t.Errorf("me = %+v", who)
	}
}

func TestReplaceKey(t *testing.T) {
	c := newCrowd(t)
	c.shop("web-shop")
	old := c.makeKey("dana", "web-shop")
	path := "/consumers/web-shop/keys/" + old.Key.Id
	var next KeyCreated
	rec := c.serve("dana", "POST", path+"/replace", `{"note":"new","oldExpiresAt":"`+in(7*day)+`"}`, http.StatusCreated, &next)
	if rec.Header().Get("Cache-Control") != "no-store" || next.Value == old.Value || next.OldKeyEnd == nil || *next.OldKeyEnd != Set {
		t.Errorf("answer = %+v", next)
	}
	if k := c.keyResource(next.Key.Id); k.Spec.Replaces != old.Key.Id || k.Spec.Note != "new" {
		t.Errorf("new = %+v", k.Spec)
	}
	// The old one goes on working, with its end, and does not ask for attention.
	k := c.ownKey(old.Key.Id)
	if k.ReplacedBy == nil || k.ReplacedBy.Id != next.Key.Id || k.ReplacedBy.Prefix != next.Key.Prefix ||
		k.ExpiresAt == nil || k.ExpiringSoon != nil {
		t.Errorf("old = %+v", k)
	}
	c.refused("dana", "POST", path+"/replace", `{}`, http.StatusConflict, ProblemCodeKeyReplaced)
	log := entries(t, c.db)
	for _, want := range []string{
		" key.replace key name=" + old.Key.Id + " related=web-shop success",
		" key.create key name=" + next.Key.Id + " related=web-shop success",
		" key.changeExpiry key name=" + old.Key.Id + " related=web-shop success",
	} {
		if !slices.Contains(log, email("dana")+want) {
			t.Errorf("history lacks %q: %q", want, log)
		}
	}

	// An end that the old Key has already is never put off.
	before := c.keyResource(next.Key.Id)
	before.Spec.ExpiresAt = new(metav1.NewTime(time.Now().Add(day)))
	if err := c.kube.Update(t.Context(), before); err != nil {
		t.Fatal(err)
	}
	var third KeyCreated
	c.serve("dana", "POST", "/consumers/web-shop/keys/"+next.Key.Id+"/replace", `{"oldExpiresAt":"`+in(30*day)+`"}`, http.StatusCreated, &third)
	if *third.OldKeyEnd != Set || c.keyResource(next.Key.Id).Spec.ExpiresAt.After(time.Now().Add(2*day)) {
		t.Errorf("the end of the old key was put off")
	}

	// Without an end nothing is said of it, and a new Key that is revoked leaves
	// the old one to be replaced again.
	fourth := c.makeKey("dana", "web-shop")
	var fifth KeyCreated
	again := "/consumers/web-shop/keys/" + fourth.Key.Id + "/replace"
	c.serve("dana", "POST", again, `{}`, http.StatusCreated, &fifth)
	if fifth.OldKeyEnd != nil || c.keyResource(fourth.Key.Id).Spec.ExpiresAt != nil {
		t.Errorf("answer = %+v", fifth)
	}
	c.serve("dana", "DELETE", "/consumers/web-shop/keys/"+fifth.Key.Id, "", http.StatusAccepted, nil)
	c.limit("web-shop", new(int32(4)))
	c.refused("dana", "POST", again, `{}`, http.StatusConflict, ProblemCodeKeyLimitReached)
	c.limit("web-shop", new(int32(9)))
	c.serve("dana", "POST", again, `{}`, http.StatusCreated, nil)
}

// Who may create Keys and not revoke them replaces one, without ending the old.
func TestEndOfTheReplacedKeyTakesTheRightToRevoke(t *testing.T) {
	c := newCrowd(t)
	c.shop("web-shop")
	old := c.makeKey("dana", "web-shop")
	path := "/consumers/web-shop/keys/" + old.Key.Id + "/replace"
	c.refused("olaf", "POST", path, `{"oldExpiresAt":"`+in(day)+`"}`, http.StatusForbidden, ProblemCodeNotOwner)
	if got := c.ownKey(old.Key.Id); got.ReplacedBy != nil {
		t.Error("replaced all the same")
	}
	c.serve("olaf", "POST", path, `{}`, http.StatusCreated, nil)
}

// The new Key is not lost when the end of the old one cannot be written.
func TestReplaceWhenTheEndIsNotWritten(t *testing.T) {
	p, _, logs := failing(t, func(verb string, obj client.Object) bool {
		_, isKey := obj.(*v1alpha1.Key)
		return verb == "update" && isKey
	})
	p.call("POST", "/consumers", `{"name":"shop"}`, http.StatusCreated, nil)
	old := p.created("/consumers/shop/keys", `{}`)
	var next KeyCreated
	p.call("POST", "/consumers/shop/keys/"+old.Key.Id+"/replace", `{"oldExpiresAt":"`+in(day)+`"}`, http.StatusCreated, &next)
	if next.Value == "" || next.OldKeyEnd == nil || *next.OldKeyEnd != Failed {
		t.Errorf("answer = %+v", next)
	}
	log := entries(t, p.db)
	if !slices.Contains(log, "key.changeExpiry key name="+old.Key.Id+" related=shop failure") ||
		!slices.Contains(log, "key.replace key name="+old.Key.Id+" related=shop success") {
		t.Errorf("history = %q", log)
	}
	if text := fmt.Sprint(log, logs); strings.Contains(text, next.Value) || strings.Contains(text, old.Value) {
		t.Error("a value was written down")
	}
}

// A Key whose date has passed is no longer shown as active, and is expired only
// once the controller has seen that the Gateways refuse it.
func TestExpiredKey(t *testing.T) {
	now := time.Now()
	c := newCrowd(t, func(o *Options) { o.Now = func() time.Time { return now } })
	c.shop("web-shop")
	c.limit("web-shop", new(int32(1)))
	const path = "/consumers/web-shop/keys"
	var got KeyCreated
	c.serve("dana", "POST", path, `{"expiresAt":"`+in(time.Hour)+`"}`, http.StatusCreated, &got)
	now = now.Add(2 * time.Hour)
	if k := c.ownKey(got.Key.Id); k.Status != KeyStatusRevoking {
		t.Errorf("status = %s", k.Status)
	}
	c.refused("dana", "POST", path, `{}`, http.StatusConflict, ProblemCodeKeyLimitReached)

	k := c.keyResource(got.Key.Id)
	k.Status = v1alpha1.KeyStatus{State: v1alpha1.KeyStateExpired}
	if err := c.kube.Status().Update(t.Context(), k); err != nil {
		t.Fatal(err)
	}
	if k := c.ownKey(got.Key.Id); k.Status != KeyStatusExpired {
		t.Errorf("status = %s", k.Status)
	}
	if a := c.applications("dana")[0]; a.KeyCount != 0 {
		t.Errorf("count = %d", a.KeyCount)
	}
	c.makeKey("dana", "web-shop")
}
