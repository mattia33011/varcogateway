// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"
	"errors"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/mattia33011/varcogateway/internal/live"
)

func TestConfirmations(t *testing.T) {
	clock := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	c := newConfirmations(func() time.Time { return clock })
	hub := live.NewHub()
	panel := hub.Listen()
	told := func() bool { return len(panel.Take()) > 0 }
	var result reconcile.Result
	var failure error
	r := c.observing(reconcile.Func(func(context.Context, reconcile.Request) (reconcile.Result, error) {
		return result, failure
	}), hub)
	round := func(after time.Duration, err error) {
		t.Helper()
		result, failure = reconcile.Result{RequeueAfter: after}, err
		request := reconcile.Request{NamespacedName: types.NamespacedName{Namespace: "apim", Name: "orders"}}
		if _, got := r.Reconcile(t.Context(), request); !errors.Is(got, err) {
			t.Fatalf("error = %v", got)
		}
	}
	confirmed := func() bool { return c.Confirmed("apim", "orders") }

	if confirmed() {
		t.Error("confirmed before any round")
	}
	for name, unfinished := range map[string]func(){
		"failed":    func() { round(0, errors.New("cannot read")) },
		"raced":     func() { round(lostRace, nil) },
		"too early": func() { round(notChecked, nil) },
	} {
		unfinished()
		if confirmed() {
			t.Errorf("%s: confirmed", name)
		}
	}
	round(resync, nil)
	if !confirmed() || c.Confirmed("other", "orders") {
		t.Error("a complete round confirms its API, and only that one")
	}
	if !told() {
		t.Error("the panel is not told of a status that is now known")
	}
	if round(resync, nil); told() {
		t.Error("the panel is told of a round that found nothing new")
	}
	// Failures do not take a confirmation away, but do not renew it: the status
	// ages, as when the controller is stopped.
	clock = clock.Add(ConfirmedFor - time.Second)
	round(0, errors.New("cannot read"))
	if !confirmed() {
		t.Error("forgotten too soon")
	}
	clock = clock.Add(time.Second)
	if confirmed() {
		t.Error("still confirmed after two missed rounds")
	}
	round(resync, nil)
	round(0, nil) // gone
	if confirmed() {
		t.Error("an API that is gone is still confirmed")
	}
	if (*Confirmations)(nil).Confirmed("apim", "orders") {
		t.Error("nothing records, yet confirmed")
	}
}
