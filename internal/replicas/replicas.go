// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

// Package replicas is what the replicas of Varco tell each other through the
// PostgreSQL that they share: the locks of the panel, the key of the logins in
// progress, and what the replica that leads has confirmed. The controllers do not
// depend on it.
package replicas

import (
	"context"
	"crypto/rand"
	"database/sql"
	"fmt"
	"log/slog"
	"time"

	"k8s.io/apimachinery/pkg/types"

	"github.com/mattia33011/varcogateway/internal/controller"
	"github.com/mattia33011/varcogateway/internal/httpapi"
	"github.com/mattia33011/varcogateway/internal/probe"
)

const (
	// lockTimeout is how long a change waits for its turn.
	lockTimeout = 15 * time.Second
	// lockHeld is how long the server waits for a replica that has a lock and says
	// nothing, before it gives the lock to another. A replica that dies gives it back
	// at once, unless its machine is gone.
	lockHeld = "60s"
	// testRequestFor is more than a test request can last (probe.RequestTimeout).
	testRequestFor = probe.RequestTimeout + 15*time.Second
	queryTimeout   = 10 * time.Second
	// loginKey is the name of the key in shared_keys.
	loginKey      = "login"
	loginKeyBytes = 32
)

// lockNumbers are the locks on the server: they never change, as two versions of
// Varco run together during an update. That of the migrations is another.
var lockNumbers = map[httpapi.LockName]int64{httpapi.LockRequests: 0x766172636f01, httpapi.LockKeys: 0x766172636f02}

// Conn gives access to the database.
type Conn func(context.Context) (*sql.DB, error)

// Shared is what the replicas share.
type Shared struct {
	conn   Conn
	logger *slog.Logger
	// mine has a place for each lock: of this replica one change at a time asks the
	// server, or those that wait would take every connection from the one that goes on.
	mine map[httpapi.LockName]chan struct{}
}

// New returns what is shared through a database.
func New(conn Conn, logger *slog.Logger) *Shared {
	s := &Shared{conn: conn, logger: logger, mine: map[httpapi.LockName]chan struct{}{}}
	for name := range lockNumbers {
		s.mine[name] = make(chan struct{}, 1)
	}
	return s
}

// Lock waits for its turn among all the replicas. The lock is of a transaction: it
// ends with the replica that has it, and works through a pooler.
func (s *Shared) Lock(ctx context.Context, name httpapi.LockName) (func(), error) {
	number, known := lockNumbers[name]
	if !known {
		return nil, fmt.Errorf("no lock %q", name)
	}
	ctx, cancel := context.WithTimeout(ctx, lockTimeout)
	defer cancel()
	mine := s.mine[name]
	select {
	case mine <- struct{}{}:
	case <-ctx.Done():
		return nil, fmt.Errorf("wait for the lock %q: %w", name, ctx.Err())
	}
	release, err := s.lock(ctx, number)
	if err != nil {
		<-mine
		return nil, fmt.Errorf("take the lock %q: %w", name, err)
	}
	return func() { release(); <-mine }, nil
}

func (s *Shared) lock(ctx context.Context, number int64) (func(), error) {
	db, err := s.conn(ctx)
	if err != nil {
		return nil, err
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	// Not of the request: a person who leaves must not open the lock while the write
	// that it protects is on its way.
	held, end := context.WithCancel(context.WithoutCancel(ctx))
	tx, err := conn.BeginTx(held, nil)
	if err != nil {
		end()
		_ = conn.Close()
		return nil, err
	}
	release := func() {
		// Nothing was written: it only ends the transaction. A server that no longer
		// answers does not keep the next change waiting.
		defer time.AfterFunc(queryTimeout, end).Stop()
		defer end()
		_ = tx.Rollback()
		_ = conn.Close()
	}
	if _, err := tx.ExecContext(ctx, "SET LOCAL idle_in_transaction_session_timeout = '"+lockHeld+"'"); err != nil {
		release()
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock($1)", number); err != nil {
		release()
		return nil, err
	}
	return release, nil
}

// TestRequest holds the only test request a person may have in flight.
func (s *Shared) TestRequest(ctx context.Context, user string) (func(), bool, error) {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	db, err := s.conn(ctx)
	if err != nil {
		return nil, false, err
	}
	holder := rand.Text()
	res, err := db.ExecContext(ctx, `INSERT INTO test_requests (username, holder, expires_at)
		VALUES ($1, $2, now() + make_interval(secs => $3))
		ON CONFLICT (username) DO UPDATE SET holder = EXCLUDED.holder, expires_at = EXCLUDED.expires_at
		WHERE test_requests.expires_at <= now()`, user, holder, testRequestFor.Seconds())
	if err != nil {
		return nil, false, fmt.Errorf("hold the test request: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return nil, false, err
	}
	return func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), queryTimeout)
		defer cancel()
		if _, err := db.ExecContext(ctx, "DELETE FROM test_requests WHERE username = $1 AND holder = $2", user, holder); err != nil {
			s.logger.WarnContext(ctx, "the end of a test request was not noted: the next waits", "error", err, "atMost", testRequestFor.String())
		}
	}, true, nil
}

