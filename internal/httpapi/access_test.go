// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	authorizationv1 "k8s.io/api/authorization/v1"

	"github.com/mattia33011/varcogateway/internal/permissions"
	"github.com/mattia33011/varcogateway/internal/permissions/permissionstest"
	"github.com/mattia33011/varcogateway/internal/session"
)

func me(t *testing.T, h http.Handler) (*httptest.ResponseRecorder, Me) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, request("GET", BasePath+"/me", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /me: status %d, body %s", rec.Code, rec.Body)
	}
	fitsContract(t, "GET", "/me", "", rec)
	var out Me
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return rec, out
}

func TestMe(t *testing.T) {
	cluster := permissionstest.Granting(permissionstest.Edit...)
	h := newHandlerWith(t, somebody, cluster)

	_, got := me(t, h)
	if got.User != "oidc:editor@example.com" || !slices.Equal(got.Groups, []string{"oidc:editors"}) ||
		!got.CanEnter || got.Level != Operator || len(got.Actions) != 13 {
		t.Errorf("editor = %+v", got)
	}

	cluster.Grant(permissionstest.Read...)
	rec, got := me(t, h)
	if !got.CanEnter || got.Level != Operator || len(got.Actions) != 0 || !strings.Contains(rec.Body.String(), `"actions":[]`) {
		t.Errorf("reader = %s", rec.Body)
	}

	cluster.Grant()
	rec, got = me(t, h)
	if got.CanEnter || got.Level != Developer || got.User == "" || !strings.Contains(rec.Body.String(), `"actions":[]`) {
		t.Errorf("without permissions = %s", rec.Body)
	}
}

// A Developer sees some APIs by name: they enter, with no action, and reach the
// operations for Developers but not the ones of the Operators.
func TestMeOfADeveloper(t *testing.T) {
	store, _ := testHistory(t)
	list := func(context.Context) ([]string, error) { return []string{"orders", "billing"}, nil }
	h, err := NewHandler(Options{
		Logger: slog.New(slog.DiscardHandler), Authenticate: somebody, History: store,
		Permissions: permissions.New(permissionstest.Granting("get apis/orders"), "apim", permissions.WithApis(list)),
	})
	if err != nil {
		t.Fatal(err)
	}
	rec, got := me(t, h)
	if !got.CanEnter || got.Level != Developer || len(got.Actions) != 0 || !strings.Contains(rec.Body.String(), `"actions":[]`) {
		t.Errorf("developer = %s", rec.Body)
	}
	for path, want := range map[string]int{
		// They are for Developers: with no cluster behind, they say so.
		"/catalog": http.StatusServiceUnavailable, "/me/applications": http.StatusServiceUnavailable,
		"/apis": http.StatusForbidden, "/consumers": http.StatusForbidden, "/history": http.StatusForbidden,
	} {
		if _, p := do(t, h, request("GET", BasePath+path, "")); p.Status != want {
			t.Errorf("GET %s: status %d, want %d", path, p.Status, want)
		}
	}
}

// The panel expects lists, also from who has no groups.
func TestMeWithoutGroups(t *testing.T) {
	for _, groups := range [][]string{nil, {}} {
		h := newHandlerWith(t, func(*http.Request) (session.Identity, error) {
			return session.Identity{User: "oidc:nobody@example.com", Groups: groups}, nil
		}, permissionstest.Granting())
		rec, _ := me(t, h)
		if body := rec.Body.String(); !strings.Contains(body, `"groups":[]`) || !strings.Contains(body, `"actions":[]`) {
			t.Errorf("body = %s", body)
		}
	}
}

// Without the minimum only GET /me answers, whatever the request holds.
func TestWithoutPermissionsOnlyMeAnswers(t *testing.T) {
	// Every write is granted: the minimum alone is missing.
	writes := permissionstest.Edit[len(permissionstest.Read):]
	for name, cluster := range map[string]permissions.Reviews{
		"nothing":     permissionstest.Granting(),
		"writes only": permissionstest.Granting(writes...),
		"all but one": permissionstest.Granting(slices.DeleteFunc(slices.Clone(permissionstest.Edit),
			func(g string) bool { return g == "list keys" })...),
	} {
		t.Run(name, func(t *testing.T) {
			h := newHandlerWith(t, somebody, cluster)
			me(t, h)
			for id, tt := range validRequests {
				if id == "getMe" {
					continue
				}
				rec, p := do(t, h, request(tt.method, BasePath+tt.path, tt.body))
				if p.Status != http.StatusForbidden || p.Code != ProblemCodeForbidden {
					t.Errorf("%s: status %d, code %s", id, p.Status, p.Code)
				}
				fitsContract(t, tt.method, tt.path, tt.body, rec)
			}
		})
	}
}

