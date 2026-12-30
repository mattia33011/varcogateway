// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

// Package counter counts the requests to an API for all the replicas of a Gateway
// together, in a store with the protocol of Redis that the Operator gives. It uses
// only what Valkey, Redis and Dragonfly all have.
//
// A limit is never a reason to close an API: when the store does not answer, the
// request passes, and only the limit that each replica keeps by itself is left.
package counter

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	// patience is how long a request waits for the store.
	patience = 100 * time.Millisecond
	// pause is how long nobody asks a store that did not answer, so that not every
	// request waits for it.
	pause = time.Second
	// prefix is what the keys in the store start with: it may be of others too.
	prefix = "varco:limit:"
)

// count adds one to a window, which starts with its first request: the clocks of
// the replicas do not matter. A window without an end, which nobody should leave,
// gets one.
var count = redis.NewScript(`
local n = redis.call('INCR', KEYS[1])
local left = redis.call('PTTL', KEYS[1])
if left < 0 then
  redis.call('PEXPIRE', KEYS[1], ARGV[1])
  left = tonumber(ARGV[1])
end
return {n, left}`)

// Limit is how many requests an API takes in a time.
type Limit struct {
	Requests int64
	Per      time.Duration
}

// Options is where the store is.
type Options struct {
	Address, Username string
	// Password is read at each connection, so that it can change; nil for none.
	Password func() (string, error)
	// TLS is asked at each connection, so that the authority can change too; nil for a
	// store that is asked in the clear.
	TLS func() (*tls.Config, error)
}

// dial opens a connection. An authority that cannot be read is a store that does not
// answer, and nothing more.
func (o Options) dial(ctx context.Context, network, address string) (net.Conn, error) {
	d := &net.Dialer{Timeout: patience}
	if o.TLS == nil {
		return d.DialContext(ctx, network, address)
	}
	config, err := o.TLS()
	if err != nil {
		return nil, err
	}
	return (&tls.Dialer{NetDialer: d, Config: config}).DialContext(ctx, network, address)
}

func (o Options) credentials(context.Context) (username, password string, err error) {
	if o.Password == nil {
		return "", "", nil
	}
	password, err = o.Password()
	return o.Username, password, err
}

// Counter counts in a store.
type Counter struct {
	client *redis.Client
	logger *slog.Logger
	now    func() time.Time
	// again is when the store may be asked again, in nanoseconds: zero while it answers.
	again atomic.Int64
}

// inner takes what the library says on its own, at every connection that fails: it is
// said once by the Counter.
type inner struct{ logger *slog.Logger }

func (i inner) Printf(ctx context.Context, format string, v ...any) {
	i.logger.DebugContext(ctx, "the client of the store", "said", fmt.Sprintf(format, v...))
}

var quieten sync.Once // the library has one logger

// New returns a Counter. It does not wait for the store.
func New(logger *slog.Logger, o Options) *Counter {
	quieten.Do(func() { redis.SetLogger(inner{logger}) })
	return &Counter{logger: logger, now: time.Now, client: redis.NewClient(&redis.Options{
		Addr: o.Address, CredentialsProviderContext: o.credentials, Dialer: o.dial,
		DialTimeout: patience, ReadTimeout: patience, WriteTimeout: patience, PoolTimeout: patience,
		ContextTimeoutEnabled: true,
		// A request that was counted and got no answer must not be counted again.
		MaxRetries: -1,
		// Neither is there in every store.
		DisableIdentity: true, Protocol: 2,
	})}
}

// Take counts a request to a route, and tells whether it is over the limit, and
// then how long until it is not. Without the store nothing is over.
func (c *Counter) Take(ctx context.Context, route string, limit Limit) (over bool, wait time.Duration) {
	if c == nil || limit.Requests < 1 || limit.Per <= 0 || !c.Available() {
		return false, 0
	}
	ctx, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	// A limit that changes starts from nothing.
	key := prefix + route + ":" + strconv.FormatInt(limit.Requests, 10) + ":" + limit.Per.String()
	got, err := count.Run(ctx, c.client, []string{key}, limit.Per.Milliseconds()).Int64Slice()
	if err == nil && len(got) != 2 {
		err = fmt.Errorf("the store answered %d values", len(got))
	}
	if err != nil {
		// A caller that went away says nothing of the store.
		if !errors.Is(err, context.Canceled) {
			c.lost(ctx, err)
		}
		return false, 0
	}
	if c.again.Swap(0) != 0 {
		c.logger.InfoContext(ctx, "the store of the limits answers again")
	}
	if got[0] <= limit.Requests {
		return false, 0
	}
	return true, time.Duration(max(got[1], 1)) * time.Millisecond
}

// Answers asks the store, whatever happened before.
func (c *Counter) Answers(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	return c.client.Ping(ctx).Err() == nil
}

// Available is false for a while after the store did not answer.
func (c *Counter) Available() bool {
	return c != nil && c.now().UnixNano() >= c.again.Load()
}

func (c *Counter) lost(ctx context.Context, err error) {
	if c.again.Swap(c.now().Add(pause).UnixNano()) == 0 {
		c.logger.WarnContext(ctx, "the store of the limits does not answer: only the limit of each replica is left", "error", err)
	}
}

// Close lets the connections go.
func (c *Counter) Close() error { return c.client.Close() }
