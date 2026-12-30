//go:build cluster

// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
)

// How long a Key revoked while Varco is stopped, and one revoked while Varco looks at
// every API for the first time, are still accepted, with a hundred other APIs. It takes
// long, and CI does not run it:
// E2E_POSTGRESQL=1 E2E_RUN='^TestARevokedKeyAmongManyAPIs$' dev/cluster/e2e.sh.
func TestARevokedKeyAmongManyAPIs(t *testing.T) {
	const (
		many   = 100
		starts = 3
	)
	config, err := clientcmd.BuildConfigFromFlags("", os.Getenv("VARCO_E2E_KUBECONFIG"))
	if err != nil {
		t.Fatal(err)
	}
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{v1alpha1.AddToScheme, corev1.AddToScheme} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	kube, err := client.New(config, client.Options{Scheme: scheme})
	if err != nil {
		t.Fatal(err)
	}
	p := &panelE2E{t: t, kube: kube, port: os.Getenv("VARCO_E2E_GATEWAY_PORT")}
	create := func(o client.Object, name string) {
		t.Helper()
		o.SetNamespace("apim")
		o.SetName(name)
		if err := kube.Create(t.Context(), o); err != nil {
			t.Fatal(err)
		}
	}
	protected := func(name string, consumers ...v1alpha1.ConsumerName) {
		t.Helper()
		e := v1alpha1.Exposure{
			Protection: v1alpha1.ProtectionProtected,
			Address: &v1alpha1.Address{
				Gateway: &v1alpha1.GatewayRef{Namespace: "apim", Name: "varco"}, Host: "api.example.test", PathPrefix: v1alpha1.Path("/" + name),
			},
			Backend: &v1alpha1.Backend{Type: v1alpha1.BackendTypeService, Service: &v1alpha1.ServiceBackend{Name: "echo", Port: 80}},
		}
		api := &v1alpha1.Api{Spec: v1alpha1.ApiSpec{Draft: e, Deployed: &e}}
		for _, c := range consumers {
			api.Spec.Access = append(api.Spec.Access, v1alpha1.Access{ConsumerName: c})
		}
		create(api, name)
	}
	key := func(n int) string { return fmt.Sprintf("web-shop-%d", n) }
	revoke := func(n int) {
		t.Helper()
		if err := kube.Delete(t.Context(), &v1alpha1.Key{ObjectMeta: metav1.ObjectMeta{Namespace: "apim", Name: key(n)}}); err != nil {
			t.Fatal(err)
		}
	}
	ready := func() (n int) {
		var apis v1alpha1.ApiList
		if err := kube.List(t.Context(), &apis, client.InNamespace("apim")); err != nil {
			t.Fatal(err)
		}
		for _, api := range apis.Items {
			if api.Status.State == v1alpha1.ApiStateReady && api.Status.ObservedGeneration == api.Generation {
				n++
			}
		}
		return n
	}
	left := 2 * (starts + 1)
	// measure starts Varco with one Key revoked before, and revokes another at once.
	measure := func(what string) {
		t.Helper()
		revoke(left - 1)
		p.kubectl("scale", "deployment/"+panelName, "--replicas=1")
		p.eventually("Varco to start", time.Minute, func() bool {
			pods := p.pods()
			return len(pods) == 1 && len(pods[0].Status.ContainerStatuses) == 1 && pods[0].Status.ContainerStatuses[0].State.Running != nil
		})
		began := time.Now()
		p.eventually("the Key revoked before the start to go", 10*time.Minute, func() bool { return p.hashes("orders") == left-1 })
		t.Logf("%s: a Key revoked before the start is off the Gateway %s after it", what, time.Since(began))
		left--
		revoke(left - 1)
		began = time.Now()
		p.eventually("the Key revoked meanwhile to go", 10*time.Minute, func() bool { return p.hashes("orders") == left-1 })
		t.Logf("%s: one revoked during the first round, after %s", what, time.Since(began))
		left--
		p.eventually("every API to be ready", 20*time.Minute, func() bool { time.Sleep(time.Second); return ready() == many+1 })
		t.Logf("%s: every API is ready %s after that", what, time.Since(began))
	}

	p.must(panelObjects, "kubectl", "apply", "-f", "-")
	p.upgraded("\nrecording: {enabled: true}\n")
	create(&v1alpha1.Consumer{}, "web-shop")
	for n := range left {
		create(&v1alpha1.Key{Spec: v1alpha1.KeySpec{ConsumerName: "web-shop", Prefix: "vk_test", Hash: "sha256:" + strings.Repeat(fmt.Sprint(n), 64)}}, key(n))
	}
	protected("orders", "web-shop")
	p.eventually("the first API", 2*time.Minute, func() bool { return ready() == 1 && p.hashes("orders") == left })
	p.stop()
	for n := range many {
		protected(fmt.Sprintf("many-%03d", n))
	}
	measure(fmt.Sprintf("%d APIs to be deployed", many))
	for range starts {
		p.stop()
		measure(fmt.Sprintf("%d APIs deployed before", many))
	}
}
