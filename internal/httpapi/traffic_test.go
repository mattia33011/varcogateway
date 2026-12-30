// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"context"
	"errors"
	"math"
	"net/http"
	"slices"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/driver"
	"github.com/mattia33011/varcogateway/internal/traffic"
)

type fakeTraffic struct {
	target traffic.Target
	period traffic.Period
	answer traffic.Traffic
	err    error
}

func (f *fakeTraffic) Read(_ context.Context, t traffic.Target, p traffic.Period) (traffic.Traffic, error) {
	f.target, f.period = t, p
	return f.answer, f.err
}

// metered has every figure but the refusals of a limit.
func metered(driver.TrafficScope) driver.Traffic {
	some := driver.Figure{Query: "some"}
	return driver.Traffic{
		Requests: some, BackendErrors: some, RefusedKey: some, Latency: some,
		RefusedRateLimit: driver.Figure{Missing: "It has none."}, UncountedWithoutEndpoints: true,
	}
}

func TestApiTraffic(t *testing.T) {
	reader := &fakeTraffic{answer: traffic.Traffic{
		Requests: 99.6, BackendErrors: 3.2, RefusedRateLimit: math.NaN(), P50: 0.01234, P95: math.NaN(),
		Points: []traffic.Point{{Time: time.Unix(1000, 0), Requests: 4, BackendErrors: 1}},
	}}
	build := func(measured bool, r TrafficReader) *panel {
		p := newPanel(t, func(o *Options) {
			g := testGateways()
			if measured {
				g[0].Capabilities.Traffic = metered
			}
			o.Gateways, o.Traffic = g, r
		})
		e := p.exposure("/orders", v1alpha1.ProtectionPublic)
		p.api("orders", v1alpha1.ApiSpec{Draft: *e, Deployed: e})
		return p
	}
	read := func(p *panel, query string) Traffic {
		t.Helper()
		var out Traffic
		p.call("GET", "/apis/orders/traffic"+query, "", http.StatusOK, &out)
		return out
	}
	p := build(true, reader)
	got := read(p, "?period=7d")
	if got.State != TrafficStateOk || *got.Figures.Requests != 100 || *got.Figures.BackendErrors != 3 || *got.Figures.RefusedNoKey != 0 || *got.Figures.LatencyP50Ms != 12.3 ||
		got.Figures.LatencyP95Ms != nil || len(*got.Points) != 1 || got.Period != N7d {
		t.Errorf("traffic = %+v %+v", got, got.Figures)
	}
	if got.Figures.RefusedRateLimit != nil || len(*got.Missing) != 1 ||
		(*got.Missing)[0] != (MissingFigure{Figure: RefusedRateLimit, Message: "It has none."}) || got.BackendDownUncounted != nil {
		t.Errorf("missing = %+v", got.Missing)
	}
	if h := reader.target.Host; reader.period != traffic.Week || h.Namespace != p.namespace || h.Gateway.Name != "public" || h.ListenerSet == "" ||
		!slices.Contains(reader.target.Routes, "varco-orders") || len(reader.target.Routes) != 2 {
		t.Errorf("asked = %+v", reader.target)
	}
	if read(p, ""); reader.period != traffic.Day {
		t.Errorf("period = %+v", reader.period)
	}
	for err, want := range map[error]TrafficState{
		traffic.ErrNoRequests: TrafficStateNoRequests, traffic.ErrNoMetrics: TrafficStateNoMetrics, errors.New("gone"): TrafficStateUnreachable,
	} {
		reader.err = err
		if got := read(p, ""); got.State != want || got.Figures != nil {
			t.Errorf("%v: %+v", err, got)
		}
	}
	p.refused("GET", "/apis/orders/traffic?period=2h", "", http.StatusUnprocessableEntity, ProblemCodeValidationFailed)
	p.api("sketch", v1alpha1.ApiSpec{Draft: *p.exposure("/s", v1alpha1.ProtectionPublic)})
	p.refused("GET", "/apis/sketch/traffic", "", http.StatusConflict, ProblemCodeNotDeployed)

	// The driver says that nothing counts what is refused for such a backend.
	reader.err = traffic.ErrNoRequests
	p.observe("orders", v1alpha1.ApiStatus{State: v1alpha1.ApiStateReady, Conditions: []metav1.Condition{
		condition(v1alpha1.ConditionBackendReady, metav1.ConditionFalse, v1alpha1.ConditionReasonNoReadyEndpoints, 5*time.Minute),
	}})
	if got := read(p, ""); got.State != TrafficStateNoRequests || got.BackendDownUncounted == nil || !*got.BackendDownUncounted {
		t.Errorf("without endpoints: %+v", got)
	}

	if got := read(build(false, reader), ""); got.State != TrafficStateUnsupported {
		t.Errorf("state = %s", got.State)
	}
	if got := read(build(true, nil), ""); got.State != TrafficStateNotConfigured {
		t.Errorf("state = %s", got.State)
	}
}
