// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package probe

import (
	"encoding/pem"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

func TestOutcomes(t *testing.T) {
	for status, want := range map[int]Outcome{
		200: Answered, 204: Answered, 302: Answered,
		401: Refused,
		400: Unexpected, 429: Unexpected, 403: Unexpected, 404: Unexpected, 500: Unexpected, 503: Unexpected,
	} {
		if got := classify(status, nil, Target{}); got.Outcome != want || got.Status != status {
			t.Errorf("status %d = %+v, want %v", status, got, want)
		}
	}
}

// The status of a Gateway that cannot check a Key is told apart only when the
// driver says that it has one: otherwise it is a status like the others.
func TestAGatewayThatCannotCheckAKeyIsUndecided(t *testing.T) {
	known := Target{UndecidedStatus: 503}
	for status, want := range map[int]Outcome{503: Undecided, 500: Unexpected, 200: Answered, 401: Refused} {
		if got := classify(status, nil, known); got.Outcome != want || got.Status != status {
			t.Errorf("status %d = %+v, want %v", status, got, want)
		}
	}
}

// A route that is open to a backend that answers 401 by itself looks refused
// to whoever reads the status alone. With the refusal of the Gateway known, a
// 401 is a refusal only if it carries it.
func TestA401OfABackendIsNotTheRefusalOfTheGateway(t *testing.T) {
	const refusal = "authentication failed"
	for name, test := range map[string]struct {
		body    string
		known   string
		want    Outcome
		foreign bool
	}{
		"the Gateway":                              {refusal, refusal, Refused, false},
		"the Gateway, a new line":                  {refusal + "\n", refusal, Refused, false},
		"a backend with no body":                   {"", refusal, Unexpected, true},
		"a backend with its own message":           {`{"error":"unauthorized"}`, refusal, Unexpected, true},
		"a longer body that starts as the refusal": {refusal + " for the user bob", refusal, Unexpected, true},
		"no refusal known, any 401 is one":         {`{"error":"unauthorized"}`, "", Refused, false},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(test.body))
			}))
			defer srv.Close()
			got := prober(t).send(t.Context(), "http", srv.Listener.Addr().String(),
				Target{Address: "gateway.test", Host: "api.example.test", PathPrefix: "/orders", RefusalBody: test.known})
			if got.Outcome != test.want || got.ForeignRefusal != test.foreign || got.Status != http.StatusUnauthorized {
				t.Errorf("result = %+v", got)
			}
		})
	}
}

func prober(t *testing.T) *HTTP {
	t.Helper()
	p, err := New("")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// The request carries the host and the path of the API, no credential, and a
// redirect is an answer, not something to follow.
func TestRequestHasNoCredentialAndFollowsNoRedirect(t *testing.T) {
	var seen *http.Request
	followed := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/elsewhere" {
			followed = true
			return
		}
		seen = r
		http.Redirect(w, r, "/elsewhere", http.StatusFound)
	}))
	defer srv.Close()
	got := prober(t).send(t.Context(), "http", srv.Listener.Addr().String(),
		Target{Address: "gateway.test", Host: "api.example.test", PathPrefix: "/orders"})
	if got.Outcome != Answered || got.Status != http.StatusFound {
		t.Fatalf("result = %+v", got)
	}
	if followed {
		t.Error("the redirect was followed")
	}
	if seen.Host != "api.example.test" || seen.URL.Path != "/orders" || seen.Method != http.MethodGet {
		t.Errorf("request = %s %s host %s", seen.Method, seen.URL.Path, seen.Host)
	}
	for _, name := range []string{"Authorization", "Cookie", "X-Api-Key", "Proxy-Authorization"} {
		if seen.Header.Get(name) != "" {
			t.Errorf("the request carries %s", name)
		}
	}
}

// What the API says only reaches the Host header and the path of the request:
// the connection goes where the configuration says, whatever it holds.
func TestHostAndPathOfTheAPINeverChooseTheConnection(t *testing.T) {
	var path, host string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, host = r.URL.EscapedPath(), r.Host
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	got := prober(t).send(t.Context(), "http", srv.Listener.Addr().String(),
		Target{Address: "gateway.test", Host: "evil.test", PathPrefix: "//attacker.test/x?q=1#f"})
	if got.Outcome != Refused {
		t.Fatalf("result = %+v", got)
	}
	if host != "evil.test" {
		t.Errorf("host = %q", host)
	}
	if path != "//attacker.test/x%3Fq=1%23f" {
		t.Errorf("path = %q", path)
	}
}

func TestNothingAnsweringIsUnreachable(t *testing.T) {
	closed := httptest.NewServer(http.NotFoundHandler())
	addr := closed.Listener.Addr().String()
	closed.Close()
	if got := prober(t).send(t.Context(), "http", addr, Target{Address: "x", Host: "h.example.test", PathPrefix: "/"}); got.Outcome != Unreachable {
		t.Errorf("closed port: %+v", got)
	}
	if got := prober(t).Probe(t.Context(), Target{}); got.Outcome != Unreachable {
		t.Errorf("empty target: %+v", got)
	}
}

func TestASlowGatewayIsUnreachableAndBounded(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer srv.Close()
	defer close(release)
	started := time.Now()
	got := prober(t).send(t.Context(), "http", srv.Listener.Addr().String(),
		Target{Address: "x", Host: "h.example.test", PathPrefix: "/"})
	if got.Outcome != Unreachable {
		t.Errorf("result = %+v", got)
	}
	if elapsed := time.Since(started); elapsed > Timeout+2*time.Second {
		t.Errorf("took %s", elapsed)
	}
}

func TestBadCABundle(t *testing.T) {
	if _, err := New("nonsense"); err == nil {
		t.Error("a bundle without a certificate must be refused")
	}
}

// With a CA bundle the Gateway is trusted by the name of the host of the API,
// and without it an unknown authority is not: the request is still sent and
// judged, and the certificate is told beside the answer.
func TestHTTPSUsesTheBundleAndTheHostName(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	bundle := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}))
	trusting, err := New(bundle)
	if err != nil {
		t.Fatal(err)
	}
	// The certificate of the test server is for example.com.
	target := Target{Address: "gateway.test", TLS: true, Host: "example.com", PathPrefix: "/"}
	if got := trusting.send(t.Context(), "https", srv.Listener.Addr().String(), target); got.Outcome != Refused || got.Certificate != nil {
		t.Errorf("with the bundle: %+v", got)
	}
	got := prober(t).send(t.Context(), "https", srv.Listener.Addr().String(), target)
	if got.Outcome != Refused || got.Certificate == nil || got.Certificate.Problem != UnknownAuthority {
		t.Errorf("without the bundle: %+v", got)
	}
	target.Host = "other.example.test"
	got = trusting.send(t.Context(), "https", srv.Listener.Addr().String(), target)
	if got.Certificate == nil || got.Certificate.Problem != WrongName {
		t.Errorf("wrong name: %+v", got)
	}
}

// A port of the configuration replaces the standard one, and only the port.
func TestAConfiguredPortIsUsed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	_, port, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		t.Fatal(err)
	}
	got := prober(t).Probe(t.Context(), Target{Address: "127.0.0.1", Port: n, Host: "api.example.test", PathPrefix: "/x"})
	if got.Outcome != Refused {
		t.Errorf("result = %+v", got)
	}
}
