// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/httpapi"
	"github.com/mattia33011/varcogateway/internal/oidctest"
)

// The whole program on a real API server: the value of a key is in the answer
// that creates it, with a header that keeps it out of caches, and nowhere else
// that the program writes or serves.
func TestKeyValuesLeaveOnlyInTheAnswerThatCreatesThem(t *testing.T) {
	cluster := newTestCluster(t)
	provider := oidctest.New(t)
	address := freeAddress(t)
	path := filepath.Join(t.TempDir(), "varco.db")
	i := startHere(t, configFor(t, "http://"+address, address, provider.Issuer(), path)+panelGateway)
	i.logIn(provider)
	// The bindings of the person take a moment.
	cluster.eventually("the permissions", func() bool {
		return i.request("GET", "http://"+address+"/api/v1/apis", "").status == http.StatusOK
	})

	i.sendJSON("POST", "/api/v1/apis", `{"name":"orders"}`, http.StatusCreated, nil)
	create := func(target, body string) (httpapi.KeyCreated, http.Header) {
		t.Helper()
		req := i.newRequest(http.MethodPost, "http://"+address+target, "http://"+address)
		req.Header.Set("Content-Type", "application/json")
		req.Body = io.NopCloser(strings.NewReader(body))
		res := i.send(req)
		if res.status != http.StatusCreated {
			t.Fatalf("POST %s: status %d, body %s", target, res.status, res.body)
		}
		var out httpapi.KeyCreated
		if err := json.Unmarshal([]byte(res.body), &out); err != nil {
			t.Fatal(err)
		}
		return out, res.header
	}
	first, header := create("/api/v1/apis/orders/keys", `{"name":"web-shop"}`)
	second, _ := create("/api/v1/consumers/web-shop/keys", `{"note":"ci"}`)
	if header.Get("Cache-Control") != "no-store" || !strings.HasPrefix(first.Value, "vk_") || first.Value == second.Value {
		t.Fatalf("header %q, values %q %q", header.Get("Cache-Control"), first.Value, second.Value)
	}

	var seen []string
	for _, target := range []string{"/api/v1/apis", "/api/v1/apis/orders", "/api/v1/apis/orders/yaml",
		"/api/v1/consumers", "/api/v1/consumers/web-shop"} {
		seen = append(seen, i.expect("GET", target, http.StatusOK).body)
	}
	// A value in place of an identifier, then the revocation and the deletion.
	i.expect("DELETE", "/api/v1/consumers/web-shop/keys/"+first.Value, http.StatusNotFound)
	i.expect("DELETE", "/api/v1/consumers/web-shop/keys/"+first.Key.Id, http.StatusAccepted)
	i.expect("DELETE", "/api/v1/apis/orders/access/web-shop", http.StatusAccepted)
	i.expect("DELETE", "/api/v1/consumers/web-shop", http.StatusAccepted)
	i.stop()
	seen = append(seen, i.Logs(),
		strings.Join(queryDatabase(t, path, `SELECT COALESCE(actor,'') || ' ' || action || ' ' || resource_type || ' ' ||
			COALESCE(resource_name,'') || ' ' || COALESCE(related_name,'') || ' ' || COALESCE(outcome,'') FROM history`), "\n"))
	if !strings.Contains(seen[len(seen)-2], `"msg":"history"`) {
		t.Fatalf("logs = %s", seen[len(seen)-2])
	}

	// What the cluster still holds, whole.
	var apis v1alpha1.ApiList
	var consumers v1alpha1.ConsumerList
	var keys v1alpha1.KeyList
	for _, list := range []client.ObjectList{&apis, &consumers, &keys} {
		if err := cluster.kube.List(t.Context(), list, client.InNamespace("apim")); err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(list)
		if err != nil {
			t.Fatal(err)
		}
		seen = append(seen, string(data))
	}
	for _, k := range []httpapi.KeyCreated{first, second} {
		for n, s := range seen {
			if strings.Contains(s, k.Value) || strings.Contains(s, k.Value[3:]) {
				t.Errorf("the value %.8s is in place %d: %.300s", k.Value, n, s)
			}
		}
	}
	// The cluster holds only the hash and the first characters.
	if len(keys.Items) == 0 || keys.Items[0].Spec.Hash == "" {
		t.Errorf("keys = %+v", keys.Items)
	}
}
