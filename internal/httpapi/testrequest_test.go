// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/driver"
	"github.com/mattia33011/varcogateway/internal/probe"
)

// fakeSender keeps what it was asked to send.
type fakeSender struct {
	target  probe.Target
	request probe.Request
	answer  func() probe.Answer
	sent    int
}

func (f *fakeSender) Send(_ context.Context, t probe.Target, r probe.Request) probe.Answer {
	f.target, f.request = t, r
	f.sent++
	return f.answer()
}

func answering(status int, contentType, body string) func() probe.Answer {
	return func() probe.Answer {
		return probe.Answer{Status: status, Header: http.Header{"Content-Type": {contentType}, "X-Two": {"a", "b"}}, Body: []byte(body)}
	}
}

// testPanel has a deployed Protected API and a Public one on a Gateway that can
// be reached.
func testPanel(t *testing.T) (*panel, *fakeSender, *bytes.Buffer) {
	t.Helper()
	sender, logs := &fakeSender{answer: answering(200, "application/json", `{"ok":true}`)}, &bytes.Buffer{}
	p := newPanel(t, func(o *Options) {
		g := testGateways()
		g[0].ProbeAddress, g[0].ProbePort = "gateway.infra.svc", 8443
		g[0].Capabilities = driver.Capabilities{RefusalBody: "authentication failed", ThrottleBody: "rate limit exceeded"}
		o.Gateways, o.Sender = g, sender
		o.Logger = slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	})
	for name, protection := range map[string]v1alpha1.Protection{
		"orders": v1alpha1.ProtectionProtected, "open": v1alpha1.ProtectionPublic,
	} {
		e := p.exposure("/"+name, protection)
		e.Address.Host, e.RewritePrefix = "secure.example.test", "/v1"
		p.api(name, v1alpha1.ApiSpec{Draft: *p.exposure("/changed", protection), Deployed: e})
	}
	p.api("sketch", v1alpha1.ApiSpec{Draft: *p.exposure("/sketch", v1alpha1.ProtectionPublic)})
	return p, sender, logs
}

func TestTestRequest(t *testing.T) {
	p, sender, _ := testPanel(t)
	var got TestResult
	rec := p.call("POST", "/apis/orders/test-request", `{"method":"POST","path":"list/a%20b","query":"q=1&x=%2F",
		"headers":[{"name":"x-trace","value":"1"},{"name":"X-Trace","value":"2"}],"key":"vk_abc","body":"hello"}`, http.StatusOK, &got)
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("headers = %v", rec.Header())
	}
	if r := sender.request; r.Method != "POST" || r.Path != "/orders/list/a%20b" || r.Query != "q=1&x=%2F" || r.Body != "hello" ||
		r.Header.Get("Authorization") != "Bearer vk_abc" || !slices.Equal(r.Header["X-Trace"], []string{"1", "2"}) {
		t.Errorf("sent = %+v", r)
	}
	if g := sender.target; g.Address != "gateway.infra.svc" || g.Port != 8443 || !g.TLS || g.Host != "secure.example.test" {
		t.Errorf("target = %+v", g)
	}
	if got.Url != "https://secure.example.test/orders/list/a%20b" || *got.BackendPath != "/v1/list/a%20b" || *got.Status != 200 ||
		*got.Body != `{"ok":true}` || got.AnsweredBy != nil || len(got.Headers) != 3 || got.Failure != nil {
		t.Errorf("answer = %+v", got)
	}

	// Who refused: the Gateway, or something that answers alike.
	for body, want := range map[string]TestResultAnsweredBy{
		"authentication failed\n": TestResultAnsweredByGateway, "please log in": TestResultAnsweredByOther,
	} {
		sender.answer = answering(401, "text/plain", body)
		got = TestResult{}
		p.call("POST", "/apis/orders/test-request", `{"method":"GET"}`, http.StatusOK, &got)
		if got.AnsweredBy == nil || *got.AnsweredBy != want {
			t.Errorf("%q: %v", body, got.AnsweredBy)
		}
	}
	// A 401 of a Public API comes from its backend.
	got = TestResult{}
	p.call("POST", "/apis/open/test-request", `{"method":"GET"}`, http.StatusOK, &got)
	if got.AnsweredBy != nil {
		t.Errorf("answered by %v", *got.AnsweredBy)
	}

	// What is not text is only measured.
	sender.answer = answering(200, "image/png", "\x89PNG\x00")
	got = TestResult{}
	p.call("POST", "/apis/open/test-request", `{"method":"GET"}`, http.StatusOK, &got)
	if got.Body != nil || *got.BodySize != 5 || *got.ContentType != "image/png" {
		t.Errorf("answer = %+v", got)
	}

	// Nothing answered: it is an answer of Varco, and a failure in the history.
	sender.answer = func() probe.Answer {
		return probe.Answer{Failure: probe.FailedCertificate, Detail: "Nothing was sent."}
	}
	got = TestResult{}
	p.call("POST", "/apis/open/test-request", `{"method":"DELETE"}`, http.StatusOK, &got)
	if got.Failure == nil || got.Failure.Message != "Nothing was sent." || got.Status != nil {
		t.Errorf("answer = %+v", got)
	}
	log := entries(t, p.db)
	if log[len(log)-1] != "api.test api name=open related= failure" || log[0] != "api.test api name=orders related= success" {
		t.Errorf("history = %q", log)
	}
	var page historyPage
	p.call("GET", "/history", "", http.StatusOK, &page)
	last, first := page.Items[0], page.Items[len(page.Items)-1]
	if *last.Method != "DELETE" || last.Status != nil || *first.Method != "POST" || *first.Status != 200 {
		t.Errorf("history = %+v, %+v", last, first)
	}
}

