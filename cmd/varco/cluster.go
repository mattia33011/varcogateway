// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/history"
	"github.com/mattia33011/varcogateway/internal/permissions"
)

// Limits of the requests to the API server, those of controller-runtime: the
// defaults of client-go are too low for the reviews of one page of the panel.
const (
	clusterQPS   = 20
	clusterBurst = 30
	// reviewQPS and reviewBurst are the limits of the reviews of permissions.
	reviewQPS   = 100
	reviewBurst = 200
	// panelTimeout bounds every request of the panel to the API server.
	panelTimeout = 10 * time.Second
)

// clusterConfig is the one place that decides which cluster Varco works on: that
// of KUBECONFIG or, without it, that of the pod it runs in. The kubeconfig of
// the home directory is never read, because its current context is whatever
// cluster the person happens to work on. The API server is not contacted here.
func clusterConfig() (*rest.Config, error) {
	config, err := loadClusterConfig(os.Getenv("KUBECONFIG"))
	if err != nil {
		return nil, fmt.Errorf("connect to the cluster: %w", err)
	}
	config.QPS, config.Burst = clusterQPS, clusterBurst
	return config, nil
}

func loadClusterConfig(kubeconfig string) (*rest.Config, error) {
	if kubeconfig == "" {
		config, err := rest.InClusterConfig()
		if errors.Is(err, rest.ErrNotInCluster) {
			return nil, errors.New("not running in a cluster: set KUBECONFIG")
		}
		return config, err
	}
	rules := &clientcmd.ClientConfigLoadingRules{Precedence: filepath.SplitList(kubeconfig)}
	return clientcmd.NewNonInteractiveDeferredLoadingClientConfig(rules, &clientcmd.ConfigOverrides{}).ClientConfig()
}

// clusterPermissions builds the permission checks on a cluster. If it cannot be
// reached every request that needs it fails.
func clusterPermissions(config *rest.Config, namespace string, options ...permissions.Option) (*permissions.Checker, error) {
	// The list of a Developer asks one review per API: with the QPS of the other
	// clients 500 APIs would take about 25 s, more than the time of a request.
	config = rest.CopyConfig(config)
	config.QPS, config.Burst = reviewQPS, reviewBurst
	return permissions.NewForConfig(config, namespace, options...)
}

// clusterPanel builds the client of the panel, which reads without a cache and
// writes only what is recorded in the history. The API server is not contacted
// here.
func clusterPanel(config *rest.Config) (*history.Client, error) {
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{v1alpha1.AddToScheme, corev1.AddToScheme, discoveryv1.AddToScheme} {
		if err := add(scheme); err != nil {
			return nil, fmt.Errorf("register resources: %w", err)
		}
	}
	config = rest.CopyConfig(config)
	config.Timeout = panelTimeout
	c, err := client.New(config, client.Options{Scheme: scheme})
	if err != nil {
		return nil, fmt.Errorf("create the client of the cluster: %w", err)
	}
	return history.NewClient(c), nil
}
