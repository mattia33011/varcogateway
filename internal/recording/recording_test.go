// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package recording_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	"google.golang.org/protobuf/proto"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/mattia33011/varcogateway/internal/driver"
	"github.com/mattia33011/varcogateway/internal/driver/agentgateway"
	"github.com/mattia33011/varcogateway/internal/driver/core"
	"github.com/mattia33011/varcogateway/internal/gateways"
	"github.com/mattia33011/varcogateway/internal/recording"
)

var public = gateways.Gateway{
	Namespace: "infra", Name: "public", Driver: "agentgateway", Capabilities: agentgateway.New(agentgateway.Options{}).Capabilities(),
}

type fixture struct {
	*recording.Recorder
	t       *testing.T
	kube    client.WithWatch
	now     time.Time
	changed int
	// failing is what the API server answers to every write.
	failing error
}

func newFixture(t *testing.T, objects ...client.Object) *fixture {
	t.Helper()
	scheme := runtime.NewScheme()
	scheme.AddKnownTypeWithName(agentgateway.PolicyGVK, &unstructured.Unstructured{})
	scheme.AddKnownTypeWithName(agentgateway.PolicyGVK.GroupVersion().WithKind(agentgateway.PolicyKind+"List"), &unstructured.UnstructuredList{})
	f := &fixture{t: t, now: time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)}
	f.kube = interceptor.NewClient(fake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).Build(), interceptor.Funcs{
		Create: func(ctx context.Context, c client.WithWatch, o client.Object, opts ...client.CreateOption) error {
			if f.failing != nil {
				return f.failing
			}
			return c.Create(ctx, o, opts...)
		},
		Delete: func(ctx context.Context, c client.WithWatch, o client.Object, opts ...client.DeleteOption) error {
			if f.failing != nil {
				return f.failing
			}
			return c.Delete(ctx, o, opts...)
		},
	})
	f.Recorder = recording.New(recording.Options{
		Logger: slog.New(slog.DiscardHandler), Namespace: "varco", URL: "http://varco-recording.varco.svc:4318",
		Drivers:  map[string]driver.Driver{"agentgateway": agentgateway.New(agentgateway.Options{}), "core": core.New()},
		Gateways: func() []gateways.Gateway { return []gateways.Gateway{public} },
		Cluster:  f.kube, Changed: func() { f.changed++ }, Now: func() time.Time { return f.now },
	})
	return f
}

func api(name string) recording.API {
	return recording.API{Name: name, UID: types.UID("uid-" + name), Routes: []string{"varco-" + name, "varco-" + name + ".2"}}
}

func (f *fixture) start(name string) {
	f.t.Helper()
	if err := f.Start(f.t.Context(), api(name), public, "ada"); err != nil {
		f.t.Fatal(err)
	}
}

// policy returns the resource on the Gateway, nil when it is not there.
func (f *fixture) policy() *unstructured.Unstructured {
	f.t.Helper()
	o := &unstructured.Unstructured{}
	o.SetGroupVersionKind(agentgateway.PolicyGVK)
	err := f.kube.Get(f.t.Context(), client.ObjectKey{Namespace: "infra", Name: "varco-recording-varco-public"}, o)
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		f.t.Fatal(err)
	}
	return o
}

func (f *fixture) otlp() map[string]any {
	f.t.Helper()
	p := f.policy()
	if p == nil {
		f.t.Fatal("no policy on the Gateway")
	}
	otlp, _, _ := unstructured.NestedMap(p.Object, "spec", "frontend", "accessLog", "otlp")
	return otlp
}

type attributes map[string]any

func call(route string, at time.Time, more attributes) attributes {
	out := attributes{
		driver.CallRoute: route, driver.CallMethod: "GET", driver.CallPath: "/x", driver.CallStatus: 200,
		driver.CallStart: at.Format(time.RFC3339Nano), driver.CallEnd: at.Add(1500 * time.Microsecond).Format(time.RFC3339Nano),
	}
	for k, v := range more {
		out[k] = v
	}
	return out
}

func export(t *testing.T, calls ...attributes) []byte {
	t.Helper()
	records := make([]*logspb.LogRecord, len(calls))
	for i, c := range calls {
		records[i] = &logspb.LogRecord{}
		for k, v := range c {
			value := &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: fmt.Sprint(v)}}
			if n, ok := v.(int); ok {
				value = &commonpb.AnyValue{Value: &commonpb.AnyValue_IntValue{IntValue: int64(n)}}
			}
			records[i].Attributes = append(records[i].Attributes, &commonpb.KeyValue{Key: k, Value: value})
		}
	}
	data, err := proto.Marshal(&logspb.LogsData{ResourceLogs: []*logspb.ResourceLogs{{ScopeLogs: []*logspb.ScopeLogs{{LogRecords: records}}}}})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func (f *fixture) post(path string, data []byte) int {
	rec := httptest.NewRecorder()
	f.ServeHTTP(rec, httptest.NewRequestWithContext(f.t.Context(), http.MethodPost, path, bytes.NewReader(data)))
	return rec.Code
}

