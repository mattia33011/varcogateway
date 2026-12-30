// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/mattia33011/varcogateway/internal/httpapi"
	"github.com/mattia33011/varcogateway/internal/live"
	"github.com/mattia33011/varcogateway/internal/permissions"
	"github.com/mattia33011/varcogateway/internal/permissions/permissionstest"
	"github.com/mattia33011/varcogateway/internal/session"
)

var panel = fstest.MapFS{
	".gitkeep":              {},
	"index.html":            {Data: []byte("<!doctype html><title>panel</title>")},
	"favicon.svg":           {Data: []byte("<svg/>")},
	"assets/app-1a2b3c.js":  {Data: []byte("console.log(1)")},
	"assets/app-1a2b3c.css": {Data: []byte("body{}")},
}

// testURL is the public address of the servers under test.
const testURL = "https://varco.example.com"

func newTestServer(t *testing.T, files fs.FS, logs io.Writer) *Server {
	t.Helper()
	s, err := New(Options{
		Logger:    slog.New(slog.NewJSONHandler(logs, nil)),
		Web:       files,
		PublicURL: testURL,
		Authenticate: func(*http.Request) (session.Identity, error) {
			return session.Identity{User: "oidc:editor@example.com"}, nil
		},
		Permissions: permissions.New(permissionstest.Granting(permissionstest.Edit...), "apim"),
		Live:        live.NewHub(),
		Login: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/plain")
			_, _ = io.WriteString(w, "login handler "+r.URL.Path) //nolint:gosec // plain text, in a test
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// get sends a request as the panel does.
func get(h http.Handler, method, target string) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(context.Background(), method, target, nil)
	req.Header.Set("Origin", testURL)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestWebPanel(t *testing.T) {
	h := newTestServer(t, panel, io.Discard).Handler()
	const index = "<!doctype html>"

	tests := map[string]struct {
		method, target string
		status         int
		contentType    string
		cache          string
		body           string
	}{
		"root":          {"GET", "/", 200, "text/html", "no-cache", index},
		"index":         {"GET", "/index.html", 200, "text/html", "no-cache", index},
		"client route":  {"GET", "/apis/orders", 200, "text/html", "no-cache", index},
		"with query":    {"GET", "/history?resourceName=a", 200, "text/html", "no-cache", index},
		"directory":     {"GET", "/assets", 200, "text/html", "no-cache", index},
		"hidden file":   {"GET", "/.gitkeep", 404, "", "", ""},
		"file":          {"GET", "/favicon.svg", 200, "image/svg+xml", "no-cache", "<svg/>"},
		"script":        {"GET", "/assets/app-1a2b3c.js", 200, "text/javascript", "immutable", "console.log"},
		"style":         {"GET", "/assets/app-1a2b3c.css", 200, "text/css", "immutable", "body{}"},
		"missing asset": {"GET", "/assets/old.js", 404, "", "", ""},
		"head":          {"HEAD", "/", 200, "text/html", "no-cache", ""},
		"write refused": {"POST", "/", 405, "application/problem+json", "", ""},
		"api not panel": {"GET", "/api/nothing", 404, "application/problem+json", "", ""},
		"api root":      {"GET", "/api", 404, "application/problem+json", "", ""},
		"api":           {"GET", "/api/v1/history", 503, "application/problem+json", "", "databaseUnavailable"},
		"api invalid":   {"GET", "/api/v1/apis/Bad_Name", 422, "application/problem+json", "", "validationFailed"},
		"login":         {"GET", "/auth/login", 200, "text/plain", "", "login handler /auth/login"},
		"logout":        {"POST", "/auth/logout", 200, "text/plain", "", "login handler /auth/logout"},
		"auth root":     {"GET", "/auth", 200, "text/plain", "", "login handler /auth"},
		"healthz":       {"GET", "/healthz", 200, "text/plain", "no-store", "ok"},
		"healthz head":  {"HEAD", "/healthz", 200, "text/plain", "no-store", ""},
		"healthz write": {"POST", "/healthz", 405, "application/problem+json", "", ""},
		"traversal":     {"GET", "/assets/%2e%2e/%2e%2e/.gitkeep", 404, "", "", ""},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			rec := get(h, tt.method, tt.target)
			if rec.Code != tt.status {
				t.Fatalf("status = %d, want %d, body %s", rec.Code, tt.status, rec.Body)
			}
			if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, tt.contentType) {
				t.Errorf("Content-Type = %q, want %q", got, tt.contentType)
			}
			if got := rec.Header().Get("Cache-Control"); !strings.Contains(got, tt.cache) {
				t.Errorf("Cache-Control = %q, want %q", got, tt.cache)
			}
			if !strings.Contains(rec.Body.String(), tt.body) {
				t.Errorf("body = %q, want %q", rec.Body, tt.body)
			}
		})
	}
}

func TestWithoutLogin(t *testing.T) {
	s, err := New(Options{Logger: slog.New(slog.DiscardHandler), Web: panel})
	if err != nil {
		t.Fatal(err)
	}
	if rec := get(s.Handler(), "GET", "/auth/login"); rec.Code != http.StatusNotFound {
		t.Errorf("login: status = %d", rec.Code)
	}
	if rec := get(s.Handler(), "GET", "/api/v1/apis"); rec.Code != http.StatusUnauthorized {
		t.Errorf("api: status = %d", rec.Code)
	}
}

