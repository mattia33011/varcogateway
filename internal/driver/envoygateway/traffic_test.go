// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package envoygateway_test

import (
	"strings"
	"testing"
	"time"

	"github.com/mattia33011/varcogateway/internal/driver"
	"github.com/mattia33011/varcogateway/internal/driver/drivertest"
	"github.com/mattia33011/varcogateway/internal/driver/envoygateway"
)

func trafficOf(o envoygateway.Options, routes ...string) driver.Traffic {
	return envoygateway.New(o).Capabilities().Traffic(driver.TrafficScope{Host: drivertest.Host(), Routes: routes, Window: "60s"})
}

func TestTheTrafficIsReadByTheRulesOfTheRoute(t *testing.T) {
	got := trafficOf(envoygateway.Options{Service: "varco-verifier", Port: 9443}, route, route+".2")
	const first, second = `{envoy_cluster_name="httproute/apim/varco-orders/rule/`, `{envoy_cluster_name="httproute/apim/varco-orders"`
	// The second name has a dot: what is after it is in the name of the metric.
	want := `sum(label_replace(increase(envoy_cluster_upstream_rq` + first + `0", envoy_response_code=~"5.."}[60s]), "term", "0", "", "")` +
		` or label_replace(increase(envoy_cluster_2_rule_0_upstream_rq` + second + `, envoy_response_code=~"5.."}[60s]), "term", "1", "", ""))`
	if got.BackendErrors.Query != want {
		t.Errorf("errors of the backend =\n%s\nwant\n%s", got.BackendErrors.Query, want)
	}
	for figure, c := range map[string]struct {
		query string
		has   []string
	}{
		"requests": {got.Requests.Query, []string{
			`envoy_cluster_upstream_rq` + first + `0"}`, `envoy_cluster_upstream_rq` + first + `1", envoy_response_code="429"}`,
			`envoy_cluster_2_rule_0_upstream_rq` + second + `}`, `envoy_cluster_2_rule_1_upstream_rq` + second + `, envoy_response_code="429"}`,
		}},
		"refused without a Key": {got.RefusedKey.Query, []string{
			`envoy_cluster_upstream_rq` + first + `1", envoy_response_code="401"}`, `envoy_cluster_2_rule_1_upstream_rq` + second + `, envoy_response_code="401"}`,
		}},
		"latency": {got.Latency.Query, []string{
			"sum by (le) (", `rate(envoy_cluster_upstream_rq_time_bucket` + first + `0"}`, `rate(envoy_cluster_2_rule_0_upstream_rq_time_bucket` + second + `}`,
		}},
		"known": {got.Known, []string{`envoy_cluster_hold_rule_0_membership_total{envoy_cluster_name="httproute/apim/` + drivertest.Host().ListenerSet + `"}`}},
	} {
		for _, s := range c.has {
			if !strings.Contains(c.query, s) {
				t.Errorf("%s: no %s in\n%s", figure, s, c.query)
			}
		}
	}
	if got.LatencyUnit != time.Millisecond || !got.UncountedWithoutEndpoints {
		t.Errorf("traffic = %+v", got)
	}
}

// Each replica counts for itself in a counter that all the APIs have in common:
// there is a number only from the verifier.
func TestTheRefusalsOfALimitHaveANumberOnlyWhenItIsShared(t *testing.T) {
	alone := trafficOf(envoygateway.Options{Service: "varco-verifier", Port: 9443}, route).RefusedRateLimit
	if alone.Query != "" || alone.Missing == "" {
		t.Errorf("limit of each replica = %+v", alone)
	}
	shared := trafficOf(envoygateway.Options{Service: "varco-verifier", Port: 9443, SharedLimit: true}, route).RefusedRateLimit
	if shared.Missing != "" || !strings.Contains(shared.Query, `ext_authz_denied{envoy_cluster_name="httproute/apim/varco-orders/rule/0"}`) ||
		!strings.Contains(shared.Query, `upstream_rq{envoy_cluster_name="httproute/apim/varco-orders/rule/1", envoy_response_code="429"}`) {
		t.Errorf("shared limit = %+v", shared)
	}
}
