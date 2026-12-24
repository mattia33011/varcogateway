// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"bufio"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mattia33011/varcogateway/internal/live"
	"github.com/mattia33011/varcogateway/internal/permissions"
	"github.com/mattia33011/varcogateway/internal/permissions/permissionstest"
)

// The stream outlives the limits of the server, which are for answers that end,
// tells what changes as it does, and ends when Varco stops.
func TestStreamChanges(t *testing.T) {
	hub := live.NewHub()
	h, err := NewHandler(Options{
		Logger: slog.New(slog.DiscardHandler), Authenticate: somebody, Live: hub,
		Permissions: permissions.New(permissionstest.Granting(permissionstest.Edit...), "apim"),
	})
	if err != nil {
		t.Fatal(err)
	}
	const limit = 200 * time.Millisecond
	s := httptest.NewUnstartedServer(h)
	s.Config.ReadTimeout, s.Config.WriteTimeout = limit, limit
	s.Start()
	defer s.Close()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, s.URL+BasePath+"/changes", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "text/event-stream" ||
		res.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("status = %d, header = %v", res.StatusCode, res.Header)
	}
	lines := bufio.NewScanner(res.Body)
	data := func() string {
		t.Helper()
		for lines.Scan() {
			if text, ok := strings.CutPrefix(lines.Text(), "data: "); ok {
				return text
			}
		}
		t.Fatalf("the stream ended: %v", lines.Err())
		return ""
	}
	// The hub hears of the listener before the headers are sent.
	hub.Changed(live.Keys)
	hub.Changed(live.APIs)
	if got := data(); got != `["apis","keys"]` {
		t.Errorf("changed = %s", got)
	}
	time.Sleep(3 * limit)
	hub.Changed(live.Consumers)
	if got := data(); got != `["consumers"]` {
		t.Errorf("changed = %s", got)
	}
	hub.Close()
	if rest, err := io.ReadAll(res.Body); err != nil {
		t.Errorf("rest = %q, %v", rest, err)
	}
}

func TestStreamChangesEnds(t *testing.T) {
	hub := live.NewHub()
	for name, stream := range map[string]func() changeStream{
		"after its time": func() changeStream { return changeStream{ctx: t.Context(), hub: hub, length: time.Millisecond} },
		"with the browser": func() changeStream {
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			return changeStream{ctx: ctx, hub: hub, length: time.Hour}
		},
		"without a hub": func() changeStream { return changeStream{ctx: t.Context(), length: time.Hour} },
	} {
		done := make(chan error, 1)
		go func() { done <- stream().VisitStreamChangesResponse(httptest.NewRecorder()) }()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
		case <-time.After(5 * time.Second):
			t.Errorf("%s: did not end", name)
		}
	}
}
