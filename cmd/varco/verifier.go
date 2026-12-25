// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"time"

	"k8s.io/client-go/kubernetes"

	"github.com/mattia33011/varcogateway/internal/config"
	"github.com/mattia33011/varcogateway/internal/verifier"
)

// runVerifier is the command "varco verifier": the service that the Gateways of
// the driver envoy-gateway ask whether a Key is valid. It is a process of its own,
// with a ServiceAccount that only reads ConfigMaps, so that the APIs do not depend
// on the panel.
func runVerifier(ctx context.Context, logger *slog.Logger, args []string, output io.Writer) int {
	flags := flag.NewFlagSet("varco verifier", flag.ContinueOnError)
	flags.SetOutput(output)
	address := flags.String("listen", ":9090", "address to answer the Gateways on")
	namespace := flags.String("namespace", "", "namespace of Varco (default: that of the pod)")
	drain := flags.Duration("drain", verifier.DefaultDrain, "how long to go on answering after it is told to stop")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() > 0 {
		logger.ErrorContext(ctx, "unexpected arguments", "arguments", flags.Args())
		return 2
	}
	if err := verify(ctx, logger, *address, *namespace, *drain); err != nil {
		logger.ErrorContext(ctx, "verifier stopped", "error", err)
		return 1
	}
	return 0
}

func verify(ctx context.Context, logger *slog.Logger, address, namespace string, drain time.Duration) error {
	if namespace == "" {
		var err error
		if namespace, err = config.InClusterNamespace(); err != nil {
			return err
		}
	}
	cluster, err := clusterConfig()
	if err != nil {
		return err
	}
	client, err := kubernetes.NewForConfig(cluster)
	if err != nil {
		return fmt.Errorf("prepare the client of the cluster: %w", err)
	}
	var listen net.ListenConfig
	listener, err := listen.Listen(ctx, "tcp", address)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	v := verifier.New()
	// It answers from the start, that it cannot tell: it is ready only once it has
	// read the Keys, which it does as soon as the cluster lets it.
	watching := make(chan struct{})
	go func() {
		err := v.Watch(ctx, client, namespace)
		if err == nil {
			logger.InfoContext(ctx, "keys read: answering the Gateways", "namespace", namespace)
		} else if ctx.Err() == nil {
			logger.ErrorContext(ctx, "keys not read", "error", err)
		}
		close(watching)
	}()
	logger.InfoContext(ctx, "verifier started", "version", version, "address", listener.Addr().String(), "namespace", namespace)
	err = v.Serve(ctx, logger, listener, drain)
	if ctx.Err() != nil {
		<-watching
	}
	return err
}
