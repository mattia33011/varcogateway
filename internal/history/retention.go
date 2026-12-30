// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package history

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// maxRetentionDays is far longer than any history, and keeps the arithmetic on
// dates within its range.
const maxRetentionDays = 365 * 1000

// Prune removes the entries older than retentionDays days and returns how many
// there were.
func (s *Store) Prune(ctx context.Context, retentionDays int) (int64, error) {
	if retentionDays < 1 {
		return 0, errors.New("prune history: the retention must be at least one day")
	}
	db, err := s.conn(ctx)
	if err != nil {
		return 0, fmt.Errorf("prune history: %w", err)
	}
	// Days of 24 hours: UTC has no daylight saving.
	limit := s.now().UTC().AddDate(0, 0, -min(retentionDays, maxRetentionDays))
	res, err := db.ExecContext(ctx, "DELETE FROM history WHERE created_at < $1", limit.UnixMilli())
	if err != nil {
		return 0, fmt.Errorf("prune history: %w", err)
	}
	return res.RowsAffected()
}

// KeepPruning prunes the history now and then every interval, sooner after a
// failure, until ctx is done.
func (s *Store) KeepPruning(ctx context.Context, retentionDays int, interval, retry time.Duration) {
	for {
		wait := interval
		removed, err := s.Prune(ctx, retentionDays)
		switch {
		case ctx.Err() != nil:
			return
		case err != nil:
			s.logger.WarnContext(ctx, "old history not removed", "error", err, "retryIn", retry.String())
			wait = retry
		case removed > 0:
			s.logger.InfoContext(ctx, "old history removed", "entries", removed, "retentionDays", retentionDays)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}
