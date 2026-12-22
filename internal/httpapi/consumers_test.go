// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/history"
	"github.com/mattia33011/varcogateway/internal/permissions"
	"github.com/mattia33011/varcogateway/internal/permissions/permissionstest"
)

var keyShape = regexp.MustCompile(`^vk_[A-Z2-7]{52}$`)

func (p *panel) key(name string) *v1alpha1.Key {
	p.t.Helper()
	var k v1alpha1.Key
	if err := p.kube.Get(p.t.Context(), client.ObjectKey{Namespace: p.namespace, Name: name}, &k); err != nil {
		p.t.Fatal(err)
	}
	return &k
}

func (p *panel) exists(obj client.Object, name string) bool {
	p.t.Helper()
	err := p.kube.Get(p.t.Context(), client.ObjectKey{Namespace: p.namespace, Name: name}, obj)
	if err != nil && client.IgnoreNotFound(err) != nil {
		p.t.Fatal(err)
	}
	return err == nil
}

func (p *panel) consumer(name string) Consumer {
	p.t.Helper()
	var out Consumer
	p.call("GET", "/consumers/"+name, "", http.StatusOK, &out)
	return out
}

// hold makes a resource stay, as the finalizer of the controller does, when it is
// deleted.
func (p *panel) hold(o client.Object) {
	p.t.Helper()
	o.SetFinalizers([]string{"example.com/hold"})
	if err := p.kube.Update(p.t.Context(), o); err != nil {
		p.t.Fatal(err)
	}
}

