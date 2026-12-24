// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"

	"sigs.k8s.io/controller-runtime/pkg/client"
	ctrlmetrics "sigs.k8s.io/controller-runtime/pkg/metrics"

	"github.com/mattia33011/varcogateway/internal/config"
	"github.com/mattia33011/varcogateway/internal/httpapi"
	"github.com/mattia33011/varcogateway/internal/metrics"
	"github.com/mattia33011/varcogateway/internal/traffic"
)

// sideServer serves something away from the panel, without a login: the metrics
// of Varco, which whoever reaches it reads, or the copies of the calls that the
// Gateways send.
type sideServer struct {
	what     string
	logger   *slog.Logger
	listener net.Listener
	server   *http.Server
}

// listenMetrics opens the address of the metrics; none is configured by default,
// and there is then nothing to serve.
func listenMetrics(ctx context.Context, logger *slog.Logger, cfg *config.Config, cluster client.Reader) (*sideServer, error) {
	if cfg.Metrics.ListenAddress == "" {
		return nil, nil
	}
	var listen net.ListenConfig
	listener, err := listen.Listen(ctx, "tcp", cfg.Metrics.ListenAddress)
	if err != nil {
		return nil, fmt.Errorf("listen for the metrics: %w", err)
	}
	return &sideServer{what: "metrics", logger: logger, listener: listener, server: &http.Server{
		Handler: metrics.NewHandler(metrics.Options{
			Logger: logger, Version: version, Namespace: cfg.Namespace, Cluster: cluster, Controllers: ctrlmetrics.Registry,
		}),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second,
		WriteTimeout: 30 * time.Second, IdleTimeout: time.Minute,
	}}, nil
}

// serve answers until ctx is done.
func (m *sideServer) serve(ctx context.Context) {
	if m == nil {
		return
	}
	stop := context.AfterFunc(ctx, func() { _ = m.server.Close() })
	defer stop()
	if err := m.server.Serve(m.listener); !errors.Is(err, http.ErrServerClosed) {
		m.logger.ErrorContext(ctx, m.what+" stopped", "error", err)
	}
}

// close gives the address back, for a server that will not serve.
func (m *sideServer) close() error {
	if m == nil {
		return nil
	}
	return m.listener.Close()
}

// trafficReader reads from the configured Prometheus, which is not contacted
// here; nil without one.
func trafficReader(p config.Prometheus) (httpapi.TrafficReader, error) {
	if p.URL == "" {
		return nil, nil
	}
	reader, err := traffic.New(traffic.Options{URL: p.URL, TokenFile: p.TokenFile, CABundle: p.CABundle})
	if err != nil {
		return nil, fmt.Errorf("prepare the reading of Prometheus: %w", err)
	}
	return reader, nil
}
