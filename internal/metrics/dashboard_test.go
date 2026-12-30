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

	"github.com/mattia33011/varcogateway/internal/driver"
	"github.com/mattia33011/varcogateway/internal/driver/agentgateway"
	"github.com/mattia33011/varcogateway/internal/driver/envoygateway"
)

var (
	metricName = regexp.MustCompile(`\b(varco|agentgateway|controller_runtime|envoy)_[a-z0-9_]+`)
	reasonIs   = regexp.MustCompile(`reason(?:=~|!~|!=|=)"([^"]+)"`)
	labelIs    = regexp.MustCompile(`[{,]\s*([a-z_]+)(?:=~|!~|!=|=)"`)
)

// metricsOf are the names of the metrics in a query: a label is in quotes, or
// before a matcher.
func metricsOf(query string) []string {
	var found []string
	for _, at := range metricName.FindAllStringIndex(query, -1) {
		if at[0] > 0 && query[at[0]-1] == '"' || at[1] < len(query) && strings.ContainsRune("=!", rune(query[at[1]])) {
			continue
		}
		found = append(found, query[at[0]:at[1]])
	}
	return found
}

// The dashboard asks only for metrics that exist: those of Varco, and those that
// the drivers read, with the same labels and reasons.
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

	// Of the library, exposed since the manager is built.
	exposed := map[string]bool{"controller_runtime_reconcile_errors_total": true}
	descriptions := make(chan *prometheus.Desc, 32)
	collector{}.Describe(descriptions)
	close(descriptions)
	for d := range descriptions {
		exposed[metricName.FindString(d.String())] = true
	}
	labels := []string{"namespace", "api", "state"}
	var reasons []string
	read := map[string]string{} // the metrics of the traffic, and whose they are
	for name, d := range map[string]driver.Driver{
		"agentgateway": agentgateway.New(agentgateway.Options{}),
		"envoygateway": envoygateway.New(envoygateway.Options{Service: "varco-verifier", Port: 9443, SharedLimit: true}),
	} {
		how := d.Capabilities().Traffic(driver.TrafficScope{
			Host: driver.Host{Namespace: "varco", ListenerSet: "varco-host"}, Routes: []string{"varco-orders", "varco-orders.2"}, Window: "60s",
		})
		for _, f := range []driver.Figure{how.Requests, how.BackendErrors, how.RefusedKey, how.RefusedRateLimit, how.Latency} {
			for _, metric := range metricsOf(f.Query) {
				exposed[metric], read[metric] = true, name
			}
			for _, m := range labelIs.FindAllStringSubmatch(f.Query, -1) {
				labels = append(labels, m[1])
			}
			for _, m := range reasonIs.FindAllStringSubmatch(f.Query, -1) {
				reasons = append(reasons, strings.Split(m[1], "|")...)
			}
		}
	}

	check := func(where, query string) {
		found := metricsOf(query)
		if len(found) == 0 {
			t.Errorf("%s: no metric in %q", where, query)
		}
		for _, name := range found {
			if !exposed[name] {
				t.Errorf("%s: %s is exposed by nobody", where, name)
			}
			delete(read, name)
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
	// One dashboard for all the Gateways: none is left out of it.
	for metric, whose := range read {
		t.Errorf("no panel asks for %s, of %s", metric, whose)
	}
}
