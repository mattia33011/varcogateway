// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers/gorillamux"

	"github.com/mattia33011/varcogateway/internal/history"
	"github.com/mattia33011/varcogateway/internal/permissions"
	"github.com/mattia33011/varcogateway/internal/permissions/permissionstest"
	"github.com/mattia33011/varcogateway/internal/session"
)

// somebody is the session of every request that has one.
func somebody(*http.Request) (session.Identity, error) {
	return session.Identity{User: "oidc:editor@example.com", Groups: []string{"oidc:editors"}}, nil
}

func noSession(*http.Request) (session.Identity, error) {
	return session.Identity{}, errors.New("no session")
}

// newTestHandler serves the contract to somebody who may do everything.
func newTestHandler(t *testing.T, auth Authenticator) http.Handler {
	t.Helper()
	return newHandlerWith(t, auth, permissionstest.Granting(permissionstest.Edit...))
}

func newHandlerWith(t *testing.T, auth Authenticator, cluster permissions.Reviews) http.Handler {
	t.Helper()
	store, _ := testHistory(t)
	return newHandlerWithHistory(t, auth, cluster, store)
}

func newHandlerWithHistory(t *testing.T, auth Authenticator, cluster permissions.Reviews, store *history.Store) http.Handler {
	t.Helper()
	h, err := NewHandler(Options{
		Logger: slog.New(slog.DiscardHandler), Authenticate: auth,
		Permissions: permissions.New(cluster, "apim"), History: store,
	})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func request(method, target, body string) *http.Request {
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequestWithContext(context.Background(), method, target, r)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	return req
}

// do serves the request and checks that the answer is a well formed problem.
func do(t *testing.T, h http.Handler, req *http.Request) (*httptest.ResponseRecorder, Problem) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if ct := rec.Header().Get("Content-Type"); ct != "application/problem+json" {
		t.Fatalf("Content-Type = %q, body %s", ct, rec.Body)
	}
	var p Problem
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		t.Fatalf("body %q: %v", rec.Body, err)
	}
	if p.Status != rec.Code || p.Title == "" || !p.Code.Valid() {
		t.Fatalf("problem %+v with status %d", p, rec.Code)
	}
	return rec, p
}

func fields(p Problem) []string {
	var out []string
	if p.Errors != nil {
		for _, e := range *p.Errors {
			out = append(out, e.Field)
		}
	}
	return out
}

var validRequests = map[string]struct{ method, path, body string }{
	"getMe":               {"GET", "/me", ""},
	"listGateways":        {"GET", "/gateways", ""},
	"listBackendServices": {"GET", "/backend-services", ""},
	"listApis":            {"GET", "/apis", ""},
	"createApi":           {"POST", "/apis", `{"name":"orders"}`},
	"getApi":              {"GET", "/apis/orders", ""},
	"deleteApi":           {"DELETE", "/apis/orders", ""},
	"saveDraft":           {"PUT", "/apis/orders/draft", `{"draftRevision":"1","draft":{"protection":"protected"}}`},
	"deployApi":           {"POST", "/apis/orders/deploy", `{"draftRevision":"1"}`},
	"withdrawApi":         {"POST", "/apis/orders/withdraw", ""},
	"discardChanges":      {"POST", "/apis/orders/discard-changes", `{"draftRevision":"1"}`},
	"grantAccess":         {"PUT", "/apis/orders/access/shop", ""},
	"removeAccess":        {"DELETE", "/apis/orders/access/shop", ""},
	"addKeyToApi":         {"POST", "/apis/orders/keys", `{"name":"shop"}`},
	"getApiYaml":          {"GET", "/apis/orders/yaml", ""},
	"listConsumers":       {"GET", "/consumers", ""},
	"createConsumer":      {"POST", "/consumers", `{"name":"shop"}`},
	"getConsumer":         {"GET", "/consumers/shop", ""},
	"deleteConsumer":      {"DELETE", "/consumers/shop", ""},
	"createKey":           {"POST", "/consumers/shop/keys", `{"note":"ci"}`},
	"revokeKey":           {"DELETE", "/consumers/shop/keys/abc", ""},
	"listHistory":         {"GET", "/history?limit=10&resourceType=api", ""},
	"listReleases":        {"GET", "/releases", ""},
	"updateConsumer":      {"PATCH", "/consumers/shop", `{"owner":"oidc:dana@example.com","maxKeys":8}`},
	"streamChanges":       {"GET", "/changes", ""},
	"listCatalog":         {"GET", "/catalog", ""},
	"getCatalogApi":       {"GET", "/catalog/orders", ""},
	"listRequests":        {"GET", "/requests?state=pending", ""},
	"createRequest":       {"POST", "/requests", `{"apiName":"orders","application":"shop"}`},
	"withdrawRequest":     {"POST", "/requests/req-1/withdraw", ""},
	"approveRequest":      {"POST", "/requests/req-1/approve", `{"reason":"ok"}`},
	"rejectRequest":       {"POST", "/requests/req-1/reject", ""},
	"listMyApplications":  {"GET", "/me/applications", ""},
	"duplicateApi":        {"POST", "/apis/orders/duplicate", `{"name":"orders-v2"}`},
	"promoteApi":          {"POST", "/apis/orders/promote", `{"name":"orders-prod","sourceRevision":"1"}`},
	"sendTestRequest":     {"POST", "/apis/orders/test-request", `{"method":"POST","path":"/secret-path","key":"secret-key"}`},
	"getRecording":        {"GET", "/apis/orders/recording", ""},
	"startRecording":      {"POST", "/apis/orders/recording", ""},
	"stopRecording":       {"DELETE", "/apis/orders/recording", ""},
	"getRecordedCall":     {"GET", "/apis/orders/recording/calls/1", ""},
	"getDeployNotes":      {"GET", "/apis/orders/deploy-notes", ""},
	"getApiTraffic":       {"GET", "/apis/orders/traffic?period=1h", ""},
	"replaceKey":          {"POST", "/consumers/shop/keys/abc/replace", `{"oldExpiresAt":"2030-01-02T03:04:05Z"}`},
	"updateKey":           {"PATCH", "/consumers/shop/keys/abc", `{"expiresAt":"2030-01-02T03:04:05Z"}`},
}

