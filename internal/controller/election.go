// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sync"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/uuid"
	coordinationv1 "k8s.io/client-go/kubernetes/typed/coordination/v1"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/leaderelection/resourcelock"
	ctrl "sigs.k8s.io/controller-runtime"
)

// The times of the election, which are the usual ones. Who waits takes the Lease
// leaseDuration after it last saw it renewed.
const (
	leaseDuration = 15 * time.Second
	// leadFor is how long after its last renewal the one that leads may still write,
	// and then never again. What it sent last has half of the rest to arrive.
	leadFor    = 10 * time.Second
	leaseRetry = 2 * time.Second
)

// ErrLeaseLost is the end of a replica that led and could not keep the Lease.
var ErrLeaseLost = errors.New("the Lease was lost: another replica may lead")

// errNotLeading refuses a write to the cluster.
var errNotLeading = errors.New("this replica does not lead: nothing was written")

// Election lets one replica at a time run the controllers, chosen with a Lease in
// the namespace of Varco. A library renews the Lease and starts and stops the
// controllers; what is here makes sure that nothing is written by who does not hold
// it: when the API server does not answer the library stops them after another could
// have taken it, and a process that was suspended goes on from where it was.
//
// A nil Election is that of the only replica, which always leads.
type Election struct {
	name string
	now  func() time.Time
	// leadFor is the constant of that name, shorter in the tests.
	leadFor time.Duration

	mu   sync.Mutex
	term *term
	lost chan struct{}
}

// NewElection returns the election on a Lease.
func NewElection(lease string) *Election {
	return &Election{name: lease, now: time.Now, leadFor: leadFor, lost: make(chan struct{})}
}

// Leading tells whether this replica may write now.
func (e *Election) Leading() bool {
	if e == nil {
		return true
	}
	t := e.current()
	return t != nil && t.until().After(e.now())
}

// Lost is closed when this replica led and lost the Lease. The process must end:
// nothing in it writes any more, and nothing it remembers is worth keeping.
func (e *Election) Lost() <-chan struct{} {
	if e == nil {
		return nil
	}
	return e.lost
}

func (e *Election) isLost() bool {
	select {
	case <-e.Lost():
		return true
	default:
		return false
	}
}

func (e *Election) current() *term {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.term
}

// lose ends everything, once.
func (e *Election) lose() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.isLost() {
		close(e.lost)
	}
}

// begin sets a manager up for the election, and returns what its controllers write
// with. The term before, if any, can write no more.
func (e *Election) begin(cluster *rest.Config, namespace string, o *ctrl.Options, writer *rest.Config) error {
	if e == nil {
		return nil
	}
	host, err := os.Hostname()
	if err != nil {
		return fmt.Errorf("prepare the election: %w", err)
	}
	config := rest.CopyConfig(cluster)
	// Two attempts fit in the time to renew.
	config.Timeout = e.leadFor / 2
	client, err := coordinationv1.NewForConfig(config)
	if err != nil {
		return fmt.Errorf("prepare the election: %w", err)
	}
	t := &term{election: e, given: make(chan struct{}), Interface: &resourcelock.LeaseLock{
		LeaseMeta: metav1.ObjectMeta{Namespace: namespace, Name: e.name}, Client: client,
		LockConfig: resourcelock.ResourceLockConfig{Identity: host + "_" + string(uuid.NewUUID())},
	}}
	e.mu.Lock()
	before := e.term
	e.term = t
	e.mu.Unlock()
	if before != nil {
		before.end()
	}
	o.LeaderElection, o.LeaderElectionResourceLockInterface = true, t
	o.LeaseDuration, o.RenewDeadline, o.RetryPeriod = new(leaseDuration), new(e.leadFor), new(leaseRetry)
	// Who stops gives the Lease back, so that another leads at once.
	o.LeaderElectionReleaseOnCancel = true
	writer.Wrap(func(next http.RoundTripper) http.RoundTripper { return onlyWhoLeads{term: t, next: next} })
	return nil
}

// term is one time that this replica stands, from which it never leads twice. It
// passes the Lease on to the library, and notes how it goes.
type term struct {
	resourcelock.Interface
	election *Election

	mu sync.Mutex
	// renewed is when the last renewal that succeeded was sent, zero if none.
	renewed time.Time
	over    bool
	timer   *time.Timer
	// given is closed when the Lease is given back: another may take it at once.
	given chan struct{}
}

