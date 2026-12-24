// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package driver_test

import (
	"slices"
	"testing"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/driver"
)

func TestMissingCapabilities(t *testing.T) {
	none := driver.Capabilities{}
	all := driver.Capabilities{
		ProtectedAPIs:    true,
		ExternalBackends: true,
		RateLimitUnits:   []v1alpha1.RateLimitUnit{v1alpha1.RateLimitPerSecond, v1alpha1.RateLimitPerMinute},
		CORS:             true,
	}
	perMinute := driver.Capabilities{RateLimitUnits: []v1alpha1.RateLimitUnit{v1alpha1.RateLimitPerMinute}}
	service := &v1alpha1.Backend{Type: v1alpha1.BackendTypeService}
	external := &v1alpha1.Backend{Type: v1alpha1.BackendTypeExternal}
	limit := &v1alpha1.RateLimit{Requests: 1, Unit: v1alpha1.RateLimitPerSecond}

	cors := &v1alpha1.CORS{AllowedOrigins: []v1alpha1.CORSOrigin{"*"}}

	tests := map[string]struct {
		capabilities driver.Capabilities
		exposure     v1alpha1.Exposure
		fields       []string
	}{
		"public to a service needs nothing": {
			none, v1alpha1.Exposure{Protection: v1alpha1.ProtectionPublic, Backend: service}, nil,
		},
		"protected": {
			none, v1alpha1.Exposure{Protection: v1alpha1.ProtectionProtected}, []string{"protection"},
		},
		"an unset protection is protected": {
			none, v1alpha1.Exposure{}, []string{"protection"},
		},
		"external backend": {
			none, v1alpha1.Exposure{Protection: v1alpha1.ProtectionPublic, Backend: external}, []string{"backend.type"},
		},
		"rate limit": {
			none, v1alpha1.Exposure{Protection: v1alpha1.ProtectionPublic, RateLimit: limit}, []string{"rateLimit"},
		},
		"unit not offered": {
			perMinute, v1alpha1.Exposure{Protection: v1alpha1.ProtectionPublic, RateLimit: limit},
			[]string{"rateLimit.unit"},
		},
		"CORS": {
			none, v1alpha1.Exposure{Protection: v1alpha1.ProtectionPublic, CORS: cors}, []string{"cors"},
		},
		"everything missing is reported at once": {
			none, v1alpha1.Exposure{Backend: external, RateLimit: limit, CORS: cors},
			[]string{"protection", "backend.type", "rateLimit", "cors"},
		},
		"everything offered": {
			all, v1alpha1.Exposure{Backend: external, RateLimit: limit, CORS: cors}, nil,
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			var fields []string
			for _, reason := range test.capabilities.Missing(test.exposure) {
				if reason.Code != v1alpha1.ReasonCapabilityUnsupported || reason.Message == "" {
					t.Errorf("reason = %+v", reason)
				}
				fields = append(fields, reason.Field)
			}
			if !slices.Equal(fields, test.fields) {
				t.Errorf("fields = %v, want %v", fields, test.fields)
			}
		})
	}
}
