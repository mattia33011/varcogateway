// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package probe

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// The limits of a request that a person sends to try an API.
const (
	RequestTimeout = 30 * time.Second
	MaxAnswerBytes = 256 << 10
)

// Request is what a person sends to try an API. Unlike the request without a
// key it may carry a credential, so nothing of it is sent over a connection
// whose certificate is not good, and nothing of it is ever part of an error.
type Request struct {
	Method string
	// Path is the whole path, escaped, and Query the query without its mark.
	Path, Query string
	Header      http.Header
	Body        string
}

// FailureKind is why nothing was answered.
type FailureKind string

// What can fail, in the order in which it happens.
const (
	FailedConnection  FailureKind = "connection"
	FailedTLS         FailureKind = "tls"
	FailedCertificate FailureKind = "certificate"
	FailedTimeout     FailureKind = "timeout"
)

// Answer is what came back.
type Answer struct {
	// Failure is empty when something answered. Detail says more of it, in words
	// that hold nothing of the request.
	Failure  FailureKind
	Detail   string
	Status   int
	Header   http.Header
	Body     []byte
	Cut      bool
	Duration time.Duration
}

// badCertificate stops a handshake.
type badCertificate struct{ fault *Fault }

func (e badCertificate) Error() string { return "the certificate is " + e.fault.Problem.String() }

// Send sends a request to the Gateway of the target, and nowhere else, as Probe
// does: no proxy, no redirect followed.
func (p *HTTP) Send(ctx context.Context, t Target, r Request) Answer {
	scheme, port := "http", 80
	if t.TLS {
		scheme, port = "https", 443
	}
	if t.Port > 0 {
		port = t.Port
	}
	return p.sendTo(ctx, scheme, net.JoinHostPort(t.Address, strconv.Itoa(port)), t, r)
}

func (p *HTTP) sendTo(ctx context.Context, scheme, hostPort string, t Target, r Request) Answer {
	start := time.Now()
	failed := func(kind FailureKind, detail string) Answer {
		return Answer{Failure: kind, Detail: detail, Duration: time.Since(start)}
	}
	ctx, cancel := context.WithTimeout(ctx, RequestTimeout)
	defer cancel()
	decoded, err := url.PathUnescape(r.Path)
	if err != nil {
		return failed(FailedConnection, "The path is not valid.")
	}
	target := url.URL{Scheme: scheme, Host: hostPort, Path: decoded, RawPath: r.Path, RawQuery: r.Query}
	request, err := http.NewRequestWithContext(ctx, r.Method, target.String(), strings.NewReader(r.Body))
	if err != nil {
		// Not told: the error repeats the address.
		return failed(FailedConnection, "The request could not be built.")
	}
	request.Host = t.Host
	request.Header = r.Header.Clone()
	if request.Header == nil {
		request.Header = http.Header{}
	}
	if request.Header.Get("User-Agent") == "" {
		request.Header.Set("User-Agent", "varco-test")
	}

	transport := &http.Transport{
		Proxy:             nil,
		DisableKeepAlives: true,
		// What was answered is shown as it came.
		DisableCompression: true,
		DialContext:        (&net.Dialer{Timeout: RequestTimeout}).DialContext,
		TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS12, ServerName: t.Host,
			InsecureSkipVerify: true, //nolint:gosec // verified below, and the handshake fails if it is not good
			VerifyConnection: func(state tls.ConnectionState) error {
				if fault, _ := p.verify(state.PeerCertificates, t.Host, time.Now()); fault != nil {
					return badCertificate{fault}
				}
				return nil
			},
		},
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	response, err := client.Do(request)
	if err != nil {
		kind, detail := whyFailed(ctx, err)
		return failed(kind, detail)
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(response.Body, MaxAnswerBytes+1))
	if err != nil && ctx.Err() != nil {
		return failed(FailedTimeout, "The answer had started, but it was not complete within 30 seconds.")
	}
	answer := Answer{
		Status: response.StatusCode, Header: response.Header, Body: body,
		// An answer that breaks off is shown as far as it came.
		Cut: err != nil, Duration: time.Since(start),
	}
	if len(body) > MaxAnswerBytes {
		answer.Body, answer.Cut = body[:MaxAnswerBytes], true
	}
	return answer
}

// whyFailed tells what failed. The errors of the library hold the address with
// its query: only words of Varco are used.
func whyFailed(ctx context.Context, err error) (FailureKind, string) {
	var certificate badCertificate
	var record tls.RecordHeaderError
	var alert tls.AlertError
	var name *net.DNSError
	var operation *net.OpError
	switch {
	case errors.As(err, &certificate):
		return FailedCertificate, "Nothing was sent: " + certificate.fault.Words() + "."
	case ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded):
		return FailedTimeout, "Nothing answered within 30 seconds."
	case errors.As(err, &record), errors.Is(err, http.ErrSchemeMismatch):
		return FailedTLS, "The Gateway does not speak TLS on this port."
	case errors.As(err, &alert), errors.As(err, &operation) && operation.Op == "remote error":
		return FailedTLS, "The Gateway refused the TLS connection for this host."
	case errors.As(err, &name):
		return FailedConnection, "The address of the Gateway in the configuration (probeAddress) cannot be resolved."
	case errors.Is(err, syscall.ECONNREFUSED):
		return FailedConnection, "The Gateway refused the connection."
	}
	return FailedConnection, "The connection to the Gateway failed or was closed before an answer."
}

// Words says what is wrong with a certificate.
func (f *Fault) Words() string {
	const day = "2006-01-02 15:04 MST"
	switch f.Problem {
	case Expired:
		return "the certificate of the host expired on " + f.NotAfter.UTC().Format(day)
	case NotYetValid:
		return "the certificate of the host is not valid before " + f.NotBefore.UTC().Format(day)
	case WrongName:
		return "the certificate is not for this host, but for " + strings.Join(f.Names, ", ")
	case UnknownAuthority:
		return "the certificate of the host is signed by an authority that Varco does not trust"
	case Unusable:
	}
	return "the certificate of the host cannot be used"
}
