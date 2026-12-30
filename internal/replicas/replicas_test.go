// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package replicas

import (
	"bytes"
	"context"
	"database/sql"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/types"

	"github.com/mattia33011/varcogateway/internal/controller"
	"github.com/mattia33011/varcogateway/internal/database"
	"github.com/mattia33011/varcogateway/internal/database/databasetest"
	"github.com/mattia33011/varcogateway/internal/httpapi"
)

// two returns two replicas on the same database, and the databases to break.
func two(t *testing.T) (a, b *Shared, of [2]*sql.DB) {
	t.Helper()
	p := databasetest.PostgreSQL(t)
	var both [2]*Shared
	for i := range both {
		d := database.NewPostgreSQL(p, slog.New(slog.DiscardHandler))
		t.Cleanup(func() { _ = d.Close() })
		db, err := d.Conn(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		both[i], of[i] = New(d.Conn, slog.New(slog.DiscardHandler)), db
	}
	return both[0], both[1], of
}

// Many changes at once on two replicas go one at a time, and leave the connections
// that the rest needs.
func TestLocksHoldAcrossTheReplicas(t *testing.T) {
	a, b, _ := two(t)
	var inside, most, done atomic.Int32
	var all sync.WaitGroup
	for i := range 40 {
		s := []*Shared{a, b}[i%2]
		all.Go(func() {
			unlock, err := s.Lock(t.Context(), httpapi.LockKeys)
			if err != nil {
				t.Error(err)
				return
			}
			most.Store(max(most.Load(), inside.Add(1)))
			// What the change does meanwhile, on the same database.
			if _, err := s.LoginKey(t.Context()); err != nil {
				t.Error(err)
			}
			inside.Add(-1)
			unlock()
			done.Add(1)
		})
	}
	all.Wait()
	if most.Load() != 1 || done.Load() != 40 {
		t.Errorf("%d at once, %d done", most.Load(), done.Load())
	}
}

func TestLocks(t *testing.T) {
	a, b, _ := two(t)
	unlock, err := a.Lock(t.Context(), httpapi.LockKeys)
	if err != nil {
		t.Fatal(err)
	}
	other, err := b.Lock(t.Context(), httpapi.LockRequests)
	if err != nil {
		t.Fatal("the other lock waits:", err)
	}
	other()
	refused := func(s *Shared) {
		t.Helper()
		short, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
		defer cancel()
		if _, err := s.Lock(short, httpapi.LockKeys); err == nil {
			t.Error("taken twice")
		}
	}
	refused(a)
	refused(b)
	unlock()
	// Who gave up left nothing behind.
	for _, s := range []*Shared{b, a} {
		again, err := s.Lock(t.Context(), httpapi.LockKeys)
		if err != nil {
			t.Fatal(err)
		}
		again()
	}
	// A person who leaves does not open the lock.
	request, leave := context.WithCancel(t.Context())
	if unlock, err = a.Lock(request, httpapi.LockKeys); err != nil {
		t.Fatal(err)
	}
	leave()
	refused(b)
	unlock()
}

// The lock of a replica that dies is free at once.
func TestALockEndsWithItsReplica(t *testing.T) {
	a, b, of := two(t)
	if _, err := a.Lock(t.Context(), httpapi.LockKeys); err != nil {
		t.Fatal(err)
	}
	if _, err := of[1].ExecContext(t.Context(), `SELECT pg_terminate_backend(pid) FROM pg_stat_activity
		WHERE datname = current_database() AND pid <> pg_backend_pid()`); err != nil {
		t.Fatal(err)
	}
	// The first attempt may meet a connection that was closed too.
	unlock, err := b.Lock(t.Context(), httpapi.LockKeys)
	if err != nil {
		t.Fatal(err)
	}
	unlock()
}

func TestOneTestRequestForAPerson(t *testing.T) {
	a, b, of := two(t)
	take := func(s *Shared, user string, want bool) func() {
		t.Helper()
		done, ok, err := s.TestRequest(t.Context(), user)
		if err != nil || ok != want {
			t.Fatalf("%s: %t, %v", user, ok, err)
		}
		return done
	}
	first := take(a, "alice", true)
	take(b, "alice", false)
	take(a, "alice", false)
	take(b, "bob", true)()
	first()
	second := take(b, "alice", true)
	// The end of the first does not end the second.
	first()
	take(a, "alice", false)
	second()
	// A replica that died in the middle keeps nobody waiting for long.
	take(a, "alice", true)
	if _, err := of[0].ExecContext(t.Context(), "UPDATE test_requests SET expires_at = now()"); err != nil {
		t.Fatal(err)
	}
	take(b, "alice", true)
}

func TestTheLoginKeyIsOne(t *testing.T) {
	a, b, _ := two(t)
	var keys [8][]byte
	var all sync.WaitGroup
	for i := range keys {
		all.Go(func() {
			key, err := []*Shared{a, b}[i%2].LoginKey(t.Context())
			if err != nil {
				t.Error(err)
			}
			keys[i] = key
		})
	}
	all.Wait()
	for _, key := range keys {
		if len(key) != 32 || !bytes.Equal(key, keys[0]) {
			t.Fatal("the replicas have different keys")
		}
	}
}

func named(name string) types.NamespacedName {
	return types.NamespacedName{Namespace: "apim", Name: name}
}

func TestConfirmationsReachTheOthers(t *testing.T) {
	a, b, _ := two(t)
	leads, follows := controller.NewConfirmations(), controller.NewConfirmations()
	news := func(s *Shared, c *controller.Confirmations) bool {
		t.Helper()
		is, err := s.exchange(t.Context(), c)
		if err != nil {
			t.Fatal(err)
		}
		return is
	}
	leads.Found(named("orders"), time.Now())
	leads.Found(named("payments"), time.Now())
	leads.Found(named("old"), time.Now().Add(-controller.ConfirmedFor-time.Second))
	news(a, leads)
	if !news(b, follows) || !follows.Confirmed("apim", "orders") || follows.Confirmed("other", "orders") {
		t.Error("not learned")
	}
	if follows.Confirmed("apim", "old") {
		t.Error("the age is lost")
	}
	if news(b, follows) {
		t.Error("news of what was known")
	}
	leads.Gone(named("orders"))
	news(a, leads)
	if !news(b, follows) || follows.Confirmed("apim", "orders") || !follows.Confirmed("apim", "payments") {
		t.Error("an API that is gone is still confirmed")
	}
}

// A database that is away loses nothing of what is to be told.
func TestConfirmationsWaitForTheDatabase(t *testing.T) {
	c := controller.NewConfirmations()
	c.Found(named("orders"), time.Now())
	away := New(func(context.Context) (*sql.DB, error) { return nil, database.ErrUnavailable }, slog.New(slog.DiscardHandler))
	if _, err := away.exchange(t.Context(), c); err == nil {
		t.Fatal("no error")
	}
	told := 0
	tell := func(answer error) func(map[types.NamespacedName]time.Duration, []types.NamespacedName) error {
		return func(found map[types.NamespacedName]time.Duration, _ []types.NamespacedName) error {
			told += len(found)
			return answer
		}
	}
	if err := c.Share(tell(sql.ErrConnDone)); err == nil || told != 1 {
		t.Fatalf("told %d, %v", told, err)
	}
	if err := c.Share(tell(nil)); err != nil || told != 2 {
		t.Fatalf("not told again: %d, %v", told, err)
	}
	if err := c.Share(tell(nil)); err != nil || told != 2 {
		t.Errorf("told once more: %d, %v", told, err)
	}
}
