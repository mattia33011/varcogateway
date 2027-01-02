// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package updates

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func checker(t *testing.T, version string, status int, tags string) *Checker {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for name, values := range r.Header {
			if strings.Contains(strings.Join(values, " "), version) {
				t.Errorf("%s tells the version", name)
			}
		}
		if r.URL.Path == "/token" {
			_, _ = io.WriteString(w, `{"token":"anonymous"}`)
			return
		}
		if r.URL.Path != "/v2/"+repository+"/tags/list" || r.Header.Get("Authorization") != "Bearer anonymous" {
			t.Errorf("asked %s as %q", r.URL, r.Header.Get("Authorization"))
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, tags)
	}))
	t.Cleanup(server.Close)
	c := New(slog.New(slog.DiscardHandler), version)
	c.registry = server.URL
	return c
}

func TestNewer(t *testing.T) {
	for name, tc := range map[string]struct{ current, tags, want string }{
		"a newer one, by number":   {"0.4.1", `["0.10.0","0.9.0","0.4.1"]`, "0.10.0"},
		"the same":                 {"0.4.1", `["0.4.0","0.4.1"]`, ""},
		"ahead of the registry":    {"0.5.0", `["0.4.1"]`, ""},
		"no prerelease":            {"0.4.1", `["0.5.0-rc.1"]`, ""},
		"after its own prerelease": {"0.5.0-rc.1", `["0.5.0"]`, "0.5.0"},
		"other tags":               {"0.4.1", `["latest","sha256-ab","1"]`, ""},
	} {
		t.Run(name, func(t *testing.T) {
			c := checker(t, tc.current, http.StatusOK, `{"tags":`+tc.tags+`}`)
			if err := c.check(t.Context()); err != nil {
				t.Fatal(err)
			}
			got := c.Newer()
			if tc.want == "" {
				if got != nil {
					t.Errorf("newer = %+v", got)
				}
				return
			}
			if got == nil || got.Version != tc.want || !strings.HasSuffix(got.URL, "/tag/v"+tc.want) {
				t.Errorf("newer = %+v, want %s", got, tc.want)
			}
		})
	}
}

func TestFailuresAreNotNews(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		body   string
	}{"refused": {http.StatusForbidden, `{}`}, "not JSON": {http.StatusOK, `<html>`}} {
		t.Run(name, func(t *testing.T) {
			c := checker(t, "0.4.1", tc.status, tc.body)
			c.newer.Store(&Release{Version: "0.5.0"})
			if err := c.check(t.Context()); err == nil {
				t.Error("no error")
			}
			if c.Newer() == nil {
				t.Error("what was known is forgotten")
			}
		})
	}
}

func TestDevelopmentBuildsDoNotAsk(t *testing.T) {
	c := New(slog.New(slog.DiscardHandler), "dev")
	c.Run(t.Context())
	if c != nil || c.Newer() != nil {
		t.Error("a development build was compared")
	}
	if s := c.Notes(); len(s.Items) != 0 || !s.UpdatedAt.IsZero() || s.Failed {
		t.Errorf("unexpected notes for dev build: %+v", s)
	}
}

