// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

// Package traffic reads from Prometheus what an API is asked and answers. The
// queries are written here, about one API at a time: who uses the panel chooses
// the API and one of three periods, never a query. Prometheus is optional, and
// the only address contacted is that of the configuration.
package traffic

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mattia33011/varcogateway/internal/driver"
)

const (
	// Timeout bounds all the queries of one answer.
	Timeout = 5 * time.Second
	// maxAnswer bounds what is read of one answer of Prometheus.
	maxAnswer = 4 << 20
)

// Period is how far back to look, and how finely.
type Period struct{ Length, Step time.Duration }

// The three periods. A step holds several scrapes also when they are a minute
// apart.
var (
	Hour = Period{time.Hour, 2 * time.Minute}
	Day  = Period{24 * time.Hour, 30 * time.Minute}
	Week = Period{7 * 24 * time.Hour, 3 * time.Hour}
)

var (
	// ErrNoAnswer means that Prometheus did not answer, or not as it should.
	ErrNoAnswer = errors.New("prometheus did not answer")
	// ErrNoRequests means that the Gateway is known and the API had no requests.
	ErrNoRequests = errors.New("no requests in the period")
	// ErrNoMetrics means that nothing is known of the Gateway.
	ErrNoMetrics = errors.New("no metrics of the Gateway")
)

// Options tells where Prometheus is.
type Options struct {
	URL string
	// TokenFile holds a bearer token. It is read at every query, so that it can
	// be rotated.
	TokenFile string
	// CABundle is an optional PEM bundle trusted besides the system authorities.
	CABundle string
}

// Reader asks Prometheus.
type Reader struct {
	base      string
	tokenFile string
	client    *http.Client
	now       func() time.Time
}

