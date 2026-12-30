// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	coordinationv1 "k8s.io/api/coordination/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/database"
	"github.com/mattia33011/varcogateway/internal/database/databasetest"
	"github.com/mattia33011/varcogateway/internal/httpapi"
	"github.com/mattia33011/varcogateway/internal/oidctest"
)

// ask sends a request to a replica as the panel does, which has one address for all.
func (i *instance) ask(method, public, path, body string) answer {
	i.t.Helper()
	req, err := http.NewRequestWithContext(i.t.Context(), method, "http://"+i.address+path, strings.NewReader(body))
	if err != nil {
		i.t.Fatal(err)
	}
	if method != http.MethodGet {
		req.Header.Set("Origin", public)
		req.Header.Set("Content-Type", "application/json")
	}
	return i.send(req)
}

// Two replicas on a real API server and PostgreSQL: whatever one is asked, the other
// knows, and one alone runs the controllers.
func TestTwoReplicas(t *testing.T) {
	p := databasetest.PostgreSQL(t)
	defer func(d time.Duration) { instanceLifetime = d }(instanceLifetime)
	instanceLifetime = 2 * time.Minute
	defer func(d time.Duration) { drain = d }(drain)
	drain = 0
	cluster := newTestCluster(t)
	provider := oidctest.New(t)
	address := freeAddress(t)
	public := "http://" + address
	configured := func(listen string) string {
		return configFor(t, public, listen, provider.Issuer(), filepath.Join(t.TempDir(), "missing", "varco.db")) + panelGateway +
			fmt.Sprintf("postgresql: {address: %q, database: %s, passwordFile: %q, caFile: %q}\nelection: {lease: varco}\n",
				p.Address, p.Database, p.PasswordFile, p.CAFile)
	}
	a := startHere(t, configured(address))
	holder := func() string {
		var lease coordinationv1.Lease
		if cluster.kube.Get(t.Context(), client.ObjectKey{Namespace: "apim", Name: "varco"}, &lease) != nil || lease.Spec.HolderIdentity == nil {
			return ""
		}
		return *lease.Spec.HolderIdentity
	}
	cluster.eventually("the first to lead", func() bool { return holder() != "" })
	first := holder()
	b := startHere(t, configured("127.0.0.1:0"))
	for _, i := range []*instance{a, b} {
		cluster.eventually("ready", func() bool { return i.request("GET", "http://"+i.address+"/readyz", "").status == http.StatusOK })
	}
	// The cookies are of the host: the browser sends them whichever replica answers.
	b.client = a.client

	// The login begins on one and ends on the other.
	res := a.expect("GET", "/auth/login?returnTo=/history", http.StatusFound)
	back := provider.Authorize(t, res.header.Get("Location"))
	if res := b.request("GET", "http://"+b.address+back.RequestURI(), ""); res.status != http.StatusSeeOther {
		t.Fatalf("callback: %d %s", res.status, res.body)
	}
	a.expect("GET", "/api/v1/history", http.StatusOK)

	// Everything is asked of the one that does not lead.
	send := func(i *instance, method, path, body string, status int, into any) {
		t.Helper()
		res := i.ask(method, public, path, body)
		if res.status != status {
			t.Fatalf("%s %s: status %d, want %d, body %s", method, path, res.status, status, res.body)
		}
		if into != nil {
			decode(t, res.body, into)
		}
	}
	var api httpapi.Api
	send(b, "POST", "/api/v1/apis", `{"name":"orders"}`, http.StatusCreated, &api)
	send(b, "PUT", "/api/v1/apis/orders/draft", `{"draftRevision":"`+api.DraftRevision+`","draft":{"protection":"public",
		"address":{"gateway":{"namespace":"apim","name":"varco"},"host":"api.example.test","pathPrefix":"/orders"},
		"backend":{"type":"service","service":{"namespace":"shop","name":"orders","port":8080}}}}`, http.StatusOK, &api)
	send(b, "POST", "/api/v1/apis/orders/deploy", `{"draftRevision":"`+api.DraftRevision+`"}`, http.StatusAccepted, nil)
	began := time.Now()
	for _, i := range []*instance{b, a} {
		cluster.eventually("a state that the controller has confirmed, on both", func() bool {
			got := i.api("orders")
			return got.Reason != nil && string(got.Reason.Code) == "referenceGrantMissing"
		})
	}
	t.Log("seen by both after", time.Since(began))
	if now := holder(); now != first {
		t.Errorf("the Lease went from %s to %s", first, now)
	}

	// Of twenty Keys asked for at once on both, the application gets its five.
	cluster.create(&v1alpha1.Consumer{
		ObjectMeta: metav1.ObjectMeta{Namespace: "apim", Name: "shop"},
		Spec:       v1alpha1.ConsumerSpec{Owner: "oidc:developer@example.com"},
	})
	for _, i := range []*instance{a, b} {
		cluster.eventually("the Consumer", func() bool {
			return i.request("GET", "http://"+i.address+"/api/v1/consumers/shop", "").status == http.StatusOK
		})
	}
	var statuses [20]int
	var all sync.WaitGroup
	for n := range statuses {
		all.Go(func() {
			statuses[n] = []*instance{a, b}[n%2].ask("POST", public, "/api/v1/consumers/shop/keys", "{}").status
		})
	}
	all.Wait()
	made := map[int]int{}
	for _, status := range statuses {
		made[status]++
	}
	if made[http.StatusCreated] != 5 || made[http.StatusConflict] != 15 {
		t.Errorf("answers = %v", made)
	}

	// The one that leads stops: the other goes on with everything.
	a.stop()
	cluster.eventually("the other to lead", func() bool { return holder() != "" && holder() != first })
	b.expect("GET", "/api/v1/history", http.StatusOK)
	send(b, "POST", "/api/v1/apis/orders/withdraw", "", http.StatusAccepted, nil)
	cluster.eventually("the withdraw", func() bool { got := b.api("orders"); return got.Status == nil && !got.Deployed })

	var logs bytes.Buffer
	if code := run(context.Background(), []string{"-config", writeConfig(t, configured(address)), "sessions", "revoke", "--all"}, &logs); code != 0 {
		t.Fatalf("revoke: %d, %s", code, &logs)
	}
	b.expect("GET", "/api/v1/history", http.StatusUnauthorized)
}