func TestCheckNotesAndETag(t *testing.T) {
	calls := 0
	var gotIfNoneMatch string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for name, values := range r.Header {
			if strings.Contains(strings.Join(values, " "), "0.5.0") {
				t.Errorf("%s tells the version", name)
			}
		}
		if r.Header.Get("Accept") != "application/vnd.github+json" {
			t.Errorf("Accept = %q", r.Header.Get("Accept"))
		}
		calls++
		gotIfNoneMatch = r.Header.Get("If-None-Match")
		if gotIfNoneMatch == `"v1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		_, _ = io.WriteString(w, `[
			{"tag_name":"v0.6.0","name":"Varco 0.6.0","body":"## What's Changed\n- Added Envoy Gateway","html_url":"https://github.com/mattia33011/varcogateway/releases/tag/v0.6.0","published_at":"2026-12-20T10:00:00Z","draft":false,"prerelease":false},
			{"tag_name":"v0.6.0-rc.1","name":"Varco 0.6.0-rc.1","body":"RC notes","html_url":"https://github.com/mattia33011/varcogateway/releases/tag/v0.6.0-rc.1","published_at":"2026-12-10T10:00:00Z","draft":false,"prerelease":true},
			{"tag_name":"v0.7.0","name":"Draft","body":"Secret","draft":true,"prerelease":false}
		]`)
	}))
	t.Cleanup(server.Close)

	c := New(slog.New(slog.DiscardHandler), "0.5.0")
	c.releasesURL = server.URL
	if err := c.checkNotes(t.Context()); err != nil {
		t.Fatal(err)
	}
	snap := c.Notes()
	if snap.Failed || snap.UpdatedAt.IsZero() {
		t.Fatalf("unexpected snapshot status: %+v", snap)
	}
	if len(snap.Items) != 2 {
		t.Fatalf("len(items) = %d, want 2 (draft excluded)", len(snap.Items))
	}
	if snap.Items[0].Version != "0.6.0" || snap.Items[0].Prerelease {
		t.Errorf("first item = %+v", snap.Items[0])
	}
	if snap.Items[1].Version != "0.6.0-rc.1" || !snap.Items[1].Prerelease {
		t.Errorf("second item = %+v", snap.Items[1])
	}

	// Second call sends ETag and handles 304 without dropping cached notes.
	if err := c.checkNotes(t.Context()); err != nil {
		t.Fatal(err)
	}
	if calls != 2 || gotIfNoneMatch != `"v1"` {
		t.Errorf("calls=%d, If-None-Match=%q", calls, gotIfNoneMatch)
	}
	snap = c.Notes()
	if snap.Failed || len(snap.Items) != 2 {
		t.Errorf("after 304: %+v", snap)
	}
}

func TestNotesFailureKeepsCache(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	t.Cleanup(server.Close)

	c := New(slog.New(slog.DiscardHandler), "0.5.0")
	c.releasesURL = server.URL
	c.notes.Store(&NotesSnapshot{Items: []Note{{Version: "0.6.0", Body: "Cached"}}})

	if err := c.checkNotes(t.Context()); err == nil {
		t.Fatal("expected error")
	}
	snap := c.Notes()
	if !snap.Failed {
		t.Error("expected Failed=true")
	}
	if len(snap.Items) != 1 || snap.Items[0].Version != "0.6.0" {
		t.Errorf("cached notes lost: %+v", snap.Items)
	}
}

func TestCheckNowRespectsCooldown(t *testing.T) {
	registryCalls := 0
	notesCalls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			_, _ = io.WriteString(w, `{"token":"anonymous"}`)
		case "/v2/" + repository + "/tags/list":
			registryCalls++
			_, _ = io.WriteString(w, `{"tags":["0.6.0"]}`)
		case "/releases":
			notesCalls++
			_, _ = io.WriteString(w, `[{"tag_name":"v0.6.0","name":"Varco 0.6.0","body":"Notes","draft":false,"prerelease":false}]`)
		}
	}))
	t.Cleanup(srv.Close)

	now := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	c := New(slog.New(slog.DiscardHandler), "0.5.0")
	c.registry = srv.URL
	c.releasesURL = srv.URL + "/releases"
	c.now = func() time.Time { return now }

	c.CheckNow(t.Context())
	if registryCalls != 1 || notesCalls != 1 {
		t.Fatalf("first CheckNow: registry=%d notes=%d, want 1/1", registryCalls, notesCalls)
	}
	if newer := c.Newer(); newer == nil || newer.Version != "0.6.0" {
		t.Fatalf("newer = %+v, want 0.6.0", newer)
	}
	if len(c.Notes().Items) != 1 {
		t.Fatalf("notes = %+v", c.Notes())
	}

	// Within cooldown: no extra calls.
	now = now.Add(30 * time.Second)
	c.CheckNow(t.Context())
	if registryCalls != 1 || notesCalls != 1 {
		t.Errorf("within cooldown: registry=%d notes=%d, want 1/1", registryCalls, notesCalls)
	}

	// After cooldown: checks again.
	now = now.Add(time.Minute)
	c.CheckNow(t.Context())
	if registryCalls != 2 || notesCalls != 2 {
		t.Errorf("after cooldown: registry=%d notes=%d, want 2/2", registryCalls, notesCalls)
	}
}