// New builds a Reader. Prometheus is not contacted.
func New(o Options) (*Reader, error) {
	config := &tls.Config{MinVersion: tls.VersionTLS12}
	if o.CABundle != "" {
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM([]byte(o.CABundle)) {
			return nil, errors.New("the CA bundle of Prometheus holds no certificate")
		}
		config.RootCAs = pool
	}
	return &Reader{
		base: strings.TrimSuffix(o.URL, "/"), tokenFile: o.TokenFile, now: time.Now,
		client: &http.Client{
			Transport: &http.Transport{Proxy: nil, TLSClientConfig: config, IdleConnTimeout: time.Minute},
			// The token must not follow a redirect.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

// Target is the API whose traffic is asked.
type Target struct {
	Metrics *driver.TrafficMetrics
	// Routes are the names of the routes the API may have, added together.
	Routes []string
	// Namespace is that of the routes.
	Namespace                     string
	GatewayNamespace, GatewayName string
}

// Point is what was asked in the step that ends at Time.
type Point struct {
	Time                    time.Time
	Requests, BackendErrors float64
}

// Traffic is what an API was asked in a period. The latencies are NaN when the
// backend answered nothing.
type Traffic struct {
	Requests, BackendErrors, RefusedNoKey, RefusedRateLimit float64
	P50, P95                                                float64 // seconds
	Points                                                  []Point
}

// Read asks everything about one API.
func (r *Reader) Read(ctx context.Context, t Target, p Period) (Traffic, error) {
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	m := t.Metrics
	routes := make([]string, len(t.Routes))
	for i, name := range t.Routes {
		routes[i] = regexp.QuoteMeta(t.Namespace + "/" + name)
	}
	route := m.RouteLabel + "=~" + strconv.Quote(strings.Join(routes, "|"))
	length, step := seconds(p.Length), seconds(p.Step)
	count := func(window string) string {
		return fmt.Sprintf("sum by (%s, %s) (increase(%s{%s}[%s]))", m.ReasonLabel, m.StatusLabel, m.Requests, route, window)
	}
	quantile := func(q string) string {
		return fmt.Sprintf("histogram_quantile(%s, sum by (le) (rate(%s_bucket{%s, %s=%q}[%s])))",
			q, m.Duration, route, m.ReasonLabel, m.Answered, length)
	}
	now := r.now()
	var (
		totals, median, high, steps, gateway []series
		wait                                 sync.WaitGroup
		mu                                   sync.Mutex
		failed                               error
	)
	ask := func(into *[]series, query string, step time.Duration) {
		wait.Go(func() {
			found, err := r.query(ctx, query, now, p.Length, step)
			mu.Lock()
			defer mu.Unlock()
			*into, failed = found, errors.Join(failed, err)
		})
	}
	ask(&totals, count(length), 0)
	ask(&median, quantile("0.5"), 0)
	ask(&high, quantile("0.95"), 0)
	ask(&steps, count(step), p.Step)
	ask(&gateway, fmt.Sprintf("count(last_over_time(%s{%s=%q}[%s]))",
		m.Requests, m.GatewayLabel, t.GatewayNamespace+"/"+t.GatewayName, length), 0)
	wait.Wait()
	if failed != nil {
		return Traffic{}, fmt.Errorf("%w: %w", ErrNoAnswer, failed)
	}

	out := Traffic{P50: only(median), P95: only(high)}
	for _, s := range totals {
		n := s.last()
		switch reason := s.Metric[m.ReasonLabel]; {
		case slices.Contains(m.RefusedKey, reason):
			out.RefusedNoKey += n
			continue
		case m.OverLimit(reason, s.Metric[m.StatusLabel]):
			out.RefusedRateLimit += n
		case m.BackendFailed(reason, s.Metric[m.StatusLabel]):
			out.BackendErrors += n
		}
		out.Requests += n
	}
	if out.Requests+out.RefusedNoKey < 0.5 {
		if only(gateway) > 0 {
			return Traffic{}, ErrNoRequests
		}
		return Traffic{}, ErrNoMetrics
	}
	out.Points = points(steps, m, now, p)
	return out, nil
}

// points adds the series of a range up, step by step. A step without a sample
// had no requests: Prometheus has the metric, or there would be no totals.
func points(found []series, m *driver.TrafficMetrics, end time.Time, p Period) []Point {
	n := int(p.Length / p.Step)
	out := make([]Point, n)
	at := make(map[int64]int, n)
	for i := range out {
		out[i].Time = end.Add(-p.Step * time.Duration(n-1-i)).UTC()
		at[out[i].Time.Unix()] = i
	}
	for _, s := range found {
		reason := s.Metric[m.ReasonLabel]
		if slices.Contains(m.RefusedKey, reason) {
			continue
		}
		for _, v := range s.Values {
			i, ok := at[int64(math.Round(v.at))]
			if !ok {
				continue
			}
			out[i].Requests += v.value
			if m.BackendFailed(reason, s.Metric[m.StatusLabel]) {
				out[i].BackendErrors += v.value
			}
		}
	}
	return out
}

func seconds(d time.Duration) string { return strconv.Itoa(int(d.Seconds())) + "s" }

// sample is a pair of a time and a value, which Prometheus writes as text.
type sample struct{ at, value float64 }

func (s *sample) UnmarshalJSON(data []byte) error {
	var pair [2]json.RawMessage
	if err := json.Unmarshal(data, &pair); err != nil {
		return err
	}
	var text string
	if err := errors.Join(json.Unmarshal(pair[0], &s.at), json.Unmarshal(pair[1], &text)); err != nil {
		return err
	}
	value, err := strconv.ParseFloat(text, 64)
	s.value = value
	return err
}

type series struct {
	Metric map[string]string `json:"metric"`
	Value  *sample           `json:"value"`
	Values []sample          `json:"values"`
}

// last is the value of an instant, zero for what is not a number.
func (s series) last() float64 {
	if s.Value == nil || math.IsNaN(s.Value.value) || math.IsInf(s.Value.value, 0) {
		return 0
	}
	return s.Value.value
}

// only is the value of a query with one result, NaN without.
func only(found []series) float64 {
	if len(found) != 1 || found[0].Value == nil || math.IsInf(found[0].Value.value, 0) {
		return math.NaN()
	}
	return found[0].Value.value
}

// query asks an instant or, with a step, the range that ends at now.
func (r *Reader) query(ctx context.Context, query string, now time.Time, length, step time.Duration) ([]series, error) {
	form, path := url.Values{"query": {query}}, "/api/v1/query"
	at := func(t time.Time) string { return strconv.FormatInt(t.Unix(), 10) }
	if step > 0 {
		path = "/api/v1/query_range"
		form.Set("start", at(now.Add(-length+step)))
		form.Set("end", at(now))
		form.Set("step", seconds(step))
	} else {
		form.Set("time", at(now))
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, r.base+path, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, fmt.Errorf("build the query: %w", err)
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("User-Agent", "varco")
	if r.tokenFile != "" {
		token, err := os.ReadFile(r.tokenFile)
		if err != nil {
			return nil, fmt.Errorf("read the token of Prometheus: %w", err)
		}
		request.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	}
	response, err := r.client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("ask Prometheus: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ask Prometheus: status %d", response.StatusCode)
	}
	var answer struct {
		Status string `json:"status"`
		Data   struct {
			Result []series `json:"result"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, maxAnswer)).Decode(&answer); err != nil {
		return nil, fmt.Errorf("read the answer of Prometheus: %w", err)
	}
	if answer.Status != "success" {
		return nil, errors.New("ask Prometheus: the query failed")
	}
	return slices.Clip(answer.Data.Result), nil
}
