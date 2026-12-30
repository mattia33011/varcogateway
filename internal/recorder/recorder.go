// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

// Package recorder is the service that the Gateways send the copies of the recorded
// calls to. It reads OTLP logs and the messages of ext_proc of Envoy, hides the secrets
// before anything else, and keeps the last calls of each recording in its memory:
// never in a file, never in a log. Only the panel can start a recording and read it,
// with a certificate that it makes for itself from the internal authority of Varco.
// Every replica of the panel is shown the same. See docs/adr/0005.
package recorder

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"k8s.io/apimachinery/pkg/types"

	"github.com/mattia33011/varcogateway/internal/recording"
)

const (
	// maxActive is how many APIs are recorded at the same time, and maxKept how many
	// recordings stay in memory, those that ended included.
	maxActive = 5
	maxKept   = 10
	// late is how long after its end a recording still takes the calls made before it:
	// some Gateways send in batches.
	late = 10 * time.Second
	// startWithin is how long the panel has to write what makes the Gateway send.
	startWithin = 20 * time.Second
	// present is how recently a replica of the panel asked to be counted, and alone how
	// long the recordings go on when none does. It is longer than it takes to replace
	// the pod of the panel.
	present = 5 * time.Second
	alone   = 30 * time.Second
	// tidyEvery is how often the ends are looked at.
	tidyEvery = time.Second
)

var (
	errTooMany = errors.New("too many APIs are being recorded")
	errNone    = errors.New("no such recording")
)

// Options configures a Recorder.
type Options struct {
	Logger *slog.Logger
	// Idle writes what stays on the Gateways between recordings, once the panel is
	// gone. Nil for nothing.
	Idle func(ctx context.Context, object map[string]any) error
	Now  func() time.Time
}

// Recorder keeps the recordings.
type Recorder struct {
	options Options
	// secret is in the path of the OTLP logs, so that nobody else can make calls up.
	secret   string
	instance string
	// receiving bounds the memory: one delivery of logs at a time, and few large
	// messages. streams counts the calls being copied.
	receiving chan struct{}
	large     chan struct{}
	streams   atomic.Int64

	mu       sync.Mutex
	version  int64
	last     int64
	byID     map[types.UID]*kept
	starting map[types.UID]*kept
	panels   map[string]time.Time
	asked    time.Time
	// left holds what stays on the Gateways, to be written when nobody else can.
	left []map[string]any
}

// kept is a recording.
type kept struct {
	uid     types.UID
	number  int64
	asked   recording.Asked
	started time.Time
	ends    time.Time
	why     recording.End
	calls   []recording.Call
	total   int
	open    map[*exchange]struct{}
}

func (k *kept) active(now time.Time) bool { return now.Before(k.ends) }

// takes tells whether a route, as a copy names it, is one of the recording.
func (k *kept) takes(route string) bool {
	return slices.ContainsFunc(k.asked.Copied, func(name string) bool {
		return name == route || strings.HasSuffix(name, "/") && strings.HasPrefix(route, name)
	})
}

// New returns a recorder that records nothing yet.
func New(o Options) *Recorder {
	if o.Now == nil {
		o.Now = time.Now
	}
	now := o.Now()
	return &Recorder{
		options: o, secret: rand.Text(), instance: rand.Text(),
		receiving: make(chan struct{}, 1), large: make(chan struct{}, maxLarge),
		// The numbers go on after those of a recorder that was here before: a page that
		// is open must not show another call under the number it knows.
		last: now.Unix() << 20,
		byID: map[types.UID]*kept{}, starting: map[types.UID]*kept{}, panels: map[string]time.Time{}, asked: now,
	}
}

// Run ends the recordings whose time has come, and all of them when no panel asks any
// more, until ctx is done.
func (r *Recorder) Run(ctx context.Context) {
	ticker := time.NewTicker(tidyEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			r.tidy(ctx)
		}
	}
}

