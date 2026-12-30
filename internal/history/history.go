// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

// Package history records what is done through the panel, and the logins, with
// who did it. Changes made with kubectl or git are not recorded.
//
// Every change goes through two steps. Begin records it before anything is
// written: if that fails, the change must not happen. Finish stores the outcome
// and writes one structured log line. In between, the entry reads as a failure
// that has not been confirmed (completed_at is NULL). A process that dies there
// leaves it so for good: nothing is replayed or guessed, and such an entry means
// that the cluster may or may not have been changed: only the resources in the
// cluster can tell.
//
// The API handler begins and finishes the changes of the operations of the
// contract on its own; they write to the cluster through Client, which refuses
// writes without a recorded change.
//
// Only names of resources are recorded, with the method and the status of a test
// request: never request bodies, key values,
// tokens, cookies or secrets. The controller does not depend on this package.
package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"sync"
	"time"
)

// Action is what has been done, as named by the contract.
type Action string

// The actions of the contract.
const (
	SessionLogin      Action = "session.login"
	SessionLogout     Action = "session.logout"
	APICreate         Action = "api.create"
	APISaveDraft      Action = "api.saveDraft"
	APIDeploy         Action = "api.deploy"
	APIWithdraw       Action = "api.withdraw"
	APIDiscardChanges Action = "api.discardChanges"
	APIDelete         Action = "api.delete"
	APIDuplicate      Action = "api.duplicate"
	APIPromote        Action = "api.promote"
	APITest           Action = "api.test"
	APIStartRecording Action = "api.startRecording"
	APIStopRecording  Action = "api.stopRecording"
	AccessGrant       Action = "access.grant"
	AccessRemove      Action = "access.remove"
	ConsumerCreate    Action = "consumer.create"
	ConsumerUpdate    Action = "consumer.update"
	ConsumerDelete    Action = "consumer.delete"
	RequestCreate     Action = "request.create"
	RequestApprove    Action = "request.approve"
	RequestReject     Action = "request.reject"
	RequestWithdraw   Action = "request.withdraw"
	KeyCreate         Action = "key.create"
	KeyRevoke         Action = "key.revoke"
	KeyReplace        Action = "key.replace"
	KeyChangeExpiry   Action = "key.changeExpiry"
)

// The resource types of the contract.
const (
	typeAPI      = "api"
	typeConsumer = "consumer"
	typeKey      = "key"
	typeRequest  = "request"
	typeSession  = "session"
)

// resourceTypes lists every action with the type of the resource it is about.
// An access is part of an Api.
var resourceTypes = map[Action]string{
	SessionLogin: typeSession, SessionLogout: typeSession,
	APICreate: typeAPI, APISaveDraft: typeAPI, APIDeploy: typeAPI, APIWithdraw: typeAPI,
	APIDiscardChanges: typeAPI, APIDelete: typeAPI, APIDuplicate: typeAPI, APIPromote: typeAPI, APITest: typeAPI,
	APIStartRecording: typeAPI, APIStopRecording: typeAPI,
	AccessGrant: typeAPI, AccessRemove: typeAPI,
	ConsumerCreate: typeConsumer, ConsumerUpdate: typeConsumer, ConsumerDelete: typeConsumer,
	RequestCreate: typeRequest, RequestApprove: typeRequest, RequestReject: typeRequest,
	RequestWithdraw: typeRequest,
	KeyCreate:       typeKey, KeyRevoke: typeKey, KeyReplace: typeKey, KeyChangeExpiry: typeKey,
}

// ResourceType is the type of the resource an action is about, as named by the
// contract; empty for an unknown action.
func (a Action) ResourceType() string { return resourceTypes[a] }

// Outcome tells whether a change happened.
type Outcome string

// The outcomes of the contract.
const (
	Success Outcome = "success"
	Failure Outcome = "failure"
)

// Event is one entry to record.
type Event struct {
	Action Action
	// Name is that of the resource: empty for sessions, and for a key not yet
	// created, which Client names when writing it.
	Name string
	// Related names the consumer of an access or of a key, or the API that was
	// duplicated or promoted.
	Related string
	// Method is that of a test request.
	Method string
}

// finishTimeout bounds the recording of an outcome, which does not depend on the
// request still being there.
const finishTimeout = 10 * time.Second

// queryTimeout bounds the rest, on a database that does not answer.
const queryTimeout = 10 * time.Second

// maxNameLength is that of the longest name of a resource.
const maxNameLength = 253