// fitsContract checks that the contract allows an answer to a request.
func fitsContract(t *testing.T, method, path, body string, rec *httptest.ResponseRecorder) {
	t.Helper()
	spec, err := GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	spec.Servers = nil
	router, err := gorillamux.NewRouter(spec)
	if err != nil {
		t.Fatal(err)
	}
	unprefixed := request(method, path, body)
	route, params, err := router.FindRoute(unprefixed)
	if err != nil {
		t.Fatal(err)
	}
	input := &openapi3filter.ResponseValidationInput{
		RequestValidationInput: &openapi3filter.RequestValidationInput{Request: unprefixed, PathParams: params, Route: route},
		Status:                 rec.Code,
		Header:                 rec.Header(),
		Options:                &openapi3filter.Options{IncludeResponseStatus: true},
	}
	input.SetBodyBytes(rec.Body.Bytes())
	if err := openapi3filter.ValidateResponse(context.Background(), input); err != nil {
		t.Error(err)
	}
}

func TestInvalidRequests(t *testing.T) {
	h := newTestHandler(t, somebody)
	long := strings.Repeat("a", 64)

	tests := map[string]struct {
		method, path, body string
		fields             []string
	}{
		"name pattern":              {"POST", "/apis", `{"name":"Not_Valid"}`, []string{"name"}},
		"name too long":             {"POST", "/consumers", `{"name":"` + long + `"}`, []string{"name"}},
		"name missing":              {"POST", "/apis", `{}`, []string{"name"}},
		"name wrong type":           {"POST", "/apis", `{"name":5}`, []string{"name"}},
		"body missing":              {"POST", "/apis", "", []string{"body"}},
		"body not json":             {"POST", "/apis", `{"name":`, []string{"body"}},
		"body not an object":        {"POST", "/apis", `[]`, []string{"body"}},
		"path parameter":            {"GET", "/apis/Not_Valid", "", []string{"apiName"}},
		"second path param":         {"PUT", "/apis/orders/access/Bad_Name", "", []string{"consumerName"}},
		"note too long":             {"POST", "/consumers/shop/keys", `{"note":"` + strings.Repeat("a", 201) + `"}`, []string{"note"}},
		"limit too high":            {"GET", "/history?limit=201", "", []string{"limit"}},
		"limit too low":             {"GET", "/history?limit=0", "", []string{"limit"}},
		"limit not a number":        {"GET", "/history?limit=ten", "", []string{"limit"}},
		"unknown enum":              {"GET", "/history?resourceType=pod", "", []string{"resourceType"}},
		"required is not defaulted": {"PUT", "/apis/orders/draft", `{"draftRevision":"1","draft":{}}`, []string{"draft.protection"}},
		"nested pattern": {
			"PUT", "/apis/orders/draft",
			`{"draftRevision":"1","draft":{"protection":"public","address":{"pathPrefix":"orders"}}}`,
			[]string{"draft.address.pathPrefix"},
		},
		"every error at once": {
			"PUT", "/apis/orders/draft",
			`{"draft":{"protection":"public","timeoutSeconds":0,"rateLimit":{"requests":0,"unit":"day"}}}`,
			[]string{"draft.rateLimit.requests", "draft.rateLimit.unit", "draft.timeoutSeconds", "draftRevision"},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			_, p := do(t, h, request(tt.method, BasePath+tt.path, tt.body))
			if p.Status != http.StatusUnprocessableEntity || p.Code != ProblemCodeValidationFailed {
				t.Fatalf("status %d, code %s", p.Status, p.Code)
			}
			got := fields(p)
			slices.Sort(got)
			if !slices.Equal(got, tt.fields) {
				t.Errorf("fields = %v, want %v (%+v)", got, tt.fields, *p.Errors)
			}
			for _, e := range *p.Errors {
				if e.Message == "" || strings.Contains(e.Message, "\n") {
					t.Errorf("message = %q", e.Message)
				}
			}
		})
	}
}