func (r *Recorder) tidy(ctx context.Context) {
	now := r.options.Now()
	r.mu.Lock()
	var open []*exchange
	gone := now.Sub(r.asked) >= alone
	for uid, k := range r.starting {
		if gone || now.Sub(k.started) >= startWithin {
			delete(r.starting, uid)
			open = append(open, closing(k)...)
			r.version++
		}
	}
	for _, k := range r.byID {
		switch {
		case k.active(now) && gone:
			k.ends, k.why = now, recording.EndAlone
			r.options.Logger.WarnContext(ctx, "no panel asks any more: a recording ends", "gateway", k.asked.Gateway.String())
			r.version++
		case !k.active(now) && len(k.open) > 0:
			r.version++
		default:
			continue
		}
		open = append(open, closing(k)...)
	}
	var left []map[string]any
	if gone {
		left = r.left
	}
	r.mu.Unlock()
	finish(open)

	if len(left) == 0 || r.options.Idle == nil {
		return
	}
	for _, object := range left {
		if err := r.options.Idle(ctx, object); err != nil {
			r.options.Logger.WarnContext(ctx, "a Gateway still sends copies, which nobody keeps", "error", err)
			return
		}
	}
	r.mu.Lock()
	r.left = nil
	r.mu.Unlock()
}

// closing takes the calls that are still open out of a recording. The lock is held.
func closing(k *kept) []*exchange {
	open := slices.Collect(maps.Keys(k.open))
	clear(k.open)
	return open
}

// finish keeps what was seen of calls that are still open, and stops their copies. The
// lock is not held.
func finish(open []*exchange) {
	for _, e := range open {
		e.finish()
		e.stop()
	}
}

// saw notes that a replica of the panel is there.
func (r *Recorder) saw(panel string) {
	now := r.options.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.asked = now
	r.panels[panel] = now
}

// leave forgets a replica of the panel that stops.
func (r *Recorder) leave(panel string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.panels, panel)
}

func (r *Recorder) state() recording.State {
	now := r.options.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	maps.DeleteFunc(r.panels, func(_ string, at time.Time) bool { return now.Sub(at) > present })
	s := recording.State{Path: r.path(), Version: r.version, Instance: r.instance, Panels: len(r.panels)}
	add := func(k *kept, confirmed bool) {
		s.Recordings = append(s.Recordings, recording.Recorded{
			UID: k.uid, Number: k.number, Gateway: k.asked.Gateway, Routes: k.asked.Routes, Confirmed: confirmed,
		})
	}
	for uid, k := range r.byID {
		if _, again := r.starting[uid]; !again && k.active(now) {
			add(k, true)
		}
	}
	for _, k := range r.starting {
		add(k, false)
	}
	slices.SortFunc(s.Recordings, func(a, b recording.Recorded) int { return cmp.Compare(a.Number, b.Number) })
	return s
}

// start begins a recording, which is one only once it is confirmed: what was recorded of
// the same API before stays until then.
func (r *Recorder) start(uid types.UID, asked recording.Asked) error {
	now := r.options.Now()
	r.mu.Lock()
	active := len(r.starting)
	if _, again := r.starting[uid]; again {
		active--
	}
	for other, k := range r.byID {
		if _, again := r.starting[other]; other != uid && !again && k.active(now) {
			active++
		}
	}
	if active >= maxActive {
		r.mu.Unlock()
		return errTooMany
	}
	var open []*exchange
	if before := r.starting[uid]; before != nil {
		open = closing(before)
	}
	r.last++
	r.starting[uid] = &kept{
		uid: uid, number: r.last, asked: asked, started: now, ends: now.Add(recording.Length), open: map[*exchange]struct{}{},
	}
	for _, object := range asked.Idle {
		if !slices.ContainsFunc(r.left, func(o map[string]any) bool { return same(o, object) }) {
			r.left = append(r.left, object)
		}
	}
	r.version++
	r.mu.Unlock()
	finish(open)
	return nil
}

func (r *Recorder) confirm(uid types.UID) error {
	now := r.options.Now()
	r.mu.Lock()
	next, ok := r.starting[uid]
	if !ok {
		r.mu.Unlock()
		return errNone
	}
	var open []*exchange
	if before := r.byID[uid]; before != nil {
		open = closing(before)
	}
	delete(r.starting, uid)
	r.byID[uid] = next
	r.forget(now)
	r.version++
	r.mu.Unlock()
	finish(open)
	return nil
}