func TestReaderOnlyReads(t *testing.T) {
	store, _ := testHistory(t)
	h, err := newHandler(Options{
		Logger: slog.New(slog.DiscardHandler), Authenticate: somebody, History: store,
		Permissions: permissions.New(permissionstest.Granting(permissionstest.Read...), "apim"),
	}, operations{}, idle(map[string]int{}))
	if err != nil {
		t.Fatal(err)
	}
	for id, tt := range validRequests {
		if id == "getMe" {
			continue
		}
		want := http.StatusForbidden
		// A Developer asks and withdraws with the entry minimum alone: Varco
		// decides from who owns the request.
		// The recorded calls hold what the callers sent: reading is not enough.
		recorded := id == "getRecording" || id == "getRecordedCall"
		if tt.method == "GET" && !recorded || id == "createRequest" || id == "withdrawRequest" {
			want = http.StatusNotImplemented
		}
		if _, p := do(t, h, request(tt.method, BasePath+tt.path, tt.body)); p.Status != want {
			t.Errorf("%s: status %d, want %d", id, p.Status, want)
		}
	}
}

// Permissions come before validation: who is not allowed learns nothing else.
func TestRefusalComesBeforeValidation(t *testing.T) {
	h := newHandlerWith(t, somebody, permissionstest.Granting(permissionstest.Read...))
	for _, req := range []*http.Request{
		request("POST", BasePath+"/apis", `{"name":"Not_Valid"}`),
		request("POST", BasePath+"/apis", `{"name":`),
		request("DELETE", BasePath+"/apis/Not_Valid", ""),
	} {
		if _, p := do(t, h, req); p.Status != http.StatusForbidden || p.Errors != nil {
			t.Errorf("%s %s: status %d, errors %v", req.Method, req.URL.Path, p.Status, fields(p))
		}
	}
}

// Every request asks the cluster again.
func TestEveryRequestIsReviewed(t *testing.T) {
	cluster := permissionstest.Granting(permissionstest.Edit...)
	h := newHandlerWith(t, somebody, cluster)
	for id, tt := range validRequests {
		before := len(cluster.Asked())
		h.ServeHTTP(httptest.NewRecorder(), request(tt.method, BasePath+tt.path, tt.body))
		if len(cluster.Asked()) == before {
			t.Errorf("%s: no review", id)
		}
	}
	cluster.Grant()
	if _, p := do(t, h, request("GET", BasePath+"/apis", "")); p.Status != http.StatusForbidden {
		t.Errorf("after revocation: status %d", p.Status)
	}
}

func TestClusterThatCannotBeAsked(t *testing.T) {
	cluster := permissionstest.Granting()
	cluster.Fail(errors.New("dial tcp 10.0.0.1:443: connection refused"))
	var logs bytes.Buffer
	h, err := NewHandler(Options{
		Logger: slog.New(slog.NewJSONHandler(&logs, nil)), Authenticate: somebody,
		Permissions: permissions.New(cluster, "apim"),
	})
	if err != nil {
		t.Fatal(err)
	}
	for id, tt := range validRequests {
		rec, p := do(t, h, request(tt.method, BasePath+tt.path, tt.body))
		if p.Status != http.StatusServiceUnavailable || p.Code != ProblemCodeClusterUnavailable {
			t.Errorf("%s: status %d, code %s", id, p.Status, p.Code)
		}
		if strings.Contains(rec.Body.String(), "10.0.0.1") {
			t.Errorf("%s: the reason is disclosed: %s", id, rec.Body)
		}
		fitsContract(t, tt.method, tt.path, tt.body, rec)
	}
	if !strings.Contains(logs.String(), "connection refused") {
		t.Errorf("the reason is not logged: %s", &logs)
	}
}

