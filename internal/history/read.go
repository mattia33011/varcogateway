// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package history

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Entry is one recorded entry, as read back. It holds names only.
type Entry struct {
	// ID grows with every entry and is never reused, even after pruning.
	ID           int64
	Time         time.Time
	Actor        string
	Action       Action
	ResourceType string
	// ResourceName is empty for sessions.
	ResourceName string
	// RelatedName is the consumer of an access or of a key, or the API that was
	// duplicated, if any.
	RelatedName string
	// Method and Status are those of a test request; no Status means no answer.
	Method string
	Status int
	// Outcome is Failure for an entry that is not confirmed: Confirmed tells
	// those apart.
	Outcome Outcome
	// Confirmed is false while the change is under way and for good if the
	// process died before knowing whether it happened.
	Confirmed bool
}

// Query selects a page of the history, newest first.
type Query struct {
	// Before, when positive, leaves out the entries from this identifier on.
	Before int64
	// Limit is the most entries to return; it must be positive.
	Limit int
	// ResourceType and ResourceName, when set, keep the entries about that
	// resource.
	ResourceType string
	ResourceName string
}

// Page is a page of the history. More tells whether older entries match.
type Page struct {
	Entries []Entry
	More    bool
}

// List reads a page of the history, newest first. Ordering is by identifier,
// which is never reused, so paging by Before does not repeat entries while others
// are written or pruned. With several replicas an entry of this very moment can
// show below one already read: it is there when the page is read again.
func (s *Store) List(ctx context.Context, q Query) (Page, error) {
	if s == nil {
		return Page{}, errors.New("read history: no history is kept")
	}
	if q.Limit < 1 {
		return Page{}, errors.New("read history: the limit must be positive")
	}
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	db, err := s.conn(ctx)
	if err != nil {
		return Page{}, fmt.Errorf("read history: %w", err)
	}
	// One more than asked tells whether there is a next page.
	rows, err := db.QueryContext(ctx, `SELECT id, created_at, actor, action, resource_type,
			COALESCE(resource_name, ''), COALESCE(related_name, ''), outcome, completed_at IS NOT NULL,
			COALESCE(method, ''), COALESCE(status, 0)
		FROM history
		WHERE ($1 = 0 OR id < $1)
			AND ($2 = '' OR resource_type = $2)
			AND ($3 = '' OR resource_name = $3)
		ORDER BY id DESC
		LIMIT $4`,
		q.Before, q.ResourceType, q.ResourceName, int64(q.Limit)+1)
	if err != nil {
		return Page{}, fmt.Errorf("read history: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var page Page
	for rows.Next() {
		var (
			e       Entry
			created int64
			action  string
			outcome string
		)
		if err := rows.Scan(&e.ID, &created, &e.Actor, &action, &e.ResourceType,
			&e.ResourceName, &e.RelatedName, &outcome, &e.Confirmed, &e.Method, &e.Status); err != nil {
			return Page{}, fmt.Errorf("read history: %w", err)
		}
		e.Time, e.Action, e.Outcome = time.UnixMilli(created).UTC(), Action(action), Outcome(outcome)
		page.Entries = append(page.Entries, e)
	}
	if err := rows.Err(); err != nil {
		return Page{}, fmt.Errorf("read history: %w", err)
	}
	if len(page.Entries) > q.Limit {
		page.Entries, page.More = page.Entries[:q.Limit], true
	}
	return page, nil
}

// RecordedName tells whether a name can be that of a recorded resource; no
// entry is found for any other.
func RecordedName(name string) bool { return recordableName(name) != "" }
