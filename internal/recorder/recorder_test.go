// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package recorder

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"
	"k8s.io/apimachinery/pkg/types"

	"github.com/mattia33011/varcogateway/internal/driver"
	"github.com/mattia33011/varcogateway/internal/recording"
)

type fixture struct {
	*Recorder
	t    *testing.T
	now  time.Time
	idle []map[string]any
	fail error
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{t: t, now: time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)}
	f.Recorder = New(Options{
		Logger: slog.New(slog.DiscardHandler), Now: func() time.Time { return f.now },
		Idle: func(_ context.Context, o map[string]any) error {
			if f.fail == nil {
				f.idle = append(f.idle, o)
			}
			return f.fail
		},
	})
	return f
}

// asked is what the panel asks for an API: the routes as one Gateway names them, and as
// another does.
func asked(name string) recording.Asked {
	return recording.Asked{
		Gateway: types.NamespacedName{Namespace: "infra", Name: "public"}, By: "ada",
		Copied: []string{"varco-" + name, "httproute/varco/varco-" + name + "/"},
		Idle: []map[string]any{{
			"apiVersion": "v1", "kind": "Policy", "metadata": map[string]any{"namespace": "varco", "name": "p"}, "spec": map[string]any{},
		}},
	}
}

func (f *fixture) begin(name string) {
	f.t.Helper()
	uid := types.UID("uid-" + name)
	if err := errors.Join(f.start(uid, asked(name)), f.confirm(uid)); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) of(name string) recording.View {
	f.t.Helper()
	view, err := f.view(types.UID("uid-" + name))
	if err != nil {
		f.t.Fatal(err)
	}
	return view
}

// whole returns the calls with their headers and bodies.
func (f *fixture) whole(name string) []recording.Call {
	f.t.Helper()
	var out []recording.Call
	for _, c := range f.of(name).Calls {
		full, err := f.call(types.UID("uid-"+name), c.ID)
		if err != nil {
			f.t.Fatal(err)
		}
		out = append(out, full)
	}
	return out
}

type attributes map[string]any

