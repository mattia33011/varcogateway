// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// ErrNotEmpty refuses a copy onto a history that has entries.
var ErrNotEmpty = errors.New("the history in PostgreSQL is not empty")

// copyBatch is how many entries go in one statement.
const copyBatch = 500

// columns of history, in the order of the copy, and how many they are.
const (
	columns     = "id, created_at, actor, action, resource_type, resource_name, related_name, outcome, completed_at, method, status"
	columnCount = 11
)

// CopyHistory copies the whole history from the SQLite database at path to
// PostgreSQL, with the same identifiers, and returns how many entries there were. It
// copies all or nothing, and only onto an empty history. The file is not changed,
// apart from what SQLite does to open it, so that going back is possible. Sessions
// are not copied. Varco must be stopped: what it writes meanwhile would be left out.
func CopyHistory(ctx context.Context, path string, to *Database) (copied int64, err error) {
	from, err := OpenExisting(ctx, path)
	if err != nil {
		return 0, err
	}
	defer func() { err = errors.Join(err, from.Close()) }()
	db, err := to.Conn(ctx)
	if err != nil {
		return 0, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	// Does nothing after the commit.
	defer func() { _ = tx.Rollback() }()
	// Nobody else writes meanwhile, and another copy waits and then finds this one.
	if _, err := tx.ExecContext(ctx, "LOCK TABLE history IN EXCLUSIVE MODE"); err != nil {
		return 0, err
	}
	var taken bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM history)").Scan(&taken); err != nil {
		return 0, err
	}
	if taken {
		return 0, ErrNotEmpty
	}
	if copied, err = copyEntries(ctx, from, tx); err != nil {
		return 0, err
	}
	// The identifiers go on from the last one ever given, even if it was pruned.
	var last int64
	if err := from.QueryRowContext(ctx, "SELECT COALESCE((SELECT seq FROM sqlite_sequence WHERE name = 'history'), 0)").Scan(&last); err != nil {
		return 0, err
	}
	if last > 0 {
		if _, err := tx.ExecContext(ctx, "SELECT setval(pg_get_serial_sequence('history', 'id'), $1)", last); err != nil {
			return 0, err
		}
	}
	var there, had int64
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM history").Scan(&there); err != nil {
		return 0, err
	}
	if err := from.QueryRowContext(ctx, "SELECT count(*) FROM history").Scan(&had); err != nil {
		return 0, err
	}
	if there != copied || had != copied {
		return 0, fmt.Errorf("%d entries in SQLite, %d copied, %d in PostgreSQL: is Varco still running?", had, copied, there)
	}
	return copied, tx.Commit()
}

func copyEntries(ctx context.Context, from *sql.DB, to *sql.Tx) (copied int64, err error) {
	rows, err := from.QueryContext(ctx, "SELECT "+columns+" FROM history ORDER BY id")
	if err != nil {
		return 0, err
	}
	defer func() { _ = rows.Close() }()
	var values []any
	flush := func() error {
		if len(values) == 0 {
			return nil
		}
		var list strings.Builder
		for i := range values {
			switch {
			case i == 0:
				list.WriteString("(")
			case i%columnCount == 0:
				list.WriteString("), (")
			default:
				list.WriteString(", ")
			}
			fmt.Fprintf(&list, "$%d", i+1)
		}
		//nolint:gosec // only the numbers of the parameters are added
		_, err := to.ExecContext(ctx, "INSERT INTO history ("+columns+") OVERRIDING SYSTEM VALUE VALUES "+list.String()+")", values...)
		copied += int64(len(values) / columnCount)
		values = values[:0]
		return err
	}
	for rows.Next() {
		var id, created int64
		var actor, action, kind, outcome string
		var name, related, method sql.NullString
		var completed, status sql.NullInt64
		if err := rows.Scan(&id, &created, &actor, &action, &kind, &name, &related, &outcome, &completed, &method, &status); err != nil {
			return 0, err
		}
		values = append(values, id, created, actor, action, kind, name, related, outcome, completed, method, status)
		if len(values) == copyBatch*columnCount {
			if err := flush(); err != nil {
				return 0, err
			}
		}
	}
	if err := errors.Join(rows.Err(), flush()); err != nil {
		return 0, err
	}
	return copied, nil
}
