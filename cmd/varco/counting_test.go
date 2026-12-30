// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mattia33011/varcogateway/internal/config"
)

// Whether the limits are counted is said only when it is known.
func TestCounting(t *testing.T) {
	if counting("apim", config.Verifier{Service: "varco-verifier"}) != nil {
		t.Error("asked without a store")
	}
	status := http.StatusOK
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }))
	ask := askCounting(server.URL)
	for code, want := range map[int]struct{ counts, known bool }{200: {true, true}, 503: {false, true}, 404: {}, 500: {}} {
		status = code
		if got, err := ask(t.Context()); got != want.counts || (err == nil) != want.known {
			t.Errorf("%d: %v, %v", code, got, err)
		}
	}
	server.Close()
	if _, err := ask(t.Context()); err == nil {
		t.Error("nobody answered, and it says it knows")
	}
}
