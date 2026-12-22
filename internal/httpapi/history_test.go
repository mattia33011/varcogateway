// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/mattia33011/varcogateway/internal/history"
	"github.com/mattia33011/varcogateway/internal/permissions/permissionstest"
)

type historyPage struct {
	Items      []HistoryEntry `json:"items"`
	NextCursor *string        `json:"nextCursor"`
}

// getHistory reads the history, checks the answer against the contract, and
// decodes it when it is a page.
func getHistory(t *testing.T, h http.Handler, query string) (*httptest.ResponseRecorder, historyPage) {
	t.Helper()
	target := "/history"
	if query != "" {
		target += "?" + query
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, request("GET", BasePath+target, ""))
	fitsContract(t, "GET", target, "", rec)
	var page historyPage
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
	}
	return rec, page
}

func historyIDs(p historyPage) []string {
	var out []string
	for _, e := range p.Items {
		out = append(out, e.Id)
	}
	return out
}

func recordMany(t *testing.T, store *history.Store, n int, e history.Event) {
	t.Helper()
	for range n {
		c, err := store.Begin(context.Background(), "oidc:editor@example.com", e)
		if err != nil {
			t.Fatal(err)
		}
		c.Finish(context.Background(), history.Success)
	}
}

func TestListHistoryPages(t *testing.T) {
	store, _ := testHistory(t)
	h := newHandlerWithHistory(t, somebody, permissionstest.Granting(permissionstest.Edit...), store)

	rec, empty := getHistory(t, h, "")
	if rec.Code != http.StatusOK || empty.Items == nil || len(empty.Items) != 0 || empty.NextCursor != nil ||
		!strings.Contains(rec.Body.String(), `"items":[]`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}

	recordMany(t, store, 120, history.Event{Action: history.APIDeploy, Name: "orders"})
	recordMany(t, store, 100, history.Event{Action: history.AccessGrant, Name: "billing", Related: "shop"})

	// Default of 50.
	_, p := getHistory(t, h, "")
	if len(p.Items) != 50 || p.NextCursor == nil || p.Items[0].Id != "220" {
		t.Fatalf("%d items, cursor %v", len(p.Items), p.NextCursor)
	}
	// Walk every page of the most, without repeating or skipping an entry.
	var seen []string
	query := "limit=200"
	for {
		_, page := getHistory(t, h, query)
		seen = append(seen, historyIDs(page)...)
		if page.NextCursor == nil {
			break
		}
		query = "limit=200&cursor=" + url.QueryEscape(*page.NextCursor)
	}
	if len(seen) != 220 || seen[0] != "220" || seen[219] != "1" {
		t.Fatalf("seen %d entries", len(seen))
	}
	if len(slices.Compact(slices.Clone(seen))) != 220 {
		t.Fatal("an entry is repeated")
	}

	// Entries written after the first page do not move the next one.
	_, first := getHistory(t, h, "limit=10")
	recordMany(t, store, 3, history.Event{Action: history.APIDeploy, Name: "orders"})
	_, second := getHistory(t, h, "limit=10&cursor="+url.QueryEscape(*first.NextCursor))
	if second.Items[0].Id != "210" {
		t.Errorf("second page starts at %s", second.Items[0].Id)
	}
}

func TestListHistoryFiltersAndRelatedName(t *testing.T) {
	store, _ := testHistory(t)
	h := newHandlerWithHistory(t, somebody, permissionstest.Granting(permissionstest.Edit...), store)
	recordMany(t, store, 1, history.Event{Action: history.APIDeploy, Name: "orders"})
	recordMany(t, store, 1, history.Event{Action: history.AccessGrant, Name: "orders", Related: "shop"})
	recordMany(t, store, 1, history.Event{Action: history.KeyCreate, Name: "key-abc", Related: "shop"})
	recordMany(t, store, 1, history.Event{Action: history.SessionLogin})

	_, p := getHistory(t, h, "resourceType=api&resourceName=orders")
	if got := historyIDs(p); !slices.Equal(got, []string{"2", "1"}) {
		t.Fatal(got)
	}
	if p.Items[0].RelatedName == nil || *p.Items[0].RelatedName != "shop" || p.Items[1].RelatedName != nil {
		t.Errorf("related names: %+v", p.Items)
	}
	_, p = getHistory(t, h, "resourceType=key")
	if len(p.Items) != 1 || *p.Items[0].RelatedName != "shop" || *p.Items[0].ResourceName != "key-abc" {
		t.Errorf("%+v", p.Items)
	}
	_, p = getHistory(t, h, "resourceType=session")
	if len(p.Items) != 1 || p.Items[0].ResourceName != nil || p.Items[0].RelatedName != nil {
		t.Errorf("%+v", p.Items)
	}
	_, p = getHistory(t, h, "resourceType=consumer")
	if len(p.Items) != 0 {
		t.Errorf("%+v", p.Items)
	}
}

