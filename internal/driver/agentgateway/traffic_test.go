// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package agentgateway_test

import (
	"strings"
	"testing"
	"time"

	"github.com/mattia33011/varcogateway/internal/driver"
	"github.com/mattia33011/varcogateway/internal/driver/agentgateway"
)

func TestTheTrafficIsReadByTheReasonOfTheAnswer(t *testing.T) {
	got := agentgateway.New(agentgateway.Options{}).Capabilities().Traffic(driver.TrafficScope{
		Host: driver.Host{Namespace: "apim", Gateway: driver.Gateway{Namespace: "infra", Name: "public"}}, Routes: []string{"varco-orders", "varco-orders.2"}, Window: "60s",
	})
	const route = `agentgateway_requests_total{route=~"apim/varco-orders|apim/varco-orders\\.2", `
	for figure, c := range map[string]struct{ got, want string }{
		"requests": {got.Requests.Query, `sum(increase(` + route + `reason!~"APIKeyAuth|Authorization"}[60s]))`},
		"errors": {got.BackendErrors.Query, `sum(label_replace(increase(` + route + `reason="Upstream", status=~"5.."}[60s]), "term", "0", "", "") or ` +
			`label_replace(increase(` + route + `reason=~"UpstreamFailure|NoHealthyBackend|Timeout"}[60s]), "term", "1", "", ""))`},
		"no Key": {got.RefusedKey.Query, `sum(increase(` + route + `reason=~"APIKeyAuth|Authorization"}[60s]))`},
		"limit":  {got.RefusedRateLimit.Query, `sum(increase(` + route + `reason=~"RateLimit|ExtAuth", status="429"}[60s]))`},
		"known":  {got.Known, `count(last_over_time(agentgateway_requests_total{gateway="infra/public"}[60s]))`},
	} {
		if c.got != c.want {
			t.Errorf("%s =\n%s\nwant\n%s", figure, c.got, c.want)
		}
	}
	if !strings.HasPrefix(got.Latency.Query, "sum by (le) (rate(agentgateway_request_duration_seconds_bucket{") || got.LatencyUnit != time.Second {
		t.Errorf("latency = %s in %s", got.Latency.Query, got.LatencyUnit)
	}
	if got.UncountedWithoutEndpoints {
		t.Error("agentgateway counts what it refuses for a backend with no endpoints")
	}
}
