// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package probe

import (
	"crypto/tls"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mattia33011/varcogateway/internal/certtest"
)

const apiHost = "api.example.test"

// serve starts a TLS server with a certificate chain, answering 401 as a
// Gateway does, and counts the requests that reach it.
func serve(t *testing.T, leaf certtest.Leaf) (address string, requests *atomic.Int32) {
	t.Helper()
	requests = &atomic.Int32{}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{leaf.KeyPair(t)}, MinVersion: tls.VersionTLS12}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv.Listener.Addr().String(), requests
}

// Every way a certificate can be wrong is told by itself, for the request
// without a key and for the handshake alone, and a good one is not told at all.
func TestEveryCertificateProblemIsTold(t *testing.T) {
	root := certtest.NewAuthority(t, "root")
	inter := root.Intermediate(t, "intermediate")
	other := certtest.NewAuthority(t, "other")
	now := time.Now()
	named := func(names ...string) certtest.Options { return certtest.Options{Names: names} }
	lasting := func(names string, from, to time.Duration) certtest.Options {
		return certtest.Options{Names: []string{names}, NotBefore: now.Add(from), NotAfter: now.Add(to)}
	}

	tests := map[string]struct {
		leaf    certtest.Leaf
		trusted *certtest.Authority // nil: no configured authority
		want    Problem             // zero: a good certificate
		names   []string
	}{
		"valid, authority configured":         {leaf: root.Issue(t, named(apiHost)), trusted: root},
		"valid through an intermediate":       {leaf: inter.Issue(t, named(apiHost)), trusted: root},
		"valid wildcard of the domain":        {leaf: root.Issue(t, named("*.example.test")), trusted: root},
		"expired":                             {leaf: root.Issue(t, lasting(apiHost, -48*time.Hour, -24*time.Hour)), trusted: root, want: Expired},
		"not yet valid":                       {leaf: root.Issue(t, lasting(apiHost, 24*time.Hour, 48*time.Hour)), trusted: root, want: NotYetValid},
		"another name":                        {leaf: root.Issue(t, named("other.example.test")), trusted: root, want: WrongName, names: []string{"other.example.test"}},
		"a wildcard of another domain":        {leaf: root.Issue(t, named("*.example.org")), trusted: root, want: WrongName, names: []string{"*.example.org"}},
		"unknown authority":                   {leaf: other.Issue(t, named(apiHost)), trusted: root, want: UnknownAuthority},
		"authority not configured":            {leaf: root.Issue(t, named(apiHost)), want: UnknownAuthority},
		"intermediate missing from the chain": {leaf: inter.Issue(t, certtest.Options{Names: []string{apiHost}, WithoutIntermediates: true}), trusted: root, want: UnknownAuthority},
		"an extra authority makes it valid":   {leaf: other.Issue(t, named(apiHost)), trusted: other},
		"expired and for another name":        {leaf: root.Issue(t, lasting("other.example.test", -48*time.Hour, -time.Hour)), trusted: root, want: Expired},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			address, requests := serve(t, tt.leaf)
			bundle := ""
			if tt.trusted != nil {
				bundle = string(tt.trusted.PEM())
			}
			p, err := New(bundle)
			if err != nil {
				t.Fatal(err)
			}
			target := Target{Address: "gateway.test", Host: apiHost, TLS: true, PathPrefix: "/"}

			got := p.send(t.Context(), "https", address, target)
			if got.Outcome != Refused {
				t.Errorf("the request is judged whatever the certificate: %+v", got)
			}
			check := func(what string, fault *Fault) {
				t.Helper()
				switch {
				case tt.want == 0 && fault != nil:
					t.Errorf("%s: a good certificate is told: %+v", what, fault)
				case tt.want != 0 && (fault == nil || fault.Problem != tt.want):
					t.Errorf("%s: fault = %+v, want %s", what, fault, tt.want)
				case fault != nil && tt.names != nil && strings.Join(fault.Names, ",") != strings.Join(tt.names, ","):
					t.Errorf("%s: names = %v, want %v", what, fault.Names, tt.names)
				}
			}
			check("request", got.Certificate)

			before := requests.Load()
			seen := p.handshake(t.Context(), address, target)
			if !seen.Reached {
				t.Fatal("the handshake was not made")
			}
			check("handshake", seen.Fault)
			if requests.Load() != before {
				t.Error("a handshake sends no request: a Public API must not be called to look at its certificate")
			}
			if tt.want == 0 && seen.Validity.NotAfter.IsZero() {
				t.Error("the last day of a good certificate is told")
			}
		})
	}
}