// LoginKey returns the key of the logins in progress, which the first replica makes.
func (s *Shared) LoginKey(ctx context.Context) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	db, err := s.conn(ctx)
	if err != nil {
		return nil, err
	}
	key := make([]byte, loginKeyBytes)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("generate key: %w", err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO shared_keys (name, value) VALUES ($1, $2) ON CONFLICT (name) DO NOTHING", loginKey, key); err != nil {
		return nil, fmt.Errorf("store the key: %w", err)
	}
	if err := db.QueryRowContext(ctx, "SELECT value FROM shared_keys WHERE name = $1", loginKey).Scan(&key); err != nil {
		return nil, fmt.Errorf("read the key: %w", err)
	}
	return key, nil
}

// KeepConfirmations tells the other replicas what this one confirms, and learns what
// they do, every interval until ctx is done. changed is called when the panel has
// something else to show, and learned after the first time.
func (s *Shared) KeepConfirmations(ctx context.Context, c *controller.Confirmations, interval time.Duration, learned, changed func()) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	failing := false
	for {
		news, err := s.exchange(ctx, c)
		switch {
		case ctx.Err() != nil:
			return
		case err != nil:
			if !failing {
				s.logger.WarnContext(ctx, "the replicas cannot tell each other the state of the APIs", "error", err)
			}
		default:
			learned()
			if news {
				changed()
			}
		}
		failing = err != nil
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Shared) exchange(ctx context.Context, c *controller.Confirmations) (news bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	db, err := s.conn(ctx)
	if err != nil {
		return false, err
	}
	if err := c.Share(func(found map[types.NamespacedName]time.Duration, gone []types.NamespacedName) error {
		return tell(ctx, db, found, gone)
	}); err != nil {
		return false, fmt.Errorf("tell what was confirmed: %w", err)
	}
	// Ages, not times: the clocks of the replicas may differ.
	rows, err := db.QueryContext(ctx, "SELECT namespace, name, EXTRACT(EPOCH FROM now() - confirmed_at)::float8 FROM confirmations")
	if err != nil {
		return false, fmt.Errorf("read what was confirmed: %w", err)
	}
	defer func() { _ = rows.Close() }()
	found := map[types.NamespacedName]time.Duration{}
	for rows.Next() {
		var key types.NamespacedName
		var seconds float64
		if err := rows.Scan(&key.Namespace, &key.Name, &seconds); err != nil {
			return false, fmt.Errorf("read what was confirmed: %w", err)
		}
		found[key] = time.Duration(seconds * float64(time.Second))
	}
	if err := rows.Err(); err != nil {
		return false, fmt.Errorf("read what was confirmed: %w", err)
	}
	return c.Learn(found), nil
}

func tell(ctx context.Context, db *sql.DB, found map[types.NamespacedName]time.Duration, gone []types.NamespacedName) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	// Does nothing after the commit.
	defer func() { _ = tx.Rollback() }()
	var namespaces, names []string
	var ages []float64
	for key, ago := range found {
		namespaces, names, ages = append(namespaces, key.Namespace), append(names, key.Name), append(ages, ago.Seconds())
	}
	// The later wins: one that no longer leads may tell its last round late.
	if _, err := tx.ExecContext(ctx, `INSERT INTO confirmations (namespace, name, confirmed_at)
		SELECT namespace, name, now() - make_interval(secs => ago)
		FROM unnest($1::text[], $2::text[], $3::float8[]) AS f (namespace, name, ago)
		ORDER BY namespace, name
		ON CONFLICT (namespace, name) DO UPDATE
		SET confirmed_at = GREATEST(confirmations.confirmed_at, EXCLUDED.confirmed_at)`, namespaces, names, ages); err != nil {
		return err
	}
	for _, key := range gone {
		if _, err := tx.ExecContext(ctx, "DELETE FROM confirmations WHERE namespace = $1 AND name = $2", key.Namespace, key.Name); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM confirmations WHERE confirmed_at < now() - interval '1 day'"); err != nil {
		return err
	}
	return tx.Commit()
}
