// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

// Package session keeps the sessions of the people logged into the panel. A
// session is identified by a random token known only to the browser: the
// database holds its hash.
package session

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Lifetime is how long a session lasts after the login. It is never extended.
const Lifetime = 8 * time.Hour

const tokenBytes = 32

// queryTimeout bounds a request of the panel on a database that does not answer.
const queryTimeout = 10 * time.Second

// ErrNotFound reports a token without a valid session: unknown, expired, logged
// out or revoked.
var ErrNotFound = errors.New("no such session")

// Identity is who logged in, with the names as presented to the cluster.
type Identity struct {
	User   string
	Groups []string
}

// Session is a valid session.
type Session struct {
	Identity
	ExpiresAt time.Time
}

// Conn gives access to the database holding the sessions.
type Conn func(context.Context) (*sql.DB, error)

// Fixed is the Conn of an already open database.
func Fixed(db *sql.DB) Conn {
	return func(context.Context) (*sql.DB, error) { return db, nil }
}

// Store keeps sessions in the database.
type Store struct {
	conn Conn
	now  func() time.Time
}

// NewStore builds a store on the given database.
func NewStore(conn Conn) *Store {
	return &Store{conn: conn, now: time.Now}
}

// Create starts a session and returns its token. Expired sessions are dropped.
func (s *Store) Create(ctx context.Context, id Identity) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	db, err := s.conn(ctx)
	if err != nil {
		return "", err
	}
	groups, err := json.Marshal(id.Groups)
	if err != nil {
		return "", fmt.Errorf("encode groups: %w", err)
	}
	random := make([]byte, tokenBytes)
	if _, err := rand.Read(random); err != nil {
		return "", fmt.Errorf("generate session token: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(random)

	now := s.now()
	if _, err := db.ExecContext(ctx, "DELETE FROM sessions WHERE expires_at <= $1", now.Unix()); err != nil {
		return "", fmt.Errorf("drop expired sessions: %w", err)
	}
	if _, err := db.ExecContext(ctx,
		"INSERT INTO sessions (token_hash, username, user_groups, created_at, expires_at) VALUES ($1, $2, $3, $4, $5)",
		hash(token), id.User, string(groups), now.Unix(), now.Add(Lifetime).Unix()); err != nil {
		return "", fmt.Errorf("store session: %w", err)
	}
	return token, nil
}

// Lookup returns the session of a token, or ErrNotFound.
func (s *Store) Lookup(ctx context.Context, token string) (Session, error) {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	db, err := s.conn(ctx)
	if err != nil {
		return Session{}, err
	}
	var out Session
	var groups string
	var expires int64
	err = db.QueryRowContext(ctx,
		"SELECT username, user_groups, expires_at FROM sessions WHERE token_hash = $1 AND expires_at > $2",
		hash(token), s.now().Unix()).Scan(&out.User, &groups, &expires)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return Session{}, ErrNotFound
	case err != nil:
		return Session{}, fmt.Errorf("read session: %w", err)
	}
	if err := json.Unmarshal([]byte(groups), &out.Groups); err != nil {
		return Session{}, fmt.Errorf("decode groups: %w", err)
	}
	out.ExpiresAt = time.Unix(expires, 0)
	return out, nil
}

// Delete ends the session of a token, if there is one.
func (s *Store) Delete(ctx context.Context, token string) error {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	db, err := s.conn(ctx)
	if err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, "DELETE FROM sessions WHERE token_hash = $1", hash(token)); err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}

// RevokeAll ends every session and returns how many there were.
func (s *Store) RevokeAll(ctx context.Context) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	db, err := s.conn(ctx)
	if err != nil {
		return 0, err
	}
	res, err := db.ExecContext(ctx, "DELETE FROM sessions")
	if err != nil {
		return 0, fmt.Errorf("revoke sessions: %w", err)
	}
	return res.RowsAffected()
}

// hash is enough without salt or stretching: tokens are long and random.
func hash(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}
