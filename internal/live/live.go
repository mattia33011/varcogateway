// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

// Package live tells the open panels that something changed, so that they read
// it again at once instead of at their next round. It carries the kind of what
// changed and nothing else: what it is now, and whether the person may see it,
// is for the reading that follows.
package live

import (
	"slices"
	"sync"
)

// Kind is a kind of resource of Varco.
type Kind string

// The kinds the panel shows.
const (
	APIs      Kind = "apis"
	Consumers Kind = "consumers"
	Keys      Kind = "keys"
	Requests  Kind = "requests"
	// Recordings are the calls recorded of an API.
	Recordings Kind = "recordings"
)

// Hub passes the changes on. It never waits for who listens: what a slow
// listener has not taken yet is added up. A nil Hub tells nothing, and its listeners have
// ended.
type Hub struct {
	mu        sync.Mutex
	closed    bool
	listeners map[*Listener]struct{}
}

// NewHub returns a hub with no listeners.
func NewHub() *Hub { return &Hub{listeners: map[*Listener]struct{}{}} }

// Listener hears of the changes since it was made.
type Listener struct {
	hub     *Hub
	pending map[Kind]struct{}
	ready   chan struct{}
	ended   chan struct{}
}

// Listen adds a listener, to be closed by who asked for it.
func (h *Hub) Listen() *Listener {
	l := &Listener{hub: h, pending: map[Kind]struct{}{}, ready: make(chan struct{}, 1), ended: make(chan struct{})}
	if h == nil {
		close(l.ended)
		return l
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		close(l.ended)
		return l
	}
	h.listeners[l] = struct{}{}
	return l
}

// Changed tells every listener that something of a kind changed.
func (h *Hub) Changed(kind Kind) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for l := range h.listeners {
		l.pending[kind] = struct{}{}
		select {
		case l.ready <- struct{}{}:
		default:
		}
	}
}

// Close ends every listener, now and later: Varco is stopping.
func (h *Hub) Close() {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for l := range h.listeners {
		close(l.ended)
	}
	clear(h.listeners)
}

// Ready receives when there is something to take.
func (l *Listener) Ready() <-chan struct{} { return l.ready }

// Ended is closed when nothing more will come.
func (l *Listener) Ended() <-chan struct{} { return l.ended }

// Take returns the kinds that changed since the last time, sorted.
func (l *Listener) Take() []Kind {
	if l.hub == nil {
		return nil
	}
	l.hub.mu.Lock()
	defer l.hub.mu.Unlock()
	kinds := make([]Kind, 0, len(l.pending))
	for kind := range l.pending {
		kinds = append(kinds, kind)
	}
	clear(l.pending)
	slices.Sort(kinds)
	return kinds
}

// Close stops listening.
func (l *Listener) Close() {
	if l.hub == nil {
		return
	}
	l.hub.mu.Lock()
	defer l.hub.mu.Unlock()
	delete(l.hub.listeners, l)
}
