// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/database"
	"github.com/mattia33011/varcogateway/internal/history"
	"github.com/mattia33011/varcogateway/internal/permissions"
	"github.com/mattia33011/varcogateway/internal/permissions/permissionstest"
)

// testHistory is a history in a fresh database.
func testHistory(t *testing.T) (*history.Store, *sql.DB) {
	t.Helper()
	return testHistoryLogging(t, slog.New(slog.DiscardHandler))
}

// testHistoryLogging is a history whose lines go to the given logger.
func testHistoryLogging(t *testing.T, logger *slog.Logger) (*history.Store, *sql.DB) {
	t.Helper()
	d := database.New(filepath.Join(t.TempDir(), "varco.db"), slog.New(slog.DiscardHandler))
	t.Cleanup(func() {
		if err := d.Close(); err != nil {
			t.Error(err)
		}
	})
	db, err := d.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return history.NewStore(d.Conn, logger), db
}

// entries reads the history, one text per entry.
func entries(t *testing.T, db *sql.DB) []string {
	t.Helper()
	rows, err := db.QueryContext(context.Background(), `SELECT actor || ' ' || action || ' ' || resource_type ||
		' name=' || COALESCE(resource_name, '') || ' related=' || COALESCE(related_name, '') || ' ' || outcome ||
		CASE WHEN completed_at IS NULL THEN ' unconfirmed' ELSE '' END FROM history ORDER BY id`)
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
		out = append(out, strings.TrimPrefix(s, "oidc:editor@example.com "))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// idle stands for the operations, none of which does anything: it counts those
// that would have run and answers that they are not implemented. The tests that
// use it stay true as the operations are implemented.
func idle(ran map[string]int) StrictMiddlewareFunc {
	return func(_ StrictHandlerFunc, operationID string) StrictHandlerFunc {
		return func(context.Context, http.ResponseWriter, *http.Request, any) (any, error) {
			ran[contractName(operationID)]++
			return nil, errNotImplemented
		}
	}
}

// served builds the handler of the contract around the given operations, for
// somebody who may do everything.
func served(t *testing.T, store *history.Store, operations StrictServerInterface, inner ...StrictMiddlewareFunc) http.Handler {
	t.Helper()
	h, err := newHandler(Options{
		Logger: slog.New(slog.DiscardHandler), Authenticate: somebody, History: store,
		Permissions: permissions.New(permissionstest.Granting(permissionstest.Edit...), "apim"),
	}, operations, inner...)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// contractOperations lists the identifiers of the contract with their method.
func contractOperations(t *testing.T) map[string]string {
	t.Helper()
	spec, err := GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, item := range spec.Paths.Map() {
		for method, op := range item.Operations() {
			out[contractName(op.OperationID)] = method
		}
	}
	return out
}

// An operation that changes something and declares nothing to record cannot be
// added without this failing.
func TestEveryChangingOperationDeclaresItsHistory(t *testing.T) {
	operations := contractOperations(t)
	for id, method := range operations {
		_, declared := recordedChanges[id]
		if reads := method == http.MethodGet || method == http.MethodHead; reads == declared {
			t.Errorf("%s %s: declared in recordedChanges = %t", method, id, declared)
		}
	}
	for id := range recordedChanges {
		if _, known := operations[id]; !known {
			t.Errorf("%s is not an operation of the contract", id)
		}
	}
}

// What each operation records.
var wantEntries = map[string][]string{
	"createApi":      {"api.create api name=orders related="},
	"saveDraft":      {"api.saveDraft api name=orders related="},
	"deployApi":      {"api.deploy api name=orders related="},
	"withdrawApi":    {"api.withdraw api name=orders related="},
	"discardChanges": {"api.discardChanges api name=orders related="},
	"deleteApi":      {"api.delete api name=orders related="},
	"grantAccess":    {"access.grant api name=orders related=shop"},
	"removeAccess":   {"access.remove api name=orders related=shop"},
	"addKeyToApi": {
		"consumer.create consumer name=shop related=",
		"key.create key name= related=shop",
		"access.grant api name=orders related=shop",
	},
	"duplicateApi":    {"api.duplicate api name=orders-v2 related=orders"},
	"promoteApi":      {"api.promote api name=orders-prod related=orders"},
	"sendTestRequest": {"api.test api name=orders related="},
	"startRecording":  {"api.startRecording api name=orders related="},
	"stopRecording":   {"api.stopRecording api name=orders related="},
	"replaceKey": {
		"key.replace key name=abc related=shop",
		"key.create key name= related=shop",
		"key.changeExpiry key name=abc related=shop",
	},
	"updateKey":       {"key.changeExpiry key name=abc related=shop"},
	"createConsumer":  {"consumer.create consumer name=shop related="},
	"deleteConsumer":  {"consumer.delete consumer name=shop related="},
	"createKey":       {"key.create key name= related=shop"},
	"revokeKey":       {"key.revoke key name=abc related=shop"},
	"updateConsumer":  {"consumer.update consumer name=shop related="},
	"createRequest":   {"request.create request name= related="},
	"withdrawRequest": {"request.withdraw request name=req-1 related="},
	"approveRequest":  {"request.approve request name=req-1 related="},
	"rejectRequest":   {"request.reject request name=req-1 related="},
}

// Every changing operation records its entries, and together they cover the
// actions of the contract but the logins.
func TestEveryChangeIsRecorded(t *testing.T) {
	produced := map[string]bool{}
	for id, method := range contractOperations(t) {
		store, db := testHistory(t)
		h := served(t, store, operations{}, idle(map[string]int{}))
		tt := validRequests[id]
		h.ServeHTTP(httptest.NewRecorder(), request(tt.method, BasePath+tt.path, tt.body))
		var want []string
		for _, e := range wantEntries[id] {
			// Nothing happened.
			want = append(want, e+" failure")
			action, _, _ := strings.Cut(e, " ")
			produced[action] = true
		}
		if got := entries(t, db); !slices.Equal(got, want) {
			t.Errorf("%s %s: entries = %q, want %q", method, id, got, want)
		}
	}

	spec, err := GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	entry := spec.Components.Schemas["HistoryEntry"].Value
	types := spec.Components.Schemas["ResourceType"].Value.Enum
	actions := entry.Properties["action"].Value.Enum
	for _, value := range actions {
		action, ok := value.(string)
		if !ok {
			t.Fatalf("action %v", value)
		}
		kind := history.Action(action).ResourceType()
		if !slices.Contains(types, any(kind)) {
			t.Errorf("%s: resource type %q", action, kind)
		}
		// Logins are recorded outside the contract.
		if !strings.HasPrefix(action, "session.") && !produced[action] {
			t.Errorf("no operation records %s", action)
		}
		delete(produced, action)
	}
	if len(actions) == 0 || len(produced) != 0 {
		t.Errorf("recorded but not in the contract: %v", produced)
	}
}

// Whatever was refused before running has changed nothing and records nothing.
func TestRefusedRequestsRecordNothing(t *testing.T) {
	store, db := testHistory(t)
	h := served(t, store, operations{})
	for _, req := range []*http.Request{
		request("POST", BasePath+"/apis", `{"name":"Not_Valid"}`),
		request("PATCH", BasePath+"/apis", ""),
		request("GET", BasePath+"/apis", ""),
	} {
		h.ServeHTTP(httptest.NewRecorder(), req)
	}
	reader := newHandlerWithHistory(t, somebody, permissionstest.Granting(permissionstest.Read...), store)
	do(t, reader, request("DELETE", BasePath+"/apis/orders", ""))
	if got := entries(t, db); len(got) != 0 {
		t.Errorf("entries = %q", got)
	}
}

// spy runs the given code as the deletion of an API.
type spy struct {
	operations
	deleteAPI      func(context.Context) (DeleteApiResponseObject, error)
	createConsumer func(context.Context, CreateConsumerRequestObject) (CreateConsumerResponseObject, error)
}

func (s spy) DeleteApi(ctx context.Context, _ DeleteApiRequestObject) (DeleteApiResponseObject, error) {
	return s.deleteAPI(ctx)
}

func (s spy) CreateConsumer(ctx context.Context, r CreateConsumerRequestObject) (CreateConsumerResponseObject, error) {
	return s.createConsumer(ctx, r)
}

// The outcome is what the person is told, and the entry exists before the
// operation runs.
func TestOutcome(t *testing.T) {
	for name, tt := range map[string]struct {
		run    func() (DeleteApiResponseObject, error)
		status int
		want   string
	}{
		"accepted": {func() (DeleteApiResponseObject, error) { return DeleteApi202Response{}, nil }, 202, "success"},
		"refused": {func() (DeleteApiResponseObject, error) {
			return DeleteApi404ApplicationProblemPlusJSONResponse{
				ProblemApplicationProblemPlusJSONResponse(NewProblem(404, ProblemCodeNotFound, "")),
			}, nil
		}, 404, "failure"},
		"failed":    {func() (DeleteApiResponseObject, error) { return nil, errors.New("cluster said no") }, 500, "failure"},
		"panicking": {func() (DeleteApiResponseObject, error) { panic("boom") }, 0, "failure"},
	} {
		t.Run(name, func(t *testing.T) {
			store, db := testHistory(t)
			h := served(t, store, spy{deleteAPI: func(ctx context.Context) (DeleteApiResponseObject, error) {
				change, ok := history.FromContext(ctx)
				if !ok || change.Actor() != "oidc:editor@example.com" {
					t.Errorf("change = %v", change)
				}
				want := []string{"api.delete api name=orders related= failure unconfirmed"}
				if got := entries(t, db); !slices.Equal(got, want) {
					t.Errorf("while running: %q", got)
				}
				return tt.run()
			}})
			rec := httptest.NewRecorder()
			func() {
				defer func() {
					if v := recover(); (v != nil) != (tt.status == 0) {
						t.Errorf("panic = %v", v)
					}
				}()
				h.ServeHTTP(rec, request("DELETE", BasePath+"/apis/orders", ""))
			}()
			if tt.status != 0 && rec.Code != tt.status {
				t.Errorf("status %d, body %s", rec.Code, rec.Body)
			}
			want := []string{"api.delete api name=orders related= " + tt.want}
			if got := entries(t, db); !slices.Equal(got, want) {
				t.Errorf("entries = %q", got)
			}
		})
	}
}

// brokenHistories are the ways a history cannot be written.
func brokenHistories(t *testing.T) map[string]*history.Store {
	t.Helper()
	missing := database.New(filepath.Join(t.TempDir(), "missing", "varco.db"), slog.New(slog.DiscardHandler))
	// Readable, so that sessions are still found, but not writable, as on a full
	// volume.
	readOnly, db := testHistory(t)
	if _, err := db.ExecContext(t.Context(), "PRAGMA query_only = 1"); err != nil {
		t.Fatal(err)
	}
	return map[string]*history.Store{
		"none":      nil,
		"unopened":  history.NewStore(missing.Conn, slog.New(slog.DiscardHandler)),
		"read only": readOnly,
	}
}

// No changing operation runs when its change cannot be recorded; reading goes
// on.
func TestChangeThatCannotBeRecordedIsRefused(t *testing.T) {
	for name, store := range brokenHistories(t) {
		t.Run(name, func(t *testing.T) {
			var logs bytes.Buffer
			ran := map[string]int{}
			h, err := newHandler(Options{
				Logger: slog.New(slog.NewJSONHandler(&logs, nil)), Authenticate: somebody, History: store,
				Permissions: permissions.New(permissionstest.Granting(permissionstest.Edit...), "apim"),
			}, operations{}, idle(ran))
			if err != nil {
				t.Fatal(err)
			}
			for id, method := range contractOperations(t) {
				if id == "getMe" {
					continue
				}
				tt := validRequests[id]
				rec, p := do(t, h, request(tt.method, BasePath+tt.path, tt.body))
				want, code := http.StatusServiceUnavailable, ProblemCodeDatabaseUnavailable
				if method == http.MethodGet {
					want, code = http.StatusNotImplemented, ProblemCodeInternal
				}
				if p.Status != want || p.Code != code || (ran[id] != 0) != (method == http.MethodGet) {
					t.Errorf("%s: status %d, code %s, ran %d times", id, p.Status, p.Code, ran[id])
				}
				fitsContract(t, tt.method, tt.path, tt.body, rec)
			}
			if !strings.Contains(logs.String(), "it cannot be recorded") {
				t.Errorf("the reason is not logged: %s", &logs)
			}
		})
	}
}

// The whole way to a real API server: the way endpoints are meant to write.
func TestChangesReachTheClusterOnlyWhenRecorded(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	env := &envtest.Environment{
		Scheme:                scheme,
		CRDDirectoryPaths:     []string{"../../deploy/chart/templates/crds"},
		ErrorIfCRDPathMissing: true,
	}
	config, err := env.Start()
	if err != nil {
		t.Fatalf("start the test environment (run with 'make test-go'): %v", err)
	}
	t.Cleanup(func() {
		if err := env.Stop(); err != nil {
			t.Error(err)
		}
	})
	kube, err := client.New(config, client.Options{Scheme: scheme})
	if err != nil {
		t.Fatal(err)
	}
	cluster := history.NewClient(kube)
	endpoint := spy{createConsumer: func(ctx context.Context, r CreateConsumerRequestObject) (CreateConsumerResponseObject, error) {
		consumer := &v1alpha1.Consumer{ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: r.Body.Name}}
		if err := cluster.Create(ctx, consumer); err != nil {
			return nil, fmt.Errorf("create consumer: %w", err)
		}
		return CreateConsumer201JSONResponse{Name: consumer.Name, Keys: []Key{}}, nil
	}}
	read := func(name string) (*v1alpha1.Consumer, error) {
		out := &v1alpha1.Consumer{}
		return out, kube.Get(t.Context(), client.ObjectKey{Namespace: "default", Name: name}, out)
	}

	for name, store := range brokenHistories(t) {
		do(t, served(t, store, endpoint), request("POST", BasePath+"/consumers", `{"name":"refused"}`))
		if _, err := read("refused"); !apierrors.IsNotFound(err) {
			t.Errorf("%s: written to the cluster: %v", name, err)
		}
	}

	store, db := testHistory(t)
	h := served(t, store, endpoint)
	for _, status := range []int{http.StatusCreated, http.StatusInternalServerError} { // the name is then taken
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, request("POST", BasePath+"/consumers", `{"name":"shop"}`))
		if rec.Code != status {
			t.Fatalf("status %d, body %s", rec.Code, rec.Body)
		}
	}
	created, err := read("shop")
	if err != nil {
		t.Fatal(err)
	}
	if got := created.Annotations[history.AnnotationLastAuthor]; got != "oidc:editor@example.com" {
		t.Errorf("author = %q", got)
	}
	want := []string{
		"consumer.create consumer name=shop related= success",
		"consumer.create consumer name=shop related= failure",
	}
	if got := entries(t, db); !slices.Equal(got, want) {
		t.Errorf("entries = %q", got)
	}
}
