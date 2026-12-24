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
}
