// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package probe

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mattia33011/varcogateway/internal/certtest"
)

func plain(t *testing.T, h http.HandlerFunc) string {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv.Listener.Addr().String()
}

func TestSendsWhatWasAskedToTheGatewayAlone(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	var asked atomic.Int32
	address := plain(t, func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		body, _ := io.ReadAll(r.Body)
		if r.Host != apiHost || r.RequestURI != "/orders/a%20b?x=1&y=%2F" || r.Method != "PATCH" || string(body) != "hello" ||
			r.Header.Get("Authorization") != "Bearer k" || r.Header.Get("User-Agent") != "varco-test" || r.Header.Get("Accept-Encoding") != "" {
			t.Errorf("request = %s %s %v %q", r.Method, r.RequestURI, r.Header, body)
		}
		w.Header().Set("Location", "http://elsewhere.test/")
		w.WriteHeader(http.StatusFound)
	})
	got := prober(t).sendTo(t.Context(), "http", address, Target{Host: apiHost}, Request{
		Method: "PATCH", Path: "/orders/a%20b", Query: "x=1&y=%2F", Header: http.Header{"Authorization": {"Bearer k"}}, Body: "hello",
	})
	if got.Failure != "" || got.Status != http.StatusFound || asked.Load() != 1 {
		t.Errorf("answer = %+v, asked %d times", got, asked.Load())
	}
}

func TestALongAnswerIsCut(t *testing.T) {
	size := MaxAnswerBytes
	address := plain(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, strings.Repeat("a", size)) })
	for extra, cut := range map[int]bool{0: false, 1: true, 1 << 20: true} {
		size = MaxAnswerBytes + extra
		got := prober(t).sendTo(t.Context(), "http", address, Target{Host: apiHost}, Request{Method: "GET", Path: "/"})
		if got.Cut != cut || len(got.Body) != MaxAnswerBytes {
			t.Errorf("%d more: cut %t, %d bytes", extra, got.Cut, len(got.Body))
		}
	}
}

// A credential is never sent over a connection whose certificate is not good.
func TestNothingIsSentWithoutAGoodCertificate(t *testing.T) {
	root, other := certtest.NewAuthority(t, "root"), certtest.NewAuthority(t, "other")
	now := time.Now()
	for name, tt := range map[string]struct {
		leaf certtest.Leaf
		want string // empty: good
	}{
		"good":         {root.Issue(t, certtest.Options{Names: []string{apiHost}}), ""},
		"other name":   {root.Issue(t, certtest.Options{Names: []string{"other.example.test"}}), "other.example.test"},
		"unknown":      {other.Issue(t, certtest.Options{Names: []string{apiHost}}), "does not trust"},
		"expired":      {root.Issue(t, certtest.Options{Names: []string{apiHost}, NotBefore: now.Add(-48 * time.Hour), NotAfter: now.Add(-time.Hour)}), "expired on"},
		"not yet good": {root.Issue(t, certtest.Options{Names: []string{apiHost}, NotBefore: now.Add(time.Hour), NotAfter: now.Add(48 * time.Hour)}), "not valid before"},
	} {
		t.Run(name, func(t *testing.T) {
			address, requests := serve(t, tt.leaf)
			p, err := New(string(root.PEM()))
			if err != nil {
				t.Fatal(err)
			}
			got := p.sendTo(t.Context(), "https", address, Target{Host: apiHost, TLS: true}, Request{Method: "GET", Path: "/"})
			if tt.want == "" {
				if got.Failure != "" || requests.Load() != 1 {
					t.Errorf("answer = %+v", got)
				}
				return
			}
			if got.Failure != FailedCertificate || !strings.Contains(got.Detail, tt.want) || requests.Load() != 0 {
				t.Errorf("answer = %+v, %d requests", got, requests.Load())
			}
		})
	}
}

// Why nothing was answered is told in words that hold nothing of the request.
func TestFailuresNeverRepeatTheRequest(t *testing.T) {
	const secret = "s3cr3t"
	hangUp := plain(t, func(w http.ResponseWriter, _ *http.Request) {
		c, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			_ = c.Close()
		}
	})
	for name, tt := range map[string]struct {
		scheme, address string
		want            FailureKind
	}{
		"refused":  {"http", "127.0.0.1:1", FailedConnection},
		"unknown":  {"http", "gateway.invalid:80", FailedConnection},
		"hung up":  {"http", hangUp, FailedConnection},
		"no TLS":   {"https", hangUp, FailedTLS},
		"nonsense": {"http", "a b:80", FailedConnection},
	} {
		t.Run(name, func(t *testing.T) {
			got := prober(t).sendTo(t.Context(), tt.scheme, tt.address, Target{Host: apiHost, TLS: tt.scheme == "https"}, Request{
				Method: "GET", Path: "/" + secret, Query: secret, Header: http.Header{"X": {secret}}, Body: secret,
			})
			if got.Failure != tt.want || got.Detail == "" || strings.Contains(got.Detail, secret) {
				t.Errorf("answer = %+v", got)
			}
		})
	}
}
