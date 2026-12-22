// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package database

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func newTestDatabase(t *testing.T, path string) *Database {
	t.Helper()
	d := New(path, slog.New(slog.DiscardHandler))
	t.Cleanup(func() {
		if err := d.Close(); err != nil {
			t.Error(err)
		}
	})
	return d
}

func TestCreatesAndMigrates(t *testing.T) {
	// A question mark must not be read as the start of the connection options.
	path := filepath.Join(t.TempDir(), "var co?x=1.db")
	for range 2 { // the second round finds an up to date database
		d := New(path, slog.New(slog.DiscardHandler))
		db, err := d.Conn(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(context.Background(), "SELECT count(*) FROM sessions"); err != nil {
			t.Fatal(err)
		}
		if err := d.Close(); err != nil {
			t.Fatal(err)
		}
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v", info.Mode().Perm())
	}
}

func TestUnavailableThenRecovers(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "volume")
	d := newTestDatabase(t, filepath.Join(dir, "varco.db"))
	if _, err := d.Conn(context.Background()); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		d.KeepTrying(ctx, time.Millisecond)
	}()
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	<-done
	if ctx.Err() != nil {
		t.Fatal("never opened")
	}
}

func TestNotADatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "varco.db")
	if err := os.WriteFile(path, []byte("this is a text file, long enough to have no sqlite header at all"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := newTestDatabase(t, path).Conn(context.Background()); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
}

func TestClosedStaysClosed(t *testing.T) {
	d := New(filepath.Join(t.TempDir(), "varco.db"), slog.New(slog.DiscardHandler))
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Conn(context.Background()); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
}

func TestOpenExistingDoesNotCreate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "varco.db")
	if _, err := OpenExisting(context.Background(), path); err == nil {
		t.Fatal("opened a missing database")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the file has been created: %v", err)
	}
}
