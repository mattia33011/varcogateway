// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package metrics

import (
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/mattia33011/varcogateway/internal/driver/agentgateway"
)

var (
	metricName = regexp.MustCompile(`\b(varco|agentgateway|controller_runtime)_[a-z0-9_]+`)
	reasonIs   = regexp.MustCompile(`reason(?:=|=~|!=)"([^"]+)"`)
	labelIs    = regexp.MustCompile(`[{,]\s*([a-z_]+)(?:=~|!=|=)"`)
)

// The dashboard asks only for metrics that exist: those of Varco, and those that
// the driver of agentgateway names, with its reasons.
func TestTheDashboardAsksForMetricsThatExist(t *testing.T) {
	data, err := os.ReadFile("../../deploy/chart/dashboards/varco.json")
	if err != nil {
		t.Fatal(err)
	}
	var dashboard struct {
		Panels []struct {
			Title   string
			Targets []struct{ Expr string }
		}
		Templating struct {
			List []struct{ Name, Definition string }
		}
	}
	if err := json.Unmarshal(data, &dashboard); err != nil {
		t.Fatal(err)
	}

	traffic := agentgateway.New(agentgateway.Options{}).Capabilities().Traffic
	exposed := map[string]bool{
		traffic.Requests: true, traffic.Duration + "_bucket": true,
		// Of the library, exposed since the manager is built.
		"controller_runtime_reconcile_errors_total": true,
	}
	descriptions := make(chan *prometheus.Desc, 32)
	collector{}.Describe(descriptions)
	close(descriptions)
	for d := range descriptions {
		exposed[metricName.FindString(d.String())] = true
	}
	reasons := slices.Concat([]string{traffic.Answered, traffic.RefusedRateLimit}, traffic.RefusedKey, traffic.NotReached)
	labels := []string{"namespace", "api", "state", traffic.RouteLabel, traffic.ReasonLabel, traffic.StatusLabel}

	check := func(where, query string) {
		found := metricName.FindAllString(query, -1)
		if len(found) == 0 {
			t.Errorf("%s: no metric in %q", where, query)
		}
		for _, name := range found {
			if !exposed[name] {
				t.Errorf("%s: %s is exposed by nobody", where, name)
			}
		}
		for _, m := range reasonIs.FindAllStringSubmatch(query, -1) {
			for reason := range strings.SplitSeq(m[1], "|") {
				if !slices.Contains(reasons, reason) {
					t.Errorf("%s: the driver knows no reason %s", where, reason)
				}
			}
		}
		for _, m := range labelIs.FindAllStringSubmatch(query, -1) {
			if !slices.Contains(labels, m[1]) {
				t.Errorf("%s: unknown label %s", where, m[1])
			}
		}
	}
	for _, p := range dashboard.Panels {
		for _, q := range p.Targets {
			check(p.Title, q.Expr)
		}
	}
	for _, v := range dashboard.Templating.List {
		if v.Definition != "" {
			check(v.Name, v.Definition)
		}
	}
}
