// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package metrics

import (
	"context"
	"errors"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
)

func scrape(t *testing.T, o Options) string {
	t.Helper()
	o.Logger, o.Version, o.Namespace = slog.New(slog.DiscardHandler), "1.2.3", "apim"
	rec := httptest.NewRecorder()
	NewHandler(o).ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), "GET", "/metrics", nil))
	if rec.Code != 200 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	return rec.Body.String()
}

func TestMetrics(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	named := func(name string) metav1.ObjectMeta {
		return metav1.ObjectMeta{Namespace: "apim", Name: name, CreationTimestamp: metav1.NewTime(now.Add(-60 * 24 * time.Hour))}
	}
	ready := func(s metav1.ConditionStatus) []metav1.Condition {
		return []metav1.Condition{{Type: v1alpha1.ConditionBackendReady, Status: s}}
	}
	ends := func(d time.Duration) *v1alpha1.CertificateDates {
		return &v1alpha1.CertificateDates{Host: "api.example.test", NotAfter: metav1.NewTime(now.Add(d))}
	}
	soon := new(metav1.NewTime(now.Add(24 * time.Hour)))
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	kube := fake.NewClientBuilder().WithScheme(scheme).WithObjects(
		&v1alpha1.Api{ObjectMeta: named("up"), Status: v1alpha1.ApiStatus{State: v1alpha1.ApiStateReady, Conditions: ready(metav1.ConditionTrue), Certificate: ends(2 * time.Hour)}},
		&v1alpha1.Api{ObjectMeta: named("down"), Status: v1alpha1.ApiStatus{
			State: v1alpha1.ApiStateError, Reason: &v1alpha1.Reason{Code: v1alpha1.ReasonGatewayUnavailable},
			Conditions: ready(metav1.ConditionFalse), Certificate: ends(time.Hour),
		}},
		&v1alpha1.Api{ObjectMeta: named("unseen"), Status: v1alpha1.ApiStatus{State: v1alpha1.ApiStateReady, Conditions: ready(metav1.ConditionUnknown)}},
		&v1alpha1.Api{ObjectMeta: named("sketch")},
		&v1alpha1.Api{ObjectMeta: named("gone"), Status: v1alpha1.ApiStatus{State: v1alpha1.ApiStateWithdrawn}},
		&v1alpha1.Api{ObjectMeta: named("again"), Spec: v1alpha1.ApiSpec{Deployed: &v1alpha1.Exposure{}}, Status: v1alpha1.ApiStatus{State: v1alpha1.ApiStateWithdrawn}},
		&v1alpha1.Api{ObjectMeta: metav1.ObjectMeta{Namespace: "elsewhere", Name: "foreign"}},
		&v1alpha1.Key{ObjectMeta: named("k1"), Spec: v1alpha1.KeySpec{ConsumerName: "private-name", ExpiresAt: soon}, Status: v1alpha1.KeyStatus{State: v1alpha1.KeyStateActive}},
		&v1alpha1.Key{ObjectMeta: named("k2"), Spec: v1alpha1.KeySpec{ExpiresAt: soon}, Status: v1alpha1.KeyStatus{State: v1alpha1.KeyStateActive}},
		&v1alpha1.Key{ObjectMeta: named("k3"), Spec: v1alpha1.KeySpec{Replaces: "k2"}},
		&v1alpha1.AccessRequest{ObjectMeta: named("r1"), Status: v1alpha1.AccessRequestStatus{State: v1alpha1.RequestStatePending}},
	).Build()

	got := scrape(t, Options{Cluster: kube, Now: func() time.Time { return now }})
	for _, want := range []string{
		`varco_build_info{version="1.2.3"} 1`,
		`varco_api_state{api="up",reason="",state="ready"} 1`,
		`varco_api_state{api="down",reason="gatewayUnavailable",state="error"} 1`,
		`varco_api_state{api="sketch",reason="",state="draft"} 1`,
		`varco_api_state{api="gone",reason="",state="withdrawn"} 1`,
		`varco_api_state{api="again",reason="",state="waiting"} 1`,
		`varco_api_backend_ready{api="up"} 1`,
		`varco_api_backend_ready{api="down"} 0`,
		`varco_certificate_expiry_timestamp_seconds{host="api.example.test"} 1.8000036e+09`,
		`varco_keys{state="active"} 2`, `varco_keys{state="waiting"} 1`, `varco_keys{state="expired"} 0`,
		`varco_keys_expiring_soon 1`,
		`varco_access_requests{state="pending"} 1`, `varco_access_requests{state="approved"} 0`,
	} {
		if !strings.Contains(got, want+"\n") {
			t.Errorf("lacks %s", want)
		}
	}
	for _, never := range []string{`ready{api="unseen"}`, "foreign", "private-name", "k1"} {
		if strings.Contains(got, never) {
			t.Errorf("shows %s", never)
		}
	}
	if t.Failed() {
		t.Log(got)
	}

	// Of several replicas one tells what is in the cluster.
	follows := scrape(t, Options{Cluster: kube, Leading: func() bool { return false }})
	if !strings.Contains(follows, "varco_leader 0\n") || !strings.Contains(follows, "varco_build_info") ||
		strings.Contains(follows, "varco_api_state{") || strings.Contains(follows, "varco_keys") {
		t.Errorf("a replica that does not lead tells %s", follows)
	}
	if !strings.Contains(got, "varco_leader 1\n") {
		t.Error("the only replica does not lead")
	}

	// A cluster that is gone leaves out what comes from it.
	gone := interceptor.NewClient(kube, interceptor.Funcs{
		List: func(context.Context, client.WithWatch, client.ObjectList, ...client.ListOption) error {
			return errors.New("gone")
		},
	})
	if got := scrape(t, Options{Cluster: gone}); !strings.Contains(got, "varco_build_info") || strings.Contains(got, "varco_keys") {
		t.Errorf("metrics = %s", got)
	}
}
