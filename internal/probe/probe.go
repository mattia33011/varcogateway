// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

// Package probe sends the request without a key that tells whether a Protected
// API refuses what it must refuse.
//
// The request goes to the address the configuration gives for the Gateway
// (probeAddress) and nowhere else: the host and the path of the API are only
// written into the Host header and the path of the request, so an API cannot
// make Varco connect to an address of its choosing. Nothing is sent that could
// open a route: no credential of any kind, and a Key is never available to
// Varco anyway. Redirects are not followed, proxies of the environment are not
// used, every connection is new, and the whole request has a time limit.
//
// Over TLS the certificate is verified against the system authorities and the
// optional configured one, for the name of the host of the API (also the server
// name), its dates and its chain. A certificate that fails does not stop the
// request, which carries no credential: the protection is judged by what it
// answers, and the certificate is reported beside it (Result.Certificate), so
// that a bad certificate is never taken for a refusal, nor hides a route that
// answers.
package probe

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/mattia33011/varcogateway/internal/driver"
)

// Timeout bounds a whole request: connecting, handshaking and the answer.
const Timeout = 5 * time.Second

// Outcome is what a request without a key found.
type Outcome int

const (
	// Unreachable means no answer was got: nothing is known about the route.
	Unreachable Outcome = iota
	// Refused means the Gateway answered 401, as a Protected API must.
	Refused
	// Answered means the route answered with a success or a redirect, which
	// means it let a request without a key through.
	Answered
	// Throttled means the Gateway answered 429 with its own body: its rate limit
	// refused the request before anything was learned of the protection. The
	// route is not known to be open, and it is not known to refuse either. A 429
	// with another body, or with no body known, is Unexpected: a backend can
	// answer it as well.
	Throttled
	// Undecided means the Gateway refused the request because it could not ask
	// whether a Key is valid: it refuses everybody, and proves nothing of what it
	// does when it can.
	Undecided
	// Unexpected means an answer that is neither: it does not prove the
	// protection, and it may be only a route that is not yet in effect.
	Unexpected
)

// Problem is what is wrong with the certificate a host is served with.
type Problem int

const (
	// Expired is a certificate whose last day has passed.
	Expired Problem = iota + 1
	// NotYetValid is a certificate whose first day has not come.
	NotYetValid
	// WrongName is a certificate that is not for the name of the host.
	WrongName
	// UnknownAuthority is a certificate whose chain does not end at an authority
	// that is trusted: a private one that was not configured, or an intermediate
	// certificate that the server does not send.
	UnknownAuthority
	// Unusable is any other reason a certificate is not accepted.
	Unusable
)

func (p Problem) String() string {
	switch p {
	case Expired:
		return "expired"
	case NotYetValid:
		return "notYetValid"
	case WrongName:
		return "wrongName"
	case UnknownAuthority:
		return "unknownAuthority"
	case Unusable:
		return "unusable"
	}
	return "none"
}

// Fault is a certificate problem with what is needed to say it. It holds only
// what the certificate publishes: never a key.
type Fault struct {
	Problem Problem
	// NotBefore and NotAfter are the dates of the certificate that was served.
	NotBefore, NotAfter time.Time
	// Names are the host names the certificate is for, for WrongName.
	Names []string
	// Detail is the text of the failure, for Unusable.
	Detail string
}

func (o Outcome) String() string {
	switch o {
	case Refused:
		return "refused"
	case Answered:
		return "answered"
	case Throttled:
		return "throttled"
	case Undecided:
		return "undecided"
	case Unexpected:
		return "unexpected"
	}
	return "unreachable"
}

// Target is where, and for what, a request without a key is sent.
type Target struct {
	// Address is the host name or IP address given in the configuration for the
	// Gateway: the only place a connection is made to.
	Address string
	// Port is the port of Address, zero for the standard one of the protocol.
	Port int
	// TLS selects HTTPS, on the port 443, instead of HTTP on the port 80.
	TLS bool
	// Host is the host of the API, sent as the Host header and the server name.
	Host string
	// PathPrefix is the path prefix of the API.
	PathPrefix string
	// RefusalBody is the body of the 401 of the Gateway. When it is set, a 401
	// with another body is not taken for a refusal: a backend answers it, and
	// the route is open to it. Empty: any 401 is a refusal.
	RefusalBody string
	// ThrottleBody is the body of the 429 of the rate limit of the Gateway.
	// Empty: no 429 is taken for it.
	ThrottleBody string
	// UndecidedStatus is the status of the Gateway that cannot check a Key. Zero:
	// no answer is taken for it.
	UndecidedStatus int
}

// Result is the answer to a request without a key.
type Result struct {
	Outcome Outcome
	// Status is the HTTP status; zero if there was no answer.
	Status int
	// ForeignRefusal is set for a 401 that is not the refusal of the Gateway.
	ForeignRefusal bool
	// Certificate is what is wrong with the certificate the Gateway served, for
	// a target with TLS: nil if it is good, and also if no handshake was made.
	// The request is sent in either case, so that the protection is judged
	// whatever the certificate is: nothing is sent that a key could open.
	Certificate *Fault
	// Validity is that of the certificate, zero when no handshake was made.
	Validity Validity
}

