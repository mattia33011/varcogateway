// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

// Package databasetest gives a test an empty database: SQLite, or PostgreSQL when
// dev/postgresql.sh has started one. So the same tests run on both, once each
// ('make test-go' and 'make test-postgresql').
package databasetest

import (
	"context"
	"crypto/rand"
	"database/sql"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mattia33011/varcogateway/internal/database"
)

// address is the variable with the host:port of the server.
const address = "VARCO_TEST_POSTGRESQL"

// New returns an empty database, closed at the end of the test.
func New(t testing.TB) *database.Database {
	t.Helper()
	db := database.New(filepath.Join(t.TempDir(), "varco.db"), slog.New(slog.DiscardHandler))
	if os.Getenv(address) != "" {
		db = database.NewPostgreSQL(PostgreSQL(t), slog.New(slog.DiscardHandler))
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	return db
}

// ReadOnly makes every later write fail, as a disk that is full does.
func ReadOnly(t testing.TB, db *sql.DB) {
	t.Helper()
	statement := "PRAGMA query_only = 1"
	if os.Getenv(address) != "" {
		// It is a setting of the connection: one is left.
		db.SetMaxOpenConns(1)
		statement = "SET default_transaction_read_only = on"
	}
	if _, err := db.ExecContext(context.Background(), statement); err != nil {
		t.Fatal(err)
	}
}

// PostgreSQL makes an empty database, removed at the end of the test, which is
// skipped without a server.
func PostgreSQL(t testing.TB) database.PostgreSQL {
	t.Helper()
	server, files := os.Getenv(address), os.Getenv("VARCO_TEST_POSTGRESQL_FILES")
	if server == "" {
		t.Skip("no PostgreSQL: see dev/postgresql.sh")
	}
	p := database.PostgreSQL{
		Address: server, Database: "varco", Username: "varco", TLS: true,
		PasswordFile: filepath.Join(files, "password"), CAFile: filepath.Join(files, "ca.crt"),
	}
	name := "t_" + strings.ToLower(rand.Text())
	run := func(statement string) {
		t.Helper()
		db, err := database.OpenPostgreSQL(context.Background(), p)
		if err != nil {
			t.Fatal(err)
		}
		_, err = db.ExecContext(context.Background(), statement)
		if closing := db.Close(); err != nil || closing != nil {
			t.Fatal(err, closing)
		}
	}
	run("CREATE DATABASE " + name)
	t.Cleanup(func() { run("DROP DATABASE " + name + " WITH (FORCE)") })
	own := p
	own.Database = name
	return own
}
