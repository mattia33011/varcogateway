// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package envoygateway

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/mattia33011/varcogateway/internal/driver"
)

// Envoy counts by cluster, and Envoy Gateway makes one of each rule of a route
// (docs/limits.md has what was measured). The rules are those the core writes: the first
// goes to the backend, and the second, of a Protected API alone, is the gate,
// where the verifier refuses.
const (
	ruleBackend = 0
	ruleGate    = 1
)

var notInAName = regexp.MustCompile(`[^a-zA-Z0-9_]`)

// series selects a metric of the cluster of a rule. Envoy takes the name of the
// cluster out of that of the metric up to the first dot: what is after it, as in
// the second name a route can have, stays in the name of the metric.
func series(metric, namespace, route string, rule int, matchers string) string {
	cluster := fmt.Sprintf("httproute/%s/%s/rule/%d", namespace, route, rule)
	name, rest, cut := strings.Cut(cluster, ".")
	prefix := "envoy_cluster_"
	if cut {
		prefix += notInAName.ReplaceAllString(rest, "_") + "_"
	}
	if matchers != "" {
		matchers = ", " + matchers
	}
	return fmt.Sprintf("%s%s{envoy_cluster_name=%q%s}", prefix, metric, name, matchers)
}

// noLimitFigure is why a limit that each replica counts has no figure: Envoy has
// one counter for the limits of all the routes.
const noLimitFigure = "Envoy counts what the rate limits refuse for all the APIs together, not for each: they are not " +
	"among the requests here either. There is a number when the limit is shared by the replicas."

// term is what is added up for each route: a metric of the cluster of a rule, and
// which of its series.
type term struct {
	metric   string
	rule     int
	matchers string
}

func (e envoyGateway) traffic(s driver.TrafficScope) driver.Traffic {
	sum := func(function, by string, of ...term) driver.Figure {
		var terms []string
		for _, route := range s.Routes {
			for _, t := range of {
				terms = append(terms, fmt.Sprintf("%s(%s[%s])", function, series(t.metric, s.Host.Namespace, route, t.rule, t.matchers), s.Window))
			}
		}
		return driver.Figure{Query: driver.Sum(by, terms...)}
	}
	// What the verifier refuses for the limit ends at the gate, or for a Public
	// API, which has none, among the answers of the only rule.
	limited := term{"upstream_rq", ruleGate, `envoy_response_code="429"`}
	out := driver.Traffic{
		Requests:      sum("increase", "", term{"upstream_rq", ruleBackend, ""}, limited),
		BackendErrors: sum("increase", "", term{"upstream_rq", ruleBackend, `envoy_response_code=~"5.."`}),
		RefusedKey:    sum("increase", "", term{"upstream_rq", ruleGate, `envoy_response_code="401"`}),
		Latency:       sum("rate", "le", term{"upstream_rq_time_bucket", ruleBackend, ""}),
		LatencyUnit:   time.Millisecond,
		// The route that holds the listener of the host always has a cluster.
		Known: fmt.Sprintf("count(last_over_time(%s[%s]))",
			series("membership_total", s.Host.Namespace, HoldName(s.Host.ListenerSet), ruleBackend, ""), s.Window),
		UncountedWithoutEndpoints: true,
	}
	if e.sharesLimit() {
		// The backend of a Public API may answer 429 too: what the verifier refused
		// has a counter of its own.
		out.RefusedRateLimit = sum("increase", "", term{"ext_authz_denied", ruleBackend, ""}, limited)
	} else {
		out.RefusedRateLimit.Missing = noLimitFigure
	}
	return out
}
