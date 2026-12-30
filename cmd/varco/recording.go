// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"net"
	"slices"
	"strconv"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/internal/authority"
	"github.com/mattia33011/varcogateway/internal/config"
	"github.com/mattia33011/varcogateway/internal/controller"
	"github.com/mattia33011/varcogateway/internal/driver"
	"github.com/mattia33011/varcogateway/internal/live"
	"github.com/mattia33011/varcogateway/internal/recording"
)

// recorderOf is the recorder as the Gateways call it.
func recorderOf(cfg *config.Config, available map[string]driver.Driver) controller.Secured {
	return controller.Secured{
		Service: cfg.Recording.Service, Port: int32(cfg.Recording.Port), //nolint:gosec // a port, checked with the configuration
		Certificate: cfg.Recording.CertificateSecret, Authority: cfg.Recording.AuthoritySecret,
		Sent: "Copies of calls", Callers: true,
		NoPolicy: !slices.ContainsFunc(cfg.GatewayClasses, func(c config.GatewayClass) bool {
			d, ok := available[c.Driver]
			return ok && d.Capabilities().RecordingByPolicy
		}),
	}
}

// newRecordings prepares the recording of calls, nil when the configuration does not ask
// for it. Neither the cluster nor the recorder is contacted here.
func newRecordings(logger *slog.Logger, cfg *config.Config, cluster *rest.Config, w *watching) (*recording.Keeper, error) {
	if !cfg.Recording.Enabled() {
		return nil, nil
	}
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{corev1.AddToScheme, gatewayv1.Install} {
		if err := add(scheme); err != nil {
			return nil, fmt.Errorf("register resources: %w", err)
		}
	}
	// Without a cache: it writes now and then, and must see what is there.
	direct, err := client.New(rest.CopyConfig(cluster), client.Options{Scheme: scheme})
	if err != nil {
		return nil, fmt.Errorf("prepare the recording of calls: %w", err)
	}
	r, secured := cfg.Recording, recorderOf(cfg, w.controller.Drivers)
	certified := secured.Host(cfg.Namespace)
	host := certified
	if r.ClusterDomain != "" {
		host += "." + r.ClusterDomain
	}
	ask := recording.NewClient(cmp.Or(r.Address, net.JoinHostPort(certified, strconv.Itoa(r.PanelPort))), certified,
		func(ctx context.Context) (authority.Pair, error) {
			var secret corev1.Secret
			if err := direct.Get(ctx, client.ObjectKey{Namespace: cfg.Namespace, Name: r.AuthoritySecret}, &secret); err != nil {
				return authority.Pair{}, fmt.Errorf("read the authority of Varco: %w", err)
			}
			return authority.Pair{Certificate: secret.Data[corev1.TLSCertKey], Key: secret.Data[corev1.TLSPrivateKeyKey]}, nil
		})
	keeper := recording.New(recording.Options{
		Logger: logger, Namespace: cfg.Namespace, Recorder: ask,
		To: driver.RecorderAddress{
			Service: r.Service, Port: secured.Port, Host: host, Certified: certified, Trust: secured.Trust(),
		},
		Drivers: w.controller.Drivers, Gateways: w.checker.List, Cluster: direct,
		Encrypted: func(ctx context.Context) (bool, error) { return secured.InPlace(ctx, direct, cfg.Namespace) },
		Changed:   func() { w.controller.Live.Changed(live.Recordings) },
	})
	w.controller.Encryption.WhenLost(r.Service, keeper.Lost)
	return keeper, nil
}