func (r *Recorder) abandon(uid types.UID) {
	r.mu.Lock()
	k := r.starting[uid]
	if k == nil {
		r.mu.Unlock()
		return
	}
	delete(r.starting, uid)
	r.version++
	open := closing(k)
	r.mu.Unlock()
	finish(open)
}

// end ends the recording of an API; what was recorded stays. number is that of the one
// that is meant, zero for whichever there is.
func (r *Recorder) end(uid types.UID, number int64, why recording.End) error {
	now := r.options.Now()
	r.mu.Lock()
	var open []*exchange
	found := false
	if k := r.starting[uid]; k != nil && (number == 0 || number == k.number) {
		delete(r.starting, uid)
		open, found = closing(k), true
	}
	if k := r.byID[uid]; k != nil && k.active(now) && (number == 0 || number == k.number) {
		k.ends, k.why = now, why
		open, found = append(open, closing(k)...), true
	}
	if found {
		r.version++
	}
	r.mu.Unlock()
	finish(open)
	if !found {
		return errNone
	}
	return nil
}

// view shows a recording, its calls without headers and bodies.
func (r *Recorder) view(uid types.UID) (recording.View, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	k, ok := r.byID[uid]
	if !ok {
		return recording.View{}, errNone
	}
	calls := slices.Clone(k.calls)
	for i := range calls {
		calls[i].Request.Headers, calls[i].Request.Body = nil, ""
		calls[i].Response.Headers, calls[i].Response.Body = nil, ""
	}
	slices.SortStableFunc(calls, func(a, b recording.Call) int {
		return cmp.Or(b.Time.Compare(a.Time), cmp.Compare(b.ID, a.ID))
	})
	return recording.View{
		Active: k.active(r.options.Now()), Why: k.why, By: k.asked.By, Started: k.started, Ends: k.ends,
		Total: k.total, Calls: calls,
	}, nil
}

func (r *Recorder) call(uid types.UID, id int64) (recording.Call, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if k, ok := r.byID[uid]; ok {
		for _, c := range k.calls {
			if c.ID == id {
				return c, nil
			}
		}
	}
	return recording.Call{}, errNone
}

// forget drops the oldest recordings that ended, beyond those that are kept. The lock is
// held.
func (r *Recorder) forget(now time.Time) {
	ended := slices.Collect(maps.Values(r.byID))
	ended = slices.DeleteFunc(ended, func(k *kept) bool { return k.active(now) })
	slices.SortFunc(ended, func(a, b *kept) int { return a.ends.Compare(b.ends) })
	for _, k := range ended[:min(len(ended), max(0, len(r.byID)-maxKept))] {
		delete(r.byID, k.uid)
	}
}

// of returns the recording that a route is of, nil when there is none: the newest,
// since an API made again with the same name has the same routes. The lock is held.
func (r *Recorder) of(route string, until time.Time) *kept {
	var found *kept
	for _, all := range []map[types.UID]*kept{r.byID, r.starting} {
		for _, k := range all {
			if until.Before(k.ends) && k.takes(route) && (found == nil || found.number < k.number) {
				found = k
			}
		}
	}
	return found
}

// add keeps a call in a recording. The lock is held.
func (r *Recorder) add(k *kept, call recording.Call) {
	r.last++
	call.ID = r.last
	k.total++
	k.calls = append(k.calls, call)
	if extra := len(k.calls) - recording.MaxCalls; extra > 0 {
		k.calls = slices.Delete(k.calls, 0, extra)
	}
	r.version++
}

// keep adds calls to the recordings they are of.
func (r *Recorder) keep(calls []copied) {
	now := r.options.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, call := range calls {
		if k := r.of(call.route, now.Add(-late)); k != nil && call.Time.Before(k.ends) {
			r.add(k, call.Call)
		}
	}
}

func (r *Recorder) path() string { return "/" + r.secret + "/v1/logs" }

// same tells whether two objects are the same resource.
func same(a, b map[string]any) bool {
	key := func(o map[string]any) [4]any {
		m, _ := o["metadata"].(map[string]any)
		return [4]any{o["apiVersion"], o["kind"], m["namespace"], m["name"]}
	}
	return key(a) == key(b)
}
