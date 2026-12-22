// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package core_test

import (
	"errors"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/driver"
	"github.com/mattia33011/varcogateway/internal/driver/core"
)

func host() driver.Host {
	return driver.Host{
		Namespace:   "apim",
		Gateway:     driver.Gateway{Namespace: "infra", Name: "public"},
		ListenerSet: "api-example-com",
	}
}

func publicAPI() driver.API {
	return driver.API{Host: host(), Name: "orders", Route: "orders", Protection: v1alpha1.ProtectionPublic}
}

func TestCapabilities(t *testing.T) {
	c := core.New().Capabilities()
	if c.ProtectedAPIs || c.ExternalBackends || c.RateLimitPerReplica || len(c.RateLimitUnits) != 0 {
		t.Errorf("capabilities = %+v", c)
	}
	// The contract requires a list, not null.
	if c.RateLimitUnits == nil {
		t.Error("the units are nil")
	}
}

// A Public API to a Service needs the standard resources alone.
func TestPublicAPINeedsNothing(t *testing.T) {
	d := core.New()
	if kinds := d.Kinds(); len(kinds) != 0 {
		t.Errorf("kinds = %v", kinds)
	}
	if reservation, err := d.Reservation(host()); err != nil || len(reservation) != 0 {
		t.Errorf("reservation = %v, %v", reservation, err)
	}
	out, err := d.Generate(publicAPI())
	if err != nil || len(out.Resources) != 0 || out.BackendRef != nil {
		t.Errorf("output = %+v, %v", out, err)
	}
	if conflicts := d.Conflicts(publicAPI(), nil); len(conflicts) != 0 {
		t.Errorf("conflicts = %v", conflicts)
	}
}

// Returning no resources for any of these would expose an API without what it
// asked for.
func TestRefusesWhatItDoesNotOffer(t *testing.T) {
	for name, change := range map[string]func(*driver.API){
		"protected":        func(a *driver.API) { a.Protection = v1alpha1.ProtectionProtected },
		"unset protection": func(a *driver.API) { a.Protection = "" },
		"rate limit": func(a *driver.API) {
			a.RateLimit = &v1alpha1.RateLimit{Requests: 1, Unit: v1alpha1.RateLimitPerSecond}
		},
		"external backend": func(a *driver.API) { a.External = &driver.ExternalBackend{Host: "example.org", Port: 443} },
	} {
		t.Run(name, func(t *testing.T) {
			api := publicAPI()
			change(&api)
			if _, err := core.New().Generate(api); !errors.Is(err, driver.ErrUnsupported) {
				t.Errorf("error = %v", err)
			}
		})
	}
}

// The driver generates nothing, so it can never vouch for a resource.
func TestNeverAcceptsAResource(t *testing.T) {
	if s := core.New().Status(host(), &unstructured.Unstructured{}); s.Phase == driver.PhaseAccepted {
		t.Errorf("status = %+v", s)
	}
}
