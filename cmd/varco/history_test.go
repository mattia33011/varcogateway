// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mattia33011/varcogateway/internal/database"
	"github.com/mattia33011/varcogateway/internal/oidctest"
)

// queryDatabase opens the database of a Varco, running or not, for one query.
func queryDatabase(t *testing.T, path, query string, args ...any) []string {
	t.Helper()
	db, err := database.OpenExisting(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	rows, err := db.QueryContext(context.Background(), query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

const recordedActions = "SELECT actor || ' ' || action || ' ' || outcome FROM history ORDER BY id"

func TestRunRecordsAndPrunesTheHistory(t *testing.T) {
	provider := oidctest.New(t)
	address := freeAddress(t)
	path := filepath.Join(t.TempDir(), "varco.db")
	config := configFor(t, "http://"+address, address, provider.Issuer(), path)
	i := start(t, config)
	i.logIn(provider)
	// Refused, but recorded.
	i.expect("DELETE", "/api/v1/consumers/shop", http.StatusNotFound)
	i.expect("POST", "/auth/logout", http.StatusNoContent)
	want := []string{
		"oidc:editor@example.com session.login success",
		"oidc:editor@example.com consumer.delete failure",
		"oidc:editor@example.com session.logout success",
	}
	if got := queryDatabase(t, path, recordedActions); !slices.Equal(got, want) {
		t.Errorf("history = %q", got)
	}
	if got := strings.Count(i.Logs(), `"msg":"history"`); got != 3 {
		t.Errorf("%d audit lines: %s", got, i.Logs())
	}
	i.stop()

	// The login is made two days old: a retention of one day removes it at
	// startup, the default of 90 days would not.
	queryDatabase(t, path, "UPDATE history SET created_at = ? WHERE action = 'session.login' RETURNING id",
		time.Now().Add(-48*time.Hour).UnixMilli())
	again := start(t, config)
	again.stop()
	if got := queryDatabase(t, path, recordedActions); !slices.Equal(got, want) {
		t.Errorf("after a restart with the default retention: %q", got)
	}
	short := start(t, config+"history:\n  retentionDays: 1\n")
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(short.Logs(), "old history removed") {
		if time.Now().After(deadline) {
			t.Fatalf("not pruned: %s", short.Logs())
		}
		time.Sleep(10 * time.Millisecond)
	}
	short.stop()
	if got := queryDatabase(t, path, recordedActions); !slices.Equal(got, want[1:]) {
		t.Errorf("after a retention of one day: %q", got)
	}
}

// A key value sent in place of an identifier is in the path of the request,
// which several lines of the log repeat.
func TestKeyValuesInPathsAreNotLogged(t *testing.T) {
	i := start(t, validConfig(t))
	const path = "/api/v1/consumers/shop/keys/vk_8f3kQ0aZ2m-x_y"
	// Refused for its origin, then for its session.
	i.post(path, "https://evil.example.net")
	req := i.newRequest(http.MethodDelete, "http://"+i.address+path, "http://varco.example.com")
	if res := i.send(req); res.status != http.StatusUnauthorized {
		t.Fatalf("status %d, body %s", res.status, res.body)
	}
	i.stop()
	if logs := i.Logs(); strings.Contains(logs, "8f3kQ0aZ2m") ||
		strings.Count(logs, "/api/v1/consumers/shop/keys/vk_redacted\"") < 3 {
		t.Errorf("logs = %s", logs)
	}
}

// A broken database stops the panel, not what watches the cluster.
func TestClusterChecksRunWithABrokenDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "varco.db")
	if err := os.WriteFile(path, []byte("this is a text file, long enough to have no sqlite header at all"), 0o600); err != nil {
		t.Fatal(err)
	}
	i := start(t, configFor(t, "http://localhost:8080", "127.0.0.1:0", "http://127.0.0.1:1", path)+oneGateway)
	i.expect("GET", "/readyz", http.StatusOK)
	deadline := time.Now().Add(10 * time.Second)
	for _, message := range []string{"the database cannot be opened", "gateway unavailable", "old history not removed"} {
		for !strings.Contains(i.Logs(), message) {
			if time.Now().After(deadline) {
				t.Fatalf("no %q: %s", message, i.Logs())
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
}

// The history read through the API: what was recorded, newest first, in pages.
func TestRunServesTheHistory(t *testing.T) {
	provider := oidctest.New(t)
	address := freeAddress(t)
	path := filepath.Join(t.TempDir(), "varco.db")
	i := start(t, configFor(t, "http://"+address, address, provider.Issuer(), path))
	i.logIn(provider)
	i.expect("DELETE", "/api/v1/consumers/shop", http.StatusNotFound)

	type page struct {
		Items []struct {
			ID, Action, Outcome, ResourceType string
		} `json:"items"`
		NextCursor string `json:"nextCursor"`
	}
	read := func(target string) page {
		t.Helper()
		var p page
		if err := json.Unmarshal([]byte(i.expect("GET", target, http.StatusOK).body), &p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	first := read("/api/v1/history?limit=1")
	if len(first.Items) != 1 || first.Items[0].Action != "consumer.delete" || first.Items[0].Outcome != "failure" || first.NextCursor == "" {
		t.Fatalf("first page %+v", first)
	}
	second := read("/api/v1/history?limit=1&cursor=" + first.NextCursor)
	if len(second.Items) != 1 || second.Items[0].Action != "session.login" || second.NextCursor != "" {
		t.Fatalf("second page %+v", second)
	}
	if p := read("/api/v1/history?resourceType=consumer"); len(p.Items) != 1 {
		t.Errorf("consumer entries %+v", p)
	}
	i.expect("GET", "/api/v1/history?cursor=nope", http.StatusUnprocessableEntity)
	i.expect("GET", "/api/v1/history?limit=201", http.StatusUnprocessableEntity)
	i.stop()
}
