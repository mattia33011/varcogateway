// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"
	"fmt"
	"math/rand/v2"
	"strings"
	"sync"
	"time"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/gateways"
	"github.com/mattia33011/varcogateway/internal/probe"
)

// The certificate of an HTTPS host is Varco's to look at and not its to issue,
// renew or write: it lives in a Secret of the namespace of Varco, which the
// operator names in the configuration of the host, and the ListenerSet points
// at it. The Gateway reports nothing wrong with a certificate that has expired,
// is for another name or comes from an authority nobody trusts, so only a
// client can tell, and the probe is that client. What is wrong puts every API
// of the host in error (certificateInvalid) and leaves the route and its
// policy as they are: nothing is taken away and nothing is opened, a request
// without a key is still refused, and the API is ready again at the first look
// that finds the certificate good, with no deploy.
//
// Where the certificate is looked at:
//
//   - a Protected API sends its request without a key as always, over TLS, and
//     the same connection says what is wrong with the certificate: ready needs a
//     401 over a connection that verified;
//   - a Public API has no such request, and sending one would call its backend.
//     It makes only a handshake, once for the host and not for each API: the
//     verdict is kept for the interval of the configuration (a minute by
//     default, with some jitter), whoever of the APIs of the host asks for it,
//     and what the requests of Protected APIs see refreshes it.
//
// The requests of the Protected APIs are sent at every round, as they were
// before HTTPS (see resync).

// DefaultCertificateInterval is how long the verdict on the certificate of a
// host holds before the host is looked at again.
const DefaultCertificateInterval = time.Minute

// hostOnGateway names a host of a Gateway.
type hostOnGateway struct {
	namespace, gateway, host string
}

// seenCertificate is what was found at a moment.
type seenCertificate struct {
	result probe.CertificateResult
	// until is when the verdict stops holding.
	until time.Time
}

// CertificateChecks remembers what was found of the certificate of each HTTPS
// host, so that a host is looked at once in an interval and not once per API.
// It holds only what a failed or a good check says: nothing of the certificate
// but its dates and names. After a restart the first round looks again.
type CertificateChecks struct {
	interval time.Duration
	now      func() time.Time
	// jitter returns a factor around 1, applied to the interval of a host so that
	// the hosts of a Gateway are not all looked at in the same instant.
	jitter func() float64

	mu   sync.Mutex
	seen map[hostOnGateway]seenCertificate
}

// NewCertificateChecks returns an empty record. A zero interval is the default.
func NewCertificateChecks(interval time.Duration) *CertificateChecks {
	if interval <= 0 {
		interval = DefaultCertificateInterval
	}
	return &CertificateChecks{
		interval: interval, now: time.Now, seen: map[hostOnGateway]seenCertificate{},
		jitter: func() float64 { return 0.9 + 0.2*rand.Float64() }, //nolint:gosec // spreading checks, not a secret
	}
}

// WithClock makes the record read the time from now and use no jitter, for a
// test that moves time by hand.
func (c *CertificateChecks) WithClock(now func() time.Time) *CertificateChecks {
	c.now, c.jitter = now, func() float64 { return 1 }
	return c
}

// get returns what holds for a host, and how long it holds.
func (c *CertificateChecks) get(h hostOnGateway) (probe.CertificateResult, time.Duration, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	found, ok := c.seen[h]
	if !ok {
		return probe.CertificateResult{}, 0, false
	}
	left := found.until.Sub(c.now())
	if left <= 0 {
		return probe.CertificateResult{}, 0, false
	}
	return found.result, left, true
}

// put records what was found, and returns how long it holds. A host that was
// not reached holds for a short while only: nothing is known of it, and the
// APIs of the host are asked about again soon.
func (c *CertificateChecks) put(h hostOnGateway, r probe.CertificateResult) time.Duration {
	hold := time.Duration(float64(c.interval) * c.jitter())
	if !r.Reached {
		hold = again
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.seen) > 4096 {
		for k, v := range c.seen {
			if !v.until.After(c.now()) {
				delete(c.seen, k)
			}
		}
	}
	c.seen[h] = seenCertificate{result: r, until: c.now().Add(hold)}
	return hold
}

// remember records what a request without a key found, which is as good as a
// handshake of its own.
func (c *CertificateChecks) remember(h hostOnGateway, seen probe.Result) {
	c.put(h, probe.CertificateResult{Reached: true, Fault: seen.Certificate, Validity: seen.Validity})
}

// last returns what was found last for a host, whether or not it still holds.
func (c *CertificateChecks) last(h hostOnGateway) (probe.CertificateResult, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	found, ok := c.seen[h]
	return found.result, ok
}

