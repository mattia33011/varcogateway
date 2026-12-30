// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package recording

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/mattia33011/varcogateway/internal/driver"
)

// Two answers of the recorder with a call in between are about the same recordings.
func TestTheSameRecordings(t *testing.T) {
	asked := func(change func(*Recorded)) []Recorded {
		r := Recorded{UID: "orders", Number: 1, Confirmed: true, Routes: []driver.RecordedRoute{{Name: "varco-orders", ListenerSet: "ls", Until: time.Unix(1_700_000_000, 0)}}}
		change(&r)
		data, err := json.Marshal([]Recorded{r})
		if err != nil {
			t.Fatal(err)
		}
		var out []Recorded
		if err := json.Unmarshal(data, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	first := asked(func(*Recorded) {})
	if !same(first, asked(func(*Recorded) {})) || !same(nil, []Recorded{}) {
		t.Error("the same recordings are told to differ")
	}
	for what, change := range map[string]func(*Recorded){
		"another recording": func(r *Recorded) { r.Number++ },
		"confirmed":         func(r *Recorded) { r.Confirmed = false },
		"another route":     func(r *Recorded) { r.Routes[0].Name = "varco-orders.2" },
		"another end":       func(r *Recorded) { r.Routes[0].Until = r.Routes[0].Until.Add(time.Second) },
		"no route":          func(r *Recorded) { r.Routes = nil },
	} {
		if same(first, asked(change)) {
			t.Errorf("%s is told to be the same", what)
		}
	}
}
