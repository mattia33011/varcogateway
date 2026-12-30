// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"strings"
	"time"

	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"

	"github.com/mattia33011/varcogateway/internal/config"
	"github.com/mattia33011/varcogateway/internal/counter"
	"github.com/mattia33011/varcogateway/internal/verifier"
)

// runVerifier is the command "varco verifier": the service that the Gateways of
// the driver envoy-gateway ask whether a Key is valid. It is a process of its own,
// with a ServiceAccount that reads ConfigMaps and its certificate and writes the
// status of the Keys, so that the APIs do not depend on the panel.
func runVerifier(ctx context.Context, logger *slog.Logger, args []string, output io.Writer) int {
	flags := flag.NewFlagSet("varco verifier", flag.ContinueOnError)
	flags.SetOutput(output)
	var o verifierOptions
	flags.StringVar(&o.encrypted, "listen-tls", ":9443", "address to answer the Gateways on")
	flags.StringVar(&o.plain, "listen", ":9090", "address of the health checks; it also answers the policies that 0.6.0-rc.1 made")
	flags.StringVar(&o.secret, "certificate", "", "name of the Secret with the certificate (tls.crt and tls.key)")
	flags.StringVar(&o.namespace, "namespace", "", "namespace of Varco (default: that of the pod)")
	flags.DurationVar(&o.drain, "drain", verifier.DefaultDrain, "how long to go on answering after it is told to stop")
	flags.StringVar(&o.store.address, "store", "", "address (host:port) of the store that counts the rate limits for all the replicas, with the protocol of Redis")
	flags.BoolVar(&o.store.tls, "store-tls", true, "whether the store is asked over TLS")
	flags.StringVar(&o.store.username, "store-username", "", "user of the store")
	flags.StringVar(&o.store.passwordFile, "store-password-file", "", "file with the password of the store")
	flags.StringVar(&o.store.caFile, "store-ca-file", "", "PEM file with the authority of the certificate of the store (default: those of the system)")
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
	if o.secret == "" {
		logger.ErrorContext(ctx, "-certificate is missing: the verifier answers only over TLS")
		return 2
	}
	if err := verify(ctx, logger, o); err != nil {
		logger.ErrorContext(ctx, "verifier stopped", "error", err)
		return 1
	}
	return 0
}

type verifierOptions struct {
	encrypted, plain  string
	secret, namespace string
	drain             time.Duration
	store             storeOptions
}

type storeOptions struct {
	address, username    string
	passwordFile, caFile string
	tls                  bool
}

// counter returns what counts in the store, nil without one. Nothing that is wrong
// with the store keeps the verifier from starting: the Keys do not depend on it.
func (o storeOptions) counter(logger *slog.Logger) *counter.Counter {
	if o.address == "" {
		return nil
	}
	options := counter.Options{Address: o.address, Username: o.username}
	if o.passwordFile != "" {
		options.Password = func() (string, error) {
			text, err := os.ReadFile(o.passwordFile)
			return strings.TrimSpace(string(text)), err
		}
	}
	if o.tls {
		options.TLS = o.trust
	}
	return counter.New(logger, options)
}

// trust is how the certificate of the store is checked.
func (o storeOptions) trust() (*tls.Config, error) {
	host, _, err := net.SplitHostPort(o.address)
	if err != nil {
		return nil, fmt.Errorf("the address of the store: %w", err)
	}
	trusted := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
	if o.caFile == "" {
		return trusted, nil
	}
	text, err := os.ReadFile(o.caFile)
	if err != nil {
		return nil, fmt.Errorf("the authority of the store: %w", err)
	}
	trusted.RootCAs = x509.NewCertPool()
	if !trusted.RootCAs.AppendCertsFromPEM(text) {
		return nil, errors.New("the authority of the store: no certificate in " + o.caFile)
	}
	return trusted, nil
}

func verify(ctx context.Context, logger *slog.Logger, o verifierOptions) error {
	count := o.store.counter(logger)
	if count != nil {
		defer func() { _ = count.Close() }()
	}
	if o.namespace == "" {
		var err error
		if o.namespace, err = config.InClusterNamespace(); err != nil {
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
	var on verifier.Listeners
	if on.Plain, err = listen.Listen(ctx, "tcp", o.plain); err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	if on.Encrypted, err = listen.Listen(ctx, "tcp", o.encrypted); err != nil {
		return errors.Join(fmt.Errorf("listen: %w", err), on.Plain.Close())
	}
	certificate := verifier.NewCertificate(logger)
	if err := certificate.Watch(ctx, client, o.namespace, o.secret); err != nil {
		return errors.Join(err, on.Plain.Close(), on.Encrypted.Close())
	}
	v := verifier.New()
	v.Count(count)
	writer, err := dynamic.NewForConfig(cluster)
	if err != nil {
		return errors.Join(fmt.Errorf("prepare the client of the Keys: %w", err), on.Plain.Close(), on.Encrypted.Close())
	}
	uses := verifier.NewUses(logger, writer, o.namespace)
	v.Record(uses)
	// It outlives ctx: requests are answered for a while after it.
	recording, stop := context.WithCancel(context.WithoutCancel(ctx))
	recorded := make(chan struct{})
	go func() {
		uses.Run(recording)
		close(recorded)
	}()
	defer func() {
		stop()
		<-recorded
	}()
	// It answers from the start, that it cannot tell: it is ready only once it has
	// read the Keys and its certificate, which it does as soon as the cluster lets it.
	watching := make(chan struct{})
	go func() {
		err := v.Watch(ctx, client, o.namespace)
		if err == nil {
			logger.InfoContext(ctx, "keys read: answering the Gateways", "namespace", o.namespace)
		} else if ctx.Err() == nil {
			logger.ErrorContext(ctx, "keys not read", "error", err)
		}
		close(watching)
	}()
	logger.InfoContext(ctx, "verifier started", "version", version, "address", on.Encrypted.Addr().String(), "namespace", o.namespace)
	err = v.Serve(ctx, logger, on, certificate, o.drain)
	if ctx.Err() != nil {
		<-watching
	}
	return err
}
