// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package counter

import (
	"context"
	"log/slog"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
)

func with(t *testing.T, address, password string) *Counter {
	t.Helper()
	c := New(slog.New(slog.DiscardHandler), Options{Address: address, Password: func() (string, error) { return password, nil }})
	t.Cleanup(func() { _ = c.Close() })
	return c
}

// Two verifiers count together, whatever comes at the same time.
func TestTheReplicasCountTogether(t *testing.T) {
	store := miniredis.RunT(t)
	replicas := []*Counter{with(t, store.Addr(), ""), with(t, store.Addr(), "")}
	limit := Limit{Requests: 50, Per: time.Minute}
	var passed atomic.Int64
	var all sync.WaitGroup
	for i := range 20 {
		all.Go(func() {
			for range 10 {
				over, wait := replicas[i%2].Take(t.Context(), "orders", limit)
				if !over {
					passed.Add(1)
				} else if wait <= 0 || wait > time.Minute {
					t.Errorf("wait = %s", wait)
				}
			}
		})
	}
	all.Wait()
	if got := passed.Load(); got != 50 {
		t.Errorf("%d requests passed", got)
	}
	// Another route, and another limit, have a count of their own.
	for route, l := range map[string]Limit{"shop": limit, "orders": {Requests: 1, Per: time.Minute}} {
		if over, _ := replicas[0].Take(t.Context(), route, l); over {
			t.Errorf("%s %+v is over at the first request", route, l)
		}
	}
	store.FastForward(time.Minute)
	if over, _ := replicas[0].Take(t.Context(), "orders", limit); over {
		t.Error("the window never ends")
	}
}

func TestAWindowWithoutAnEndGetsOne(t *testing.T) {
	store := miniredis.RunT(t)
	c := with(t, store.Addr(), "")
	limit := Limit{Requests: 1, Per: time.Second}
	c.Take(t.Context(), "orders", limit)
	key := store.Keys()[0]
	if err := store.Set(key, "1"); err != nil { // which takes its end away
		t.Fatal(err)
	}
	if over, wait := c.Take(t.Context(), "orders", limit); !over || wait != time.Second || store.TTL(key) != time.Second {
		t.Errorf("over %v, wait %s, ttl %s", over, wait, store.TTL(key))
	}
}

func TestWithoutTheStoreNothingIsOver(t *testing.T) {
	limit := Limit{Requests: 1, Per: time.Minute}
	take := func(t *testing.T, c *Counter) {
		t.Helper()
		for range 5 {
			if over, _ := c.Take(t.Context(), "orders", limit); over {
				t.Fatal("refused")
			}
		}
	}
	t.Run("none is configured", func(t *testing.T) { take(t, nil) })
	t.Run("the password is wrong", func(t *testing.T) {
		store := miniredis.RunT(t)
		store.RequireAuth("right")
		c := with(t, store.Addr(), "wrong")
		take(t, c)
		if c.Available() {
			t.Error("it says it counts")
		}
	})
	t.Run("it hangs, and only one request waits", func(t *testing.T) {
		l, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = l.Close() }()
		c := with(t, l.Addr().String(), "")
		start := time.Now()
		take(t, c)
		if took := time.Since(start); took > 4*patience {
			t.Errorf("5 requests waited %s", took)
		}
	})
	t.Run("it goes and comes back", func(t *testing.T) {
		store := miniredis.RunT(t)
		c := with(t, store.Addr(), "")
		at := time.Now()
		c.now = func() time.Time { return at }
		c.Take(t.Context(), "orders", limit)
		store.Close()
		take(t, c)
		if err := store.Restart(); err != nil {
			t.Fatal(err)
		}
		at = at.Add(pause)
		if over, _ := c.Take(t.Context(), "orders", limit); !over || !c.Available() {
			t.Error("it does not count again")
		}
	})
	t.Run("a caller that goes away", func(t *testing.T) {
		c := with(t, miniredis.RunT(t).Addr(), "")
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if over, _ := c.Take(ctx, "orders", limit); over || !c.Available() {
			t.Error("the store was given up for a caller")
		}
	})
}