func TestWrongContentType(t *testing.T) {
	h := newTestHandler(t, somebody)
	req := request("POST", BasePath+"/apis", `{"name":"orders"}`)
	req.Header.Set("Content-Type", "text/plain")
	_, p := do(t, h, req)
	if p.Status != http.StatusUnprocessableEntity || p.Code != ProblemCodeValidationFailed {
		t.Errorf("status %d, code %s", p.Status, p.Code)
	}
}

func TestBodyTooLarge(t *testing.T) {
	h := newTestHandler(t, somebody)
	body := `{"name":"orders","padding":"` + strings.Repeat("a", maxBodyBytes) + `"}`
	_, p := do(t, h, request("POST", BasePath+"/apis", body))
	if p.Status != http.StatusRequestEntityTooLarge || p.Code != ProblemCodeValidationFailed {
		t.Errorf("status %d, code %s", p.Status, p.Code)
	}
}

func TestUnknownRoutes(t *testing.T) {
	h := newTestHandler(t, somebody)
	for name, req := range map[string]*http.Request{
		"unknown path":   request("GET", BasePath+"/nothing", ""),
		"unknown method": request("PATCH", BasePath+"/apis", ""),
		"base path":      request("GET", BasePath, ""),
		"other version":  request("GET", "/api/v2/apis", ""),
	} {
		t.Run(name, func(t *testing.T) {
			_, p := do(t, h, req)
			if p.Status != http.StatusNotFound || p.Code != ProblemCodeNotFound {
				t.Errorf("status %d, code %s", p.Status, p.Code)
			}
		})
	}
}

func TestWithoutAuthenticationEverythingIsRefused(t *testing.T) {
	for name, auth := range map[string]Authenticator{
		"none configured": nil,
		"rejecting":       noSession,
	} {
		t.Run(name, func(t *testing.T) {
			_, p := do(t, newTestHandler(t, auth), request("GET", BasePath+"/apis", ""))
			if p.Status != http.StatusUnauthorized || p.Code != ProblemCodeUnauthenticated {
				t.Errorf("status %d, code %s", p.Status, p.Code)
			}
		})
	}
}

// Not even an invalid request gets past the authentication.
func TestEveryOperationNeedsASession(t *testing.T) {
	cluster := permissionstest.Granting(permissionstest.Edit...)
	h := newHandlerWith(t, noSession, cluster)
	// Without a session the cluster is not even asked.
	defer func() {
		if asked := cluster.Asked(); len(asked) != 0 {
			t.Errorf("%d reviews without a session", len(asked))
		}
	}()
	for id, tt := range validRequests {
		t.Run(id, func(t *testing.T) {
			_, p := do(t, h, request(tt.method, BasePath+tt.path, tt.body))
			if p.Status != http.StatusUnauthorized || p.Code != ProblemCodeUnauthenticated {
				t.Errorf("status %d, code %s", p.Status, p.Code)
			}
		})
	}
	_, p := do(t, h, request("POST", BasePath+"/apis", `{"name":"Not_Valid"}`))
	if p.Status != http.StatusUnauthorized || p.Errors != nil {
		t.Errorf("invalid request: status %d, errors %v", p.Status, fields(p))
	}
}

func TestSessionsThatCannotBeChecked(t *testing.T) {
	h := newTestHandler(t, func(*http.Request) (session.Identity, error) {
		return session.Identity{}, fmt.Errorf("lookup: %w", ErrSessionsUnavailable)
	})
	for name, req := range map[string]*http.Request{
		"valid request":   request("GET", BasePath+"/apis", ""),
		"invalid request": request("POST", BasePath+"/apis", `{}`),
	} {
		t.Run(name, func(t *testing.T) {
			_, p := do(t, h, req)
			if p.Status != http.StatusServiceUnavailable || p.Code != ProblemCodeDatabaseUnavailable {
				t.Errorf("status %d, code %s", p.Status, p.Code)
			}
		})
	}
}

func TestUnexpectedErrorsAreNotDisclosed(t *testing.T) {
	rec := httptest.NewRecorder()
	responder{logger: slog.New(slog.DiscardHandler)}.handlerError(rec, request("GET", "/", ""), errors.New("secret detail"))
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "secret detail") {
		t.Errorf("status %d, body %s", rec.Code, rec.Body)
	}
}
