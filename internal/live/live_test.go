// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package live

import (
	"slices"
	"testing"
)

func TestHub(t *testing.T) {
	h := NewHub()
	h.Changed(APIs) // nobody listens yet
	l := h.Listen()
	select {
	case <-l.Ready():
		t.Fatal("told of what changed before")
	default:
	}
	// Nothing waits for the listener, and what it has not taken adds up.
	for range 100 {
		h.Changed(Keys)
		h.Changed(APIs)
	}
	<-l.Ready()
	if got := l.Take(); !slices.Equal(got, []Kind{APIs, Keys}) {
		t.Errorf("changed = %v", got)
	}
	if got := l.Take(); len(got) != 0 {
		t.Errorf("told twice: %v", got)
	}

	closed := h.Listen()
	closed.Close()
	h.Changed(Consumers)
	if got := closed.Take(); len(got) != 0 {
		t.Errorf("told after it stopped listening: %v", got)
	}

	h.Close()
	<-l.Ended()
	<-h.Listen().Ended()
	h.Changed(APIs)
	l.Close()
}

func TestNoHub(t *testing.T) {
	var h *Hub
	h.Changed(APIs)
	l := h.Listen()
	<-l.Ended()
	if got := l.Take(); got != nil {
		t.Errorf("changed = %v", got)
	}
	l.Close()
	h.Close()
}
