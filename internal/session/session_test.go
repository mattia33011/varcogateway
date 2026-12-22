// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package session

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/mattia33011/varcogateway/internal/database"
)

func newTestStore(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "varco.db")
	db := database.New(path, slog.New(slog.DiscardHandler))
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	return NewStore(db.Conn), path
}

var someone = Identity{User: "oidc:editor@example.com", Groups: []string{"oidc:ops", "oidc:dev"}}

func create(t *testing.T, s *Store) string {
	t.Helper()
	token, err := s.Create(context.Background(), someone)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func TestCreateAndLookup(t *testing.T) {
	s, _ := newTestStore(t)
	token := create(t, s)
	got, err := s.Lookup(context.Background(), token)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Identity, someone) {
		t.Errorf("identity = %+v", got.Identity)
	}
	if left := time.Until(got.ExpiresAt); left > Lifetime || left < Lifetime-time.Minute {
		t.Errorf("expires in %v", left)
	}
}

func TestNoGroups(t *testing.T) {
	s, _ := newTestStore(t)
	token, err := s.Create(context.Background(), Identity{User: "oidc:a"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Lookup(context.Background(), token)
	if err != nil || len(got.Groups) != 0 {
		t.Fatalf("%+v, %v", got, err)
	}
}

func TestTokensAreRandom(t *testing.T) {
	s, _ := newTestStore(t)
	a, b := create(t, s), create(t, s)
	if a == b {
		t.Fatal("same token twice")
	}
	raw, err := base64.RawURLEncoding.DecodeString(a)
	if err != nil || len(raw) != 32 {
		t.Errorf("token of %d bytes, %v", len(raw), err)
	}
}

func TestDatabaseDoesNotHoldTheToken(t *testing.T) {
	s, path := newTestStore(t)
	token := create(t, s)
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{path, path + "-wal"} {
		data, err := os.ReadFile(name) //nolint:gosec // a temporary file
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(data, []byte(token)) || bytes.Contains(data, raw) {
			t.Errorf("%s holds the token", name)
		}
	}
	// The stored value is of no use as a cookie.
	db, err := s.conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var hash []byte
	if err := db.QueryRowContext(context.Background(), "SELECT token_hash FROM sessions").Scan(&hash); err != nil {
		t.Fatal(err)
	}
	for _, stolen := range []string{string(hash), base64.RawURLEncoding.EncodeToString(hash)} {
		if _, err := s.Lookup(context.Background(), stolen); !errors.Is(err, ErrNotFound) {
			t.Errorf("err = %v", err)
		}
	}
}

func TestUnknownTokens(t *testing.T) {
	s, _ := newTestStore(t)
	token := create(t, s)
	for _, other := range []string{"", "nothing", token + "a", token[1:]} {
		if _, err := s.Lookup(context.Background(), other); !errors.Is(err, ErrNotFound) {
			t.Errorf("%q: err = %v", other, err)
		}
	}
}

func TestExpiry(t *testing.T) {
	s, _ := newTestStore(t)
	now := time.Now()
	s.now = func() time.Time { return now }
	token := create(t, s)

	now = now.Add(Lifetime - 2*time.Second)
	if _, err := s.Lookup(context.Background(), token); err != nil {
		t.Fatalf("just before expiry: %v", err)
	}
	now = now.Add(3 * time.Second)
	if _, err := s.Lookup(context.Background(), token); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after expiry: %v", err)
	}
	// Expired sessions are removed when a new one is created.
	create(t, s)
	if n, err := s.RevokeAll(context.Background()); err != nil || n != 1 {
		t.Errorf("sessions left: %d, %v", n, err)
	}
}

func TestDelete(t *testing.T) {
	s, _ := newTestStore(t)
	a, b := create(t, s), create(t, s)
	if err := s.Delete(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Lookup(context.Background(), a); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted: %v", err)
	}
	if _, err := s.Lookup(context.Background(), b); err != nil {
		t.Errorf("other session: %v", err)
	}
}

func TestRevokeAll(t *testing.T) {
	s, path := newTestStore(t)
	a, b := create(t, s), create(t, s)

	// As the command does: through its own connection, while the server is open.
	other, err := database.OpenExisting(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := other.Close(); err != nil {
			t.Error(err)
		}
	}()
	n, err := NewStore(Fixed(other)).RevokeAll(context.Background())
	if err != nil || n != 2 {
		t.Fatalf("revoked %d, %v", n, err)
	}
	for _, token := range []string{a, b} {
		if _, err := s.Lookup(context.Background(), token); !errors.Is(err, ErrNotFound) {
			t.Errorf("err = %v", err)
		}
	}
}

func TestUnavailableDatabase(t *testing.T) {
	db := database.New(filepath.Join(t.TempDir(), "missing", "varco.db"), slog.New(slog.DiscardHandler))
	s := NewStore(db.Conn)
	if _, err := s.Create(context.Background(), someone); !errors.Is(err, database.ErrUnavailable) {
		t.Errorf("create: %v", err)
	}
	if _, err := s.Lookup(context.Background(), "token"); !errors.Is(err, database.ErrUnavailable) {
		t.Errorf("lookup: %v", err)
	}
}
