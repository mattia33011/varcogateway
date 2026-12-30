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

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/mattia33011/varcogateway/internal/config"
	"github.com/mattia33011/varcogateway/internal/recorder"
	"github.com/mattia33011/varcogateway/internal/recording"
	"github.com/mattia33011/varcogateway/internal/verifier"
)

type recorderOptions struct {
	copies, panel, health string
	secret, namespace     string
	drain                 time.Duration
}

// runRecorder is the command "varco recorder": the service that the Gateways send the
// copies of the recorded calls to. It is a process of its own, so that every replica of
// the panel shows the same calls. It can read its certificate, and little else.
func runRecorder(ctx context.Context, logger *slog.Logger, args []string, output io.Writer) int {
	flags := flag.NewFlagSet("varco recorder", flag.ContinueOnError)
	flags.SetOutput(output)
	var o recorderOptions
	flags.StringVar(&o.copies, "listen-tls", ":4318", "address that the Gateways send the copies to")
	flags.StringVar(&o.panel, "listen-panel", ":9444", "address that the panel asks on, with a certificate of the authority of Varco")
	flags.StringVar(&o.health, "listen", ":9090", "address of the health checks")
	flags.StringVar(&o.secret, "certificate", "", "name of the Secret with the certificate (tls.crt and tls.key) and the authority of who may ask (ca.crt)")
	flags.StringVar(&o.namespace, "namespace", "", "namespace of Varco (default: that of the pod)")
	flags.DurationVar(&o.drain, "drain", recorder.DefaultDrain, "how long to go on after it is told to stop")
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
		logger.ErrorContext(ctx, "-certificate is missing: the recorder answers only over TLS")
		return 2
	}
	if err := record(ctx, logger, o); err != nil {
		logger.ErrorContext(ctx, "recorder stopped", "error", err)
		return 1
	}
	return 0
}

func record(ctx context.Context, logger *slog.Logger, o recorderOptions) error {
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
	reader, err := kubernetes.NewForConfig(cluster)
	if err != nil {
		return fmt.Errorf("prepare the client of the cluster: %w", err)
	}
	var on recorder.Listeners
	var opened []net.Listener
	closeAll := func(err error) error {
		for _, l := range opened {
			err = errors.Join(err, l.Close())
		}
		return err
	}
	var listen net.ListenConfig
	for address, listener := range map[string]*net.Listener{o.copies: &on.Copies, o.panel: &on.Panel, o.health: &on.Health} {
		if *listener, err = listen.Listen(ctx, "tcp", address); err != nil {
			return closeAll(fmt.Errorf("listen: %w", err))
		}
		opened = append(opened, *listener)
	}
	if len(opened) != 3 {
		return closeAll(errors.New("the three addresses must differ"))
	}
	certificate := verifier.NewCertificate(logger)
	if err := certificate.Watch(ctx, reader, o.namespace, o.secret); err != nil {
		return closeAll(err)
	}
	r := recorder.New(recorder.Options{Logger: logger, Idle: stopSending(cluster)})
	running := make(chan struct{})
	going, stop := context.WithCancel(ctx)
	go func() {
		r.Run(going)
		close(running)
	}()
	defer func() {
		stop()
		<-running
	}()
	logger.InfoContext(ctx, "recorder started", "version", version, "address", on.Copies.Addr().String(), "namespace", o.namespace)
	return r.Serve(ctx, on, certificate, o.drain)
}

// stopSending takes the recorded routes out of a resource that stays on a Gateway. The panel
// does it, as long as it is there.
func stopSending(cluster *rest.Config) func(context.Context, map[string]any) error {
	return func(ctx context.Context, object map[string]any) error {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		// Made when it is needed, which is hardly ever.
		c, err := client.New(rest.CopyConfig(cluster), client.Options{Scheme: runtime.NewScheme()})
		if err != nil {
			return fmt.Errorf("prepare the client of the cluster: %w", err)
		}
		wanted := &unstructured.Unstructured{Object: object}
		live := &unstructured.Unstructured{}
		live.SetGroupVersionKind(wanted.GroupVersionKind())
		if err := c.Get(ctx, client.ObjectKeyFromObject(wanted), live); err != nil {
			if apierrors.IsNotFound(err) {
				return nil
			}
			return fmt.Errorf("read what makes a Gateway send copies: %w", err)
		}
		if live.GetLabels()[recording.MarkLabel] != "true" {
			return nil
		}
		live.Object["spec"] = object["spec"]
		annotations := live.GetAnnotations()
		if annotations == nil {
			annotations = map[string]string{}
		}
		annotations[recording.RoutesAnnotation] = wanted.GetAnnotations()[recording.RoutesAnnotation]
		live.SetAnnotations(annotations)
		if err := c.Update(ctx, live); err != nil {
			return fmt.Errorf("write what makes a Gateway send copies: %w", err)
		}
		return nil
	}
}
