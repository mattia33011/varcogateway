// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package database

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/pressly/goose/v3"
)

// A database left by an earlier version gains the history and keeps what it
// holds.
func TestUpgradesAnExistingDatabase(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "varco.db")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	old, err := open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	files, err := fs.Sub(migrations, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	provider, err := goose.NewProvider(goose.DialectSQLite3, old, files)
	if err != nil {
		t.Fatal(err)
	}
	// The schema of the version with the sessions alone.
	if _, err := provider.UpTo(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := old.ExecContext(ctx, "INSERT INTO sessions VALUES (x'01', 'oidc:a@example.com', '[]', 1, 2)"); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := newTestDatabase(t, path).Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var sessions, entries int
	if err := db.QueryRowContext(ctx,
		"SELECT (SELECT count(*) FROM sessions), (SELECT count(*) FROM history)").Scan(&sessions, &entries); err != nil {
		t.Fatal(err)
	}
	if sessions != 1 || entries != 0 {
		t.Errorf("sessions %d, entries %d", sessions, entries)
	}
}
