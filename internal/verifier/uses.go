// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package verifier

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
)

const (
	// writeAgain is how long to wait after a day could not be written.
	writeAgain = 30 * time.Second
	// failures is how many Keys may fail before the others wait too: one that the
	// cluster refuses does not hold them back, and a cluster that is gone is not
	// asked for each.
	failures = 3
)

// Uses writes the last day each Key was used in its status: the day alone, so
// that it says little of the person behind the Key, and is written once a day by
// each replica. No request waits for it.
type Uses struct {
	logger *slog.Logger
	write  func(ctx context.Context, key, day string) error
	now    func() time.Time
	again  time.Duration

	mu sync.RWMutex
	// known is the last day seen of each Key, written or about to be.
	known map[string]string
	// pending are the Keys whose day is not written yet.
	pending map[string]bool
	// more has a message while there is something pending.
	more chan struct{}
}

// NewUses returns what writes the days of the Keys of a namespace.
func NewUses(logger *slog.Logger, client dynamic.Interface, namespace string) *Uses {
	keys := client.Resource(v1alpha1.GroupVersion.WithResource("keys")).Namespace(namespace)
	return newUses(logger, func(ctx context.Context, key, day string) error {
		patch, err := json.Marshal(map[string]any{"status": map[string]any{"lastUsedOn": day}})
		if err != nil {
			return fmt.Errorf("prepare the last use of a Key: %w", err)
		}
		_, err = keys.Patch(ctx, key, types.MergePatchType, patch, metav1.PatchOptions{}, "status")
		return err //nolint:wrapcheck // its kind is looked at
	})
}

func newUses(logger *slog.Logger, write func(context.Context, string, string) error) *Uses {
	return &Uses{
		logger: logger, write: write, now: time.Now, again: writeAgain,
		known: map[string]string{}, pending: map[string]bool{}, more: make(chan struct{}, 1),
	}
}

// Saw takes note that a request with a Key was let in.
func (u *Uses) Saw(key string) {
	if u == nil || key == "" {
		return
	}
	day := u.now().UTC().Format(time.DateOnly)
	u.mu.RLock()
	same := u.known[key] == day
	u.mu.RUnlock()
	if same {
		return
	}
	u.mu.Lock()
	// A clock that goes back does not take a day away.
	if u.known[key] < day {
		u.known[key], u.pending[key] = day, true
	}
	u.mu.Unlock()
	u.wake()
}

func (u *Uses) wake() {
	select {
	case u.more <- struct{}{}:
	default:
	}
}

// Run writes the days until ctx is done, and then what is left.
func (u *Uses) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			last, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			defer cancel()
			u.flush(last)
			return
		case <-u.more:
		}
		if u.flush(ctx) {
			continue
		}
		select {
		case <-ctx.Done():
		case <-time.After(u.again):
		}
		u.wake()
	}
}

// flush writes what is pending, in no order, and tells whether nothing is left
// behind.
func (u *Uses) flush(ctx context.Context) bool {
	u.mu.RLock()
	days := make(map[string]string, len(u.pending))
	for key := range u.pending {
		days[key] = u.known[key]
	}
	u.mu.RUnlock()
	failed := 0
	for key, day := range days {
		err := u.write(ctx, key, day)
		if err != nil && !apierrors.IsNotFound(err) {
			if ctx.Err() == nil {
				u.logger.WarnContext(ctx, "the last use of a Key was not written", "key", key, "error", err)
			}
			if failed++; failed == failures {
				break
			}
			continue
		}
		u.mu.Lock()
		if u.known[key] == day {
			delete(u.pending, key)
		}
		if err != nil {
			// Revoked meanwhile. Its name does not come back.
			delete(u.known, key)
		}
		u.mu.Unlock()
	}
	return failed == 0
}
