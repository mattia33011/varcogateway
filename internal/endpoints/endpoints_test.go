// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package endpoints_test

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/mattia33011/varcogateway/internal/endpoints"
)

func service(kind corev1.ServiceType) *corev1.Service {
	return &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Namespace: "shop", Name: "orders"},
		Spec: corev1.ServiceSpec{Type: kind, Ports: []corev1.ServicePort{
			{Name: "http", Port: 80}, {Name: "admin", Port: 9000},
		}},
	}
}

func slice(service, port string, ready ...*bool) *discoveryv1.EndpointSlice {
	s := &discoveryv1.EndpointSlice{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "shop", Name: service + "-" + port,
			Labels: map[string]string{discoveryv1.LabelServiceName: service},
		},
		AddressType: discoveryv1.AddressTypeIPv4,
		Ports:       []discoveryv1.EndpointPort{{Name: &port}},
	}
	for _, r := range ready {
		s.Endpoints = append(s.Endpoints, discoveryv1.Endpoint{
			Addresses: []string{"10.0.0.1"}, Conditions: discoveryv1.EndpointConditions{Ready: r},
		})
	}
	return s
}

func TestLook(t *testing.T) {
	yes, no := new(true), new(false)
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{corev1.AddToScheme, discoveryv1.AddToScheme} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	for name, c := range map[string]struct {
		objects []client.Object
		port    int32
		want    endpoints.State
	}{
		"one ready among others": {[]client.Object{service(""), slice("orders", "http", no, yes)}, 80, endpoints.Ready},
		"does not say":           {[]client.Object{service(""), slice("orders", "http", nil)}, 80, endpoints.Ready},
		"none ready":             {[]client.Object{service(""), slice("orders", "http", no)}, 80, endpoints.None},
		"no pods":                {[]client.Object{service(""), slice("orders", "http")}, 80, endpoints.None},
		"no slices":              {[]client.Object{service("")}, 80, endpoints.None},
		"another port":           {[]client.Object{service(""), slice("orders", "admin", yes)}, 80, endpoints.None},
		"another service":        {[]client.Object{service(""), slice("other", "http", yes)}, 80, endpoints.None},
		"no such port":           {[]client.Object{service(""), slice("orders", "http", yes)}, 81, endpoints.NoService},
		"no service":             {nil, 80, endpoints.NoService},
		"external name":          {[]client.Object{service(corev1.ServiceTypeExternalName)}, 80, endpoints.NotChecked},
	} {
		t.Run(name, func(t *testing.T) {
			cluster := fake.NewClientBuilder().WithScheme(scheme).WithObjects(c.objects...).Build()
			got, err := endpoints.Look(context.Background(), cluster, "shop", "orders", c.port)
			if err != nil || got != c.want {
				t.Errorf("Look = %v, %v, want %v", got, err, c.want)
			}
		})
	}
}