func (p *panel) created(path, body string) KeyCreated {
	p.t.Helper()
	var out KeyCreated
	rec := p.call("POST", path, body, http.StatusCreated, &out)
	if rec.Header().Get("Cache-Control") != "no-store" {
		p.t.Errorf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
	return out
}

func TestConsumersAndKeys(t *testing.T) {
	p := newPanel(t)
	if got := p.call("GET", "/consumers", "", http.StatusOK, nil).Body.String(); !strings.Contains(got, `"items":[]`) {
		t.Errorf("list = %s", got)
	}
	var shop Consumer
	p.call("POST", "/consumers", `{"name":"shop"}`, http.StatusCreated, &shop)
	if shop.Name != "shop" || shop.Deleting || shop.Keys == nil || len(shop.Keys) != 0 || shop.Apis == nil || len(shop.Apis) != 0 {
		t.Errorf("shop = %+v", shop)
	}
	p.refused("POST", "/consumers", `{"name":"shop"}`, http.StatusConflict, ProblemCodeNameTaken)
	p.refused("GET", "/consumers/nothing", "", http.StatusNotFound, ProblemCodeNotFound)
	p.refused("POST", "/consumers/nothing/keys", `{}`, http.StatusNotFound, ProblemCodeNotFound)

	first := p.created("/consumers/shop/keys", `{"note":"ci"}`)
	value, id := first.Value, first.Key.Id
	sum := sha256.Sum256([]byte(value))
	stored := p.key(id).Spec
	if first.ConsumerName != "shop" || !keyShape.MatchString(value) || first.Key.Prefix != value[:8] ||
		first.Key.Status != KeyStatusWaiting || *first.Key.Note != "ci" || *first.Key.CreatedBy != "oidc:editor@example.com" ||
		stored.Hash != "sha256:"+hex.EncodeToString(sum[:]) || stored.Prefix != first.Key.Prefix || stored.ConsumerName != "shop" ||
		p.key(id).Annotations[history.AnnotationLastAuthor] != "oidc:editor@example.com" {
		t.Errorf("created = %+v, stored = %+v", first, stored)
	}
	second := p.created("/consumers/shop/keys", `{}`)
	if second.Value == value || second.Key.Id == id || second.Key.Note != nil {
		t.Errorf("second = %+v", second)
	}

	// Read again, a key shows no value.
	got := p.consumer("shop")
	// Created within a second of each other, they have no order to tell.
	ids := []string{got.Keys[0].Id, got.Keys[1].Id}
	slices.Sort(ids)
	if len(got.Keys) != 2 || !slices.Equal(ids, slices.Sorted(slices.Values([]string{id, second.Key.Id}))) {
		t.Errorf("keys = %+v", got.Keys)
	}
	var list struct{ Items []Consumer }
	p.call("GET", "/consumers", "", http.StatusOK, &list)
	if len(list.Items) != 1 || len(list.Items[0].Keys) != 2 {
		t.Errorf("list = %+v", list)
	}

	// A revoked key is listed as long as the cluster holds it.
	p.hold(p.key(id))
	p.call("DELETE", "/consumers/shop/keys/"+id, "", http.StatusAccepted, nil)
	p.call("DELETE", "/consumers/shop/keys/"+id, "", http.StatusAccepted, nil)
	for _, k := range p.consumer("shop").Keys {
		if want := map[bool]KeyStatus{true: KeyStatusRevoking, false: KeyStatusWaiting}[k.Id == id]; k.Status != want {
			t.Errorf("key %s is %s", k.Id, k.Status)
		}
	}
	// What is not this consumer's, or no key, or a value in place of an
	// identifier: not found, and nothing of it repeated.
	p.refused("DELETE", "/consumers/other/keys/"+second.Key.Id, "", http.StatusNotFound, ProblemCodeNotFound)
	p.refused("DELETE", "/consumers/shop/keys/key-missing", "", http.StatusNotFound, ProblemCodeNotFound)
	rec := p.call("DELETE", "/consumers/shop/keys/"+value, "", http.StatusNotFound, nil)
	if strings.Contains(rec.Body.String(), value) {
		t.Errorf("the value is repeated: %s", rec.Body)
	}
	p.call("DELETE", "/consumers/shop/keys/"+second.Key.Id, "", http.StatusAccepted, nil)
	if p.exists(&v1alpha1.Key{}, second.Key.Id) {
		t.Error("the revoked key is still there")
	}

	// A consumer being deleted is listed as such, takes no key and keeps its name.
	var c v1alpha1.Consumer
	p.exists(&c, "shop")
	p.hold(&c)
	p.call("DELETE", "/consumers/shop", "", http.StatusAccepted, nil)
	p.call("DELETE", "/consumers/shop", "", http.StatusAccepted, nil)
	if got := p.consumer("shop"); !got.Deleting {
		t.Errorf("consumer = %+v", got)
	}
	p.refused("POST", "/consumers/shop/keys", `{}`, http.StatusConflict, ProblemCodeResourceDeleting)
	p.refused("POST", "/consumers", `{"name":"shop"}`, http.StatusConflict, ProblemCodeResourceDeleting)
	p.refused("DELETE", "/consumers/nothing", "", http.StatusNotFound, ProblemCodeNotFound)

	got2 := entries(t, p.db)
	for _, want := range []string{
		"consumer.create consumer name=shop related= success",
		"consumer.create consumer name=shop related= failure",
		"key.create key name=" + id + " related=shop success",
		"key.create key name=" + second.Key.Id + " related=shop success",
		"key.revoke key name=" + id + " related=shop success",
		"key.revoke key name=" + second.Key.Id + " related=shop success",
		"consumer.delete consumer name=shop related= success",
	} {
		if !slices.Contains(got2, want) {
			t.Errorf("history lacks %q: %q", want, got2)
		}
	}
}

// A key cannot be created by the name of a consumer to which something still
// refers: it would inherit what the old one was allowed.
func TestNameStillReferredTo(t *testing.T) {
	p := newPanel(t)
	p.api("orders", v1alpha1.ApiSpec{Access: []v1alpha1.Access{{ConsumerName: "ghost"}}})
	p.create(&v1alpha1.Key{
		ObjectMeta: metav1.ObjectMeta{Namespace: p.namespace, Name: "key-old"},
		Spec:       v1alpha1.KeySpec{ConsumerName: "phantom", Hash: "sha256:" + strings.Repeat("a", 64), Prefix: "vk_AAAA"},
	})
	for _, name := range []string{"ghost", "phantom"} {
		p.refused("POST", "/consumers", `{"name":"`+name+`"}`, http.StatusConflict, ProblemCodeNameTaken)
		p.refused("POST", "/apis/orders/keys", `{"name":"`+name+`"}`, http.StatusConflict, ProblemCodeNameTaken)
		if p.exists(&v1alpha1.Consumer{}, name) {
			t.Errorf("%s was created", name)
		}
	}
}

func TestAccess(t *testing.T) {
	p := newPanel(t)
	p.api("orders", v1alpha1.ApiSpec{})
	p.api("legacy", v1alpha1.ApiSpec{})
	p.call("POST", "/consumers", `{"name":"shop"}`, http.StatusCreated, nil)
	p.refused("PUT", "/apis/orders/access/nothing", "", http.StatusNotFound, ProblemCodeNotFound)
	p.refused("PUT", "/apis/nothing/access/shop", "", http.StatusNotFound, ProblemCodeNotFound)
	p.refused("DELETE", "/apis/orders/access/shop", "", http.StatusNotFound, ProblemCodeNotFound)

	p.call("PUT", "/apis/orders/access/shop", "", http.StatusAccepted, nil)
	version := p.resource("orders").ResourceVersion
	// Granting what is granted writes nothing.
	p.call("PUT", "/apis/orders/access/shop", "", http.StatusAccepted, nil)
	if p.resource("orders").ResourceVersion != version {
		t.Error("granted again")
	}
	got := p.get("orders")
	if got.AccessCount != 1 || len(got.Access) != 1 || got.Access[0].ConsumerName != "shop" || got.Access[0].Status != AccessStatusWaiting {
		t.Errorf("access = %+v", got.Access)
	}
	if c := p.consumer("shop"); len(c.Apis) != 1 || c.Apis[0].ApiName != "orders" || c.Apis[0].Status != AccessStatusWaiting {
		t.Errorf("consumer = %+v", c)
	}

	// The controller applies it, then the access is removed: it stays listed as
	// removing for as long as the controller reports it, and not longer.
	exposure := p.exposure("/orders", v1alpha1.ProtectionProtected)
	api := p.resource("orders")
	api.Spec.Draft, api.Spec.Deployed = *exposure, exposure
	if err := p.kube.Update(t.Context(), api); err != nil {
		t.Fatal(err)
	}
	p.observe("orders", v1alpha1.ApiStatus{State: v1alpha1.ApiStateReady, Access: []v1alpha1.AccessStatus{
		{ConsumerName: "shop", State: v1alpha1.AccessStateActive}}})
	p.call("DELETE", "/apis/orders/access/shop", "", http.StatusAccepted, nil)
	if len(p.resource("orders").Spec.Access) != 0 {
		t.Error("access not removed")
	}
	got = p.get("orders")
	if got.AccessCount != 0 || len(got.Access) != 1 || got.Access[0].Status != AccessStatusRemoving {
		t.Errorf("access = %+v", got.Access)
	}
	if c := p.consumer("shop"); len(c.Apis) != 1 || c.Apis[0].Status != AccessStatusRemoving {
		t.Errorf("consumer = %+v", c)
	}
	p.call("DELETE", "/apis/orders/access/shop", "", http.StatusAccepted, nil)
	p.observe("orders", v1alpha1.ApiStatus{State: v1alpha1.ApiStateReady})
	if got := p.get("orders"); len(got.Access) != 0 {
		t.Errorf("access = %+v", got.Access)
	}
	p.refused("DELETE", "/apis/orders/access/shop", "", http.StatusNotFound, ProblemCodeNotFound)

	// An API or a consumer that is going takes no access.
	var legacy v1alpha1.Api
	p.exists(&legacy, "legacy")
	p.hold(&legacy)
	if err := p.kube.Delete(t.Context(), &legacy); err != nil {
		t.Fatal(err)
	}
	p.refused("PUT", "/apis/legacy/access/shop", "", http.StatusConflict, ProblemCodeResourceDeleting)
	var c v1alpha1.Consumer
	p.exists(&c, "shop")
	p.hold(&c)
	if err := p.kube.Delete(t.Context(), &c); err != nil {
		t.Fatal(err)
	}
	p.refused("PUT", "/apis/orders/access/shop", "", http.StatusConflict, ProblemCodeResourceDeleting)

	if got := entries(t, p.db); !slices.Contains(got, "access.grant api name=orders related=shop success") ||
		!slices.Contains(got, "access.remove api name=orders related=shop success") {
		t.Errorf("history = %q", got)
	}
}

// What a key says of itself, across the deployed protected APIs of its consumer.
func TestKeyStatusAcrossAPIs(t *testing.T) {
	p := newPanel(t)
	protected := p.exposure("/a", v1alpha1.ProtectionProtected)
	public := p.exposure("/b", v1alpha1.ProtectionPublic)
	p.call("POST", "/consumers", `{"name":"shop"}`, http.StatusCreated, nil)
	p.api("one", v1alpha1.ApiSpec{Draft: *protected, Deployed: protected, Access: []v1alpha1.Access{{ConsumerName: "shop"}}})
	p.api("two", v1alpha1.ApiSpec{Draft: *protected, Deployed: protected, Access: []v1alpha1.Access{{ConsumerName: "shop"}}})
	p.api("open", v1alpha1.ApiSpec{Draft: *public, Deployed: public, Access: []v1alpha1.Access{{ConsumerName: "shop"}}})
	id := p.created("/consumers/shop/keys", `{}`).Key.Id
	status := func() Key {
		got := p.consumer("shop")
		if len(got.Keys) != 1 {
			t.Fatalf("keys = %+v", got.Keys)
		}
		return got.Keys[0]
	}
	accessIs := func(api string, state v1alpha1.AccessState, why *v1alpha1.Reason) {
		p.observe(api, v1alpha1.ApiStatus{State: v1alpha1.ApiStateReady, Access: []v1alpha1.AccessStatus{
			{ConsumerName: "shop", State: state, Reason: why}}})
	}
	keyIs := func(state v1alpha1.KeyState) {
		k := p.key(id)
		k.Status.State = state
		if err := p.kube.Status().Update(t.Context(), k); err != nil {
			t.Fatal(err)
		}
	}
	keyIs(v1alpha1.KeyStateActive)
	accessIs("one", v1alpha1.AccessStateActive, nil)
	// One lags.
	if got := status(); got.Status != KeyStatusWaiting {
		t.Errorf("status = %s", got.Status)
	}
	accessIs("two", v1alpha1.AccessStateActive, nil)
	if got := status(); got.Status != KeyStatusActive {
		t.Errorf("status = %s", got.Status)
	}
	accessIs("two", v1alpha1.AccessStateError, &v1alpha1.Reason{Code: v1alpha1.ReasonInvalidResource, Message: "no"})
	if got := status(); got.Status != KeyStatusError || got.Reason == nil {
		t.Errorf("status = %s, %v", got.Status, got.Reason)
	}
	accessIs("two", v1alpha1.AccessStateActive, nil)
	keyIs(v1alpha1.KeyStateWaiting)
	if got := status(); got.Status != KeyStatusWaiting {
		t.Errorf("status = %s", got.Status)
	}
}

// Every step that fails leaves nothing of what the request created, and does not
// touch what was there.
func TestAddKeyToAPI(t *testing.T) {
	p := newPanel(t)
	p.api("orders", v1alpha1.ApiSpec{})
	p.call("POST", "/consumers", `{"name":"other"}`, http.StatusCreated, nil)
	other := p.created("/consumers/other/keys", `{}`)

	got := p.created("/apis/orders/keys", `{"name":"web-shop"}`)
	if got.ConsumerName != "web-shop" || !keyShape.MatchString(got.Value) || got.Key.Status != KeyStatusWaiting {
		t.Errorf("created = %+v", got)
	}
	if access := p.resource("orders").Spec.Access; len(access) != 1 || access[0].ConsumerName != "web-shop" {
		t.Errorf("access = %+v", access)
	}
	if k := p.key(got.Key.Id); k.Spec.ConsumerName != "web-shop" || k.Spec.CreatedBy != "oidc:editor@example.com" {
		t.Errorf("key = %+v", k.Spec)
	}
	shown := p.get("orders").Access
	if len(shown) != 1 || shown[0].ConsumerName != "web-shop" || len(shown[0].Keys) != 1 || shown[0].Keys[0].Id != got.Key.Id {
		t.Errorf("access = %+v", shown)
	}
	want := []string{
		"consumer.create consumer name=web-shop related= success",
		"key.create key name=" + got.Key.Id + " related=web-shop success",
		"access.grant api name=orders related=web-shop success",
	}
	if all := entries(t, p.db); !slices.Equal(all[len(all)-3:], want) {
		t.Errorf("history = %q", all)
	}

	// Refused before anything is written.
	p.refused("POST", "/apis/orders/keys", `{"name":"web-shop"}`, http.StatusConflict, ProblemCodeNameTaken)
	p.refused("POST", "/apis/nothing/keys", `{"name":"fresh"}`, http.StatusNotFound, ProblemCodeNotFound)
	var deleting v1alpha1.Api
	p.api("going", v1alpha1.ApiSpec{})
	p.exists(&deleting, "going")
	p.hold(&deleting)
	if err := p.kube.Delete(t.Context(), &deleting); err != nil {
		t.Fatal(err)
	}
	p.refused("POST", "/apis/going/keys", `{"name":"fresh"}`, http.StatusConflict, ProblemCodeResourceDeleting)
	if p.exists(&v1alpha1.Consumer{}, "fresh") {
		t.Error("a consumer was created")
	}

	// The unrelated consumer and its key are as they were.
	if !p.exists(&v1alpha1.Consumer{}, "other") || p.key(other.Key.Id).Spec.ConsumerName != "other" {
		t.Error("what was there changed")
	}
}

// failing runs the request against a cluster that fails a call.
func failing(t *testing.T, fails func(verb string, obj client.Object) bool) (*panel, *[]string, *bytes.Buffer) {
	t.Helper()
	var mu sync.Mutex
	var calls []string
	var logs bytes.Buffer
	record := func(verb string, obj client.Object) error {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, verb+" "+typeName(obj))
		if fails(verb, obj) {
			return errors.New("the cluster is gone")
		}
		return nil
	}
	p := newPanel(t, func(o *Options) {
		o.Logger = slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
		o.Cluster = history.NewClient(interceptor.NewClient(testKube(t), interceptor.Funcs{
			Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
				if err := record("create", obj); err != nil {
					return err
				}
				return c.Create(ctx, obj, opts...)
			},
			Update: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
				if err := record("update", obj); err != nil {
					return err
				}
				return c.Update(ctx, obj, opts...)
			},
			Delete: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.DeleteOption) error {
				if err := record("delete", obj); err != nil {
					return err
				}
				return c.Delete(ctx, obj, opts...)
			},
		}))
	})
	return p, &calls, &logs
}

