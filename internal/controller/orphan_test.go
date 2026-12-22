// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller_test

import (
	"testing"
	"time"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
)

// A Consumer deleted before the controller put its finalizer on it leaves its
// Keys behind, in error. Without a grace period, which is how the tests run
// everything else, nothing is deleted.
func TestOrphanKeysStayWithoutAGrace(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.rawKey("lost-key", "ghost", "a")
	for range 3 {
		f.keyRound("lost-key")
		time.Sleep(20 * time.Millisecond)
	}
	k, ok := f.keyExists("lost-key")
	if !ok || k.Status.State != v1alpha1.KeyStateError {
		t.Errorf("key = %+v, exists %v", k, ok)
	}
}

// After the grace the Key of a Consumer that is not there is revoked as any
// Key is; the Key of a Consumer that appears in time is kept and accepted.
func TestOrphanKeysAreRevokedAfterTheGrace(t *testing.T) {
	f := newAgentgatewayFixture(t)
	f.options.OrphanGrace = 400 * time.Millisecond
	f.rawKey("lost-key", "ghost", "a")
	f.rawKey("late-key", "late", "b")

	for _, name := range []string{"lost-key", "late-key"} {
		res := f.keyRound(name)
		if res.RequeueAfter <= 0 {
			t.Errorf("%s: nothing says when to look again", name)
		}
	}
	for _, name := range []string{"lost-key", "late-key"} {
		if k, ok := f.keyExists(name); !ok || k.Status.State != v1alpha1.KeyStateError || k.Status.Reason == nil {
			t.Fatalf("%s = %+v, exists %v: still in its grace", name, k, ok)
		}
	}

	// The Consumer of one comes in time.
	f.consumer("late")
	f.keyRound("late-key")
	if got := f.keyState("late-key"); got == v1alpha1.KeyStateError {
		t.Errorf("the Key of a Consumer that appeared is in %s", got)
	}

	time.Sleep(500 * time.Millisecond)
	f.keyRound("lost-key") // revoked: held by its finalizer until nothing accepts it
	f.keyRound("lost-key")
	if _, ok := f.keyExists("lost-key"); ok {
		t.Error("the Key of a Consumer that never came is still there")
	}
	f.keyRound("late-key")
	if _, ok := f.keyExists("late-key"); !ok {
		t.Error("the Key of a Consumer that came in time was deleted")
	}
}
