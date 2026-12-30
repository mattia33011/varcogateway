// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/go-logr/logr"
	"k8s.io/client-go/rest"
	ctrllog "sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/config"
	"github.com/mattia33011/varcogateway/internal/controller"
	"github.com/mattia33011/varcogateway/internal/driver"
	"github.com/mattia33011/varcogateway/internal/driver/agentgateway"
	"github.com/mattia33011/varcogateway/internal/driver/core"
	"github.com/mattia33011/varcogateway/internal/driver/envoygateway"
	"github.com/mattia33011/varcogateway/internal/gateways"
	"github.com/mattia33011/varcogateway/internal/httpapi"
	"github.com/mattia33011/varcogateway/internal/live"
	"github.com/mattia33011/varcogateway/internal/probe"
	"github.com/mattia33011/varcogateway/internal/verifier"
)

// drivers returns those compiled into the binary, by configured name.
func drivers(verifier config.Verifier) map[string]driver.Driver {
	return map[string]driver.Driver{
		config.DriverCore: core.New(),
		config.DriverAgentgateway: agentgateway.New(agentgateway.Options{
			Service: verifier.Service, Port: int32(verifier.Port), //nolint:gosec // a port, checked with the configuration
			SharedLimit: verifier.SharedLimit,
		}),
		config.DriverEnvoyGateway: envoygateway.New(envoygateway.Options{
			Service: verifier.Service, Port: int32(verifier.Port), //nolint:gosec // a port, checked with the configuration
			SharedLimit: verifier.SharedLimit,
		}),
	}
}

// counting asks the verifier whether the store of the shared limits answers, nil
// without a store.
func counting(namespace string, v config.Verifier) func(context.Context) (bool, error) {
	if !v.SharedLimit {
		return nil
	}
	return askCounting("http://" + net.JoinHostPort(v.Service+"."+namespace+".svc", strconv.Itoa(v.HealthPort)) + verifier.CountingPath)
}

func askCounting(url string) func(context.Context) (bool, error) {
	ask := &http.Client{Timeout: 3 * time.Second}
	return func(ctx context.Context) (bool, error) {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return false, err
		}
		answer, err := ask.Do(request)
		if err != nil {
			return false, err
		}
		_ = answer.Body.Close()
		switch answer.StatusCode {
		case http.StatusOK:
			return true, nil
		case http.StatusServiceUnavailable:
			return false, nil
		}
		return false, fmt.Errorf("the verifier answered %d", answer.StatusCode)
	}
}

// encryption is what the Gateways call encrypted.
func encryption(cfg *config.Config, available map[string]driver.Driver) *controller.Encryption {
	var services []controller.Secured
	if v := cfg.Verifier; v.Service != "" {
		services = append(services, controller.Secured{
			Service: v.Service, Port: int32(v.Port), //nolint:gosec // a port, checked with the configuration
			Certificate: v.CertificateSecret, Authority: v.AuthoritySecret,
		})
	}
	if cfg.Recording.Enabled() {
		services = append(services, recorderOf(cfg, available))
	}
	return controller.NewEncryption(services...)
}

// watching is what looks after the cluster, and what the panel asks it.
type watching struct {
	logger     *slog.Logger
	restConfig *rest.Config
	checker    *gateways.Checker
	controller controller.Options
	prober     *probe.HTTP
}

// sender sends the test requests, with the authorities that the checks trust.
func (w *watching) sender() httpapi.Sender {
	if w.prober == nil {
		return nil
	}
	return w.prober
}

// newWatching prepares the checks of the configured Gateways and the
// controller, without contacting the cluster.
func newWatching(ctx context.Context, logger *slog.Logger, cfg *config.Config, restConfig *rest.Config) *watching {
	cluster, err := gateways.Connect(rest.CopyConfig(restConfig))
	if err != nil {
		logger.WarnContext(ctx, "no access to a cluster", "error", err)
	}
	available := drivers(cfg.Verifier)
	checker := gateways.NewChecker(gateways.Options{
		Logger: logger, Namespace: cfg.Namespace, Classes: cfg.GatewayClasses,
		Drivers: available, Cluster: cluster, Counting: counting(cfg.Namespace, cfg.Verifier),
	})
	// Without a prober a Protected API only waits: nothing opens by mistake.
	var prober probe.Prober
	sending, err := probe.New(cfg.Probe.CABundle)
	if err != nil {
		sending = nil
		logger.ErrorContext(ctx, "no request without a key can be sent: Protected APIs will wait", "error", err)
	} else {
		prober = sending
	}
	return &watching{
		logger: logger, restConfig: restConfig, checker: checker, prober: sending,
		controller: controller.Options{
			Logger: logger, Namespace: cfg.Namespace, BackendNamespaces: cfg.BackendNamespaces,
			Gateways: checker, Drivers: available, Confirmations: controller.NewConfirmations(),
			Probe: prober, Certificates: controller.NewCertificateChecks(time.Duration(cfg.Probe.CertificateIntervalSeconds) * time.Second), Settle: controller.DefaultSettle, Handover: controller.DefaultHandover, OrphanGrace: controller.DefaultOrphanGrace,
			RequestRetention: time.Duration(cfg.Requests.RetentionDays) * 24 * time.Hour, Changes: controller.NewChanges(),
			Encryption: encryption(cfg, available),
			Live:       live.NewHub(),
			Election:   election(cfg.Election),
		},
	}
}

// election is nil for the only replica, which runs the controllers without asking.
func election(e config.Election) *controller.Election {
	if e.Lease == "" {
		return nil
	}
	return controller.NewElection(e.Lease)
}

// Confirmed tells whether the controller has recently confirmed the status of
// an Api.
func (w *watching) Confirmed(namespace, name string) bool {
	return w.controller.Confirmations.Confirmed(namespace, name)
}

// Refusal tells why the controller would not deploy an exposure.
func (w *watching) Refusal(api string, e v1alpha1.Exposure) *v1alpha1.Reason {
	return controller.Refusal(w.controller, api, e)
}

// run keeps checking the configured Gateways and keeps the controller running
// until ctx is done. A cluster that cannot be used or reached only makes the
// Gateways unavailable and delays the controller: the panel does not wait for
// either, and neither needs the database. It returns an error when this replica led
// and lost the Lease, and Varco must stop.
func (w *watching) run(ctx context.Context) error {
	ctrllog.SetLogger(logr.FromSlogHandler(w.logger.Handler()))
	var running sync.WaitGroup
	defer running.Wait()
	running.Go(func() {
		if err := w.checker.Start(ctx); err != nil {
			w.logger.ErrorContext(ctx, "gateway checks stopped", "error", err)
		}
	})
	// It runs without any configured Gateway too: APIs deployed on one that was
	// removed must say so, and a withdrawal needs none.
	return controller.Run(ctx, w.restConfig, w.controller, controller.DefaultRetry)
}
