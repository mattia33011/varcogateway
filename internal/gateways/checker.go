// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

// Package gateways knows whether the configured Gateways can be used. It only
// reads the cluster: a Gateway that becomes unavailable keeps every resource.
package gateways

import (
	"context"
	"log/slog"
	"reflect"
	"slices"
	"sync"
	"time"

	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/config"
	"github.com/mattia33011/varcogateway/internal/driver"
)

// DefaultInterval is how often the Gateways are checked.
const DefaultInterval = 15 * time.Second

// Gateway is a configured Gateway and what the last check found.
type Gateway struct {
	Namespace string
	Name      string
	// Class is the configured GatewayClass.
	Class string
	// Driver is the configured name of the driver.
	Driver string
	// Environment is the one the Gateway belongs to, empty without environments.
	Environment string
	Hosts       []config.Host
	// ProxyNamespace is where the proxies are when not beside the Gateway, if configured.
	ProxyNamespace string
	// ProbeAddress is the host name, from the configuration, that a request
	// without a key is sent to: the only address Varco ever probes.
	ProbeAddress string
	// ProbePort is the port to probe, zero for the standard one of the protocol.
	ProbePort int
	// Capabilities are those of the driver, none when it is not in the binary.
	Capabilities driver.Capabilities
	// ControllerName is that of the GatewayClass, empty until it was read.
	ControllerName gatewayv1.GatewayController
	Available      bool
	// Reason tells why the Gateway is not available, nil when it is.
	Reason *v1alpha1.Reason
	// Replicas is how many proxies are ready. It is only counted when the limits of
	// requests depend on it, and zero when it cannot be told.
	Replicas int
	// Counting tells whether the limits that are shared are being counted for all the
	// replicas. Nil when none is shared, or when it cannot be told.
	Counting *bool
}

// Options configures a Checker.
type Options struct {
	Logger *slog.Logger
	// Namespace is that of Varco, where its ListenerSets will be.
	Namespace string
	Classes   []config.GatewayClass
	// Drivers are those compiled into the binary, by configured name.
	Drivers map[string]driver.Driver
	// Cluster is nil when there is no access to a cluster.
	Cluster *Cluster
	// Interval defaults to DefaultInterval.
	Interval time.Duration
	// Counting asks whether the store of the shared limits answers, an error when it
	// cannot be told. Nil without a store.
	Counting func(context.Context) (bool, error)
}

// Checker keeps the availability of the configured Gateways up to date.
type Checker struct {
	options Options

	// checking serializes the rounds.
	checking sync.Mutex

	mu       sync.RWMutex
	gateways []Gateway
	// checked is closed after the first check.
	checked chan struct{}
	// changed is closed, and replaced, when a check finds something new.
	changed chan struct{}
}

// NewChecker returns a checker. Until the first check every Gateway is
// unavailable.
func NewChecker(o Options) *Checker {
	if o.Interval <= 0 {
		o.Interval = DefaultInterval
	}
	c := &Checker{options: o, checked: make(chan struct{}), changed: make(chan struct{})}
	for _, class := range o.Classes {
		for _, configured := range class.Gateways {
			g := Gateway{
				Namespace: configured.Namespace, Name: configured.Name,
				Class: class.Name, Driver: class.Driver, Environment: configured.Environment, Hosts: slices.Clone(configured.Hosts),
				ProxyNamespace: class.ProxyNamespace,
				ProbeAddress:   configured.ProbeAddress, ProbePort: configured.ProbePort,
				Capabilities: driver.Capabilities{RateLimitUnits: []v1alpha1.RateLimitUnit{}},
				Reason:       unavailableBecause("The Gateway has not been checked yet."),
			}
			if d, ok := o.Drivers[class.Driver]; ok {
				g.Capabilities = d.Capabilities()
			}
			c.gateways = append(c.gateways, g)
		}
	}
	if len(c.gateways) == 0 {
		close(c.checked)
	}
	return c
}

