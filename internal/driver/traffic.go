// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package driver

import (
	"fmt"
	"strings"
	"time"
)

// TrafficScope is the API whose traffic is asked, and how far back.
type TrafficScope struct {
	// Host is where the API is deployed now. Its Namespace is that of the routes.
	Host Host
	// Routes are the names of the routes the API may have, added together.
	Routes []string
	// Window is how far back each query looks, as PromQL writes it.
	Window string
}

// Traffic tells how Prometheus holds the traffic of an API: the core asks for
// figures and knows the name of no metric.
type Traffic struct {
	// Requests are all but those refused for the lack of a valid Key.
	Requests Figure
	// BackendErrors are the answers 5xx of the backend, and the requests that did
	// not reach it.
	BackendErrors Figure
	// RefusedKey are those without a valid Key, an expired one included.
	RefusedKey Figure
	// RefusedRateLimit are those refused by the rate limit of the API, not by one
	// of the backend.
	RefusedRateLimit Figure
	// Latency are the buckets of the time the backend took to answer, by le, as a
	// rate. LatencyUnit is what they are measured in.
	Latency     Figure
	LatencyUnit time.Duration
	// Known is a query that gives a number over zero when Prometheus has metrics
	// of the Gateway, also if nobody called the API.
	Known string
	// UncountedWithoutEndpoints is true when the requests that the Gateway refuses
	// because the backend has no ready endpoints are in none of the figures.
	UncountedWithoutEndpoints bool
}

// Figure is how one figure is read. One of the two is set.
type Figure struct {
	// Query is PromQL that gives one number, or nothing for none.
	Query string
	// Missing says, to who reads the panel, why there is no such figure.
	Missing string
}

// Sum adds up counters, or buckets by the labels given, that may not be there. Each
// is a term of its own, also when two have the same labels.
func Sum(by string, terms ...string) string {
	if len(terms) > 1 {
		marked := make([]string, len(terms))
		for i, term := range terms {
			marked[i] = fmt.Sprintf(`label_replace(%s, "term", "%d", "", "")`, term, i)
		}
		terms = marked
	}
	if by != "" {
		by = " by (" + by + ") "
	}
	return "sum" + by + "(" + strings.Join(terms, " or ") + ")"
}
