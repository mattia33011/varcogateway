// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"k8s.io/client-go/rest"

	"github.com/mattia33011/varcogateway/internal/config"
)

const oneGateway = `
gatewayClasses:
  - name: example
    driver: core
    gateways:
      - namespace: infra
        name: public
        hosts:
          - name: api.example.com
            protocol: HTTP
`

// buffer collects logs written while the test reads them.
type buffer struct {
	mu   sync.Mutex
	data bytes.Buffer
}

func (b *buffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.data.Write(p)
}

func (b *buffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.data.String()
}

// With an unreachable cluster the checks keep running and the logs tell why a
// Gateway cannot be used.
func TestWatchingWithoutACluster(t *testing.T) {
	cfg, err := config.Load(writeConfig(t, validConfig(t)+oneGateway))
	if err != nil {
		t.Fatal(err)
	}
	for name, test := range map[string]struct {
		restConfig *rest.Config
		reason     string
	}{
		"unusable configuration": {&rest.Config{Host: "://"}, "no access to a Kubernetes cluster"},
		"unreachable":            {&rest.Config{Host: "http://127.0.0.1:1"}, "could not be read"},
	} {
		t.Run(name, func(t *testing.T) {
			logs := &buffer{}
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan struct{})
			go func() {
				defer close(done)
				if err := newWatching(ctx, slog.New(slog.NewJSONHandler(logs, nil)), cfg, test.restConfig).run(ctx); err != nil {
					t.Error(err)
				}
			}()
			t.Cleanup(func() {
				cancel()
				select {
				case <-done:
				case <-time.After(10 * time.Second):
					t.Error("it did not stop")
				}
			})

			deadline := time.Now().Add(10 * time.Second)
			for !strings.Contains(logs.String(), "gateway unavailable") || !strings.Contains(logs.String(), test.reason) {
				select {
				case <-done:
					t.Fatalf("the checks ended: %s", logs)
				default:
				}
				if time.Now().After(deadline) {
					t.Fatalf("logs = %s", logs)
				}
				time.Sleep(10 * time.Millisecond)
			}
		})
	}
}

// The controller runs without any configured Gateway, and stops when asked even
// while it cannot reach the cluster.
func TestWatchingWithoutGateways(t *testing.T) {
	cfg, err := config.Load(writeConfig(t, validConfig(t)))
	if err != nil {
		t.Fatal(err)
	}
	logs := &buffer{}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := newWatching(ctx, slog.New(slog.NewJSONHandler(logs, nil)), cfg, &rest.Config{Host: "://"}).run(ctx); err != nil {
			t.Error(err)
		}
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("it did not stop")
	}
	if !strings.Contains(logs.String(), "controller stopped") {
		t.Errorf("logs = %s", logs)
	}
}