func TestCopyHistoryCommand(t *testing.T) {
	p := databasetest.PostgreSQL(t)
	provider := oidctest.New(t)
	address, path := freeAddress(t), filepath.Join(t.TempDir(), "varco.db")
	i := start(t, configFor(t, "http://"+address, address, provider.Issuer(), path))
	i.logIn(provider)
	i.stop()
	var logs bytes.Buffer
	args := []string{"history", "copy", "-from", path, "-address", p.Address, "-database", p.Database, "-password-file", p.PasswordFile, "-ca-file", p.CAFile}
	if code := run(t.Context(), args, &logs); code != 0 || !strings.Contains(logs.String(), `"entries":1`) {
		t.Errorf("exit code = %d, %s", code, &logs)
	}
	if code := run(t.Context(), args, &logs); code != 1 || !strings.Contains(logs.String(), database.ErrNotEmpty.Error()) {
		t.Errorf("again: exit code = %d, %s", code, &logs)
	}
	for name, args := range map[string][]string{
		"nothing": {"history", "copy"}, "no address": {"history", "copy", "-from", path}, "more": append(args, "x"), "not a flag": {"history", "copy", "-x"},
	} {
		if code := run(t.Context(), args, &logs); code != 2 {
			t.Errorf("%s: exit code = %d", name, code)
		}
	}
}

func decode(t *testing.T, body string, into any) {
	t.Helper()
	if err := json.Unmarshal([]byte(body), into); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
}
