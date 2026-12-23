// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package history

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mattia33011/varcogateway/internal/database"
)

const actor = "oidc:editor@example.com"

type env struct {
	store *Store
	db    *sql.DB
	logs  *bytes.Buffer
}

func newEnv(t *testing.T) *env {
	t.Helper()
	logs := &bytes.Buffer{}
	logger := slog.New(slog.NewJSONHandler(logs, nil))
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
	return &env{store: NewStore(d.Conn, logger), db: db, logs: logs}
}

// row is an entry as the database holds it.
type row struct {
	Actor, Action, Type, Name, Related, Outcome string
	Completed                                   bool
}

func (e *env) rows(t *testing.T) []row {
	t.Helper()
	rows, err := e.db.QueryContext(context.Background(), `SELECT actor, action, resource_type,
		COALESCE(resource_name, ''), COALESCE(related_name, ''), outcome, completed_at IS NOT NULL
		FROM history ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.Actor, &r.Action, &r.Type, &r.Name, &r.Related, &r.Outcome, &r.Completed); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// lines returns the audit lines of the log.
func (e *env) lines(t *testing.T) []map[string]any {
	t.Helper()
	var out []map[string]any
	for line := range strings.Lines(e.logs.String()) {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatal(err)
		}
		if entry["msg"] == "history" {
			out = append(out, entry)
		}
	}
	return out
}

// What a process that dies after recording leaves behind: the entry is there,
// reads as a failure and is marked as never confirmed.
func TestBeginRecordsAnUnconfirmedFailure(t *testing.T) {
	e := newEnv(t)
	if _, err := e.store.Begin(t.Context(), actor, Event{Action: APIDeploy, Name: "orders"}); err != nil {
		t.Fatal(err)
	}
	want := []row{{actor, "api.deploy", "api", "orders", "", "failure", false}}
	if got := e.rows(t); !slices.Equal(got, want) {
		t.Errorf("rows = %+v", got)
	}
	if lines := e.lines(t); len(lines) != 0 {
		t.Errorf("logged before the outcome is known: %v", lines)
	}
}

func TestFinish(t *testing.T) {
	for _, outcome := range []Outcome{Success, Failure} {
		e := newEnv(t)
		change, err := e.store.Begin(t.Context(), actor,
			Event{Action: ConsumerCreate, Name: "shop"},
			Event{Action: AccessGrant, Name: "orders", Related: "shop"})
		if err != nil {
			t.Fatal(err)
		}
		if change.Actor() != actor {
			t.Errorf("actor = %q", change.Actor())
		}
		// The request may be over: the outcome is recorded all the same.
		gone, cancel := context.WithCancel(t.Context())
		cancel()
		change.Finish(gone, outcome)
		change.Finish(t.Context(), Success) // only the first counts

		want := []row{
			{actor, "consumer.create", "consumer", "shop", "", string(outcome), true},
			{actor, "access.grant", "api", "orders", "shop", string(outcome), true},
		}
		if got := e.rows(t); !slices.Equal(got, want) {
			t.Errorf("rows = %+v", got)
		}
		lines := e.lines(t)
		if len(lines) != 2 {
			t.Fatalf("lines = %v", lines)
		}
		for key, value := range map[string]any{
			"level": "INFO", "actor": actor, "action": "access.grant", "resourceType": "api",
			"resourceName": "orders", "related": "shop", "outcome": string(outcome), "id": float64(2),
		} {
			if lines[1][key] != value {
				t.Errorf("%s = %v, want %v", key, lines[1][key], value)
			}
		}
	}
}

// The log line is written even when the database breaks after the change.
func TestFinishWithABrokenDatabase(t *testing.T) {
	e := newEnv(t)
	change, err := e.store.Begin(t.Context(), actor, Event{Action: APIDelete, Name: "orders"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.ExecContext(t.Context(), "PRAGMA query_only = 1"); err != nil {
		t.Fatal(err)
	}
	change.Finish(t.Context(), Success)
	if got := e.rows(t); got[0].Outcome != "failure" || got[0].Completed {
		t.Errorf("rows = %+v", got)
	}
	if lines := e.lines(t); len(lines) != 1 || lines[0]["outcome"] != "success" {
		t.Errorf("lines = %v", lines)
	}
	if !strings.Contains(e.logs.String(), "history outcome not recorded") {
		t.Errorf("logs = %s", e.logs)
	}
}

func TestWhatCannotBeRecorded(t *testing.T) {
	e := newEnv(t)
	good := Event{Action: APIDeploy, Name: "orders"}
	for name, begin := range map[string]func() (*Change, error){
		"no actor": func() (*Change, error) { return e.store.Begin(t.Context(), "", good) },
		"no event": func() (*Change, error) { return e.store.Begin(t.Context(), actor) },
		"unknown action": func() (*Change, error) {
			return e.store.Begin(t.Context(), actor, good, Event{Action: "api.explode"})
		},
		"no store": func() (*Change, error) {
			var none *Store
			return none.Begin(t.Context(), actor, good)
		},
		"unopenable database": func() (*Change, error) {
			d := database.New(filepath.Join(t.TempDir(), "missing", "varco.db"), slog.New(slog.DiscardHandler))
			return NewStore(d.Conn, slog.New(slog.DiscardHandler)).Begin(t.Context(), actor, good)
		},
	} {
		if change, err := begin(); err == nil || change != nil {
			t.Errorf("%s: change %v, err %v", name, change, err)
		}
	}
	if got := e.rows(t); len(got) != 0 {
		t.Errorf("rows = %+v", got)
	}

	// All the events of a change or none.
	if _, err := e.db.ExecContext(t.Context(), `CREATE TRIGGER full BEFORE INSERT ON history
		WHEN NEW.action = 'access.grant' BEGIN SELECT RAISE(ABORT, 'disk full'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.Begin(t.Context(), actor, good, Event{Action: AccessGrant, Name: "orders"}); err == nil {
		t.Error("recorded")
	}
	if got := e.rows(t); len(got) != 0 {
		t.Errorf("rows = %+v", got)
	}
}

// Names come from requests. Anything that cannot be the name of a resource is
// left out, so that a key value sent by mistake is never recorded.
func TestOnlyResourceNamesAreRecorded(t *testing.T) {
	e := newEnv(t)
	const value = "vk_8f3kQ0aZ2m"
	change, err := e.store.Begin(t.Context(), actor,
		Event{Action: KeyRevoke, Name: value, Related: value},
		Event{Action: KeyRevoke, Name: strings.Repeat("a", 254), Related: "shop"})
	if err != nil {
		t.Fatal(err)
	}
	change.Finish(t.Context(), Failure)
	for _, r := range e.rows(t) {
		if r.Name != "" || r.Related == value {
			t.Errorf("row = %+v", r)
		}
	}
	if strings.Contains(e.logs.String(), "vk_") {
		t.Errorf("logs = %s", e.logs)
	}
}

func TestPrune(t *testing.T) {
	e := newEnv(t)
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	for _, age := range []time.Duration{91 * day, 90*day + time.Second, 90 * day, 0} {
		e.store.now = func() time.Time { return now.Add(-age) }
		if _, err := e.store.Begin(t.Context(), actor, Event{Action: SessionLogin}); err != nil {
			t.Fatal(err)
		}
	}
	e.store.now = func() time.Time { return now }
	removed, err := e.store.Prune(t.Context(), 90)
	if err != nil || removed != 2 || len(e.rows(t)) != 2 {
		t.Errorf("removed %d, left %d, %v", removed, len(e.rows(t)), err)
	}
	// The retention is configurable.
	if removed, err := e.store.Prune(t.Context(), 1); err != nil || removed != 1 {
		t.Errorf("removed %d, %v", removed, err)
	}
	// Identifiers are never given out again: cursors rely on it.
	change, err := e.store.Begin(t.Context(), actor, Event{Action: SessionLogin})
	if err != nil {
		t.Fatal(err)
	}
	if got := change.entries[0].id; got != 5 {
		t.Errorf("id = %d", got)
	}
	for _, days := range []int{0, -1} {
		if _, err := e.store.Prune(t.Context(), days); err == nil {
			t.Errorf("retention of %d days accepted", days)
		}
	}
	// Longer than any history.
	if removed, err := e.store.Prune(t.Context(), 1<<40); err != nil || removed != 0 {
		t.Errorf("removed %d, %v", removed, err)
	}
}

// Pruning waits for a database that cannot be used yet.
func TestKeepPruning(t *testing.T) {
	e := newEnv(t)
	e.store.now = func() time.Time { return time.Now().AddDate(0, 0, -100) }
	if _, err := e.store.Begin(t.Context(), actor, Event{Action: SessionLogin}); err != nil {
		t.Fatal(err)
	}
	e.store.now = time.Now
	conn, calls := e.store.conn, 0
	e.store.conn = func(ctx context.Context) (*sql.DB, error) {
		if calls++; calls < 3 {
			return nil, errors.New("not yet")
		}
		return conn(ctx)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.store.KeepPruning(ctx, 90, time.Millisecond, time.Millisecond)
	}()
	deadline := time.Now().Add(10 * time.Second)
	for len(e.rows(t)) != 0 {
		if time.Now().After(deadline) {
			t.Fatal("never pruned")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("did not stop")
	}
}

// Of a change with a part that did not happen, only that part is a failure; a
// test request keeps the status it was answered with.
func TestPartOfAChange(t *testing.T) {
	e := newEnv(t)
	c, err := e.store.Begin(t.Context(), actor,
		Event{Action: KeyReplace, Name: "key-1", Related: "shop"}, Event{Action: KeyChangeExpiry, Name: "key-1", Related: "shop"})
	if err != nil {
		t.Fatal(err)
	}
	c.Failed(KeyChangeExpiry)
	c.Finish(t.Context(), Success)
	c, err = e.store.Begin(t.Context(), actor, Event{Action: APITest, Name: "orders", Method: "PUT"})
	if err != nil {
		t.Fatal(err)
	}
	c.Answered(503)
	c.Finish(t.Context(), Success)
	p, err := e.store.List(t.Context(), Query{Limit: 5})
	if err != nil || len(p.Entries) != 3 {
		t.Fatalf("%+v, %v", p, err)
	}
	if g := p.Entries[0]; g.Method != "PUT" || g.Status != 503 || g.Outcome != Success {
		t.Errorf("test = %+v", g)
	}
	if end, replaced := p.Entries[1], p.Entries[2]; end.Outcome != Failure || !end.Confirmed || replaced.Outcome != Success || replaced.Status != 0 {
		t.Errorf("entries = %+v", p.Entries)
	}
}
