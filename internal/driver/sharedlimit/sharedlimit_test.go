// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package sharedlimit

import (
	"testing"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
)

func TestPath(t *testing.T) {
	limit := v1alpha1.RateLimit{Requests: 5, Unit: v1alpha1.RateLimitPerMinute}
	for _, more := range []string{"", "/", "/orders/1", "//x/../y"} {
		route, l, ok := Parse(Path("varco-orders.2", limit) + more)
		if !ok || route != "varco-orders.2" || l != limit {
			t.Errorf("with %q: %q %+v %v", more, route, l, ok)
		}
	}
	for _, path := range []string{
		"/", "/limit/", "/limit/a", "/limit/a/5", "/limit//5/minute", "/limit/a/0/minute", "/limit/a/-1/second",
		"/limit/a/x/minute", "/limit/a/5/hour", "/limit/a/99999999999/minute", "/used/a", "x/limit/a/5/minute",
	} {
		if route, l, ok := Parse(path); ok {
			t.Errorf("%s = %q %+v", path, route, l)
		}
	}
}