// A server that is not there, or that does not speak TLS, is not a certificate
// problem: nothing is known.
func TestNothingToVerifyIsNotAProblem(t *testing.T) {
	p := prober(t)
	target := Target{Address: "127.0.0.1", Port: 1, Host: apiHost, TLS: true}
	if got := p.Certificate(t.Context(), target); got.Reached || got.Fault != nil {
		t.Errorf("no server: %+v", got)
	}
	if got := p.Probe(t.Context(), target); got.Outcome != Unreachable || got.Certificate != nil {
		t.Errorf("no server: %+v", got)
	}
	plain := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer plain.Close()
	if got := p.handshake(t.Context(), plain.Listener.Addr().String(), target); got.Reached || got.Fault != nil {
		t.Errorf("not TLS: %+v", got)
	}
}

// The message of a failed certificate comes from the dates and names the
// certificate publishes.
func TestTheFaultCarriesTheDates(t *testing.T) {
	root := certtest.NewAuthority(t, "root")
	end := time.Now().Add(-time.Hour).Truncate(time.Second)
	leaf := root.Issue(t, certtest.Options{Names: []string{apiHost}, NotBefore: end.Add(-24 * time.Hour), NotAfter: end})
	address, _ := serve(t, leaf)
	p, err := New(string(root.PEM()))
	if err != nil {
		t.Fatal(err)
	}
	got := p.handshake(t.Context(), address, Target{Address: "gateway.test", Host: apiHost, TLS: true})
	if got.Fault == nil || got.Fault.Problem != Expired || !got.Fault.NotAfter.Equal(end) || !got.Validity.NotAfter.Equal(end) {
		t.Errorf("fault = %+v", got)
	}
}

// The date that counts is that of the certificate that ends first, with its own
// life: a renewed certificate under an intermediate that is about to end fails
// with it. The root is nobody's business but that of who verifies.
func TestTheChainEndsWithItsFirstCertificateToEnd(t *testing.T) {
	root := certtest.NewAuthority(t, "root")
	inter := root.Intermediate(t, "intermediate")
	p, err := New(string(root.PEM()))
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		leaf         certtest.Leaf
		end          time.Time
		intermediate bool
	}{
		"the certificate ends first": {inter.Issue(t, certtest.Options{
			Names: []string{apiHost}, NotAfter: time.Now().Add(time.Hour),
		}), time.Now().Add(time.Hour), false},
		"the intermediate ends first": {inter.Issue(t, certtest.Options{
			Names: []string{apiHost}, NotAfter: time.Now().Add(72 * time.Hour),
		}), inter.Cert.NotAfter, true},
		"the root ends first": {root.Issue(t, certtest.Options{
			Names: []string{apiHost}, NotAfter: time.Now().Add(72 * time.Hour),
		}), time.Now().Add(72 * time.Hour), false},
	} {
		t.Run(name, func(t *testing.T) {
			address, _ := serve(t, c.leaf)
			target := Target{Address: "gateway.test", Host: apiHost, TLS: true, PathPrefix: "/"}
			for what, got := range map[string]Validity{
				"handshake": p.handshake(t.Context(), address, target).Validity,
				"request":   p.send(t.Context(), "https", address, target).Validity,
			} {
				if got.Intermediate != c.intermediate || got.NotAfter.Sub(c.end).Abs() > 5*time.Second {
					t.Errorf("%s: validity = %+v, want the end %s", what, got, c.end)
				}
				if got.NotBefore.IsZero() {
					t.Errorf("%s: no start", what)
				}
			}
		})
	}
}
