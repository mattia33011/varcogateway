// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package gateways_test

import (
	"io"
	"log/slog"
	"testing"

	"github.com/mattia33011/varcogateway/internal/config"
	"github.com/mattia33011/varcogateway/internal/driver"
	"github.com/mattia33011/varcogateway/internal/driver/core"
	"github.com/mattia33011/varcogateway/internal/gateways"
)

func closed(c <-chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}

// Whoever depends on the availability must be able to tell "not checked yet"
// from "unavailable", and to learn that it changed.
func TestChecked(t *testing.T) {
	checker := gateways.NewChecker(gateways.Options{
		Logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		Namespace: varcoNamespace,
		Classes: []config.GatewayClass{{Name: "example", Driver: config.DriverCore, Gateways: []config.Gateway{
			{Namespace: otherNamespace, Name: "missing"},
		}}},
		Drivers: map[string]driver.Driver{config.DriverCore: core.New()},
	})
	if checker.Checked() {
		t.Fatal("checked before the first check")
	}
	first := checker.Changed()
	checker.Check(t.Context())
	if !checker.Checked() {
		t.Error("not checked after the first check")
	}
	if !closed(first) {
		t.Error("the first check was not announced")
	}
	// Nothing changes: nothing is announced.
	second := checker.Changed()
	checker.Check(t.Context())
	if closed(second) {
		t.Error("a check without changes was announced")
	}
}

func TestCheckedWithoutGateways(t *testing.T) {
	checker := gateways.NewChecker(gateways.Options{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if !checker.Checked() {
		t.Error("nothing to check, yet not checked")
	}
}