func TestTestRequestOfThePreviousAddress(t *testing.T) {
	p, sender, _ := testPanel(t)
	body := `{"method":"GET","previousAddress":true,"path":"/x"}`
	p.refused("POST", "/apis/orders/test-request", body, http.StatusConflict, ProblemCodeNotDeployed)
	before := p.exposure("/before", v1alpha1.ProtectionProtected).Address
	p.observe("orders", v1alpha1.ApiStatus{State: v1alpha1.ApiStateReady, PreviousAddress: before})
	var got TestResult
	p.call("POST", "/apis/orders/test-request", body, http.StatusOK, &got)
	if sender.request.Path != "/before/x" || sender.target.Host != "api.example.test" || sender.target.TLS || got.BackendPath != nil {
		t.Errorf("sent = %+v to %+v", sender.request, sender.target)
	}
	p.refused("POST", "/apis/sketch/test-request", `{"method":"GET"}`, http.StatusConflict, ProblemCodeNotDeployed)
}

// Whatever is written in the path, the request stays below the prefix.
func TestTestPath(t *testing.T) {
	for in, want := range map[string]string{
		"": "/orders", "/": "/orders/", "a/b": "/orders/a/b", "/a%20b": "/orders/a%20b", "/caffè": "/orders/caff%C3%A8",
		"/a..b/...": "/orders/a..b/...", "/100%25": "/orders/100%25", "//x": "/orders//x",
	} {
		if got, message := testPath("/orders", in); got != want || message != "" {
			t.Errorf("%q: %q %q, want %q", in, got, message, want)
		}
	}
	for _, in := range []string{
		"/..", "../x", "/a/../../x", "/.", "/%2e%2e/x", "/%2E./x", "/%252e%252e/x", "/..;a=b/x", "/%2e%2e;x/y",
		"/a%2fb", "/a%5cb", "/a\\b", "/a%252fb", "/a?b", "/a#b", "/a%0d%0ab", "/a\nb", "/%zz",
	} {
		if got, message := testPath("/orders", in); message == "" {
			t.Errorf("%q becomes %q", in, got)
		}
	}
	if got, _ := testPath("/", "/x"); got != "/x" {
		t.Errorf("root = %q", got)
	}
}

