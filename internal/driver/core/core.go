// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

// Package core is the driver for any implementation of the Gateway API: it
// generates nothing beyond the standard resources of the core, so it supports
// Public APIs to a Service only.
package core

import (
	"fmt"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/driver"
)

type coreDriver struct{}

// New returns the driver.
func New() driver.Driver { return coreDriver{} }

func (coreDriver) Capabilities() driver.Capabilities {
	return driver.Capabilities{RateLimitUnits: []v1alpha1.RateLimitUnit{}}
}

func (coreDriver) Kinds() []schema.GroupVersionKind { return nil }

func (coreDriver) Rivals() []schema.GroupVersionKind { return nil }

func (coreDriver) Reservation(driver.Host) ([]driver.Resource, error) { return nil, nil }

func (coreDriver) Common(driver.Host) ([]driver.Resource, error) { return nil, nil }

func (d coreDriver) Generate(api driver.API) (driver.Output, error) {
	var missing string
	switch {
	case api.Protection != v1alpha1.ProtectionPublic:
		missing = "protected APIs"
	case api.RateLimit != nil:
		missing = "rate limits"
	case api.CORS != nil:
		missing = "CORS settings"
	case api.External != nil:
		missing = "external backends"
	default:
		return driver.Output{}, nil
	}
	return driver.Output{}, fmt.Errorf("API %s: %w: %s", api.Name, driver.ErrUnsupported, missing)
}

func (coreDriver) Status(driver.Host, *unstructured.Unstructured) driver.Status {
	return driver.Status{Phase: driver.PhaseRejected, Message: "This driver generates no resources."}
}

// Conflicts reports nothing: the driver knows no resource of any
// implementation.
func (coreDriver) Conflicts(driver.API, []*unstructured.Unstructured) []driver.Conflict { return nil }

// Enforced is always false: no route of this driver refuses requests.
func (coreDriver) Enforced(driver.Host, *gatewayv1.HTTPRoute, []*unstructured.Unstructured) bool {
	return false
}
