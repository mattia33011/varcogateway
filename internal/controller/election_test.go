// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller_test

import (
	"context"
	"errors"
	"net"
	"sync"
	"testing"
	"time"

	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/internal/controller"
)

// link is the way of a replica to the API server, which can be cut.
type link struct {
	mu   sync.Mutex
	gone bool
	open []net.Conn
}

func (l *link) config() *rest.Config {
	c := rest.CopyConfig(restConfig)
	c.Dial = func(ctx context.Context, network, address string) (net.Conn, error) {
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.gone {
			return nil, errors.New("cut")
		}
		conn, err := (&net.Dialer{}).DialContext(ctx, network, address)
		if err == nil {
			l.open = append(l.open, conn)
		}
		return conn, err
	}
	return c
}

func (l *link) cut() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.gone = true
	for _, conn := range l.open {
		_ = conn.Close()
	}
}

// replica is one of those that share a Lease.
type replica struct {
	link
	election *controller.Election
	stop     context.CancelFunc
	done     chan error
}

func startReplica(t *testing.T, o controller.Options) *replica {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	r := &replica{election: controller.NewElection("varco"), stop: cancel, done: make(chan error, 1)}
	o.Election = r.election
	go func() { r.done <- controller.Run(ctx, r.config(), o, 100*time.Millisecond) }()
	t.Cleanup(cancel)
	return r
}

func (r *replica) ended(t *testing.T) error {
	t.Helper()
	select {
	case err := <-r.done:
		return err
	case <-time.After(40 * time.Second):
		t.Fatal("the controller did not stop")
		return nil
	}
}

func waitFor(t *testing.T, limit time.Duration, what string, done func() bool) time.Duration {
	t.Helper()
	began := time.Now()
	for !done() {
		if time.Since(began) > limit {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
	return time.Since(began)
}

// Two replicas on one cluster: one works at a time, whether the one before leaves or
// is cut off from the API server.
func TestReplicasTakeTurns(t *testing.T) {
	f := newFixture(t)
	first := startReplica(t, f.options)
	waitFor(t, 20*time.Second, "the first to lead", first.election.Leading)
	second := startReplica(t, f.options)

	// Never both, looked at all along.
	watched, both := make(chan struct{}), make(chan struct{})
	third := make(chan *replica, 1)
	go func() {
		defer close(both)
		all := []*replica{first, second}
		for {
			leading := 0
			for _, r := range all {
				if r.election.Leading() {
					leading++
				}
			}
			if leading > 1 {
				t.Error("two lead")
				return
			}
			select {
			case r := <-third:
				all = append(all, r)
			case <-watched:
				return
			case <-time.After(time.Millisecond):
			}
		}
	}()

	works := func(name string) {
		t.Helper()
		f.api(name, publicExposure("/"+name))
		ls := controller.ListenerSetName(gatewayNamespace, gatewayName, apiHost)
		eventually(t, "what the controller makes for "+name, func() bool {
			var found gatewayv1.ListenerSet
			return len(f.getAPI(name).Finalizers) > 0 &&
				kube.Get(t.Context(), client.ObjectKey{Namespace: f.namespace, Name: ls}, &found) == nil
		})
	}
	works("orders")

	first.stop()
	if err := first.ended(t); err != nil {
		t.Errorf("a clean stop: %v", err)
	}
	t.Log("led after a clean stop in", waitFor(t, 6*time.Second, "the second to lead", second.election.Leading))
	works("payments")

	last := startReplica(t, f.options)
	third <- last
	second.cut()
	t.Log("led after a cut in", waitFor(t, 25*time.Second, "the third to lead", last.election.Leading))
	if err := second.ended(t); !errors.Is(err, controller.ErrLeaseLost) {
		t.Errorf("the one that was cut off: %v", err)
	}
	works("returns")
	close(watched)
	<-both
	last.stop()
	if err := last.ended(t); err != nil {
		t.Error(err)
	}
}
