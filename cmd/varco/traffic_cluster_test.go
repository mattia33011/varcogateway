// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

//go:build cluster

package main

// What the Traffic tab says of an API, against requests that were counted: the
// metrics of the real proxies, through the Prometheus of
// deploy/chart/examples/prometheus.yaml (see agentgateway_cluster_test.go for the
// environment).

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/mattia33011/varcogateway/internal/httpapi"
)

const (
	examplePrometheus = "../../deploy/chart/examples/prometheus.yaml"
	// scrapeEvery is that of the test: the example has 30 seconds.
	scrapeEvery = 5 * time.Second
)

// kubectlIn is kubectl on the cluster of the test, never on another.
func kubectlIn(ctx context.Context, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, "kubectl", append([]string{"--kubeconfig", os.Getenv("VARCO_E2E_KUBECONFIG")}, args...)...) //nolint:gosec // kubectl with the kubeconfig of this test
}

// startPrometheus applies the example and forwards a local port to it, until the
// test ends. It returns its address.
func startPrometheus(t *testing.T) string {
	t.Helper()
	manifest, err := os.ReadFile(examplePrometheus)
	if err != nil {
		t.Fatal(err)
	}
	quick := strings.Replace(string(manifest), "scrape_interval: 30s", "scrape_interval: "+scrapeEvery.String(), 1)
	if quick == string(manifest) {
		t.Fatal("the example has no interval to change")
	}
	apply := kubectlIn(t.Context(), "apply", "-f", "-")
	apply.Stdin = strings.NewReader(quick)
	if out, err := apply.CombinedOutput(); err != nil {
		t.Fatalf("apply the example: %v\n%s", err, out)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		remove := kubectlIn(ctx, "delete", "--ignore-not-found", "-f", "-")
		remove.Stdin = strings.NewReader(quick)
		if out, err := remove.CombinedOutput(); err != nil {
			t.Errorf("delete the example: %v\n%s", err, out)
		}
	})
	if out, err := kubectlIn(t.Context(), "-n", "monitoring", "rollout", "status", "deployment/prometheus", "--timeout=300s").CombinedOutput(); err != nil {
		t.Fatalf("the Prometheus of the example: %v\n%s", err, out)
	}
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	var running sync.WaitGroup
	t.Cleanup(func() {
		stop()
		running.Wait()
	})
	running.Go(func() {
		for ctx.Err() == nil {
			_ = kubectlIn(ctx, "-n", "monitoring", "port-forward", "--address", "127.0.0.1", "service/prometheus",
				address[strings.LastIndex(address, ":")+1:]+":9090").Run()
			select {
			case <-ctx.Done():
			case <-time.After(time.Second):
			}
		}
	})
	return "http://" + address
}

// asked is what a caller did: the figures must say as much.
type asked struct{ requests, backendErrors, refusedNoKey int }

