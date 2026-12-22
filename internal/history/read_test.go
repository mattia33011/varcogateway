// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package history

import (
	"slices"
	"testing"
)

func (e *env) record(t *testing.T, outcome Outcome, events ...Event) {
	t.Helper()
	c, err := e.store.Begin(t.Context(), actor, events...)
	if err != nil {
		t.Fatal(err)
	}
	if outcome != "" {
		c.Finish(t.Context(), outcome)
	}
}

func ids(p Page) []int64 {
	var out []int64
	for _, e := range p.Entries {
		out = append(out, e.ID)
	}
	return out
}

func TestListEmptyHistory(t *testing.T) {
	p, err := newEnv(t).store.List(t.Context(), Query{Limit: 10})
	if err != nil || len(p.Entries) != 0 || p.More {
		t.Fatalf("%+v, %v", p, err)
	}
}

func TestListNewestFirstInPages(t *testing.T) {
	e := newEnv(t)
	for range 5 {
		e.record(t, Success, Event{Action: APIDeploy, Name: "orders"})
	}
	first, err := e.store.List(t.Context(), Query{Limit: 2})
	if err != nil || !slices.Equal(ids(first), []int64{5, 4}) || !first.More {
		t.Fatalf("%v %v %v", ids(first), first.More, err)
	}
	second, _ := e.store.List(t.Context(), Query{Limit: 2, Before: 4})
	if !slices.Equal(ids(second), []int64{3, 2}) || !second.More {
		t.Fatalf("%v %v", ids(second), second.More)
	}
	// Exactly the entries left: no further page.
	last, _ := e.store.List(t.Context(), Query{Limit: 1, Before: 2})
	if !slices.Equal(ids(last), []int64{1}) || last.More {
		t.Fatalf("%v %v", ids(last), last.More)
	}
	all, _ := e.store.List(t.Context(), Query{Limit: 5})
	if len(all.Entries) != 5 || all.More {
		t.Fatalf("%v %v", ids(all), all.More)
	}
	beyond, _ := e.store.List(t.Context(), Query{Limit: 5, Before: 1})
	if len(beyond.Entries) != 0 || beyond.More {
		t.Fatalf("%v", ids(beyond))
	}
}

func TestListFilters(t *testing.T) {
	e := newEnv(t)
	e.record(t, Success, Event{Action: APIDeploy, Name: "orders"})
	e.record(t, Success, Event{Action: AccessGrant, Name: "orders", Related: "shop"})
	e.record(t, Success, Event{Action: ConsumerCreate, Name: "orders"})
	e.record(t, Success, Event{Action: SessionLogin})
	e.record(t, Success, Event{Action: APIDeploy, Name: "billing"})

	for name, tt := range map[string]struct {
		q    Query
		want []int64
	}{
		"type":      {Query{ResourceType: "api"}, []int64{5, 2, 1}},
		"type name": {Query{ResourceType: "api", ResourceName: "orders"}, []int64{2, 1}},
		"name":      {Query{ResourceName: "orders"}, []int64{3, 2, 1}},
		"session":   {Query{ResourceType: "session"}, []int64{4}},
		"none":      {Query{ResourceType: "key"}, nil},
		"cursor":    {Query{ResourceType: "api", Before: 2}, []int64{1}},
	} {
		t.Run(name, func(t *testing.T) {
			tt.q.Limit = 10
			p, err := e.store.List(t.Context(), tt.q)
			if err != nil || !slices.Equal(ids(p), tt.want) {
				t.Fatalf("%v, %v", ids(p), err)
			}
		})
	}
}

func TestListEntries(t *testing.T) {
	e := newEnv(t)
	e.record(t, Success, Event{Action: AccessGrant, Name: "orders", Related: "shop"})
	e.record(t, "", Event{Action: SessionLogin}) // never confirmed
	p, _ := e.store.List(t.Context(), Query{Limit: 10})
	if len(p.Entries) != 2 {
		t.Fatal(p)
	}
	login, grant := p.Entries[0], p.Entries[1]
	if login.Outcome != Failure || login.Confirmed || login.ResourceName != "" || login.RelatedName != "" || login.Actor != actor {
		t.Errorf("%+v", login)
	}
	if grant.Outcome != Success || !grant.Confirmed || grant.Action != AccessGrant || grant.ResourceType != "api" ||
		grant.ResourceName != "orders" || grant.RelatedName != "shop" || grant.Time.IsZero() {
		t.Errorf("%+v", grant)
	}
}

// Identifiers are never reused, so a cursor stays valid when older entries are
// pruned and newer ones written.
func TestListIsStableUnderWritesAndPruning(t *testing.T) {
	e := newEnv(t)
	for range 4 {
		e.record(t, Success, Event{Action: APIDeploy, Name: "orders"})
	}
	if _, err := e.db.ExecContext(t.Context(), "DELETE FROM history"); err != nil {
		t.Fatal(err)
	}
	e.record(t, Success, Event{Action: APIDeploy, Name: "orders"})
	p, _ := e.store.List(t.Context(), Query{Limit: 10})
	if !slices.Equal(ids(p), []int64{5}) {
		t.Fatal(ids(p))
	}
	next, _ := e.store.List(t.Context(), Query{Limit: 10, Before: 5})
	if len(next.Entries) != 0 {
		t.Fatal(ids(next))
	}
}

func TestListRejectsWhatItCannotDo(t *testing.T) {
	e := newEnv(t)
	if _, err := e.store.List(t.Context(), Query{}); err == nil {
		t.Error("no limit")
	}
	var none *Store
	if _, err := none.List(t.Context(), Query{Limit: 1}); err == nil {
		t.Error("no store")
	}
}