// An entry that was never confirmed reads as a failure.
func TestListHistoryUnconfirmedEntryReadsAsFailure(t *testing.T) {
	store, _ := testHistory(t)
	h := newHandlerWithHistory(t, somebody, permissionstest.Granting(permissionstest.Edit...), store)
	if _, err := store.Begin(context.Background(), "oidc:editor@example.com", history.Event{Action: history.APIDelete, Name: "orders"}); err != nil {
		t.Fatal(err)
	}
	_, p := getHistory(t, h, "")
	if len(p.Items) != 1 || p.Items[0].Outcome != HistoryEntryOutcome("failure") || p.Items[0].Actor != "oidc:editor@example.com" {
		t.Fatalf("%+v", p.Items)
	}
	if c := p.Items[0].Confirmed; c == nil || *c {
		t.Errorf("an entry never closed reads as confirmed: %v", c)
	}
}

// A closed entry is confirmed, whatever its outcome: a real failure is not
// told apart from a success by this field.
func TestListHistoryClosedEntriesAreConfirmed(t *testing.T) {
	store, _ := testHistory(t)
	h := newHandlerWithHistory(t, somebody, permissionstest.Granting(permissionstest.Edit...), store)
	for _, outcome := range []history.Outcome{history.Success, history.Failure} {
		c, err := store.Begin(context.Background(), "oidc:editor@example.com", history.Event{Action: history.APIDeploy, Name: "orders"})
		if err != nil {
			t.Fatal(err)
		}
		c.Finish(context.Background(), outcome)
	}
	_, p := getHistory(t, h, "")
	if len(p.Items) != 2 {
		t.Fatalf("%+v", p.Items)
	}
	for _, e := range p.Items {
		if e.Confirmed == nil || !*e.Confirmed {
			t.Errorf("%+v", e)
		}
	}
	if p.Items[0].Outcome != "failure" || p.Items[1].Outcome != "success" {
		t.Errorf("%+v", p.Items)
	}
}

func TestListHistoryRefusesInvalidQueries(t *testing.T) {
	store, _ := testHistory(t)
	h := newHandlerWithHistory(t, somebody, permissionstest.Granting(permissionstest.Edit...), store)
	valid := historyCursor(5)
	for name, query := range map[string]string{
		"limit zero":          "limit=0",
		"limit too large":     "limit=201",
		"limit not a number":  "limit=many",
		"cursor garbage":      "cursor=!!!",
		"cursor not ours":     "cursor=" + url.QueryEscape("MTIz"),
		"cursor padded":       "cursor=" + valid + "%3D%3D",
		"cursor zero":         "cursor=" + historyCursor(0),
		"cursor negative":     "cursor=" + historyCursor(-4),
		"cursor empty":        "cursor=",
		"unknown type":        "resourceType=gateway",
		"name not a name":     "resourceName=Not%20A%20Name",
		"name empty":          "resourceName=",
		"name is a key value": "resourceName=vk_ABCDEF",
		"name too long":       "resourceName=" + strings.Repeat("a", 254),
	} {
		t.Run(name, func(t *testing.T) {
			rec, _ := getHistory(t, h, query)
			if rec.Code != http.StatusUnprocessableEntity {
				t.Errorf("status %d: %s", rec.Code, rec.Body)
			}
		})
	}
}

func TestListHistoryWithoutDatabase(t *testing.T) {
	down := history.NewStore(func(context.Context) (*sql.DB, error) { return nil, errors.New("down") }, slog.New(slog.DiscardHandler))
	for name, store := range map[string]*history.Store{"unreachable": down, "none": nil} {
		t.Run(name, func(t *testing.T) {
			h := newHandlerWithHistory(t, somebody, permissionstest.Granting(permissionstest.Edit...), store)
			rec, _ := getHistory(t, h, "")
			var p Problem
			if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
				t.Fatal(err)
			}
			if rec.Code != http.StatusServiceUnavailable || p.Code != ProblemCodeDatabaseUnavailable {
				t.Errorf("%d %s", rec.Code, rec.Body)
			}
		})
	}
}

func TestListHistoryNeedsASessionAndThePermissionToEnter(t *testing.T) {
	store, _ := testHistory(t)
	rec, _ := getHistory(t, newHandlerWithHistory(t, noSession, permissionstest.Granting(permissionstest.Edit...), store), "")
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("without a session: %d", rec.Code)
	}
	rec, _ = getHistory(t, newHandlerWithHistory(t, somebody, permissionstest.Granting(), store), "")
	if rec.Code != http.StatusForbidden {
		t.Errorf("without permissions: %d", rec.Code)
	}
}

// What the history shows is bounded by the contract: no hash, token or value.
func TestListHistoryShowsNothingBeyondTheContract(t *testing.T) {
	store, _ := testHistory(t)
	h := newHandlerWithHistory(t, somebody, permissionstest.Granting(permissionstest.Edit...), store)
	recordMany(t, store, 1, history.Event{Action: history.KeyCreate, Name: "vk_SECRETVALUE", Related: "shop"})
	rec, _ := getHistory(t, h, "")
	var raw struct{ Items []map[string]any }
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	allowed := []string{"id", "time", "actor", "action", "resourceType", "resourceName", "relatedName", "outcome", "confirmed"}
	for key := range raw.Items[0] {
		if !slices.Contains(allowed, key) {
			t.Errorf("unexpected field %s", key)
		}
	}
	if strings.Contains(rec.Body.String(), "SECRETVALUE") {
		t.Errorf("shows a key value: %s", rec.Body)
	}
}
