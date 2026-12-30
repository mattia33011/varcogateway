// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/gateways"
	"github.com/mattia33011/varcogateway/internal/history"
	"github.com/mattia33011/varcogateway/internal/live"
	"github.com/mattia33011/varcogateway/internal/permissions"
	"github.com/mattia33011/varcogateway/internal/recording"
	"github.com/mattia33011/varcogateway/internal/updates"
)

// Gateways tells what is known about the configured Gateways, as
// gateways.Checker does.
type Gateways interface {
	List() []gateways.Gateway
	Get(namespace, name string) (gateways.Gateway, bool)
}

// Controller is what the panel asks the controller.
type Controller interface {
	// Confirmed tells whether the status of an Api has been confirmed recently.
	// Without that it may describe a cluster that nobody looks at any more.
	Confirmed(namespace, name string) bool
	// Refusal returns why the controller would not generate the resources of an
	// exposure, were it deployed as it is; nil if it would try.
	Refusal(api string, e v1alpha1.Exposure) *v1alpha1.Reason
}

// operations serves the contract.
type operations struct {
	permissions       *permissions.Checker
	cluster           *history.Client
	history           *history.Store
	namespace         string
	backendNamespaces []string
	gateways          Gateways
	controller        Controller
	logger            *slog.Logger
	maxPending        int
	defaultKeyLimit   int
	// keyMaxLifetimeDays is zero without a maximum.
	keyMaxLifetimeDays int
	// environments are in the order of promotion.
	environments []string
	version      string
	updates      *updates.Checker
	sender       Sender
	traffic      TrafficReader
	live         *live.Hub
	recordings   *recording.Keeper
	now          func() time.Time
	locks        Locks
}

// Locks keep apart what two people must not do at once, whichever replica of Varco
// each of them asked.
type Locks interface {
	// Lock waits for its turn, and returns how to give it back.
	Lock(ctx context.Context, name LockName) (unlock func(), err error)
	// TestRequest holds the only test request that a person may have in flight. It
	// returns false when there is one already.
	TestRequest(ctx context.Context, user string) (done func(), ok bool, err error)
}

// LockName is one of the locks.
type LockName string

const (
	// LockRequests is held by the checks and the writes that depend on the other
	// requests and Consumers: limits, names, duplicates.
	LockRequests LockName = "requests"
	// LockKeys is held by the count of the Keys of a Consumer and the creation of the
	// next. One for all Consumers is enough for how seldom Keys are made.
	LockKeys LockName = "keys"
)

// errNotLocked marks a change refused because the lock could not be asked for.
// Nothing was written.
var errNotLocked = errors.New("lock not taken")

func (o operations) lock(ctx context.Context, name LockName) (func(), error) {
	unlock, err := o.locks.Lock(ctx, name)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errNotLocked, err)
	}
	return unlock, nil
}

// localLocks are those of the only replica.
type localLocks struct {
	requests, keys sync.Mutex
	testing        sync.Map
}

func (l *localLocks) Lock(_ context.Context, name LockName) (func(), error) {
	one := &l.keys
	if name == LockRequests {
		one = &l.requests
	}
	one.Lock()
	return one.Unlock, nil
}

func (l *localLocks) TestRequest(_ context.Context, user string) (func(), bool, error) {
	if _, busy := l.testing.LoadOrStore(user, true); busy {
		return nil, false, nil
	}
	return func() { l.testing.Delete(user) }, true, nil
}

// Built-in values for the settings that Options leaves out.
const (
	defaultMaxPending = 10
	defaultKeyLimit   = 5
)

var _ StrictServerInterface = operations{}

func newOperations(o Options) operations {
	out := operations{
		permissions: o.Permissions, cluster: o.Cluster, history: o.History, namespace: o.Namespace,
		backendNamespaces: o.BackendNamespaces, gateways: o.Gateways, controller: o.Controller,
		logger: o.Logger, maxPending: o.MaxPendingRequests, defaultKeyLimit: o.DefaultKeyLimit,
		keyMaxLifetimeDays: o.KeyMaxLifetimeDays, environments: o.Environments,
		version: o.Version, updates: o.Updates, sender: o.Sender, traffic: o.Traffic, now: o.Now,
		live: o.Live, recordings: o.Recordings,
		locks: o.Locks,
	}
	if out.locks == nil {
		out.locks = &localLocks{}
	}
	if out.maxPending <= 0 {
		out.maxPending = defaultMaxPending
	}
	if out.defaultKeyLimit <= 0 {
		out.defaultKeyLimit = defaultKeyLimit
	}
	if out.now == nil {
		out.now = time.Now
	}
	if out.logger == nil {
		out.logger = slog.New(slog.DiscardHandler)
	}
	if out.gateways == nil {
		out.gateways = noGateways{}
	}
	if out.controller == nil {
		out.controller = noController{}
	}
	return out
}

type noGateways struct{}

func (noGateways) List() []gateways.Gateway { return nil }

func (noGateways) Get(string, string) (gateways.Gateway, bool) { return gateways.Gateway{}, false }

type noController struct{}

func (noController) Confirmed(string, string) bool { return false }

func (noController) Refusal(string, v1alpha1.Exposure) *v1alpha1.Reason { return nil }

// errClusterFailed marks a request to the cluster that failed for no fault of
// the person: the answer says only that the cluster is unavailable.
var errClusterFailed = errors.New("request to the cluster failed")

// reader returns the client of the cluster, if there is one.
func (o operations) reader() (*history.Client, error) {
	if o.cluster == nil {
		return nil, fmt.Errorf("%w: no access to a cluster", errClusterFailed)
	}
	return o.cluster, nil
}

func clusterFailure(what string, err error) error {
	return fmt.Errorf("%w: %s: %w", errClusterFailed, what, err)
}

// logClusterFailure reports a request to the cluster that failed. One given up
// by who sent it, as a browser does when leaving a page, is not a fault.
func logClusterFailure(request context.Context, logger *slog.Logger, err error, args ...any) {
	level := slog.LevelError
	if errors.Is(request.Err(), context.Canceled) {
		level = slog.LevelDebug
	}
	logger.Log(request, level, "cluster request failed", append(args, "error", err)...)
}

// refusal is the error of an operation that answers with a problem.
type refusal struct {
	problem Problem
	// cause, when set, is what the cluster said: it goes to the log alone.
	cause error
}

func (r *refusal) Error() string { return string(r.problem.Code) }

func refuse(status int, code ProblemCode, detail string, errs ...FieldError) error {
	return &refusal{problem: NewProblem(status, code, detail, errs...)}
}

func noSuchAPI() error {
	return refuse(http.StatusNotFound, ProblemCodeNotFound, "There is no API with this name.")
}