func TestTestRequestThatIsNotValid(t *testing.T) {
	p, sender, _ := testPanel(t)
	for name, tt := range map[string]struct{ api, body, field string }{
		"way out":              {"orders", `"path":"/../open"`, "path"},
		"query with a space":   {"orders", `"query":"a b"`, "query"},
		"host":                 {"orders", `"headers":[{"name":"X-A","value":"1"},{"name":"host","value":"x"}]`, "headers.1.name"},
		"framing":              {"orders", `"headers":[{"name":"transfer-encoding","value":"chunked"}]`, "headers.0.name"},
		"authorization":        {"orders", `"headers":[{"name":"authorization","value":"x"}]`, "headers.0.name"},
		"header with a line":   {"orders", `"headers":[{"name":"X-A","value":"a\r\nHost: b"}]`, "headers.0.value"},
		"not a header":         {"orders", `"headers":[{"name":"X A","value":"a"}]`, "headers.0.name"},
		"key of a Public API":  {"open", `"key":"vk_a"`, "key"},
		"key with a line":      {"orders", `"key":"a\r\nb"`, "key"},
		"body that is too big": {"orders", `"body":"` + strings.Repeat("è", 40<<10) + `"`, "body"},
	} {
		t.Run(name, func(t *testing.T) {
			got := p.refused("POST", "/apis/"+tt.api+"/test-request", `{"method":"GET",`+tt.body+`}`,
				http.StatusUnprocessableEntity, ProblemCodeValidationFailed)
			if !slices.Equal(fields(got), []string{tt.field}) {
				t.Errorf("fields = %q", fields(got))
			}
		})
	}
	if sender.sent != 0 {
		t.Errorf("%d were sent", sender.sent)
	}
	// A Public API may read its own Authorization.
	p.call("POST", "/apis/open/test-request", `{"method":"GET","headers":[{"name":"Authorization","value":"Basic x"}]}`, http.StatusOK, nil)
}

func TestOneTestRequestAtATime(t *testing.T) {
	p, sender, _ := testPanel(t)
	waiting, goOn, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	sender.answer = func() probe.Answer {
		close(waiting)
		<-goOn
		return probe.Answer{Status: 204}
	}
	go func() {
		defer close(done)
		p.call("POST", "/apis/orders/test-request", `{"method":"GET"}`, http.StatusOK, nil)
	}()
	<-waiting
	p.refused("POST", "/apis/open/test-request", `{"method":"GET"}`, http.StatusConflict, ProblemCodeTestInProgress)
	close(goOn)
	<-done
	sender.answer = answering(200, "text/plain", "")
	p.call("POST", "/apis/open/test-request", `{"method":"GET"}`, http.StatusOK, nil)
}

// Nothing of what a person sends is written anywhere, whatever happens to it.
func TestNothingOfATestRequestIsWrittenDown(t *testing.T) {
	p, sender, logs := testPanel(t)
	const secret = "s3cr3t"
	body := func(rest string) string {
		return `{"method":"GET","path":"/` + secret + `-path","query":"q=` + secret + `-query","body":"` + secret + `-body",
			"headers":[{"name":"X-A","value":"` + secret + `-header"}],"key":"` + secret + `-key"` + rest + `}`
	}
	const path = "/apis/orders/test-request"
	p.call("POST", path, body(""), http.StatusOK, nil)
	sender.answer = func() probe.Answer { return probe.Answer{Failure: probe.FailedTimeout, Detail: "Nothing answered."} }
	p.call("POST", path, body(""), http.StatusOK, nil)
	// Refusals neither, those of the contract included.
	refused := []string{
		body(`,"previousAddress":true`),
		strings.Replace(body(""), secret+"-key", secret+` key\n`, 1),
		strings.Replace(body(""), secret+"-key", strings.Repeat(secret, 200), 1),
		strings.Replace(body(""), secret+"-path", secret+"/..", 1),
		strings.Replace(body(""), `"GET"`, `"`+secret+`"`, 1),
		body("")[:120],
	}
	for i, b := range refused {
		_, problem := do(t, p.handler, request("POST", BasePath+path, b))
		if problem.Status < 400 || strings.Contains(marshal(t, problem), secret) {
			t.Errorf("%d: %+v", i, problem)
		}
	}
	if strings.Contains(logs.String(), secret) || strings.Contains(dumpHistory(t, p), secret) {
		t.Errorf("written down: %s %s", logs, dumpHistory(t, p))
	}
}

// The same cases as the panel shows, with the prefix alone too.
func TestBackendPath(t *testing.T) {
	for _, c := range []struct{ path, prefix, rewrite, want string }{
		{"/meta/orders", "/meta/orders", "", "/meta/orders"},
		{"/meta/orders/send", "/meta/orders", "", "/meta/orders/send"},
		{"/meta/orders", "/meta/orders", "/", "/"},
		{"/meta/orders/send", "/meta/orders", "/", "/send"},
		{"/meta/orders", "/meta/orders", "/v2", "/v2"},
		{"/meta/orders/send", "/meta/orders/", "/v2/", "/v2/send"},
		{"/send", "/", "/v2", "/v2/send"},
	} {
		if got := backendPath(c.path, c.prefix, c.rewrite); got != c.want {
			t.Errorf("backendPath(%q, %q, %q) = %q, want %q", c.path, c.prefix, c.rewrite, got, c.want)
		}
	}
}