func typeName(obj client.Object) string {
	switch obj.(type) {
	case *v1alpha1.Api:
		return "api"
	case *v1alpha1.Consumer:
		return "consumer"
	case *v1alpha1.Key:
		return "key"
	}
	return "other"
}

// dumpHistory is every column of every entry of the history.
func dumpHistory(t *testing.T, p *panel) string {
	t.Helper()
	rows, err := p.db.QueryContext(t.Context(), "SELECT * FROM history")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	columns, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	for rows.Next() {
		values := make([]any, len(columns))
		pointers := make([]any, len(columns))
		for i := range values {
			pointers[i] = &values[i]
		}
		if err := rows.Scan(pointers...); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintln(&out, values...)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func marshal(t *testing.T, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestAddKeyToAPIFailsHalfway(t *testing.T) {
	for name, tt := range map[string]struct {
		fails func(string, client.Object) bool
		calls []string
	}{
		"the key": {
			func(verb string, obj client.Object) bool { return verb == "create" && typeName(obj) == "key" },
			[]string{"create consumer", "create key", "delete consumer"},
		},
		"the access": {
			func(verb string, obj client.Object) bool { return verb == "update" && typeName(obj) == "api" },
			[]string{"create consumer", "create key", "update api", "delete key", "delete consumer"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			p, calls, logs := failing(t, tt.fails)
			p.api("orders", v1alpha1.ApiSpec{})
			p.create(&v1alpha1.Consumer{ObjectMeta: metav1.ObjectMeta{Namespace: p.namespace, Name: "other"}})
			p.refused("POST", "/apis/orders/keys", `{"name":"web-shop"}`, http.StatusServiceUnavailable, ProblemCodeClusterUnavailable)
			if !slices.Equal(*calls, tt.calls) {
				t.Errorf("calls = %q, want %q", *calls, tt.calls)
			}
			var keys v1alpha1.KeyList
			if err := p.kube.List(t.Context(), &keys, client.InNamespace(p.namespace)); err != nil || len(keys.Items) != 0 {
				t.Errorf("keys = %v, %v", keys.Items, err)
			}
			if p.exists(&v1alpha1.Consumer{}, "web-shop") || !p.exists(&v1alpha1.Consumer{}, "other") ||
				len(p.resource("orders").Spec.Access) != 0 {
				t.Error("the cluster is not as it was")
			}
			all := entries(t, p.db)
			if !strings.HasSuffix(all[len(all)-1], "failure") || strings.Contains(strings.Join(all, " "), "success") {
				t.Errorf("history = %q", all)
			}
			if strings.Contains(logs.String(), "vk_") {
				t.Errorf("logs = %s", logs)
			}
		})
	}
}

// What cannot be removed stays, and is logged by name.
func TestAddKeyToAPIThatCannotUndo(t *testing.T) {
	p, _, logs := failing(t, func(verb string, obj client.Object) bool {
		return verb == "delete" || (verb == "update" && typeName(obj) == "api")
	})
	p.api("orders", v1alpha1.ApiSpec{})
	p.refused("POST", "/apis/orders/keys", `{"name":"web-shop"}`, http.StatusServiceUnavailable, ProblemCodeClusterUnavailable)
	if !p.exists(&v1alpha1.Consumer{}, "web-shop") || strings.Count(logs.String(), "could not remove what it had created") != 2 ||
		!strings.Contains(logs.String(), `"name":"web-shop"`) || strings.Contains(logs.String(), "vk_") {
		t.Errorf("logs = %s", logs)
	}
}

// Permissions are those of the three things it writes, checked before any is.
func TestAddKeyNeedsEveryPermission(t *testing.T) {
	for _, missing := range []string{"create consumers", "create keys", "update apis"} {
		t.Run(missing, func(t *testing.T) {
			grants := slices.DeleteFunc(slices.Clone(permissionstest.Edit), func(g string) bool { return g == missing })
			p := newPanel(t, func(o *Options) {
				o.Permissions = permissions.New(permissionstest.Granting(grants...), o.Namespace)
			})
			p.api("orders", v1alpha1.ApiSpec{})
			p.refused("POST", "/apis/orders/keys", `{"name":"web-shop"}`, http.StatusForbidden, ProblemCodeForbidden)
			if p.exists(&v1alpha1.Consumer{}, "web-shop") {
				t.Error("a consumer was created")
			}
			if got := entries(t, p.db); len(got) != 0 {
				t.Errorf("history = %q", got)
			}
		})
	}
}

// The value of a key is in the answer that creates it and nowhere else: not in
// any other answer, in the log, the history, or any resource of the cluster.
func TestKeyValueIsShownOnce(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	store, db := testHistoryLogging(t, logger)
	p := newPanel(t, func(o *Options) { o.Logger, o.History = logger, store })
	p.db = db
	p.api("orders", v1alpha1.ApiSpec{Draft: *p.exposure("/orders", v1alpha1.ProtectionProtected)})
	var values []string
	for _, c := range []struct{ path, body string }{
		{"/apis/orders/keys", `{"name":"web-shop"}`},
		{"/consumers/web-shop/keys", `{"note":"ci"}`},
	} {
		got := p.created(c.path, c.body)
		values = append(values, got.Value)
	}
	p.call("POST", "/consumers", `{"name":"mobile"}`, http.StatusCreated, nil)
	p.created("/consumers/mobile/keys", `{}`)
	p.call("PUT", "/apis/orders/access/mobile", "", http.StatusAccepted, nil)
	// A value pasted in place of an identifier, and a refusal.
	p.call("DELETE", "/consumers/web-shop/keys/"+values[0], "", http.StatusNotFound, nil)
	p.call("POST", "/apis/orders/keys", `{"name":"web-shop"}`, http.StatusConflict, nil)

	var seen []string
	for _, path := range []string{"/apis", "/apis/orders", "/apis/orders/yaml", "/consumers", "/consumers/web-shop", "/consumers/mobile"} {
		rec := httptest.NewRecorder()
		p.handler.ServeHTTP(rec, request("GET", BasePath+path, ""))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status %d", path, rec.Code)
		}
		seen = append(seen, rec.Body.String())
	}
	seen = append(seen, logs.String(), strings.Join(entries(t, p.db), "\n"), dumpHistory(t, p))
	// The cluster: every resource of Varco, with its metadata and status.
	var apis v1alpha1.ApiList
	var consumers v1alpha1.ConsumerList
	var keys v1alpha1.KeyList
	in := client.InNamespace(p.namespace)
	for _, list := range []client.ObjectList{&apis, &consumers, &keys} {
		if err := p.kube.List(t.Context(), list, in); err != nil {
			t.Fatal(err)
		}
	}
	seen = append(seen, marshal(t, apis), marshal(t, consumers), marshal(t, keys))
	if len(keys.Items) != 3 {
		t.Fatalf("keys = %d", len(keys.Items))
	}
	for _, v := range values {
		for i, s := range seen {
			if strings.Contains(s, v) || strings.Contains(s, v[3:]) {
				t.Errorf("the value %q is in place %d: %.300s", v[:8], i, s)
			}
		}
	}
	// The hash is not shown either, but by the cluster that holds it.
	for i, s := range seen[:len(seen)-1] {
		if strings.Contains(s, "sha256:") {
			t.Errorf("a hash is in place %d", i)
		}
	}
	if strings.Contains(logs.String(), "web-shop") == false {
		t.Error("the log has nothing to scan")
	}
}
