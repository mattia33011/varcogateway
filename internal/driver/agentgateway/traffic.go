// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package agentgateway

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/mattia33011/varcogateway/internal/driver"
)

// The metrics of agentgateway 1.8.1 (telemetry/metrics.rs): a counter and a
// histogram in seconds, with the route and the Gateway as namespace/name, the
// status and the reason of the answer. The histogram is a classic one unless its
// configuration asks for native ones alone: there is then no latency to read.
const (
	requestsMetric = "agentgateway_requests_total"
	latencyMetric  = "agentgateway_request_duration_seconds_bucket"
)

// The reasons are those of ProxyResponseReason (proxy/mod.rs).
const (
	// refusedKey are the reasons of a request without a valid Key, an expired one
	// included.
	refusedKey = "APIKeyAuth|Authorization"
	// refusedLimit are those of one over the limit, when it was answered 429.
	// ExtAuth is the verifier, which counts for all the replicas.
	refusedLimit = "RateLimit|ExtAuth"
	// answered is that of what the backend answered itself, notReached those of
	// requests that got no answer from it.
	answered   = "Upstream"
	notReached = "UpstreamFailure|NoHealthyBackend|Timeout"
)

func traffic(s driver.TrafficScope) driver.Traffic {
	routes := make([]string, len(s.Routes))
	for i, name := range s.Routes {
		routes[i] = regexp.QuoteMeta(s.Host.Namespace + "/" + name)
	}
	route := "route=~" + strconv.Quote(strings.Join(routes, "|"))
	count := func(matchers string) string {
		return fmt.Sprintf("increase(%s{%s, %s}[%s])", requestsMetric, route, matchers, s.Window)
	}
	return driver.Traffic{
		Requests: driver.Figure{Query: driver.Sum("", count(`reason!~"`+refusedKey+`"`))},
		BackendErrors: driver.Figure{Query: driver.Sum("",
			count(`reason="`+answered+`", status=~"5.."`), count(`reason=~"`+notReached+`"`))},
		RefusedKey:       driver.Figure{Query: driver.Sum("", count(`reason=~"`+refusedKey+`"`))},
		RefusedRateLimit: driver.Figure{Query: driver.Sum("", count(`reason=~"`+refusedLimit+`", status="429"`))},
		Latency: driver.Figure{Query: driver.Sum("le",
			fmt.Sprintf(`rate(%s{%s, reason="%s"}[%s])`, latencyMetric, route, answered, s.Window))},
		LatencyUnit: time.Second,
		Known: fmt.Sprintf("count(last_over_time(%s{gateway=%q}[%s]))",
			requestsMetric, s.Host.Gateway.Namespace+"/"+s.Host.Gateway.Name, s.Window),
	}
}
