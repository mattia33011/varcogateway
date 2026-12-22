// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

// Package database opens the SQLite database of Varco, which holds sessions and
// history. A database that cannot be opened never prevents Varco from running:
// opening is retried until it works.
package database

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/url"
	"os"
	"sync"
	"time"

	"github.com/pressly/goose/v3"
	_ "modernc.org/sqlite" // the SQLite driver, without cgo
)

//go:embed migrations/*.sql
var migrations embed.FS

// ErrUnavailable reports a database that cannot be used.
var ErrUnavailable = errors.New("database unavailable")

// Database opens the database on first use and keeps it open.
type Database struct {
	path   string
	logger *slog.Logger

	mu     sync.Mutex
	db     *sql.DB
	closed bool
}

// New prepares the database at path without touching it.
func New(path string, logger *slog.Logger) *Database {
	return &Database{path: path, logger: logger}
}

// Conn returns the open and migrated database, opening it if needed. Every
// failure wraps ErrUnavailable.
func (d *Database) Conn(ctx context.Context) (*sql.DB, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return nil, fmt.Errorf("%w: closed", ErrUnavailable)
	}
	if d.db != nil {
		return d.db, nil
	}
	db, err := create(ctx, d.path)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %w", ErrUnavailable, d.path, err)
	}
	d.db = db
	d.logger.InfoContext(ctx, "database open", "path", d.path)
	return db, nil
}

// KeepTrying opens the database, logging the reason of every failure and trying
// again after interval. It returns once the database is open or ctx is done.
func (d *Database) KeepTrying(ctx context.Context, interval time.Duration) {
	for {
		_, err := d.Conn(ctx)
		if err == nil || ctx.Err() != nil {
			return
		}
		d.logger.ErrorContext(ctx, "the database cannot be opened: the panel is not usable",
			"error", err, "retryIn", interval.String())
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}
	}
}

// Close closes the database for good.
func (d *Database) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.closed = true
	if d.db == nil {
		return nil
	}
	db := d.db
	d.db = nil
	return db.Close()
}

// OpenExisting opens a database that Varco has already created, without creating
// or migrating anything. It is meant for commands running next to the server.
func OpenExisting(ctx context.Context, path string) (*sql.DB, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	db, err := open(ctx, path)
	if err != nil {
		return nil, fmt.Errorf("open database %s: %w", path, err)
	}
	return db, nil
}

// create creates the database if needed and brings its schema up to date.
func create(ctx context.Context, path string) (*sql.DB, error) {
	// Created here so that only its owner can read it; SQLite gives the same
	// permissions to its journals.
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600) //nolint:gosec // the path comes from the configuration
	if err != nil {
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	db, err := open(ctx, path)
	if err != nil {
		return nil, err
	}
	if err := migrate(ctx, db); err != nil {
		return nil, errors.Join(fmt.Errorf("migrate: %w", err), db.Close())
	}
	return db, nil
}

func open(ctx context.Context, path string) (*sql.DB, error) {
	options := url.Values{
		// Never create the file implicitly.
		"mode":    {"rw"},
		"_pragma": {"busy_timeout(5000)", "journal_mode(WAL)", "foreign_keys(1)"},
		"_txlock": {"immediate"},
	}
	dsn := "file:" + (&url.URL{Path: path}).EscapedPath() + "?" + options.Encode()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// One panel user: a single connection avoids lock conflicts within Varco.
	db.SetMaxOpenConns(1)
	if err := db.PingContext(ctx); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return db, nil
}

func migrate(ctx context.Context, db *sql.DB) error {
	files, err := fs.Sub(migrations, "migrations")
	if err != nil {
		return err
	}
	provider, err := goose.NewProvider(goose.DialectSQLite3, db, files)
	if err != nil {
		return err
	}
	_, err = provider.Up(ctx)
	return err
}
