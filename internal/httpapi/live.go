// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/mattia33011/varcogateway/internal/live"
)

const (
	// liveGather is how long the changes that come together are waited for: one
	// deploy writes several resources.
	liveGather = 100 * time.Millisecond
	// liveQuiet is how long a stream says nothing before a comment, which keeps
	// what stands between from closing it.
	liveQuiet = 20 * time.Second
	// liveLength is how long a stream lasts. The browser opens another by itself,
	// and the session and the permissions are checked again.
	liveLength = 5 * time.Minute
	// liveWrite bounds one write to a browser that does not read.
	liveWrite = 10 * time.Second
)

// StreamChanges tells the panel what kinds of resources change, as they do.
func (o operations) StreamChanges(ctx context.Context, _ StreamChangesRequestObject) (StreamChangesResponseObject, error) {
	return changeStream{ctx: ctx, hub: o.live, length: liveLength}, nil
}

// changeStream answers with server-sent events.
type changeStream struct {
	ctx    context.Context //nolint:containedctx // that of the request, which the answer lasts as long as
	hub    *live.Hub
	length time.Duration
}

// VisitStreamChangesResponse writes until the browser leaves, Varco stops or the
// stream has lasted long enough.
func (s changeStream) VisitStreamChangesResponse(w http.ResponseWriter) error {
	listener := s.hub.Listen()
	defer listener.Close()

	connection := http.NewResponseController(w)
	// The limits of the server are for answers that end. Reading must go on, or
	// the request would be given up while it is answered.
	if err := connection.SetReadDeadline(time.Time{}); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return fmt.Errorf("keep the stream open: %w", err)
	}
	header := w.Header()
	header.Set("Content-Type", "text/event-stream")
	header.Set("Cache-Control", "no-store")
	// Some proxies hold an answer back until it is whole.
	header.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	// A failure to write means that the browser is gone: nobody is left to tell.
	send := func(text string) bool {
		_ = connection.SetWriteDeadline(time.Now().Add(liveWrite))
		if _, err := w.Write([]byte(text)); err != nil {
			return false
		}
		return connection.Flush() == nil
	}
	if !send("retry: 1000\n\n") {
		return nil
	}
	end := time.NewTimer(s.length)
	defer end.Stop()
	quiet := time.NewTicker(liveQuiet)
	defer quiet.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return nil
		case <-listener.Ended():
			return nil
		case <-end.C:
			return nil
		case <-quiet.C:
			if !send(": \n\n") {
				return nil
			}
		case <-listener.Ready():
			select {
			case <-s.ctx.Done():
				return nil
			case <-time.After(liveGather):
			}
			kinds := listener.Take()
			if len(kinds) == 0 {
				continue // taken with the changes before
			}
			data, err := json.Marshal(kinds)
			if err != nil {
				return fmt.Errorf("write the changes: %w", err)
			}
			if !send("event: changed\ndata: " + string(data) + "\n\n") {
				return nil
			}
		}
	}
}
