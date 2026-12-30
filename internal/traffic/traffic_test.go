// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package traffic

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mattia33011/varcogateway/internal/driver/agentgateway"
)

var now = time.Unix(1_800_000_000, 0)

func target() Target {
	return Target{
		Metrics: agentgateway.New(agentgateway.Options{}).Capabilities().Traffic, Namespace: "apim", Routes: []string{"varco-orders", "varco-orders.2"},
		GatewayNamespace: "infra", GatewayName: "public",
	}
}

// prometheus answers by the kind of the query, and keeps the queries.
type prometheus struct {
	mu      sync.Mutex
	queries map[string]string
	token   string
	answers map[string]string
}

func (p *prometheus) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	query := r.PostFormValue("query")
	kind := "totals"
	switch {
	case strings.HasSuffix(r.URL.Path, "query_range"):
		kind = "steps"
	case strings.HasPrefix(query, "histogram_quantile(0.5,"):
		kind = "p50"
	case strings.HasPrefix(query, "histogram_quantile("):
		kind = "p95"
	case strings.HasPrefix(query, "count("):
		kind = "gateway"
	}
	p.queries[kind], p.token = query, r.Header.Get("Authorization")
	_, _ = fmt.Fprintf(w, `{"status":"success","data":{"resultType":"x","result":[%s]}}`, p.answers[kind])
}

func reader(t *testing.T, p *prometheus, o Options) *Reader {
	t.Helper()
	p.queries = map[string]string{}
	srv := httptest.NewServer(p)
	t.Cleanup(srv.Close)
	o.URL = srv.URL + "/"
	r, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	r.now = func() time.Time { return now }
	return r
}

func one(reason, status, value string) string {
	return fmt.Sprintf(`{"metric":{"reason":%q,"status":%q},"value":[1800000000.0,%q]}`, reason, status, value)
}

func TestRead(t *testing.T) {
	file := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(file, []byte("first\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := &prometheus{answers: map[string]string{
		"totals": strings.Join([]string{
			one("Upstream", "200", "90"), one("Upstream", "503", "4"), one("UpstreamFailure", "503", "2"), one("Timeout", "504", "1"),
			one("APIKeyAuth", "401", "4"), one("Authorization", "403", "3"), one("RateLimit", "429", "2"), one("ExtAuth", "429", "3"), one("Upstream", "404", "3"), one("Upstream", "500", "NaN"),
		}, ","),
		"p50": `{"metric":{},"value":[1800000000,"0.012"]}`, "p95": `{"metric":{},"value":[1800000000,"NaN"]}`,
		"steps": fmt.Sprintf(`{"metric":{"reason":"Upstream","status":"200"},"values":[[%d,"8"],[%d,"2"]]},
			{"metric":{"reason":"Upstream","status":"500"},"values":[[%d,"1"]]},
			{"metric":{"reason":"APIKeyAuth","status":"401"},"values":[[%d,"9"]]}`,
			now.Unix(), now.Unix()-120, now.Unix(), now.Unix()),
	}}
	r := reader(t, p, Options{TokenFile: file})
	got, err := r.Read(t.Context(), target(), Hour)
	if err != nil {
		t.Fatal(err)
	}
	// Without a Key is told apart: the check of Varco makes some of them too.
	if got.Requests != 105 || got.BackendErrors != 7 || got.RefusedNoKey != 7 || got.RefusedRateLimit != 5 || got.P50 != 0.012 || !math.IsNaN(got.P95) {
		t.Errorf("traffic = %+v", got)
	}
	n := len(got.Points)
	if n != 30 || got.Points[n-1] != (Point{now.UTC(), 9, 1}) || got.Points[n-2].Requests != 2 || got.Points[0].Requests != 0 {
		t.Errorf("points = %+v", got.Points)
	}
	const selector = `{route=~"apim/varco-orders|apim/varco-orders\\.2"}`
	if q := p.queries["totals"]; q != `sum by (reason, status) (increase(agentgateway_requests_total`+selector+`[3600s]))` {
		t.Errorf("totals = %s", q)
	}
	if q := p.queries["steps"]; !strings.Contains(q, "[120s]") {
		t.Errorf("steps = %s", q)
	}
	if q := p.queries["p95"]; !strings.Contains(q, "agentgateway_request_duration_seconds_bucket{") || !strings.Contains(q, `reason="Upstream"`) {
		t.Errorf("p95 = %s", q)
	}
	if q := p.queries["gateway"]; !strings.Contains(q, `{gateway="infra/public"}`) {
		t.Errorf("gateway = %s", q)
	}

	// A token that was rotated is read again.
	if p.token != "Bearer first" {
		t.Errorf("token = %q", p.token)
	}
	if err := os.WriteFile(file, []byte("second"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Read(t.Context(), target(), Day); err != nil || p.token != "Bearer second" {
		t.Errorf("token = %q, %v", p.token, err)
	}
}

func TestNothingToRead(t *testing.T) {
	r := reader(t, &prometheus{answers: map[string]string{"gateway": `{"metric":{},"value":[1,"3"]}`}}, Options{})
	if _, err := r.Read(t.Context(), target(), Day); !errors.Is(err, ErrNoRequests) {
		t.Errorf("err = %v", err)
	}
	r = reader(t, &prometheus{}, Options{})
	if _, err := r.Read(t.Context(), target(), Week); !errors.Is(err, ErrNoMetrics) {
		t.Errorf("err = %v", err)
	}
	// Only requests that were refused are traffic too.
	r = reader(t, &prometheus{answers: map[string]string{"totals": one("APIKeyAuth", "401", "3")}}, Options{})
	if got, err := r.Read(t.Context(), target(), Week); err != nil || got.RefusedNoKey != 3 {
		t.Errorf("traffic = %+v, %v", got, err)
	}
}

func TestPrometheusThatDoesNotAnswerWell(t *testing.T) {
	elsewhere := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("a redirect was followed") }))
	defer elsewhere.Close()
	for name, h := range map[string]http.HandlerFunc{
		"refused":  func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) },
		"redirect": func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, elsewhere.URL, http.StatusFound) },
		"a page":   func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("<html>")) },
		"an error": func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"status":"error"}`)) },
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(h)
			defer srv.Close()
			r, err := New(Options{URL: srv.URL})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := r.Read(t.Context(), target(), Day); !errors.Is(err, ErrNoAnswer) {
				t.Errorf("err = %v", err)
			}
		})
	}
	if _, err := New(Options{URL: "http://p", CABundle: "nothing"}); err == nil {
		t.Error("a bundle without a certificate was accepted")
	}
}
