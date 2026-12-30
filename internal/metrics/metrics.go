// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

// Package metrics exposes what Varco knows of its APIs to Prometheus, with the
// metrics of the controllers. It names APIs and hosts, which whoever reads the
// metrics of a Gateway sees already, and never a Consumer, a Key or a person.
package metrics

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/expiry"
)

// readTimeout bounds the reading of the cluster for one scrape.
const readTimeout = 8 * time.Second

// The metrics of Varco. Their names are read by dashboards and alerts.
var (
	buildInfo = prometheus.NewDesc("varco_build_info",
		"The version of Varco that is running.", []string{"version"}, nil)
	leader = prometheus.NewDesc("varco_leader",
		"1 for the replica that runs the controllers. It alone tells the metrics below.", nil, nil)
	apiState = prometheus.NewDesc("varco_api_state",
		"1 for the state an API is in; an API that exposes nothing is a draft.", []string{"api", "state", "reason"}, nil)
	backendReady = prometheus.NewDesc("varco_api_backend_ready",
		"Whether the Service of a deployed API has a ready endpoint; absent when it is not checked.", []string{"api"}, nil)
	certificateExpiry = prometheus.NewDesc("varco_certificate_expiry_timestamp_seconds",
		"When the certificate that the Gateway serves for a host expires, or one of its chain if sooner.", []string{"host"}, nil)
	keyStates = prometheus.NewDesc("varco_keys",
		"Keys by state.", []string{"state"}, nil)
	keysExpiring = prometheus.NewDesc("varco_keys_expiring_soon",
		"Keys about to expire that were not replaced.", nil, nil)
	requestStates = prometheus.NewDesc("varco_access_requests",
		"Access requests by state.", []string{"state"}, nil)
)

// Options configures the metrics.
type Options struct {
	Logger    *slog.Logger
	Version   string
	Namespace string
	// Cluster reads the resources of Varco at every scrape.
	Cluster client.Reader
	// Controllers holds the metrics of the controllers, if any.
	Controllers prometheus.Gatherer
	// Leading tells whether this replica runs the controllers. It alone tells what is
	// in the cluster, or every replica would add the same again to a sum. Nil when
	// there is one replica.
	Leading func() bool
	Now     func() time.Time
}

type collector struct{ Options }

// NewHandler serves the metrics. A cluster that cannot be read leaves out what
// comes from it, so that nothing old is taken for current.
func NewHandler(o Options) http.Handler {
	if o.Now == nil {
		o.Now = time.Now
	}
	registry := prometheus.NewRegistry()
	registry.MustRegister(collector{o})
	gatherers := prometheus.Gatherers{registry}
	if o.Controllers != nil {
		gatherers = append(gatherers, o.Controllers)
	}
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", promhttp.HandlerFor(gatherers, promhttp.HandlerOpts{
		ErrorHandling: promhttp.ContinueOnError, MaxRequestsInFlight: 3,
	}))
	return mux
}

func (c collector) Describe(ch chan<- *prometheus.Desc) {
	for _, d := range []*prometheus.Desc{
		buildInfo, leader, apiState, backendReady, certificateExpiry, keyStates, keysExpiring, requestStates,
	} {
		ch <- d
	}
}

func (c collector) Collect(ch chan<- prometheus.Metric) {
	gauge := func(d *prometheus.Desc, value float64, labels ...string) {
		ch <- prometheus.MustNewConstMetric(d, prometheus.GaugeValue, value, labels...)
	}
	gauge(buildInfo, 1, c.Version)
	if c.Leading != nil && !c.Leading() {
		gauge(leader, 0)
		return
	}
	gauge(leader, 1)

	ctx, cancel := context.WithTimeout(context.Background(), readTimeout)
	defer cancel()
	var apis v1alpha1.ApiList
	if c.read(ctx, &apis) {
		c.apis(apis.Items, gauge)
	}
	var keys v1alpha1.KeyList
	if c.read(ctx, &keys) {
		c.keys(keys.Items, gauge)
	}
	var requests v1alpha1.AccessRequestList
	if c.read(ctx, &requests) {
		count := map[v1alpha1.RequestState]int{
			v1alpha1.RequestStatePending: 0, v1alpha1.RequestStateApproved: 0,
			v1alpha1.RequestStateRejected: 0, v1alpha1.RequestStateWithdrawn: 0,
		}
		for i := range requests.Items {
			if s := requests.Items[i].Status.State; s != "" {
				count[s]++
			}
		}
		for state, n := range count {
			gauge(requestStates, float64(n), string(state))
		}
	}
}

func (c collector) read(ctx context.Context, into client.ObjectList) bool {
	if err := c.Cluster.List(ctx, into, client.InNamespace(c.Namespace)); err != nil {
		c.Logger.WarnContext(ctx, "metrics left out: the cluster could not be read", "error", err)
		return false
	}
	return true
}

func (c collector) apis(items []v1alpha1.Api, gauge func(*prometheus.Desc, float64, ...string)) {
	ends := map[string]time.Time{}
	for i := range items {
		api := &items[i]
		state, reason := string(api.Status.State), ""
		if !api.Status.State.Exposes() {
			switch {
			case api.Spec.Deployed != nil:
				state = string(v1alpha1.ApiStateWaiting)
			case state == "":
				state = string(v1alpha1.ApiStateDraft)
			}
		}
		if api.Status.Reason != nil {
			reason = string(api.Status.Reason.Code)
		}
		gauge(apiState, 1, api.Name, state, reason)
		if ready := meta.FindStatusCondition(api.Status.Conditions, v1alpha1.ConditionBackendReady); ready != nil {
			switch ready.Status {
			case metav1.ConditionTrue:
				gauge(backendReady, 1, api.Name)
			case metav1.ConditionFalse:
				gauge(backendReady, 0, api.Name)
			case metav1.ConditionUnknown:
			}
		}
		if dates := api.Status.Certificate; dates != nil {
			// The APIs of a host may have looked at different times: the first
			// end is told until all have seen the renewed one.
			if end, ok := ends[string(dates.Host)]; !ok || dates.NotAfter.Time.Before(end) {
				ends[string(dates.Host)] = dates.NotAfter.Time
			}
		}
	}
	for host, end := range ends {
		gauge(certificateExpiry, float64(end.Unix()), host)
	}
}

func (c collector) keys(items []v1alpha1.Key, gauge func(*prometheus.Desc, float64, ...string)) {
	count := map[v1alpha1.KeyState]int{
		v1alpha1.KeyStateWaiting: 0, v1alpha1.KeyStateActive: 0, v1alpha1.KeyStateError: 0,
		v1alpha1.KeyStateRevoking: 0, v1alpha1.KeyStateExpired: 0,
	}
	replaced := map[string]bool{}
	for i := range items {
		replaced[items[i].Spec.Replaces] = true
	}
	soon := 0
	for i := range items {
		k := &items[i]
		state := k.Status.State
		switch {
		case !k.DeletionTimestamp.IsZero():
			state = v1alpha1.KeyStateRevoking
		case state == "":
			state = v1alpha1.KeyStateWaiting
		}
		count[state]++
		if k.DeletionTimestamp.IsZero() && k.Spec.ExpiresAt != nil && !replaced[k.Name] &&
			expiry.Soon(k.CreationTimestamp.Time, k.Spec.ExpiresAt.Time, c.Now()) {
			soon++
		}
	}
	for state, n := range count {
		gauge(keyStates, float64(n), string(state))
	}
	gauge(keysExpiring, float64(soon))
}