// send delivers calls as the Gateway does, to the address that its policy says.
func (f *fixture) send(path string, calls ...attributes) {
	f.t.Helper()
	if status := f.post(path, export(f.t, calls...)); status != http.StatusOK {
		f.t.Fatalf("status = %d", status)
	}
}

func (f *fixture) address() string {
	f.t.Helper()
	address, _ := f.otlp()["url"].(string)
	u, err := url.Parse(address)
	if err != nil || u.Host != "varco-recording.varco.svc:4318" {
		f.t.Fatalf("address = %q", address)
	}
	return u.Path
}

func (f *fixture) view(name string) recording.View {
	f.t.Helper()
	view, ok := f.View(api(name).UID)
	if !ok {
		f.t.Fatalf("nothing of %s", name)
	}
	return view
}

func TestARecordingFromStartToEnd(t *testing.T) {
	f := newFixture(t)
	if _, ok := f.View("uid-orders"); ok || f.policy() != nil {
		t.Fatal("something is recorded before anybody asked")
	}
	f.start("orders")
	view := f.view("orders")
	if !view.Active || view.By != "ada" || !view.Ends.Equal(f.now.Add(15*time.Minute)) || f.changed != 1 {
		t.Errorf("view = %+v, changed %d", view, f.changed)
	}
	filter, _ := f.otlp()["filter"].(string)
	for _, want := range []string{`proxy.route.namespace == "varco"`, `"varco-orders"`, `"varco-orders.2"`, "2026-12-23T10:15:00Z"} {
		if !strings.Contains(filter, want) {
			t.Errorf("the filter lacks %s: %s", want, filter)
		}
	}
	path := f.address()
	f.send(path, call("varco-orders", f.now, nil), call("varco-orders.2", f.now.Add(time.Second), nil), call("varco-other", f.now, nil))
	view = f.view("orders")
	if view.Total != 2 || len(view.Calls) != 2 || !view.Calls[0].Time.After(view.Calls[1].Time) ||
		view.Calls[0].Duration != 1500*time.Microsecond || view.Calls[0].Status != 200 {
		t.Errorf("view = %+v", view)
	}
	if got, ok := f.Call("uid-orders", view.Calls[1].ID); !ok || got.ID != view.Calls[1].ID {
		t.Errorf("call = %+v, %v", got, ok)
	}

	f.now = f.now.Add(time.Minute)
	stopped := f.now
	f.Stop(t.Context(), "uid-orders")
	if view = f.view("orders"); view.Active || !view.Ends.Equal(stopped) || f.policy() != nil {
		t.Errorf("after the stop: %+v", view)
	}
	// The Gateway sends in batches: what was made before the stop still counts.
	f.now = f.now.Add(2 * time.Second)
	f.send(path, call("varco-orders", stopped.Add(-time.Second), nil), call("varco-orders", stopped.Add(time.Second), nil))
	if got := f.view("orders").Total; got != 3 {
		t.Errorf("total = %d", got)
	}
	f.start("orders")
	if view = f.view("orders"); !view.Active || view.Total != 0 {
		t.Errorf("started again: %+v", view)
	}
}

func TestTheAPIsOfAGatewayShareAPolicy(t *testing.T) {
	f := newFixture(t)
	f.start("orders")
	f.now = f.now.Add(time.Minute)
	f.start("payments")
	filter, _ := f.otlp()["filter"].(string)
	if !strings.Contains(filter, `"varco-orders"`) || !strings.Contains(filter, "10:15:00Z") ||
		!strings.Contains(filter, `"varco-payments"`) || !strings.Contains(filter, "10:16:00Z") {
		t.Errorf("filter = %s", filter)
	}
	f.Stop(t.Context(), "uid-orders")
	if filter, _ = f.otlp()["filter"].(string); strings.Contains(filter, "varco-orders") || !strings.Contains(filter, "varco-payments") {
		t.Errorf("filter = %s", filter)
	}
}