var resourceName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$`)

// recordableName leaves out anything that cannot be the name of a resource.
// Names come from requests: a key value sent in place of one, which holds an
// underscore, must not end up in the history or in the logs.
func recordableName(name string) string {
	if len(name) > maxNameLength || !resourceName.MatchString(name) {
		return ""
	}
	return name
}

// Conn gives access to the database holding the history.
type Conn func(context.Context) (*sql.DB, error)

// Store keeps the history in the database. A nil Store records nothing, so that
// every change is refused.
type Store struct {
	conn   Conn
	logger *slog.Logger
	now    func() time.Time
}

// NewStore builds a store on the given database; logger receives one line for
// every entry whose outcome is known.
func NewStore(conn Conn, logger *slog.Logger) *Store {
	return &Store{conn: conn, logger: logger, now: time.Now}
}

type entry struct {
	id int64
	Event
	// failed is set for a part of the change that did not happen.
	failed bool
}

// Change is a change that has been recorded and whose outcome is not yet known.
type Change struct {
	store *Store
	actor string

	mu       sync.Mutex
	entries  []entry
	status   int
	finished bool
}

// Begin records, all or none, the entries of a change that is about to happen.
// On error nothing may be changed.
func (s *Store) Begin(ctx context.Context, actor string, events ...Event) (*Change, error) {
	switch {
	case s == nil:
		return nil, errors.New("record history: no history is kept")
	case actor == "":
		return nil, errors.New("record history: a change without an actor")
	case len(events) == 0:
		return nil, errors.New("record history: a change without events")
	}
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	db, err := s.conn(ctx)
	if err != nil {
		return nil, fmt.Errorf("record history: %w", err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("record history: %w", err)
	}
	// Does nothing after the commit.
	defer func() { _ = tx.Rollback() }()

	change := &Change{store: s, actor: actor}
	created := s.now().UnixMilli()
	for _, e := range events {
		kind := e.Action.ResourceType()
		if kind == "" {
			return nil, fmt.Errorf("record history: unknown action %q", e.Action)
		}
		e.Name, e.Related = recordableName(e.Name), recordableName(e.Related)
		var id int64
		if err := tx.QueryRowContext(ctx, `INSERT INTO history
			(created_at, actor, action, resource_type, resource_name, related_name, method)
			VALUES ($1, $2, $3, $4, NULLIF($5, ''), NULLIF($6, ''), NULLIF($7, '')) RETURNING id`,
			created, actor, string(e.Action), kind, e.Name, e.Related, e.Method).Scan(&id); err != nil {
			return nil, fmt.Errorf("record history: %w", err)
		}
		change.entries = append(change.entries, entry{id: id, Event: e})
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("record history: %w", err)
	}
	return change, nil
}

// Actor is who makes the change.
func (c *Change) Actor() string { return c.actor }

// Answered notes the status a test request was answered with, stored by Finish.
func (c *Change) Answered(status int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.status = status
}

// Failed notes that one part of the change did not happen, whatever Finish says
// of the others.
func (c *Change) Failed(a Action) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := range c.entries {
		if c.entries[i].Action == a {
			c.entries[i].failed = true
		}
	}
}

func (e entry) outcome(of Outcome) Outcome {
	if e.failed {
		return Failure
	}
	return of
}

// Finish stores the outcome of the change and logs it. Only the first call
// counts. It does not fail: the change has happened or not already, and an
// outcome that cannot be stored leaves the entries unconfirmed.
func (c *Change) Finish(ctx context.Context, outcome Outcome) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.finished {
		return
	}
	c.finished = true

	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), finishTimeout)
	defer cancel()
	if err := c.complete(ctx, outcome); err != nil {
		c.store.logger.ErrorContext(ctx, "history outcome not recorded", "outcome", string(outcome), "error", err)
	}
	for _, e := range c.entries {
		c.store.logger.LogAttrs(ctx, slog.LevelInfo, "history",
			slog.Int64("id", e.id),
			slog.String("actor", c.actor),
			slog.String("action", string(e.Action)),
			slog.String("resourceType", e.Action.ResourceType()),
			slog.String("resourceName", e.Name),
			slog.String("related", e.Related),
			slog.String("outcome", string(e.outcome(outcome))),
		)
	}
}

func (c *Change) complete(ctx context.Context, outcome Outcome) error {
	db, err := c.store.conn(ctx)
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	// Does nothing after the commit.
	defer func() { _ = tx.Rollback() }()
	completed := c.store.now().UnixMilli()
	for _, e := range c.entries {
		if _, err := tx.ExecContext(ctx, "UPDATE history SET outcome = $1, completed_at = $2, status = NULLIF($3, 0) WHERE id = $4",
			string(e.outcome(outcome)), completed, int64(c.status), e.id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// prepareWrite refuses writes of a finished change, and gives its name to a key
// that is about to be created, storing it so that it is known even if the
// outcome never is.
func (c *Change) prepareWrite(ctx context.Context, newKey *string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.finished {
		return fmt.Errorf("%w: the change is over", ErrNotRecorded)
	}
	if newKey == nil {
		return nil
	}
	for i, e := range c.entries {
		if e.Action != KeyCreate || e.Name != "" {
			continue
		}
		if recordableName(*newKey) == "" {
			return fmt.Errorf("%w: a key to be created needs a name", ErrNotRecorded)
		}
		db, err := c.store.conn(ctx)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrNotRecorded, err)
		}
		if _, err := db.ExecContext(ctx, "UPDATE history SET resource_name = $1 WHERE id = $2", *newKey, e.id); err != nil {
			return fmt.Errorf("%w: %w", ErrNotRecorded, err)
		}
		c.entries[i].Name = *newKey
		return nil
	}
	return nil
}

type changeKey struct{}

// WithChange gives a context the change that the writes made with it belong to.
func WithChange(ctx context.Context, c *Change) context.Context {
	return context.WithValue(ctx, changeKey{}, c)
}

// FromContext returns the change of a context.
func FromContext(ctx context.Context) (*Change, bool) {
	c, ok := ctx.Value(changeKey{}).(*Change)
	return c, ok && c != nil
}