func TestWebPanelNotBuilt(t *testing.T) {
	h := newTestServer(t, fstest.MapFS{".gitkeep": {}}, io.Discard).Handler()
	rec := get(h, "GET", "/")
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "not included in this build") {
		t.Errorf("status %d, body %q", rec.Code, rec.Body)
	}
}

func TestReadiness(t *testing.T) {
	s := newTestServer(t, panel, io.Discard)
	if rec := get(s.Handler(), "GET", "/readyz"); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("before serving: status = %d", rec.Code)
	}
	s.ready.Store(true)
	if rec := get(s.Handler(), "GET", "/readyz"); rec.Code != http.StatusOK {
		t.Errorf("serving: status = %d", rec.Code)
	}
}

// With other replicas, one that stops goes on answering until nothing is sent to it.
func TestDrain(t *testing.T) {
	s := newTestServer(t, panel, io.Discard)
	s.drain = 500 * time.Millisecond
	server := httptest.NewUnstartedServer(nil)
	address := server.Listener.Addr().String()
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx, server.Listener) }()
	ask := func(path string) (status int, closes bool) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+address+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		return res.StatusCode, res.Close
	}
	if status, closes := ask("/readyz"); status != http.StatusOK || closes {
		t.Fatalf("status %d, closes %t", status, closes)
	}
	stop()
	for deadline := time.Now().Add(400 * time.Millisecond); ; {
		if status, _ := ask("/readyz"); status == http.StatusServiceUnavailable {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("still ready")
		}
	}
	if status, closes := ask("/healthz"); status != http.StatusOK || !closes {
		t.Errorf("status %d, closes %t", status, closes)
	}
	if err := <-done; err != nil {
		t.Error(err)
	}
}

func TestReadinessWaitsForTheRest(t *testing.T) {
	var rest atomic.Bool
	s, err := New(Options{Logger: slog.New(slog.DiscardHandler), Web: panel, PublicURL: testURL, Ready: rest.Load})
	if err != nil {
		t.Fatal(err)
	}
	s.ready.Store(true)
	status := func() int { return get(s.Handler(), "GET", "/readyz").Code }
	if status() != http.StatusServiceUnavailable {
		t.Error("ready before the rest")
	}
	rest.Store(true)
	if status() != http.StatusOK {
		t.Error("not ready")
	}
	// A database that goes away later takes no replica out: none would be left.
	rest.Store(false)
	if status() != http.StatusOK {
		t.Error("no longer ready")
	}
}

func TestServeUntilCancelled(t *testing.T) {
	var logs bytes.Buffer
	s := newTestServer(t, panel, &logs)
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx, ln) }()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+ln.Addr().String()+"/readyz", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if err := res.Body.Close(); err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusOK {
		t.Errorf("status = %d", res.StatusCode)
	}

	// An open stream of changes, which never ends by itself, is ended too.
	req, err = http.NewRequestWithContext(context.Background(), http.MethodGet, "http://"+ln.Addr().String()+"/api/v1/changes", nil)
	if err != nil {
		t.Fatal(err)
	}
	stream, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stream.Body.Close() }()
	if ct := stream.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("Content-Type = %q, status = %d", ct, stream.StatusCode)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	// net/http waits 5 seconds for a connection that was opened and never used, which
	// the client can leave. A stream that is not ended gives an error, above.
	case <-time.After(2 * shutdownTimeout):
		t.Fatal("did not stop")
	}
	if s.ready.Load() {
		t.Error("still ready after shutdown")
	}
}

func TestRequestsAreLogged(t *testing.T) {
	var logs bytes.Buffer
	h := newTestServer(t, panel, &logs).Handler()
	get(h, "GET", "/healthz")
	if logs.Len() != 0 {
		t.Errorf("probes are logged above debug: %s", &logs)
	}
	get(h, "GET", "/api/v1/apis/Bad_Name?token=hidden")
	var entry struct {
		Msg, Method, Path string
		Status            int
	}
	if err := json.Unmarshal(logs.Bytes(), &entry); err != nil {
		t.Fatalf("%q: %v", &logs, err)
	}
	if entry.Msg != "request" || entry.Method != "GET" || entry.Path != "/api/v1/apis/Bad_Name" || entry.Status != 422 {
		t.Errorf("entry = %+v", entry)
	}
	if strings.Contains(logs.String(), "hidden") {
		t.Error("the query is logged")
	}
}

func TestPanicBecomesProblem(t *testing.T) {
	var logs bytes.Buffer
	h := recoverPanics(slog.New(slog.NewJSONHandler(&logs, nil)), http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("secret detail")
	}))
	rec := get(h, "GET", "/")
	var p httpapi.Problem
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusInternalServerError || p.Code != httpapi.ProblemCodeInternal {
		t.Errorf("status %d, code %s", rec.Code, p.Code)
	}
	if strings.Contains(rec.Body.String(), "secret detail") || !strings.Contains(logs.String(), "secret detail") {
		t.Errorf("body %s, logs %s", rec.Body, &logs)
	}
}
