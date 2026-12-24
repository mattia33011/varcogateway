// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"

	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/mattia33011/varcogateway/internal/config"
	"github.com/mattia33011/varcogateway/internal/live"
	"github.com/mattia33011/varcogateway/internal/recording"
)

// newRecorder prepares the recording of calls, nil when the configuration does not
// ask for it. The cluster is not contacted here.
func newRecorder(logger *slog.Logger, cfg *config.Config, cluster *rest.Config, w *watching) (*recording.Recorder, error) {
	if !cfg.Recording.Enabled() {
		return nil, nil
	}
	// Without a cache: it writes now and then, and must see what is there.
	writer, err := client.New(rest.CopyConfig(cluster), client.Options{Scheme: runtime.NewScheme()})
	if err != nil {
		return nil, fmt.Errorf("prepare the recording of calls: %w", err)
	}
	return recording.New(recording.Options{
		Logger: logger, Namespace: cfg.Namespace, URL: cfg.Recording.URL,
		Drivers: w.controller.Drivers, Gateways: w.checker.List, Cluster: writer,
		Changed: func() { w.controller.Live.Changed(live.Recordings) },
	}), nil
}

// listenRecording opens the address that the Gateways send the calls to.
func listenRecording(ctx context.Context, logger *slog.Logger, cfg *config.Config, recorder *recording.Recorder) (*sideServer, error) {
	if recorder == nil {
		return nil, nil
	}
	var listen net.ListenConfig
	listener, err := listen.Listen(ctx, "tcp", cfg.Recording.ListenAddress)
	if err != nil {
		return nil, fmt.Errorf("listen for the recorded calls: %w", err)
	}
	return &sideServer{what: "recording", logger: logger, listener: listener, server: &http.Server{
		Handler: recorder, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second,
		WriteTimeout: 40 * time.Second, IdleTimeout: time.Minute,
	}}, nil
}
