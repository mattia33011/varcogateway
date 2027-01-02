// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/mattia33011/varcogateway/internal/permissions"
	"github.com/mattia33011/varcogateway/internal/permissions/permissionstest"
	"github.com/mattia33011/varcogateway/internal/updates"
)

func getReleases(t *testing.T, h http.Handler) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, request(http.MethodGet, BasePath+"/releases", ""))
	fitsContract(t, http.MethodGet, "/releases", "", rec)
	return rec
}

func newHandlerForReleases(t *testing.T, auth Authenticator, cluster permissions.Reviews, version string, checker *updates.Checker) http.Handler {
	t.Helper()
	h, err := NewHandler(Options{
		Logger:       slog.New(slog.DiscardHandler),
		Authenticate: auth,
		Permissions:  permissions.New(cluster, "apim"),
		Version:      version,
		Updates:      checker,
	})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestListReleasesReturnsCachedNotes(t *testing.T) {
	published := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	updated := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	checker := updates.KnownNotes(updates.NotesSnapshot{
		UpdatedAt: updated,
		Items: []updates.Note{
			{
				Version:     "0.6.0",
				Title:       "Varco 0.6.0",
				Body:        "## Changes\n- Added Envoy Gateway",
				URL:         "https://github.com/mattia33011/varcogateway/releases/tag/v0.6.0",
				PublishedAt: published,
				Prerelease:  false,
			},
			{
				Version:     "0.6.0-rc.1",
				Body:        "RC notes",
				URL:         "https://github.com/mattia33011/varcogateway/releases/tag/v0.6.0-rc.1",
				PublishedAt: published.Add(-24 * time.Hour),
				Prerelease:  true,
			},
		},
	})
	h := newHandlerForReleases(t, somebody, permissionstest.Granting(permissionstest.Edit...), "0.5.0", checker)
	rec := getReleases(t, h)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var got Releases
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !got.Enabled || got.Stale || got.CurrentVersion != "0.5.0" {
		t.Fatalf("got = %+v", got)
	}
	if got.UpdatedAt == nil || !got.UpdatedAt.Equal(updated) {
		t.Errorf("updatedAt = %v, want %v", got.UpdatedAt, updated)
	}
	if len(got.Items) != 2 {
		t.Fatalf("len(items) = %d, want 2", len(got.Items))
	}
	if got.Items[0].Version != "0.6.0" || got.Items[0].Title == nil || *got.Items[0].Title != "Varco 0.6.0" {
		t.Errorf("items[0] = %+v", got.Items[0])
	}
	if got.Items[1].Title != nil || !got.Items[1].Prerelease {
		t.Errorf("items[1] = %+v", got.Items[1])
	}
}

func TestListReleasesWhenDisabled(t *testing.T) {
	h := newHandlerForReleases(t, somebody, permissionstest.Granting(permissionstest.Edit...), "dev", nil)
	rec := getReleases(t, h)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var got Releases
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Enabled || got.Stale || got.CurrentVersion != "dev" || len(got.Items) != 0 {
		t.Fatalf("got = %+v", got)
	}
}

func TestListReleasesRefusesUnauthenticatedAndNonOperator(t *testing.T) {
	rec := getReleases(t, newHandlerForReleases(t, noSession, permissionstest.Granting(permissionstest.Edit...), "0.5.0", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("without session: status = %d, want 401", rec.Code)
	}
	rec = getReleases(t, newHandlerForReleases(t, somebody, permissionstest.Granting("get apis/orders"), "0.5.0", nil))
	if rec.Code != http.StatusForbidden {
		t.Errorf("developer: status = %d, want 403, body = %s", rec.Code, rec.Body.String())
	}
}

func TestListReleasesAcceptsRefreshQuery(t *testing.T) {
	h := newHandlerForReleases(t, somebody, permissionstest.Granting(permissionstest.Edit...), "0.5.0", updates.KnownNotes(updates.NotesSnapshot{}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, request(http.MethodGet, BasePath+"/releases?refresh=true", ""))
	fitsContract(t, http.MethodGet, "/releases?refresh=true", "", rec)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
}