// Start checks the Gateways now and then at every interval, until ctx is done.
// It makes the checker a runnable of a controller-runtime manager.
func (c *Checker) Start(ctx context.Context) error {
	if len(c.gateways) == 0 {
		return nil
	}
	ticker := time.NewTicker(c.options.Interval)
	defer ticker.Stop()
	for {
		c.Check(ctx)
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// Check checks every Gateway once.
func (c *Checker) Check(ctx context.Context) {
	c.checking.Lock()
	defer c.checking.Unlock()

	before := c.List()
	after := slices.Clone(before)
	round := newRound(c.options)
	failures := make([]error, len(after))
	counting := c.counting(ctx, after)
	for i := range after {
		g := &after[i]
		g.ControllerName, g.Reason, failures[i] = round.check(ctx, *g)
		g.Available = g.Reason == nil
		g.Replicas = 0
		g.Counting = nil
		if g.Capabilities.RateLimitShared {
			g.Counting = counting
		}
		// A shared limit that is not being counted is again one of each replica.
		if g.Available && (g.Capabilities.RateLimitPerReplica || g.Counting != nil && !*g.Counting) {
			var err error
			// Only shown: without it the Gateway works all the same.
			if g.Replicas, err = round.replicas(ctx, *g); err != nil {
				c.options.Logger.DebugContext(ctx, "replicas of a gateway not counted", "error", err)
			}
		}
	}
	// What failed because the round was interrupted says nothing.
	if ctx.Err() != nil {
		return
	}

	c.mu.Lock()
	c.gateways = after
	first := !c.Checked()
	if first {
		close(c.checked)
	}
	if first || !slices.EqualFunc(before, after, sameFinding) {
		close(c.changed)
		c.changed = make(chan struct{})
	}
	c.mu.Unlock()
	for i, g := range after {
		c.logChange(ctx, before[i], g, failures[i])
	}
}

// counting asks for the store of the shared limits, once for all the Gateways.
func (c *Checker) counting(ctx context.Context, list []Gateway) *bool {
	if c.options.Counting == nil || !slices.ContainsFunc(list, func(g Gateway) bool { return g.Capabilities.RateLimitShared }) {
		return nil
	}
	is, err := c.options.Counting(ctx)
	if err != nil {
		c.options.Logger.DebugContext(ctx, "not known whether the shared limits are counted", "error", err)
		return nil
	}
	return &is
}

// sameFinding tells whether two checks of a Gateway found the same.
func sameFinding(a, b Gateway) bool {
	return a.ControllerName == b.ControllerName && reflect.DeepEqual(a.Reason, b.Reason) && reflect.DeepEqual(a.Counting, b.Counting)
}

// Checked tells whether every Gateway has been checked at least once. Until then
// unavailable only means not known yet.
func (c *Checker) Checked() bool {
	select {
	case <-c.checked:
		return true
	default:
		return false
	}
}

// Changed returns a channel closed when a check finds something different from
// the previous one. Ask again for the next change.
func (c *Checker) Changed() <-chan struct{} {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.changed
}

func (c *Checker) logChange(ctx context.Context, before, after Gateway, failure error) {
	attributes := []any{"namespace", after.Namespace, "name", after.Name}
	switch {
	case after.Available && !before.Available:
		c.options.Logger.InfoContext(ctx, "gateway available", attributes...)
	case !after.Available && (before.Available || before.Reason.Message != after.Reason.Message):
		attributes = append(attributes, "reason", after.Reason.Message)
		if failure != nil {
			attributes = append(attributes, "error", failure)
		}
		c.options.Logger.WarnContext(ctx, "gateway unavailable", attributes...)
	}
}

// List returns the configured Gateways, in the order of the configuration.
func (c *Checker) List() []Gateway {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return slices.Clone(c.gateways)
}

// Get returns a configured Gateway.
func (c *Checker) Get(namespace, name string) (Gateway, bool) {
	for _, g := range c.List() {
		if g.Namespace == namespace && g.Name == name {
			return g, true
		}
	}
	return Gateway{}, false
}