func logged(route string, at time.Time, more attributes) attributes {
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

func (f *fixture) send(calls ...attributes) {
	f.t.Helper()
	if status := f.post(f.state().Path, export(f.t, calls...)); status != http.StatusOK {
		f.t.Fatalf("status = %d", status)
	}
}

func TestARecordingFromStartToEnd(t *testing.T) {
	f := newFixture(t)
	f.begin("orders")
	view := f.of("orders")
	if !view.Active || view.By != "ada" || !view.Ends.Equal(f.now.Add(15*time.Minute)) {
		t.Errorf("view = %+v", view)
	}
	f.send(logged("varco-orders", f.now, nil), logged("varco-orders", f.now.Add(time.Second), nil), logged("varco-orders.2", f.now, nil))
	view = f.of("orders")
	if view.Total != 2 || len(view.Calls) != 2 || !view.Calls[0].Time.After(view.Calls[1].Time) ||
		view.Calls[0].Duration != 1500*time.Microsecond || view.Calls[0].Status != 200 {
		t.Errorf("view = %+v", view)
	}
	f.now = f.now.Add(time.Minute)
	stopped := f.now
	if err := f.end("uid-orders", 0, ""); err != nil {
		t.Fatal(err)
	}
	if view = f.of("orders"); view.Active || view.Why != "" || !view.Ends.Equal(stopped) || len(f.state().Recordings) != 0 {
		t.Errorf("after the stop: %+v", view)
	}
	// Some Gateways send in batches: what was made before the stop still counts.
	f.now = f.now.Add(2 * time.Second)
	f.send(logged("varco-orders", stopped.Add(-time.Second), nil), logged("varco-orders", stopped.Add(time.Second), nil))
	if got := f.of("orders").Total; got != 3 {
		t.Errorf("total = %d", got)
	}
	if err := f.end("uid-orders", 0, ""); !errors.Is(err, errNone) {
		t.Errorf("a second stop: %v", err)
	}
	f.begin("orders")
	if view = f.of("orders"); !view.Active || view.Total != 0 {
		t.Errorf("started again: %+v", view)
	}
}

// What was recorded before stays until the Gateway is told to send again.
func TestAStartThatIsNotConfirmed(t *testing.T) {
	f := newFixture(t)
	f.begin("orders")
	f.send(logged("varco-orders", f.now, nil))
	for name, over := range map[string]func(){
		"given up": func() { f.abandon("uid-orders") },
		"left alone": func() {
			for range 21 {
				f.now = f.now.Add(time.Second)
				f.saw("panel")
				f.tidy(t.Context())
			}
		},
	} {
		if err := f.start("uid-orders", asked("orders")); err != nil {
			t.Fatal(err)
		}
		if s := f.state(); len(s.Recordings) != 1 || s.Recordings[0].Confirmed || f.of("orders").Total != 1 {
			t.Errorf("%s, before: %+v", name, s)
		}
		over()
		if s := f.state(); len(s.Recordings) != 1 || !s.Recordings[0].Confirmed || f.of("orders").Total != 1 {
			t.Errorf("%s: %+v", name, s)
		}
		if err := f.confirm("uid-orders"); !errors.Is(err, errNone) {
			t.Errorf("%s: confirmed all the same: %v", name, err)
		}
	}
}

// A replica that saw something wrong with a recording must not end the next one.
func TestTheEndIsOfTheRecordingThatWasSeen(t *testing.T) {
	f := newFixture(t)
	f.begin("orders")
	seen := f.state().Recordings[0].Number
	f.begin("orders")
	if err := f.end("uid-orders", seen, recording.EndNotInPlace); !errors.Is(err, errNone) || !f.of("orders").Active {
		t.Errorf("error = %v, view = %+v", err, f.of("orders"))
	}
	if err := f.end("uid-orders", f.state().Recordings[0].Number, recording.EndNotInPlace); err != nil || f.of("orders").Why != recording.EndNotInPlace {
		t.Errorf("error = %v, view = %+v", err, f.of("orders"))
	}
}

func TestOnlyTheLastCallsAreKept(t *testing.T) {
	f := newFixture(t)
	f.begin("orders")
	var calls []attributes
	for i := range recording.MaxCalls + 5 {
		calls = append(calls, logged("varco-orders", f.now.Add(time.Duration(i)*time.Millisecond), attributes{driver.CallPath: fmt.Sprintf("/%d", i)}))
	}
	f.send(calls...)
	view := f.of("orders")
	if view.Total != recording.MaxCalls+5 || len(view.Calls) != recording.MaxCalls || view.Calls[0].Path != "/204" || view.Calls[199].Path != "/5" {
		t.Errorf("total %d, kept %d", view.Total, len(view.Calls))
	}
}

func TestTooMany(t *testing.T) {
	f := newFixture(t)
	for i := range maxActive {
		f.begin(fmt.Sprintf("api-%d", i))
	}
	if err := f.start("uid-orders", asked("orders")); !errors.Is(err, errTooMany) {
		t.Errorf("error = %v", err)
	}
	f.begin("api-0") // again
	for i := range 3 * maxKept {
		_ = f.end(types.UID(fmt.Sprintf("uid-api-%d", i)), 0, "")
		f.begin(fmt.Sprintf("api-%d", i+maxActive))
	}
	if len(f.byID) > maxKept {
		t.Errorf("%d recordings are kept", len(f.byID))
	}
}

func TestWhoMaySendCalls(t *testing.T) {
	f := newFixture(t)
	f.begin("orders")
	good := export(t, logged("varco-orders", f.now, nil))
	for name, path := range map[string]string{"no secret": "/v1/logs", "a wrong one": "/abc/v1/logs", "nothing": "/", "the panel": recording.StatePath} {
		if status := f.post(path, good); status != http.StatusNotFound {
			t.Errorf("%s: status = %d", name, status)
		}
	}
	if status := f.post(f.path(), []byte("not logs")); status != http.StatusBadRequest {
		t.Errorf("status = %d", status)
	}
	if f.of("orders").Total != 0 {
		t.Error("a call was kept")
	}
}

func TestWhenThePanelIsGone(t *testing.T) {
	f := newFixture(t)
	f.saw("one")
	f.begin("orders")
	f.now = f.now.Add(alone - time.Second)
	f.tidy(t.Context())
	if !f.of("orders").Active || len(f.idle) != 0 {
		t.Fatal("ended too early")
	}
	f.now = f.now.Add(time.Second)
	f.fail = errors.New("the API server is away")
	f.tidy(t.Context())
	if view := f.of("orders"); view.Active || view.Why != recording.EndAlone {
		t.Errorf("view = %+v", view)
	}
	f.fail = nil
	f.tidy(t.Context())
	f.tidy(t.Context())
	if len(f.idle) != 1 {
		t.Errorf("what stays was written %d times", len(f.idle))
	}
}

func TestWhatALogShows(t *testing.T) {
	f := newFixture(t)
	f.begin("orders")
	encode := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	long := strings.Repeat("è", driver.MaxRecordedBody)
	f.send(logged("varco-orders", f.now, attributes{
		driver.CallPath:            "/v2/7?token=abc&color=red&Api_Key=def&key=ghi",
		driver.CallURLPath:         "/orders/7",
		driver.CallConsumer:        "web-shop",
		driver.CallRequestHeaders:  `{"accept":["a","b"],"x-note":"has vk_abc123 inside","x-auth-token":"should not have come","x-varco-pass":"abc"}`,
		driver.CallRequestHidden:   `{"authorization":"","cookie":""}`,
		driver.CallRequestSize:     len(long),
		driver.CallRequestBody:     encode(long),
		driver.CallResponseHeaders: `not json`,
		driver.CallResponseSize:    3,
		driver.CallResponseBody:    encode("\x00\xff\xfe"),
	}), logged("varco-orders", f.now.Add(-time.Second), attributes{
		driver.CallRequestSize: 8, driver.CallRequestBody: encode("vk_abc12"), driver.CallStatus: "",
		// Longer than what is sent, and not text: the Gateway leaves the body out.
		driver.CallResponseSize: 50_000,
	}))
	calls := f.whole("orders")
	first, second := calls[0], calls[1]
	if first.Path != "/orders/7?token=hidden&color=red&Api_Key=hidden&key=hidden" || first.BackendPath != "/v2/7" || first.Consumer != "web-shop" {
		t.Errorf("call = %+v", first)
	}
	want := []recording.Header{
		{Name: "accept", Value: "a"}, {Name: "accept", Value: "b"}, {Name: "authorization", Hidden: true}, {Name: "cookie", Hidden: true},
		{Name: "x-auth-token", Hidden: true}, {Name: "x-note", Value: "has vk_hidden inside"}, {Name: "x-varco-pass", Hidden: true},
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
	if listed := f.of("orders").Calls[0]; listed.Request.Body != "" || listed.Request.Headers != nil {
		t.Error("the list holds the bodies")
	}
}

// The messages of ext_proc, as Envoy writes them.

func field(n protowire.Number, value []byte) []byte {
	return protowire.AppendBytes(protowire.AppendTag(nil, n, protowire.BytesType), value)
}

func headersMessage(n protowire.Number, last bool, headers ...string) []byte {
	var all []byte
	for one := range slices.Chunk(headers, 2) {
		all = append(all, field(1, append(field(1, []byte(one[0])), field(3, []byte(one[1]))...))...)
	}
	return field(n, append(field(1, all), end(3, last)...))
}

func bodyMessage(n protowire.Number, last bool, body string) []byte {
	return field(n, append(field(1, []byte(body)), end(2, last)...))
}

func end(n protowire.Number, last bool) []byte {
	if !last {
		return nil
	}
	return protowire.AppendVarint(protowire.AppendTag(nil, n, protowire.VarintType), 1)
}

func with(t *testing.T, message []byte, attributes map[string]any) []byte {
	t.Helper()
	values, err := structpb.NewStruct(attributes)
	if err != nil {
		t.Fatal(err)
	}
	data, err := proto.Marshal(values)
	if err != nil {
		t.Fatal(err)
	}
	observing := protowire.AppendVarint(protowire.AppendTag(nil, 10, protowire.VarintType), 1)
	return slices.Concat(message, field(fieldAttributes, append(field(1, []byte("envoy.filters.http.ext_proc")), field(2, data)...)), observing)
}

func frame(message []byte) []byte {
	return append(binary.BigEndian.AppendUint32([]byte{0}, uint32(len(message))), message...) //nolint:gosec // small
}

const ordersRoute = "httproute/varco/varco-orders/rule/0/match/0/api_example_test"

// copyServer answers over HTTP/2, as a proxy asks.
func (f *fixture) copyServer() *httptest.Server {
	server := httptest.NewUnstartedServer(f)
	server.EnableHTTP2 = true
	server.StartTLS()
	f.t.Cleanup(server.Close)
	return server
}

// stream is the copy of a call while it passes.
type stream struct {
	t        *testing.T
	body     *io.PipeWriter
	response *http.Response
}

func (f *fixture) stream(server *httptest.Server) *stream {
	f.t.Helper()
	reader, writer := io.Pipe()
	req, err := http.NewRequestWithContext(f.t.Context(), http.MethodPost, server.URL+extProcPath, reader)
	if err != nil {
		f.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/grpc")
	response, err := server.Client().Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { _ = response.Body.Close() })
	return &stream{t: f.t, body: writer, response: response}
}

func (s *stream) send(messages ...[]byte) {
	for _, m := range messages {
		if _, err := s.body.Write(frame(m)); err != nil {
			return // the recorder has closed it
		}
	}
}

// status waits for the end of the stream.
func (s *stream) status() string {
	_, _ = io.Copy(io.Discard, s.response.Body)
	return s.response.Trailer.Get("Grpc-Status")
}

func TestWhatACopyOfEnvoyShows(t *testing.T) {
	f := newFixture(t)
	f.begin("orders")
	server := f.copyServer()

	s := f.stream(server)
	s.send(
		with(t, headersMessage(fieldRequestHeaders, false, ":method", "POST", ":path", "/orders/7?token=abc&a=b", ":authority", "api.example.test",
			"x-varco-pass", "opens", "cookie", "a=b", "x-note", "has vk_abc123 inside"),
			map[string]any{"xds.route_name": ordersRoute, "request.method": "POST", "request.path": "/orders/7?token=abc&a=b"}),
		bodyMessage(fieldRequestBody, false, "hello "), bodyMessage(fieldRequestBody, true, "world"),
		with(t, headersMessage(fieldResponseHeaders, false, ":status", "201", "set-cookie", "s=1", "content-type", "text/plain"),
			map[string]any{"response.code_details": "via_upstream"}),
		bodyMessage(fieldResponseBody, false, strings.Repeat("a", 10_000)), bodyMessage(fieldResponseBody, true, strings.Repeat("b", 10_000)),
	)
	if got := s.status(); got != statusOK {
		t.Errorf("status = %q", got)
	}
	calls := f.whole("orders")
	if len(calls) != 1 {
		t.Fatalf("%d calls", len(calls))
	}
	c := calls[0]
	if c.Method != "POST" || c.Path != "/orders/7?token=hidden&a=b" || c.Status != 201 || c.Error != "" {
		t.Errorf("call = %+v", c)
	}
	if want := []recording.Header{
		{Name: "cookie", Hidden: true}, {Name: "host", Value: "api.example.test"}, {Name: "x-note", Value: "has vk_hidden inside"},
		{Name: "x-varco-pass", Hidden: true},
	}; !slices.Equal(c.Request.Headers, want) {
		t.Errorf("headers = %+v", c.Request.Headers)
	}
	if c.Request.Body != "hello world" || c.Request.Cut || c.Request.Unseen {
		t.Errorf("request = %+v", c.Request)
	}
	if r := c.Response; r.Size != 20_000 || !r.Cut || len(r.Body) != driver.MaxRecordedBody || r.Headers[1] != (recording.Header{Name: "set-cookie", Hidden: true}) {
		t.Errorf("response: %d bytes, cut %v, shown %d, headers %+v", r.Size, r.Cut, len(r.Body), r.Headers)
	}
}

// Of a call that the Gateway refuses before the filter only the answer is copied.
func TestACallThatWasRefusedBeforeTheCopy(t *testing.T) {
	f := newFixture(t)
	f.begin("orders")
	s := f.stream(f.copyServer())
	s.send(with(t, headersMessage(fieldResponseHeaders, false, ":status", "401"), map[string]any{
		"xds.route_name": ordersRoute, "request.method": "GET", "request.path": "/orders?key=abc", "response.code_details": "ext_authz_denied",
	}), bodyMessage(fieldResponseBody, true, "no key"))
	s.status()
	c := f.whole("orders")[0]
	if c.Method != "GET" || c.Path != "/orders?key=hidden" || c.Status != 401 || !c.Request.Unseen || c.Error != "ext_authz_denied" || c.Response.Body != "no key" {
		t.Errorf("call = %+v", c)
	}
}

func TestStreamsThatEndAtOnce(t *testing.T) {
	f := newFixture(t)
	f.begin("orders")
	server := f.copyServer()
	first := func(route string) []byte {
		return with(t, headersMessage(fieldRequestHeaders, false, ":method", "GET", ":path", "/"), map[string]any{"xds.route_name": route})
	}
	for name, tt := range map[string]struct {
		message []byte
		status  string
	}{
		"another route": {first("httproute/varco/varco-orders.2/rule/0/match/0/x"), statusOK},
		"no route":      {headersMessage(fieldRequestHeaders, false, ":path", "/"), statusOK},
		"not ext_proc":  {[]byte{0xff, 0xff}, statusInvalid},
	} {
		s := f.stream(server)
		s.send(tt.message)
		if got := s.status(); got != tt.status {
			t.Errorf("%s: status = %q", name, got)
		}
	}
	if n := f.of("orders").Total; n != 0 {
		t.Errorf("%d calls were kept", n)
	}

	// The copy ends when the call becomes a WebSocket: what follows is not HTTP.
	s := f.stream(server)
	s.send(first(ordersRoute), headersMessage(fieldResponseHeaders, false, ":status", "101"))
	if got := s.status(); got != statusOK || f.of("orders").Calls[0].Status != 101 {
		t.Errorf("status = %q, view = %+v", got, f.of("orders"))
	}

	// And when the recording does, with what was seen.
	s = f.stream(server)
	s.send(first(ordersRoute))
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		f.mu.Lock()
		open := len(f.byID["uid-orders"].open)
		f.mu.Unlock()
		if open == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the copy did not begin")
		}
	}
	if err := f.end("uid-orders", 0, ""); err != nil {
		t.Fatal(err)
	}
	s.status()
	if view := f.of("orders"); view.Total != 2 || view.Calls[0].Status != 0 {
		t.Errorf("view = %+v", view)
	}
	s = f.stream(server)
	s.send(first(ordersRoute))
	s.status()
	if n := f.of("orders").Total; n != 2 {
		t.Errorf("a call after the end was kept: %d", n)
	}
}