func TestOnlyTheLastCallsAreKept(t *testing.T) {
	f := newFixture(t)
	f.start("orders")
	var calls []attributes
	for i := range recording.MaxCalls + 5 {
		calls = append(calls, call("varco-orders", f.now.Add(time.Duration(i)*time.Millisecond), attributes{driver.CallPath: fmt.Sprintf("/%d", i)}))
	}
	f.send(f.address(), calls...)
	view := f.view("orders")
	if view.Total != recording.MaxCalls+5 || len(view.Calls) != recording.MaxCalls || view.Calls[0].Path != "/204" || view.Calls[199].Path != "/5" {
		t.Errorf("total %d, kept %d, from %s to %s", view.Total, len(view.Calls), view.Calls[0].Path, view.Calls[len(view.Calls)-1].Path)
	}
}

// An API made again with the same name does not show the calls of the first.
func TestAnotherAPIOfTheSameNameShowsNothing(t *testing.T) {
	f := newFixture(t)
	f.start("orders")
	if _, ok := f.View("uid-of-the-second"); ok {
		t.Error("the calls of an API that was deleted are shown")
	}
}

func TestWhatKeepsARecordingFromStarting(t *testing.T) {
	policy := func(name string, spec map[string]any) *unstructured.Unstructured {
		return &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "agentgateway.dev/v1alpha1", "kind": "AgentgatewayPolicy",
			"metadata": map[string]any{"name": name, "namespace": "infra"}, "spec": spec,
		}}
	}
	onGateway := func(name string) map[string]any {
		return map[string]any{
			"targetRefs": []any{map[string]any{"group": "gateway.networking.k8s.io", "kind": "Gateway", "name": name}},
			"frontend":   map[string]any{"accessLog": map[string]any{"filter": "true"}},
		}
	}
	forbidden := apierrors.NewForbidden(schema.GroupResource{Resource: "agentgatewaypolicies"}, "x", errors.New("no"))

	t.Run("the access log of somebody else", func(t *testing.T) {
		f := newFixture(t, policy("logs", onGateway("public")))
		var rival *recording.RivalError
		if err := f.Start(t.Context(), api("orders"), public, "ada"); !errors.As(err, &rival) || rival.Name != "infra/logs" {
			t.Fatalf("error = %v", err)
		}
		if _, ok := f.View("uid-orders"); ok || f.policy() != nil {
			t.Error("it is recorded all the same")
		}
	})
	t.Run("not that of another Gateway", func(t *testing.T) {
		newFixture(t, policy("logs", onGateway("internal"))).start("orders")
	})
	t.Run("a policy of others with our name", func(t *testing.T) {
		f := newFixture(t, policy("varco-recording-varco-public", onGateway("public")))
		var rival *recording.RivalError
		if err := f.Start(t.Context(), api("orders"), public, "ada"); !errors.As(err, &rival) {
			t.Fatalf("error = %v", err)
		}
		if f.policy() == nil {
			t.Error("the policy of others was removed")
		}
	})
	t.Run("no permission", func(t *testing.T) {
		f := newFixture(t)
		f.start("orders")
		f.Stop(t.Context(), "uid-orders")
		f.failing = forbidden
		if err := f.Start(t.Context(), api("orders"), public, "ada"); !errors.Is(err, recording.ErrForbidden) {
			t.Fatalf("error = %v", err)
		}
		if view := f.view("orders"); view.Active {
			t.Error("the recording of before is lost")
		}
	})
	t.Run("another implementation", func(t *testing.T) {
		g := gateways.Gateway{Namespace: "infra", Name: "plain", Driver: "core", Capabilities: core.New().Capabilities()}
		if err := newFixture(t).Start(t.Context(), api("orders"), g, "ada"); !errors.Is(err, recording.ErrUnsupported) {
			t.Errorf("error = %v", err)
		}
	})
	t.Run("turned off", func(t *testing.T) {
		var off *recording.Recorder
		if err := off.Start(t.Context(), api("orders"), public, "ada"); !errors.Is(err, recording.ErrDisabled) {
			t.Errorf("error = %v", err)
		}
		off.Stop(t.Context(), "uid-orders")
		off.Run(t.Context())
	})
	t.Run("too many", func(t *testing.T) {
		f := newFixture(t)
		for i := range 5 {
			f.start(fmt.Sprintf("api-%d", i))
		}
		if err := f.Start(t.Context(), api("orders"), public, "ada"); !errors.Is(err, recording.ErrTooMany) {
			t.Errorf("error = %v", err)
		}
		f.start("api-0") // again
	})
}