// Validity is the life of the certificate that ends first in a chain that was
// verified, without the root: the chain stops being good with it.
type Validity struct {
	NotBefore, NotAfter time.Time
	// Intermediate is set when it is not the certificate of the host.
	Intermediate bool
}

// CertificateResult is what looking at the certificate of a host found.
type CertificateResult struct {
	// Reached tells whether a handshake was made. Without it nothing is known.
	Reached bool
	// Fault is nil if the certificate is good.
	Fault *Fault
	// Validity is zero when no certificate was served.
	Validity Validity
}

// Prober sends a request without a key.
type Prober interface {
	Probe(ctx context.Context, target Target) Result
	// Certificate makes a TLS handshake with the Gateway for the host of the
	// target and checks the certificate, without sending any request: a Public
	// API has no protection to look at, and must not be called to look at its
	// certificate.
	Certificate(ctx context.Context, target Target) CertificateResult
}

// HTTP is the Prober that sends a real request.
type HTTP struct {
	roots *x509.CertPool
}

// New returns a Prober. caBundle is an optional PEM bundle that is trusted in
// addition to the system roots, for a Gateway served with a private authority.
func New(caBundle string) (*HTTP, error) {
	p := &HTTP{}
	if caBundle == "" {
		return p, nil
	}
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	if !pool.AppendCertsFromPEM([]byte(caBundle)) {
		return nil, errors.New("the CA bundle of the probe holds no certificate")
	}
	p.roots = pool
	return p, nil
}

// Probe sends a GET without any credential and classifies the answer.
func (p *HTTP) Probe(ctx context.Context, t Target) Result {
	scheme, port := "http", 80
	if t.TLS {
		scheme, port = "https", 443
	}
	if t.Port > 0 {
		port = t.Port
	}
	return p.send(ctx, scheme, net.JoinHostPort(t.Address, strconv.Itoa(port)), t)
}

// Certificate makes a handshake and checks what the Gateway serves for the host
// of the target.
func (p *HTTP) Certificate(ctx context.Context, t Target) CertificateResult {
	port := 443
	if t.Port > 0 {
		port = t.Port
	}
	return p.handshake(ctx, net.JoinHostPort(t.Address, strconv.Itoa(port)), t)
}

func (p *HTTP) handshake(ctx context.Context, hostPort string, t Target) CertificateResult {
	if t.Address == "" || t.Host == "" {
		return CertificateResult{}
	}
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	seen := &seen{}
	dialer := tls.Dialer{NetDialer: &net.Dialer{Timeout: Timeout}, Config: p.tlsConfig(t.Host, seen)}
	conn, err := dialer.DialContext(ctx, "tcp", hostPort)
	if err != nil {
		return CertificateResult{}
	}
	_ = conn.Close()
	return CertificateResult{Reached: true, Fault: seen.fault, Validity: seen.validity}
}

// seen is what the check of a certificate found, written during the handshake.
type seen struct {
	fault    *Fault
	validity Validity
}

// tlsConfig makes the handshake complete whatever the certificate is, and
// records what is wrong with it: the verification is the one of the standard
// library, run by hand so that its verdict does not stop the connection. The
// request that follows carries no credential, so that a server that cannot be
// trusted learns nothing from it, and what it answers is judged apart from it.
func (p *HTTP) tlsConfig(host string, found *seen) *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS12, ServerName: host,
		// The verification is made in VerifyConnection, which is called in every
		// handshake, resumed ones included.
		InsecureSkipVerify: true, //nolint:gosec // see above: the certificate is verified there
		VerifyConnection: func(state tls.ConnectionState) error {
			found.fault, found.validity = p.verify(state.PeerCertificates, host, time.Now())
			return nil
		},
	}
}

// verify checks a chain as a client does: the name, the dates and the chain up
// to the system authorities and the configured one.
func (p *HTTP) verify(chain []*x509.Certificate, host string, now time.Time) (*Fault, Validity) {
	if len(chain) == 0 {
		return &Fault{Problem: Unusable, Detail: "the server sent no certificate"}, Validity{}
	}
	leaf := chain[0]
	intermediates := x509.NewCertPool()
	for _, c := range chain[1:] {
		intermediates.AddCert(c)
	}
	chains, err := leaf.Verify(x509.VerifyOptions{DNSName: host, Roots: p.roots, Intermediates: intermediates, CurrentTime: now})
	if err == nil {
		return nil, firstToEnd(chains, leaf)
	}
	fault := &Fault{Problem: Unusable, NotBefore: leaf.NotBefore, NotAfter: leaf.NotAfter, Detail: err.Error()}
	var invalid x509.CertificateInvalidError
	var wrongName x509.HostnameError
	var unknown x509.UnknownAuthorityError
	switch {
	case errors.As(err, &invalid) && invalid.Reason == x509.Expired:
		fault.Problem = Expired
		if now.Before(leaf.NotBefore) {
			fault.Problem = NotYetValid
		}
	case errors.As(err, &wrongName):
		fault.Problem = WrongName
		fault.Names = leaf.DNSNames
		if len(fault.Names) == 0 && leaf.Subject.CommonName != "" {
			fault.Names = []string{leaf.Subject.CommonName}
		}
	case errors.As(err, &unknown):
		fault.Problem = UnknownAuthority
	case strings.HasSuffix(err.Error(), "certificate is not trusted"):
		// What the verifier of macOS says when the system roots are used: it
		// gives no typed error.
		fault.Problem = UnknownAuthority
	}
	return fault, Validity{NotBefore: leaf.NotBefore, NotAfter: leaf.NotAfter}
}

