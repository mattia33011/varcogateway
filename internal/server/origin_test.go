// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mattia33011/varcogateway/internal/httpapi"
	"github.com/mattia33011/varcogateway/internal/permissions"
	"github.com/mattia33011/varcogateway/internal/permissions/permissionstest"
	"github.com/mattia33011/varcogateway/internal/session"
)

// from sends a request with the given Origin headers.
func from(h http.Handler, method, target string, origins ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(context.Background(), method, target, nil)
	for _, o := range origins {
		req.Header.Add("Origin", o)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func isOriginRejection(t *testing.T, rec *httptest.ResponseRecorder) bool {
	t.Helper()
	var p httpapi.Problem
	return rec.Code == http.StatusForbidden && json.Unmarshal(rec.Body.Bytes(), &p) == nil &&
		p.Code == httpapi.ProblemCodeOriginRejected
}

// guarded is a server that counts what gets past the check.
func guarded(t *testing.T, publicURL string) (http.Handler, *int) {
	t.Helper()
	reached := new(int)
	s, err := New(Options{
		Logger: slog.New(slog.DiscardHandler), Web: panel, PublicURL: publicURL,
		Authenticate: func(*http.Request) (session.Identity, error) {
			*reached++
			return session.Identity{User: "oidc:editor@example.com"}, nil
		},
		Permissions: permissions.New(permissionstest.Granting(permissionstest.Edit...), "apim"),
		Login:       http.HandlerFunc(func(http.ResponseWriter, *http.Request) { *reached++ }),
	})
	if err != nil {
		t.Fatal(err)
	}
	return s.Handler(), reached
}

// Every operation of the contract that changes something is covered, and so are
// the logout and addresses that do not exist.
func changingRequests(t *testing.T) []struct{ method, path string } {
	t.Helper()
	spec, err := httpapi.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	parameters := strings.NewReplacer("{apiName}", "orders", "{consumerName}", "shop", "{keyId}", "abc")
	out := []struct{ method, path string }{
		{"POST", "/auth/logout"}, {"POST", "/auth/login"}, {"PATCH", "/api/v1/apis"},
		{"POST", "/api/v1/me"}, {"POST", "/"}, {"DELETE", "/anything"}, {"POST", "/healthz"},
		{"TRACE", "/api/v1/apis"}, {"PURGE", "/api/v1/apis"},
	}
	for path, item := range spec.Paths.Map() {
		for method := range item.Operations() {
			if method != http.MethodGet {
				out = append(out, struct{ method, path string }{method, httpapi.BasePath + parameters.Replace(path)})
			}
		}
	}
	return out
}

func TestChangesNeedTheOrigin(t *testing.T) {
	const own = "https://varco.example.com"
	h, reached := guarded(t, own)
	refused := map[string][]string{
		"missing":        nil,
		"empty":          {""},
		"null":           {"null"},
		"another site":   {"https://evil.example.net"},
		"longer host":    {own + ".evil.net"},
		"subdomain":      {"https://x.varco.example.com"},
		"other scheme":   {"http://varco.example.com"},
		"other port":     {own + ":8443"},
		"trailing slash": {own + "/"},
		"two origins":    {own, "https://evil.example.net"},
		"twice":          {own, own},
		"a list":         {own + " https://evil.example.net"},
	}
	for _, r := range changingRequests(t) {
		for name, origins := range refused {
			if rec := from(h, r.method, r.path, origins...); !isOriginRejection(t, rec) {
				t.Errorf("%s %s, %s: status %d, body %s", r.method, r.path, name, rec.Code, rec.Body)
			}
		}
	}
	if *reached != 0 {
		t.Errorf("%d refused requests got through", *reached)
	}
	for _, r := range changingRequests(t) {
		if rec := from(h, r.method, r.path, own); isOriginRejection(t, rec) {
			t.Errorf("%s %s from the panel: %s", r.method, r.path, rec.Body)
		}
	}
	if *reached == 0 {
		t.Error("nothing got through from the panel")
	}
}

// A Referer is not a substitute, and a read needs neither.
func TestReadsNeedNoOrigin(t *testing.T) {
	h, _ := guarded(t, "https://varco.example.com")
	for _, method := range []string{"GET", "HEAD", "OPTIONS"} {
		for _, path := range []string{"/", "/api/v1/apis", "/auth/login", "/healthz"} {
			rec := from(h, method, path)
			if isOriginRejection(t, rec) {
				t.Errorf("%s %s: refused", method, path)
			}
			// CORS is not enabled.
			if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
				t.Errorf("%s %s: Access-Control-Allow-Origin = %q", method, path, got)
			}
		}
	}
	req := httptest.NewRequestWithContext(context.Background(), "POST", "/auth/logout", nil)
	req.Header.Set("Referer", "https://varco.example.com/apis")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if !isOriginRejection(t, rec) {
		t.Errorf("referer: status %d", rec.Code)
	}
}

// Browsers send the origin in lower case and without the default port.
func TestOriginOfThePublicAddress(t *testing.T) {
	for publicURL, origin := range map[string]string{
		"http://localhost:8080":            "http://localhost:8080",
		"https://Varco.Example.COM":        "https://varco.example.com",
		"HTTPS://varco.example.com:443":    "https://varco.example.com",
		"http://varco.example.com:80":      "http://varco.example.com",
		"http://varco.example.com:443":     "http://varco.example.com:443",
		"https://varco.example.com:80":     "https://varco.example.com:80",
		"https://varco.example.com:":       "https://varco.example.com",
		"http://[::1]:8080":                "http://[::1]:8080",
		"https://[2001:DB8::1]":            "https://[2001:db8::1]",
		"https://varco.example.com:8443":   "https://varco.example.com:8443",
		"https://varco.example.com/ignore": "https://varco.example.com",
	} {
		h, _ := guarded(t, publicURL)
		if rec := from(h, "POST", "/auth/logout", origin); isOriginRejection(t, rec) {
			t.Errorf("%s: origin %s refused", publicURL, origin)
		}
	}
}

func TestWithoutPublicAddressNothingChanges(t *testing.T) {
	for _, publicURL := range []string{"", "varco.example.com", "://"} {
		h, _ := guarded(t, publicURL)
		for _, origins := range [][]string{nil, {""}, {"null"}, {publicURL}, {"://"}} {
			if rec := from(h, "POST", "/auth/logout", origins...); !isOriginRejection(t, rec) {
				t.Errorf("%q with %v: status %d", publicURL, origins, rec.Code)
			}
		}
	}
}

func TestOriginRejectionsAreLogged(t *testing.T) {
	var logs strings.Builder
	h := newTestServer(t, panel, io.Writer(&logs)).Handler()
	from(h, "POST", "/auth/logout", "https://evil.example.net")
	if !strings.Contains(logs.String(), "evil.example.net") {
		t.Errorf("logs = %s", &logs)
	}
}
