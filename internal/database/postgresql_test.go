// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package database_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/mattia33011/varcogateway/internal/database"
	"github.com/mattia33011/varcogateway/internal/database/databasetest"
)

func newPostgreSQL(t *testing.T, p database.PostgreSQL) *database.Database {
	t.Helper()
	db := database.NewPostgreSQL(p, slog.New(slog.DiscardHandler))
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func value[T any](t *testing.T, db *sql.DB, query string, args ...any) (out T) {
	t.Helper()
	if err := db.QueryRowContext(t.Context(), query, args...).Scan(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

// Replicas that start together on an empty database make the tables once.
func TestReplicasMigrateOneAtATime(t *testing.T) {
	p := databasetest.PostgreSQL(t)
	var all sync.WaitGroup
	for range 5 {
		all.Go(func() {
			if _, err := newPostgreSQL(t, p).Conn(t.Context()); err != nil {
				t.Error(err)
			}
		})
	}
	all.Wait()
}

// During an update, and when going back, a version runs on the tables of a later one.
func TestAVersionBeforeOpensALaterDatabase(t *testing.T) {
	p := databasetest.PostgreSQL(t)
	db, err := newPostgreSQL(t, p).Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		"INSERT INTO goose_db_version (version_id, is_applied) VALUES (99, true)",
		"ALTER TABLE history ADD COLUMN later TEXT",
	} {
		if _, err := db.ExecContext(t.Context(), statement); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := newPostgreSQL(t, p).Conn(t.Context()); err != nil {
		t.Error(err)
	}
}

func TestMigrationsOnlyAdd(t *testing.T) {
	takes := regexp.MustCompile(`(?i)\b(DROP|RENAME|TRUNCATE|DELETE|ALTER\s+COLUMN|SET\s+NOT\s+NULL|ADD\s+CONSTRAINT|CREATE\s+UNIQUE)\b`)
	files, err := filepath.Glob("migrations/postgresql/*.sql")
	if err != nil || len(files) == 0 {
		t.Fatal(files, err)
	}
	for _, file := range files {
		data, err := os.ReadFile(file) //nolint:gosec // files of the repository
		if err != nil {
			t.Fatal(err)
		}
		up, _, _ := strings.Cut(string(data), "-- +goose Down")
		for line := range strings.Lines(up) {
			code, _, _ := strings.Cut(line, "--")
			if found := takes.FindString(code); found != "" {
				t.Errorf("%s: %s takes away what the version before uses: %s", file, found, line)
			}
			if column := strings.ToUpper(code); strings.Contains(column, "ADD COLUMN") &&
				strings.Contains(column, "NOT NULL") && !strings.Contains(column, "DEFAULT") {
				t.Errorf("%s: the version before does not fill this column: %s", file, line)
			}
		}
	}
}

func TestPostgreSQLIsChecked(t *testing.T) {
	p := databasetest.PostgreSQL(t)
	wrong := filepath.Join(t.TempDir(), "password")
	if err := os.WriteFile(wrong, []byte("wrong"), 0o600); err != nil {
		t.Fatal(err)
	}
	password, err := os.ReadFile(p.PasswordFile)
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := strings.Cut(p.Address, ":")
	for name, change := range map[string]func(*database.PostgreSQL){
		"another authority": func(p *database.PostgreSQL) { p.CAFile = "" },
		"no authority":      func(p *database.PostgreSQL) { p.CAFile = wrong },
		"another name":      func(p *database.PostgreSQL) { p.Address = "localhost:" + port },
		"a wrong password":  func(p *database.PostgreSQL) { p.PasswordFile = wrong },
		"no password":       func(p *database.PostgreSQL) { p.PasswordFile = "" },
		"no such file":      func(p *database.PostgreSQL) { p.PasswordFile = wrong + "x" },
		"nobody listens":    func(p *database.PostgreSQL) { p.Address = "127.0.0.1:1" },
	} {
		t.Run(name, func(t *testing.T) {
			changed := p
			change(&changed)
			// What the environment says does not count.
			t.Setenv("PGSSLMODE", "disable")
			t.Setenv("PGPASSWORD", "x")
			_, err := newPostgreSQL(t, changed).Conn(t.Context())
			if !errors.Is(err, database.ErrUnavailable) {
				t.Errorf("err = %v", err)
			}
			// It goes in the log.
			if err != nil && strings.Contains(err.Error(), string(password)) {
				t.Error("the error tells the password")
			}
		})
	}
}

// A password that changes needs no restart.
func TestThePasswordIsReadAgain(t *testing.T) {
	p := databasetest.PostgreSQL(t)
	good, err := os.ReadFile(p.PasswordFile)
	if err != nil {
		t.Fatal(err)
	}
	p.PasswordFile = filepath.Join(t.TempDir(), "password")
	write := func(content string) {
		if err := os.WriteFile(p.PasswordFile, []byte(content), 0o600); err != nil { //nolint:gosec // a file of the test
			t.Fatal(err)
		}
	}
	write(string(good) + "\n")
	db, err := newPostgreSQL(t, p).Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxIdleConns(0)
	write("wrong")
	if err := db.PingContext(t.Context()); err == nil {
		t.Error("the old password is still used")
	}
	write(string(good))
	if err := db.PingContext(t.Context()); err != nil {
		t.Error(err)
	}
}

// sqliteWith is a history in SQLite of that many entries, the first of which are pruned.
func sqliteWith(t *testing.T, entries, pruned int) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "varco.db")
	d := database.New(path, slog.New(slog.DiscardHandler))
	db, err := d.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		fmt.Sprintf(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < %d)
			INSERT INTO history (created_at, actor, action, resource_type, resource_name, outcome, completed_at, method, status)
			SELECT 1700000000000 + i, 'oidc:è@example.com', 'api.test', 'api', CASE WHEN i %% 2 = 0 THEN 'orders' END,
				CASE WHEN i %% 3 = 0 THEN 'success' ELSE 'failure' END, CASE WHEN i %% 3 = 0 THEN i END, 'GET', CASE WHEN i %% 3 = 0 THEN 200 END FROM n`, entries),
		fmt.Sprintf("DELETE FROM history WHERE id <= %d", pruned),
		"INSERT INTO sessions VALUES (x'01', 'oidc:a@example.com', '[]', 1, 2)",
	} {
		if _, err := db.ExecContext(t.Context(), statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func dump(t *testing.T, db *sql.DB) string {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), `SELECT id, created_at, actor, action, resource_type, resource_name, related_name,
		outcome, completed_at, method, status FROM history ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out strings.Builder
	for rows.Next() {
		row := make([]sql.NullString, 11)
		into := make([]any, len(row))
		for i := range row {
			into[i] = &row[i]
		}
		if err := rows.Scan(into...); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintln(&out, row)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestCopyHistory(t *testing.T) {
	path := sqliteWith(t, 1203, 1)
	to := newPostgreSQL(t, databasetest.PostgreSQL(t))
	copied, err := database.CopyHistory(t.Context(), path, to)
	if err != nil || copied != 1202 {
		t.Fatalf("copied %d, %v", copied, err)
	}
	db, err := to.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	from, err := database.OpenExisting(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = from.Close() }()
	if want, got := dump(t, from), dump(t, db); got != want {
		t.Error("the entries are not the same")
	}
	if n := value[int](t, db, "SELECT count(*) FROM sessions"); n != 0 {
		t.Errorf("%d sessions copied", n)
	}
	if id := value[int64](t, db, `INSERT INTO history (created_at, actor, action, resource_type) VALUES (1, 'a', 'b', 'c') RETURNING id`); id != 1204 {
		t.Errorf("the next entry is %d", id)
	}
	if _, err := database.CopyHistory(t.Context(), path, to); !errors.Is(err, database.ErrNotEmpty) {
		t.Errorf("copied twice: %v", err)
	}
	if n := value[int](t, db, "SELECT count(*) FROM history"); n != 1203 {
		t.Errorf("%d entries after a copy that was refused", n)
	}
}

// Everything pruned: the identifiers are still not given again.
func TestCopyAnEmptyHistory(t *testing.T) {
	to := newPostgreSQL(t, databasetest.PostgreSQL(t))
	if copied, err := database.CopyHistory(t.Context(), sqliteWith(t, 7, 7), to); err != nil || copied != 0 {
		t.Fatalf("copied %d, %v", copied, err)
	}
	db, err := to.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if id := value[int64](t, db, `INSERT INTO history (created_at, actor, action, resource_type) VALUES (1, 'a', 'b', 'c') RETURNING id`); id != 8 {
		t.Errorf("the next entry is %d", id)
	}
	missing := filepath.Join(t.TempDir(), "varco.db")
	if _, err := database.CopyHistory(context.Background(), missing, to); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a missing file: %v", err)
	}
}