// A browser that leaves a page gives up its requests: nothing is wrong then.
func TestAbandonedRequestsAreNotErrors(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cluster := permissionstest.Answering(func(context.Context, authorizationv1.SubjectAccessReviewSpec) (authorizationv1.SubjectAccessReviewStatus, error) {
		cancel()
		return authorizationv1.SubjectAccessReviewStatus{}, context.Canceled
	})
	var logs bytes.Buffer
	h, err := NewHandler(Options{
		Logger: slog.New(slog.NewJSONHandler(&logs, nil)), Authenticate: somebody,
		Permissions: permissions.New(cluster, "apim"),
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/me", "/apis"} {
		if _, p := do(t, h, request("GET", BasePath+path, "").WithContext(ctx)); p.Status != http.StatusServiceUnavailable {
			t.Errorf("%s: status %d", path, p.Status)
		}
	}
	if logs.Len() != 0 {
		t.Errorf("logs = %s", &logs)
	}
}

func TestWithoutPermissionsConfigured(t *testing.T) {
	h, err := NewHandler(Options{Logger: slog.New(slog.DiscardHandler), Authenticate: somebody})
	if err != nil {
		t.Fatal(err)
	}
	for id, tt := range validRequests {
		if _, p := do(t, h, request(tt.method, BasePath+tt.path, tt.body)); p.Status != http.StatusForbidden {
			t.Errorf("%s: status %d", id, p.Status)
		}
	}
}

// The contract asks a session for every operation, which is what makes the
// permissions checked. Should one ever not, it must not run.
func TestOperationsRunOnlyWhenAdmitted(t *testing.T) {
	ran := false
	run := requireAdmission(func(context.Context, http.ResponseWriter, *http.Request, any) (any, error) {
		ran = true
		return nil, nil
	}, "CreateApi")
	admitted := func(a *admission) context.Context {
		return context.WithValue(t.Context(), admissionKey{}, a)
	}
	for name, ctx := range map[string]context.Context{
		"no admission":      t.Context(),
		"never checked":     admitted(&admission{}),
		"another operation": admitted(&admission{operation: "listApis"}),
	} {
		if _, err := run(ctx, nil, nil, nil); !errors.Is(err, errNotAdmitted) || ran {
			t.Errorf("%s: ran %t, %v", name, ran, err)
		}
	}
	if _, err := run(admitted(&admission{operation: "createApi"}), nil, nil, nil); err != nil || !ran {
		t.Errorf("admitted: ran %t, %v", ran, err)
	}
	rec := httptest.NewRecorder()
	responder{logger: slog.New(slog.DiscardHandler)}.handlerError(rec, request("GET", "/", ""), errNotAdmitted)
	if rec.Code != http.StatusForbidden {
		t.Errorf("status %d", rec.Code)
	}
}

// No operation may drop the session of the contract.
func TestEveryOperationKeepsTheSecurity(t *testing.T) {
	spec, err := GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	for path, item := range spec.Paths.Map() {
		for method, op := range item.Operations() {
			if op.Security != nil {
				t.Errorf("%s %s overrides the security of the contract", method, path)
			}
		}
	}
	if len(spec.Security) != 1 {
		t.Errorf("security = %v", spec.Security)
	}
}

// Reviews carry the names of the session and nothing else.
func TestReviewsCarryTheSessionNames(t *testing.T) {
	cluster := permissionstest.Granting(permissionstest.Edit...)
	h := newHandlerWith(t, somebody, cluster)
	h.ServeHTTP(httptest.NewRecorder(), request("POST", BasePath+"/apis", `{"name":"orders"}`))
	specs := cluster.Asked()
	if len(specs) != 7 {
		t.Fatalf("%d reviews", len(specs))
	}
	for _, s := range specs {
		if s.User != "oidc:editor@example.com" || !slices.Equal(s.Groups, []string{"oidc:editors"}) ||
			s.UID != "" || s.Extra != nil || s.ResourceAttributes.Namespace != "apim" {
			t.Errorf("review = %+v", s)
		}
	}
}