func TestTheGatewayIsLeftAsItWas(t *testing.T) {
	left := agentgateway.New(agentgateway.Options{}).(driver.Recorder).Record(driver.Recording{
		Gateway: driver.Gateway{Namespace: "infra", Name: "public"}, Name: "varco-recording-varco-public",
	})
	left.SetLabels(map[string]string{"varcogateway.dev/recording": "true"})
	f := newFixture(t, left)
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { f.Run(ctx); close(done) }()
	for deadline := time.Now().Add(5 * time.Second); f.policy() != nil; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("what another Varco left is still there")
		}
	}
	f.start("orders")
	stop()
	<-done
	if f.policy() != nil {
		t.Error("Varco stopped and the Gateway still records")
	}
}

func TestAStopThatCannotBeWrittenKeepsNothingMore(t *testing.T) {
	f := newFixture(t)
	f.start("orders")
	path := f.address()
	f.failing = errors.New("the API server is away")
	f.Stop(t.Context(), "uid-orders")
	if f.policy() == nil {
		t.Fatal("removed, although it could not")
	}
	f.send(path, call("varco-orders", f.now.Add(time.Second), nil))
	if view := f.view("orders"); view.Active || view.Total != 0 {
		t.Errorf("view = %+v", view)
	}
	f.failing = nil
	f.start("payments")
	f.Stop(t.Context(), "uid-payments")
	if f.policy() != nil {
		t.Error("it was not tried again")
	}
}

func TestWhoMaySendCalls(t *testing.T) {
	f := newFixture(t)
	f.start("orders")
	good := export(t, call("varco-orders", f.now, nil))
	for name, path := range map[string]string{"no secret": "/v1/logs", "a wrong one": "/abc/v1/logs", "nothing": "/"} {
		if status := f.post(path, good); status != http.StatusNotFound {
			t.Errorf("%s: status = %d", name, status)
		}
	}
	if status := f.post(f.address(), []byte("not logs")); status != http.StatusBadRequest {
		t.Errorf("status = %d", status)
	}
	if f.view("orders").Total != 0 {
		t.Error("a call was kept")
	}
}

func TestWhatACallShows(t *testing.T) {
	f := newFixture(t)
	f.start("orders")
	encode := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	long := strings.Repeat("è", driver.MaxRecordedBody)
	f.send(f.address(), call("varco-orders", f.now, attributes{
		driver.CallPath:            "/v2/7?token=abc&color=red&Api_Key=def&key=ghi",
		driver.CallURLPath:         "/orders/7",
		driver.CallConsumer:        "web-shop",
		driver.CallRequestHeaders:  `{"accept":["a","b"],"x-note":"has vk_abc123 inside","x-auth-token":"should not have come"}`,
		driver.CallRequestHidden:   `{"authorization":"","cookie":""}`,
		driver.CallRequestSize:     len(long),
		driver.CallRequestBody:     encode(long),
		driver.CallResponseHeaders: `not json`,
		driver.CallResponseSize:    3,
		driver.CallResponseBody:    encode("\x00\xff\xfe"),
	}), call("varco-orders", f.now.Add(-time.Second), attributes{
		driver.CallRequestSize: 8, driver.CallRequestBody: encode("vk_abc12"), driver.CallStatus: "",
		// Longer than what is sent, and not text: the Gateway leaves the body out.
		driver.CallResponseSize: 50_000,
	}))
	calls := f.view("orders").Calls
	first, second := calls[0], calls[1]
	if first.Path != "/orders/7?token=hidden&color=red&Api_Key=hidden&key=hidden" || first.BackendPath != "/v2/7" || first.Consumer != "web-shop" {
		t.Errorf("call = %+v", first)
	}
	want := []recording.Header{
		{Name: "accept", Value: "a"}, {Name: "accept", Value: "b"}, {Name: "authorization", Hidden: true}, {Name: "cookie", Hidden: true},
		{Name: "x-auth-token", Hidden: true}, {Name: "x-note", Value: "has vk_hidden inside"},
	}
	if !slices.Equal(first.Request.Headers, want) {
		t.Errorf("headers = %+v", first.Request.Headers)
	}
	if r := first.Request; !r.Text || !r.Cut || len(r.Body) > driver.MaxRecordedBody || strings.Trim(r.Body, "è") != "" {
		t.Errorf("long body: text %v, cut %v, %d bytes", r.Text, r.Cut, len(r.Body))
	}
	if r := first.Response; r.Text || r.Cut || r.Size != 3 || len(r.Headers) != 0 {
		t.Errorf("binary body = %+v", r)
	}
	if second.Request.Body != "vk_hidden" || second.Status != 0 || second.Response.Text || second.Response.Size != 50_000 {
		t.Errorf("call = %+v", second)
	}
}