// unreached records that the Gateway did not answer for a host, unless what was
// found before still holds.
func (c *CertificateChecks) unreached(h hostOnGateway) {
	if _, _, holds := c.get(h); !holds {
		c.put(h, probe.CertificateResult{})
	}
}

// certificateFor says why the certificate of the host an API is on is not good,
// or nil if it is; when nothing is known the answer is a waiting outcome. The
// handshake is made at most once for the host in an interval.
func (r *reconciler) certificateFor(ctx context.Context, want *desired, g gateways.Gateway) (*v1alpha1.Reason, *outcome) {
	if !want.secure {
		return nil, nil
	}
	key := hostOnGateway{namespace: string(want.gateway.Namespace), gateway: want.gateway.Name, host: want.host}
	result, left, known := r.options.Certificates.get(key)
	if !known {
		target, ok := targetAt(&v1alpha1.Address{Host: v1alpha1.Hostname(want.host), PathPrefix: "/"}, g)
		if !ok || r.options.Probe == nil {
			w := waiting("The certificate of " + want.host + " has not been looked at: Varco cannot make a connection to the Gateway.")
			w.after = again
			return nil, &w
		}
		result = r.options.Probe.Certificate(ctx, target)
		left = r.options.Certificates.put(key, result)
		if !result.Reached {
			w := waiting("The certificate of " + want.host + " has not been looked at yet: " +
				"Varco could not make a TLS connection to the Gateway.")
			w.after = again
			return nil, &w
		}
		r.options.Logger.DebugContext(ctx, "certificate looked at", "host", want.host, "problem", faultOf(result.Fault))
	}
	if result.Fault != nil {
		return certificateProblem(want, result.Fault), nil
	}
	if !result.Reached {
		// Still holding: it was not reached, and the interval is a short one.
		w := waiting("The certificate of " + want.host + " has not been looked at yet.")
		w.after = max(left, again)
		return nil, &w
	}
	return nil, nil
}

// nextCertificateLook is how soon an API on the host is looked at again so that its verdict
// is renewed on time.
func (r *reconciler) nextCertificateLook(want *desired) time.Duration {
	key := hostOnGateway{namespace: string(want.gateway.Namespace), gateway: want.gateway.Name, host: want.host}
	if _, left, known := r.options.Certificates.get(key); known {
		return max(left, time.Second)
	}
	return again
}

// badCertificate is the outcome of an API whose host has a certificate that
// fails. It is looked at again within the interval, not after the long resync of
// an error: it is ready again at the first look that finds the certificate good.
func (r *reconciler) badCertificate(reason *v1alpha1.Reason) outcome {
	o := failed(reason)
	o.after = min(r.options.Certificates.interval, resync)
	return o
}

func faultOf(f *probe.Fault) string {
	if f == nil {
		return "none"
	}
	return f.Problem.String()
}

// certificateProblem says what is wrong with the certificate and what to do:
// where it comes from, and what it takes to put it right.
func certificateProblem(want *desired, f *probe.Fault) *v1alpha1.Reason {
	const (
		layout = "2006-01-02 15:04 MST"
		when   = "the Secret %s of the namespace of Varco"
	)
	secret := fmt.Sprintf(when, want.certificateSecret)
	var what string
	switch f.Problem {
	case probe.Expired:
		what = fmt.Sprintf("The certificate of %s expired on %s. Renew the certificate in %s.",
			want.host, f.NotAfter.UTC().Format(layout), secret)
	case probe.NotYetValid:
		what = fmt.Sprintf("The certificate of %s is not valid before %s. Use a certificate that is valid now in %s.",
			want.host, f.NotBefore.UTC().Format(layout), secret)
	case probe.WrongName:
		names := "no name"
		if len(f.Names) > 0 {
			names = strings.Join(f.Names[:min(len(f.Names), 4)], ", ")
		}
		what = fmt.Sprintf("The certificate served for %s is for %s, not for %s. Put a certificate for %s in %s.",
			want.host, names, want.host, want.host, secret)
	case probe.UnknownAuthority:
		what = fmt.Sprintf("The certificate of %s was not issued by an authority that Varco trusts: either its authority "+
			"is private and is not in probe.caBundle, or the chain is incomplete. Put the certificate with the "+
			"intermediate certificates in %s, or add the authority to the configuration of Varco.", want.host, secret)
	default:
		what = fmt.Sprintf("The certificate of %s cannot be verified (%s). Check %s.", want.host, f.Detail, secret)
	}
	return because(v1alpha1.ReasonCertificateInvalid, fieldHost,
		"%s The APIs of this host keep their routes and policies, and a request without a key is still refused; "+
			"they are ready again by themselves once the certificate is good.", what)
}