func TestTheTrafficOfAnAPIOnAGateway(t *testing.T) {
	prometheus := startPrometheus(t)
	e := newE2EWith(t, func(port string) string {
		return fmt.Sprintf(e2eGatewayConfig, port) + "prometheus: {url: \"" + prometheus + "\"}\n"
	})
	before := e.settled()
	e.awaitVerifiers(2)
	shared := os.Getenv("VARCO_E2E_STORE") != ""
	const five = `{"requests":5,"unit":"minute"}`

	traffic := func(name string) httpapi.Traffic {
		t.Helper()
		var out httpapi.Traffic
		e.i.sendJSON("GET", "/api/v1/apis/"+name+"/traffic?period=1h", "", http.StatusOK, &out)
		return out
	}
	// The series as the proxies expose them, to understand a failure.
	dump := func(name string) {
		if dir := os.Getenv("VARCO_E2E_LOG_DIR"); dir != "" {
			var lines []string
			for _, s := range askPrometheus(t, prometheus, `{__name__=~"envoy_cluster_.*(upstream_rq|upstream_rq_time_bucket|ext_authz.*|membership_total)|envoy_http_local_rate.*|agentgateway_request.*"}`) {
				lines = append(lines, fmt.Sprintf("%v %v", s.Metric, s.Value[1]))
			}
			slices.Sort(lines)
			out := []byte(strings.Join(lines, "\n"))
			_ = os.WriteFile(filepath.Join(dir, "metrics-"+name+".txt"), out, 0o600) //nolint:gosec // the directory is chosen by whoever runs the test
		}
	}
	backendAnswers := func(status string) {
		req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, "http://"+e.gateway+"/plain/health", strings.NewReader(status))
		if err != nil {
			t.Fatal(err)
		}
		req.Host = e2eHost
		res, err := e.http.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
	}
	keys := map[string]string{}

	e.step("Protected and Public APIs, one under its second name, two with a limit", func() {
		e.deploy("orders", "protected", "/orders")
		e.deploy("payments", "protected", "/before")
		e.deploy("plain", "public", "/plain")
		e.deployLimited("catalog", "public", "/catalog", five)
		e.deployLimited("guarded", "protected", "/guarded", five)
		for _, name := range []string{"orders", "payments", "plain", "catalog", "guarded"} {
			e.awaitReady(name)
		}
		e.saveAndDeploy("payments", e.api("payments").DraftRevision, "protected", e2eHost, "/payments", "")
		e.awaitStatus("/payments", "", http.StatusUnauthorized)
		e.awaitReady("payments")
		for name, consumer := range map[string]string{"orders": "web-shop", "payments": "lab", "guarded": "caller"} {
			keys[name] = e.createKey("/api/v1/apis/"+name+"/keys", `{"name":"`+consumer+`"}`).Value
			e.awaitStatus("/"+name, keys[name], http.StatusOK)
		}
	})
	e.step("an API that nobody called has no requests, and the Gateway is known", func() {
		e.deploy("silent", "public", "/silent")
		e.awaitReady("silent")
		e.eventually("Prometheus to know the Gateway", func() (bool, string) {
			got := traffic("silent")
			return got.State == httpapi.TrafficStateNoRequests, string(got.State)
		})
	})

	// Prometheus does not count what a series has when it first sees it, and each
	// replica of the proxy has its own: enough of each kind to reach them all come
	// before the count. It also adds to a series as much as a part of its age, a lot
	// for one that is seconds old: they are left to grow.
	const (
		first = 25
		grow  = 10 * scrapeEvery
	)
	ask := func(name string, a asked) {
		key := keys[name]
		for range a.requests - a.backendErrors {
			e.expectStatus("/"+name+"?wait=100ms", key, http.StatusOK)
		}
		if a.backendErrors > 0 {
			backendAnswers("503")
			for range a.backendErrors {
				e.expectStatus("/"+name+"/health", key, http.StatusServiceUnavailable)
			}
			backendAnswers("200")
		}
		for range a.refusedNoKey {
			e.expectStatus("/"+name, "vk_wrong", http.StatusUnauthorized)
		}
	}
	each := map[string]asked{
		"orders":   {requests: 90, backendErrors: 30, refusedNoKey: 60},
		"payments": {requests: 70, backendErrors: 10, refusedNoKey: 45},
		"plain":    {requests: 80, backendErrors: 20},
	}
	e.step("what was asked is what the tab says", func() {
		for name, a := range each {
			some := asked{requests: 2 * first, backendErrors: first}
			if a.refusedNoKey > 0 {
				some.refusedNoKey = first
			}
			ask(name, some)
		}
		time.Sleep(grow)
		dump("before")
		was := map[string]httpapi.Traffic{}
		for name := range each {
			was[name] = traffic(name)
		}
		for name, a := range each {
			ask(name, a)
		}
		time.Sleep(3 * scrapeEvery)
		dump("after")
		for name, a := range each {
			got, old := traffic(name), was[name]
			if got.State != httpapi.TrafficStateOk {
				t.Fatalf("%s: %+v", name, got)
			}
			more := func(figure string, now, then *int, want, slack int) {
				t.Helper()
				if now == nil {
					t.Errorf("%s: no %s", name, figure)
					return
				}
				n := *now - known(then)
				t.Logf("%s: %s %d, asked %d", name, figure, n, want)
				// Prometheus guesses what is beyond the first and the last scrape.
				if n < want*9/10 || n > want*13/10+slack {
					t.Errorf("%s: %s %d, asked %d", name, figure, n, want)
				}
			}
			if old.Figures == nil {
				old.Figures = &httpapi.TrafficFigures{}
			}
			// Varco asks without a Key, about two a minute.
			more("requests", got.Figures.Requests, old.Figures.Requests, a.requests, 5)
			more("errors of the backend", got.Figures.BackendErrors, old.Figures.BackendErrors, a.backendErrors, 1)
			more("refused without a Key", got.Figures.RefusedNoKey, old.Figures.RefusedNoKey, a.refusedNoKey, 10)
			if p := got.Figures.LatencyP50Ms; p == nil || *p < 25 || *p > 250 {
				t.Errorf("%s: median %v ms, the backend takes 100", name, p)
			} else {
				t.Logf("%s: median %.1f ms", name, *p)
			}
		}
	})
	e.step("the dashboard of the chart shows them too", func() {
		for title, by := range map[string]string{
			"Requests": "api", "Errors of the Backend": "api", "Latency, 95th percentile": "api", "Refused by the Gateway": "",
		} {
			value, asked := 0.0, 0
			apis := map[string]bool{}
			for _, query := range dashboardQueries(t, title) {
				for _, s := range askPrometheus(t, prometheus, query) {
					asked++
					if n, err := strconv.ParseFloat(fmt.Sprint(s.Value[1]), 64); err == nil && n > 0 {
						value += n
						apis[s.Metric[by]] = true
					}
				}
			}
			t.Logf("%s: %d series, %.2f in all, %v", title, asked, value, apis)
			if value == 0 || by != "" && (!apis["orders"] || !apis["payments"]) {
				t.Errorf("%s: %.2f, %v", title, value, apis)
			}
		}
	})
	e.step("the requests over a limit", func() {
		over := func(name string, n int) int {
			statuses, _ := e.burst(e2eHost, "/"+name, keys[name], n)
			return tally(statuses, http.StatusTooManyRequests)
		}
		limited := []string{"catalog", "guarded"}
		for _, name := range limited {
			over(name, 2*first)
		}
		time.Sleep(grow)
		was, refused := map[string]httpapi.Traffic{}, map[string]int{}
		for _, name := range limited {
			was[name] = traffic(name)
			if was[name].Figures == nil {
				was[name] = httpapi.Traffic{Figures: &httpapi.TrafficFigures{}}
			}
			refused[name] = over(name, 60)
		}
		time.Sleep(3 * scrapeEvery)
		dump("limits")
		for _, name := range limited {
			got := traffic(name)
			if got.State != httpapi.TrafficStateOk {
				t.Fatalf("%s: %+v", name, got)
			}
			if onEnvoy() && !shared {
				// Each replica counts for itself, and nobody can tell of which API.
				if got.Figures.RefusedRateLimit != nil || got.Missing == nil || len(*got.Missing) != 1 || (*got.Missing)[0].Figure != httpapi.RefusedRateLimit {
					t.Errorf("%s: %+v, missing %+v", name, got.Figures, got.Missing)
				}
				continue
			}
			n, want := known(got.Figures.RefusedRateLimit)-known(was[name].Figures.RefusedRateLimit), refused[name]
			t.Logf("%s: over the limit %d, asked %d", name, n, want)
			if got.Missing != nil || want < 50 || n < want*9/10 || n > want*13/10 {
				t.Errorf("%s: over the limit %d, asked %d, missing %+v", name, n, want, got.Missing)
			}
		}
	})
	e.step("a Backend with no ready endpoints", func() {
		replicas := func(n int) {
			e.patch(schema.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"}, "echo", fmt.Sprintf(`{"spec":{"replicas":%d}}`, n))
		}
		t.Cleanup(func() { replicas(1) })
		replicas(0)
		e.awaitStatus("/orders", keys["orders"], http.StatusServiceUnavailable)
		// Their reason is a new one: a series of its own on each replica, again.
		for range first {
			e.expectStatus("/orders", keys["orders"], http.StatusServiceUnavailable)
		}
		time.Sleep(grow)
		was := traffic("orders")
		for range 40 {
			e.expectStatus("/orders", keys["orders"], http.StatusServiceUnavailable)
		}
		deadline := time.Now().Add(3 * time.Minute)
		for e.api("orders").BackendDown == nil {
			if time.Now().After(deadline) {
				t.Fatal("Varco does not say that the Backend is down")
			}
			time.Sleep(time.Second)
		}
		dump("down")
		got := traffic("orders")
		if got.State != httpapi.TrafficStateOk {
			t.Fatalf("%+v", got)
		}
		said := got.BackendDownUncounted != nil && *got.BackendDownUncounted
		counted := known(got.Figures.BackendErrors) - known(was.Figures.BackendErrors)
		t.Logf("40 requests refused, %d more errors of the Backend, said to be uncounted: %t", counted, said)
		if said != (counted < 20) {
			t.Errorf("counted %d of 40, and said to be uncounted: %t", counted, said)
		}
		replicas(1)
		e.awaitStatus("/orders", keys["orders"], http.StatusOK)
	})
	e.leave(before, []string{"orders", "payments", "plain", "catalog", "guarded", "silent"}, []string{"web-shop", "lab", "caller"})
}