func TestNothingRecordedIsLogged(t *testing.T) {
	var log bytes.Buffer
	f := newFixture(t)
	f.options.Logger = slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug}))
	f.begin("orders")
	f.send(logged("varco-orders", f.now, attributes{driver.CallPath: "/find-me"}))
	f.now = f.now.Add(time.Hour)
	f.tidy(t.Context())
	if strings.Contains(log.String(), "find-me") {
		t.Errorf("log = %s", &log)
	}
}

func TestWhatThePanelIsAnswered(t *testing.T) {
	f := newFixture(t)
	panel := f.Panel()
	ask := func(method, path string, body any) *httptest.ResponseRecorder {
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequestWithContext(t.Context(), method, path, bytes.NewReader(data))
		req.Header.Set(recording.PanelHeader, "one")
		rec := httptest.NewRecorder()
		panel.ServeHTTP(rec, req)
		return rec
	}
	one := recording.RecordingsPath + "uid-orders"
	for _, tt := range []struct {
		method, path string
		body         any
		status       int
	}{
		{"GET", one, nil, 404}, {"PUT", one, "no", 400}, {"PUT", one, asked("orders"), 204}, {"POST", one + "/confirm", nil, 204},
		{"GET", one, nil, 200}, {"GET", one + "/calls/1", nil, 404}, {"POST", one + "/abandon", nil, 204},
		{"POST", one + "/end?why=notInPlace", nil, 204}, {"POST", one + "/end", nil, 404},
	} {
		if got := ask(tt.method, tt.path, tt.body).Code; got != tt.status {
			t.Errorf("%s %s = %d, want %d", tt.method, tt.path, got, tt.status)
		}
	}
	var state recording.State
	if err := json.Unmarshal(ask("GET", recording.StatePath, nil).Body.Bytes(), &state); err != nil || state.Panels != 1 {
		t.Errorf("state = %+v, %v", state, err)
	}
	if err := json.Unmarshal(ask("POST", recording.StatePath+"/leave", nil).Body.Bytes(), &state); err != nil || state.Panels != 0 {
		t.Errorf("after the last left: %+v, %v", state, err)
	}
}