// firstToEnd finds the certificate that ends first in the chain that lasts the
// longest: a client may use any of them. The root is left out, as it is in the
// store of whoever verifies.
func firstToEnd(chains [][]*x509.Certificate, leaf *x509.Certificate) Validity {
	var best Validity
	for _, chain := range chains {
		first := Validity{NotBefore: leaf.NotBefore, NotAfter: leaf.NotAfter}
		for i := 1; i < len(chain)-1; i++ {
			if c := chain[i]; c.NotAfter.Before(first.NotAfter) {
				first = Validity{NotBefore: c.NotBefore, NotAfter: c.NotAfter, Intermediate: true}
			}
		}
		if first.NotAfter.After(best.NotAfter) {
			best = first
		}
	}
	return best
}

// send makes the request to a connection address: the only one a request is
// ever made to.
func (p *HTTP) send(ctx context.Context, scheme, hostPort string, t Target) Result {
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	found := &seen{}
	request, transport, err := p.request(ctx, scheme, hostPort, t, found)
	if err != nil {
		return Result{}
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Transport: transport,
		// The first answer is the one that counts: a redirect is not followed,
		// and it is an answer.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	response, err := client.Do(request)
	if err != nil {
		// A certificate that was seen is told even if no answer came after it.
		return Result{Certificate: found.fault, Validity: found.validity}
	}
	// The body matters only to tell the 401 of the Gateway from that of a
	// backend, and it could be large: no more than the refusal is read.
	var body []byte
	if known := t.knownBody(response.StatusCode); known != "" {
		body, _ = io.ReadAll(io.LimitReader(response.Body, int64(max(len(known), len(driver.SharedThrottleBody)))+16))
	}
	_ = response.Body.Close()
	result := classify(response.StatusCode, body, t)
	result.Certificate, result.Validity = found.fault, found.validity
	return result
}

// Throttles tells whether the body of a 429 is that of a limit of the Gateway: its
// own, or the one that the verifier of Varco counts for it.
func (t Target) Throttles(body []byte) bool {
	text := strings.TrimSpace(string(body))
	return text != "" && (text == t.ThrottleBody || text == driver.SharedThrottleBody)
}

// knownBody is the body of the Gateway for a status, "" if there is none.
func (t Target) knownBody(status int) string {
	switch status {
	case http.StatusUnauthorized:
		return t.RefusalBody
	case http.StatusTooManyRequests:
		return t.ThrottleBody
	}
	return ""
}

func classify(status int, body []byte, t Target) Result {
	refusal := t.RefusalBody
	switch {
	case status == http.StatusUnauthorized && refusal != "" && strings.TrimSpace(string(body)) != refusal:
		// Not the refusal of the Gateway: the answer of whatever is behind it.
		return Result{Outcome: Unexpected, Status: status, ForeignRefusal: true}
	case status == http.StatusUnauthorized:
		return Result{Outcome: Refused, Status: status}
	case status == http.StatusTooManyRequests && t.Throttles(body):
		return Result{Outcome: Throttled, Status: status}
	case t.UndecidedStatus != 0 && status == t.UndecidedStatus:
		return Result{Outcome: Undecided, Status: status}
	case status >= 200 && status < 400:
		return Result{Outcome: Answered, Status: status}
	}
	return Result{Outcome: Unexpected, Status: status}
}

func (p *HTTP) request(ctx context.Context, scheme, hostPort string, t Target, found *seen) (*http.Request, *http.Transport, error) {
	if t.Address == "" || t.Host == "" {
		return nil, nil, errors.New("no address to probe")
	}
	path := t.PathPrefix
	if path == "" || path[0] != '/' {
		path = "/" + path
	}
	target := url.URL{Scheme: scheme, Host: hostPort, Path: path}

	transport := &http.Transport{
		// The environment must not send the request elsewhere.
		Proxy:                 nil,
		DisableKeepAlives:     true,
		DialContext:           (&net.Dialer{Timeout: Timeout}).DialContext,
		TLSHandshakeTimeout:   Timeout,
		ResponseHeaderTimeout: Timeout,
		TLSClientConfig:       p.tlsConfig(t.Host, found),
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), http.NoBody)
	if err != nil {
		return nil, nil, fmt.Errorf("build the request: %w", err)
	}
	request.Host = t.Host
	request.Header.Set("User-Agent", "varco-probe")
	return request, transport, nil
}