// dashboardQueries are those of a panel, for two of the APIs of the test.
func dashboardQueries(t *testing.T, title string) []string {
	t.Helper()
	data, err := os.ReadFile("../../deploy/chart/dashboards/varco.json")
	if err != nil {
		t.Fatal(err)
	}
	var dashboard struct {
		Panels []struct {
			Title   string
			Targets []struct{ Expr string }
		}
	}
	if err := json.Unmarshal(data, &dashboard); err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, p := range dashboard.Panels {
		if p.Title == title {
			for _, target := range p.Targets {
				found = append(found, strings.NewReplacer("$namespace", e2eNamespace, "$api", "orders|payments", "$__rate_interval", "2m").Replace(target.Expr))
			}
		}
	}
	return found
}

type promSeries struct {
	Metric map[string]string
	Value  [2]any
}

// askPrometheus is the answer of Prometheus to one query, now.
func askPrometheus(t *testing.T, address, query string) []promSeries {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, address+"/api/v1/query?query="+url.QueryEscape(query), nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	var out struct {
		Status, Error string
		Data          struct{ Result []promSeries }
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil || out.Status != "success" {
		t.Fatalf("%s\n%s %s, %v", query, out.Status, out.Error, err)
	}
	return out.Data.Result
}

func known(n *int) int {
	if n == nil {
		return 0
	}
	return *n
}
