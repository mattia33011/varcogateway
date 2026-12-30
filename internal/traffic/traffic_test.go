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

	"github.com/mattia33011/varcogateway/internal/driver"
)

var now = time.Unix(1_800_000_000, 0)

// metrics is how a driver reads the figures, with a name in place of each query. A
// limit has none.
func metrics(s driver.TrafficScope) driver.Traffic {
	query := func(name string) driver.Figure {
		return driver.Figure{Query: name + "(" + strings.Join(s.Routes, ",") + ")[" + s.Window + "]"}
	}
	return driver.Traffic{
		Requests: query("requests"), BackendErrors: query("errors"), RefusedKey: query("key"),
		RefusedRateLimit: driver.Figure{Missing: "It has none."},
		Latency:          query("buckets"), LatencyUnit: time.Millisecond, Known: "known(" + s.Host.Gateway.Name + ")",
	}
}

func target() Target {
	return Target{
		Traffic: metrics, Routes: []string{"varco-orders", "varco-orders.2"},
		Host: driver.Host{Namespace: "apim", Gateway: driver.Gateway{Namespace: "infra", Name: "public"}},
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
	kind, _, _ := strings.Cut(query, "(")
	switch {
	case strings.HasSuffix(r.URL.Path, "query_range"):
		kind += " by step"
	case strings.HasPrefix(query, "histogram_quantile(0.5,"):
		kind = "p50"
	case strings.HasPrefix(query, "histogram_quantile("):
		kind = "p95"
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

func one(value string) string { return fmt.Sprintf(`{"metric":{},"value":[1800000000.0,%q]}`, value) }

func TestRead(t *testing.T) {
	file := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(file, []byte("first\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := &prometheus{answers: map[string]string{
		"requests": one("105"), "errors": one("7"), "p50": one("12"), "p95": one("NaN"),
		"requests by step": fmt.Sprintf(`{"metric":{},"values":[[%d,"9"],[%d,"2"]]}`, now.Unix(), now.Unix()-120),
		"errors by step":   fmt.Sprintf(`{"metric":{},"values":[[%d,"1"]]}`, now.Unix()),
	}}
	r := reader(t, p, Options{TokenFile: file})
	got, err := r.Read(t.Context(), target(), Hour)
	if err != nil {
		t.Fatal(err)
	}
	// Nothing about a figure is none; one that the driver has not is not known.
	if got.Requests != 105 || got.BackendErrors != 7 || got.RefusedNoKey != 0 || !math.IsNaN(got.RefusedRateLimit) || got.P50 != 0.012 || !math.IsNaN(got.P95) {
		t.Errorf("traffic = %+v", got)
	}
	n := len(got.Points)
	if n != 30 || got.Points[n-1] != (Point{now.UTC(), 9, 1}) || got.Points[n-2].Requests != 2 || got.Points[0].Requests != 0 {
		t.Errorf("points = %+v", got.Points)
	}
	for kind, want := range map[string]string{
		"requests": "requests(varco-orders,varco-orders.2)[3600s]", "requests by step": "requests(varco-orders,varco-orders.2)[120s]",
		"p95": "histogram_quantile(0.95, buckets(varco-orders,varco-orders.2)[3600s])", "known": "known(public)",
	} {
		if p.queries[kind] != want {
			t.Errorf("%s = %s", kind, p.queries[kind])
		}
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
	r := reader(t, &prometheus{answers: map[string]string{"known": one("3")}}, Options{})
	if _, err := r.Read(t.Context(), target(), Day); !errors.Is(err, ErrNoRequests) {
		t.Errorf("err = %v", err)
	}
	r = reader(t, &prometheus{}, Options{})
	if _, err := r.Read(t.Context(), target(), Week); !errors.Is(err, ErrNoMetrics) {
		t.Errorf("err = %v", err)
	}
	// Only requests that were refused are traffic too.
	r = reader(t, &prometheus{answers: map[string]string{"key": one("3")}}, Options{})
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