// until is the moment from which this term writes nothing, zero without the Lease.
func (t *term) until() time.Time {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.over || t.renewed.IsZero() {
		return time.Time{}
	}
	now := t.election.now()
	// Both clocks: one goes on while the machine is suspended, the other does not
	// go back. The later is the one to believe.
	passed := max(now.Sub(t.renewed), now.Round(0).Sub(t.renewed.Round(0)))
	return now.Add(t.election.leadFor - passed)
}

// Get reads the Lease. One that somebody else has while this term leads was taken.
func (t *term) Get(ctx context.Context) (*resourcelock.LeaderElectionRecord, []byte, error) {
	record, raw, err := t.Interface.Get(ctx)
	if err == nil && record.HolderIdentity != t.Identity() && record.HolderIdentity != "" && t.led() {
		t.lose()
	}
	return record, raw, err
}

// Create takes a Lease that does not exist.
func (t *term) Create(ctx context.Context, record resourcelock.LeaderElectionRecord) error {
	return t.write(ctx, record, t.Interface.Create)
}

// Update takes, renews or gives back the Lease.
func (t *term) Update(ctx context.Context, record resourcelock.LeaderElectionRecord) error {
	return t.write(ctx, record, t.Interface.Update)
}

func (t *term) write(ctx context.Context, record resourcelock.LeaderElectionRecord,
	send func(context.Context, resourcelock.LeaderElectionRecord) error,
) error {
	if record.HolderIdentity != t.Identity() {
		// Given back: nothing is written from before the other can take it, and what is
		// still on its way is given up. The library gives it back without waiting for a
		// controller that takes too long to stop.
		t.giveBack()
		return send(ctx, record)
	}
	if t.lapsed() {
		t.lose()
		return ErrLeaseLost
	}
	sent := t.election.now()
	if err := send(ctx, record); err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.over {
		return ErrLeaseLost
	}
	t.renewed = sent
	if t.timer != nil {
		t.timer.Stop()
	}
	t.timer = time.AfterFunc(t.election.leadFor, func() {
		if t.lapsed() {
			t.lose()
		}
	})
	return nil
}

// led tells whether this term ever had the Lease.
func (t *term) led() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return !t.renewed.IsZero()
}

// lapsed tells whether this term led, and may not any more.
func (t *term) lapsed() bool { return t.led() && !t.until().After(t.election.now()) }

// end stops every write of this term, for good.
func (t *term) end() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.over = true
	if t.timer != nil {
		t.timer.Stop()
	}
}

// giveBack is end for a Lease that another may take at once.
func (t *term) giveBack() {
	t.end()
	t.mu.Lock()
	defer t.mu.Unlock()
	select {
	case <-t.given:
	default:
		close(t.given)
	}
}

// lose is end for a Lease that was not given back.
func (t *term) lose() {
	t.mu.Lock()
	over := t.over
	t.mu.Unlock()
	if over {
		return
	}
	t.end()
	t.election.lose()
}

// onlyWhoLeads sends the writes of the controllers while their term has the Lease,
// and gives up those that would arrive when another may have it.
type onlyWhoLeads struct {
	term *term
	next http.RoundTripper
}

func (w onlyWhoLeads) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return w.next.RoundTrip(r)
	}
	until := w.term.until()
	if !until.After(w.term.election.now()) {
		if r.Body != nil {
			_ = r.Body.Close()
		}
		return nil, errNotLeading
	}
	ctx, cancel := context.WithDeadline(r.Context(), until.Add((leaseDuration-leadFor)/2))
	done := make(chan struct{})
	go func() {
		select {
		case <-w.term.given:
			cancel()
		case <-done:
		}
	}()
	defer close(done)
	answer, err := w.next.RoundTrip(r.WithContext(ctx))
	if err != nil {
		cancel()
		return nil, err
	}
	answer.Body = cancelling{ReadCloser: answer.Body, cancel: cancel}
	return answer, nil
}

// cancelling is a body that gives its context back when it was read.
type cancelling struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c cancelling) Close() error {
	defer c.cancel()
	return c.ReadCloser.Close()
}