// Many large answers at once, on the one connection of a proxy: a stream that is not
// read holds back the others, and with them the calls.
func TestManyLargeAnswersAtOnce(t *testing.T) {
	const calls, size = 60, 1 << 20
	f := newFixture(t)
	f.begin("orders")
	server := f.copyServer()
	done := make(chan string, calls)
	for range calls {
		s := f.stream(server)
		go func() {
			s.send(
				with(t, headersMessage(fieldRequestHeaders, true, ":method", "GET", ":path", "/"), map[string]any{"xds.route_name": ordersRoute}),
				headersMessage(fieldResponseHeaders, false, ":status", "200"),
				bodyMessage(fieldResponseBody, false, strings.Repeat("a", size)), bodyMessage(fieldResponseBody, true, "end"),
			)
			done <- s.status()
		}()
	}
	limit := time.After(20 * time.Second)
	for i := range calls {
		select {
		case got := <-done:
			if got != statusOK {
				t.Errorf("status = %q", got)
			}
		case <-limit:
			t.Fatalf("%d of %d answers were read", i, calls)
		}
	}
	for _, c := range f.whole("orders") {
		if c.Response.Size != size+3 || !c.Response.Cut || len(c.Response.Body) != driver.MaxRecordedBody {
			t.Fatalf("response: %d bytes, cut %v, shown %d", c.Response.Size, c.Response.Cut, len(c.Response.Body))
		}
	}
}
