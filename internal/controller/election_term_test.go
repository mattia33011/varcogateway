// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"k8s.io/client-go/tools/leaderelection/resourcelock"
)

// fakeLease is a Lease that answers what the test says.
type fakeLease struct {
	resourcelock.Interface
	holder string
	err    error
	during func()
}

func (f *fakeLease) Identity() string { return "me" }

func (f *fakeLease) Get(context.Context) (*resourcelock.LeaderElectionRecord, []byte, error) {
	return &resourcelock.LeaderElectionRecord{HolderIdentity: f.holder}, nil, f.err
}

func (f *fakeLease) Create(ctx context.Context, r resourcelock.LeaderElectionRecord) error {
	return f.Update(ctx, r)
}

func (f *fakeLease) Update(_ context.Context, r resourcelock.LeaderElectionRecord) error {
	if f.during != nil {
		f.during()
	}
	if f.err == nil {
		f.holder = r.HolderIdentity
	}
	return f.err
}

type transport func(*http.Request) (*http.Response, error)

func (t transport) RoundTrip(r *http.Request) (*http.Response, error) { return t(r) }

func newTerm() (*Election, *term, *fakeLease, *time.Time) {
	clock := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	e, lease := NewElection("varco"), &fakeLease{}
	e.now = func() time.Time { return clock }
	e.term = &term{election: e, given: make(chan struct{}), Interface: lease}
	return e, e.term, lease, &clock
}

func mine() resourcelock.LeaderElectionRecord {
	return resourcelock.LeaderElectionRecord{HolderIdentity: "me"}
}

// write sends a change as the controllers do, and tells whether it left.
func write(t *testing.T, of *term) (sent bool, deadline time.Time) {
	t.Helper()
	w := onlyWhoLeads{term: of, next: transport(func(r *http.Request) (*http.Response, error) {
		sent = true
		deadline, _ = r.Context().Deadline()
		return &http.Response{Body: io.NopCloser(strings.NewReader(""))}, nil
	})}
	r, err := http.NewRequestWithContext(t.Context(), http.MethodPatch, "http://cluster.test", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	answer, err := w.RoundTrip(r)
	if err == nil {
		_ = answer.Body.Close()
	} else if !errors.Is(err, errNotLeading) {
		t.Fatal(err)
	}
	return sent, deadline
}

func TestOnlyWhoLeadsWrites(t *testing.T) {
	e, one, lease, clock := newTerm()
	if sent, _ := write(t, one); sent || e.Leading() {
		t.Fatal("writes before it leads")
	}
	lease.err = errors.New("away")
	if err := one.Create(t.Context(), mine()); err == nil || e.Leading() {
		t.Fatal("leads without the Lease")
	}
	lease.err = nil
	// The time counts from before the renewal is sent.
	started := *clock
	lease.during = func() { *clock = clock.Add(3 * time.Second) }
	if err := one.Create(t.Context(), mine()); err != nil {
		t.Fatal(err)
	}
	lease.during = nil
	sent, deadline := write(t, one)
	if !sent || !e.Leading() {
		t.Fatal("does not write while it leads")
	}
	if last := started.Add(leaseDuration); !deadline.Before(last) {
		t.Errorf("a write may arrive until %s, and another leads from %s", deadline, last)
	}
	// Suspended, or without an answer: it goes on later than it may.
	*clock = started.Add(leadFor)
	if sent, _ := write(t, one); sent || e.Leading() {
		t.Error("writes after its time")
	}
	if err := one.Update(t.Context(), mine()); !errors.Is(err, ErrLeaseLost) {
		t.Errorf("renewed after its time: %v", err)
	}
	if !e.isLost() {
		t.Error("nobody is told")
	}
}

// The wall clock goes on in a machine that is suspended, and the other may not.
func TestASuspendedMachineLeadsNoMore(t *testing.T) {
	e, one, _, _ := newTerm()
	begun := time.Now()
	passed := time.Duration(0)
	e.now = func() time.Time { return begun.Add(passed) }
	if err := one.Create(t.Context(), mine()); err != nil {
		t.Fatal(err)
	}
	// Without its monotonic part, a time is compared by the wall clock alone.
	one.renewed = one.renewed.Round(0)
	passed = leadFor
	if e.Leading() {
		t.Error("leads after a suspension")
	}
}

func TestALeaseThatAnotherTook(t *testing.T) {
	e, one, lease, _ := newTerm()
	lease.holder = "other"
	if _, _, err := one.Get(t.Context()); err != nil || e.isLost() {
		t.Fatal("lost what it never had")
	}
	if err := one.Update(t.Context(), mine()); err != nil {
		t.Fatal(err)
	}
	lease.holder = "other"
	if _, _, err := one.Get(t.Context()); err != nil {
		t.Fatal(err)
	}
	if sent, _ := write(t, one); sent || !e.isLost() {
		t.Error("goes on with a Lease that another has")
	}
}

// Who stops writes nothing from before the Lease is free, and has not lost it.
func TestALeaseGivenBack(t *testing.T) {
	e, one, lease, _ := newTerm()
	if err := one.Create(t.Context(), mine()); err != nil {
		t.Fatal(err)
	}
	var leading atomic.Bool
	lease.during = func() { leading.Store(e.Leading()) }
	if err := one.Update(t.Context(), resourcelock.LeaderElectionRecord{}); err != nil {
		t.Fatal(err)
	}
	if leading.Load() || e.Leading() || e.isLost() {
		t.Error("leads while it gives the Lease back, or lost it")
	}
}

// A controller that did not stop in time may still be sending when the Lease is free.
func TestWhatIsOnItsWayIsGivenUpWithTheLease(t *testing.T) {
	e, one, _, _ := newTerm()
	e.now = time.Now // the transport has the clock of the machine
	if err := one.Create(t.Context(), mine()); err != nil {
		t.Fatal(err)
	}
	sending := make(chan struct{})
	w := onlyWhoLeads{term: one, next: transport(func(r *http.Request) (*http.Response, error) {
		close(sending)
		select {
		case <-r.Context().Done():
			return nil, r.Context().Err()
		case <-time.After(5 * time.Second):
			return nil, errors.New("still on its way")
		}
	})}
	ended := make(chan error, 1)
	go func() {
		r, err := http.NewRequestWithContext(t.Context(), http.MethodPut, "http://cluster.test", http.NoBody)
		if err == nil {
			_, err = w.RoundTrip(r) //nolint:bodyclose // there is no answer
		}
		ended <- err
	}()
	<-sending
	if err := one.Update(t.Context(), resourcelock.LeaderElectionRecord{}); err != nil {
		t.Fatal(err)
	}
	if err := <-ended; !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
}

func TestWithoutElection(t *testing.T) {
	var e *Election
	if !e.Leading() || e.Lost() != nil || e.isLost() {
		t.Error("the only replica does not lead")
	}
}
