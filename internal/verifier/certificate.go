// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package verifier

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/client-go/informers"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/cache"
)

// SwitchAfter is how long a new certificate waits while the one in use is good.
// It may be of a new authority: Varco tells the Gateways of it when it reads it,
// at the latest after half a minute, and until then they would refuse it.
const SwitchAfter = 2 * time.Minute

// Certificate is the one the verifier, or another service of Varco, answers with,
// taken from a Secret and changed while it runs.
type Certificate struct {
	logger *slog.Logger
	now    func() time.Time

	mu      sync.Mutex
	current *tls.Certificate
	next    *tls.Certificate
	from    time.Time // when next takes the place of current
	// callers is the authority of who may ask, for a service that asks who it is.
	callers *x509.CertPool
}

// NewCertificate returns one that has none yet.
func NewCertificate(logger *slog.Logger) *Certificate {
	return &Certificate{logger: logger, now: time.Now}
}

// Watch follows the Secret until ctx is done. It may read that one alone.
func (c *Certificate) Watch(ctx context.Context, client kubernetes.Interface, namespace, secret string) error {
	factory := informers.NewSharedInformerFactoryWithOptions(client, 0, informers.WithNamespace(namespace),
		informers.WithTweakListOptions(func(o *metav1.ListOptions) {
			o.FieldSelector = fields.OneTermEqualSelector(metav1.ObjectNameField, secret).String()
		}))
	take := func(o any) {
		// Empty until Varco has written it. Deleted, what was read stays in use.
		if s, ok := o.(*corev1.Secret); ok && s.Name == secret && len(s.Data[corev1.TLSCertKey]) > 0 {
			c.trust(s.Data[corev1.ServiceAccountRootCAKey])
			if err := c.set(s.Data[corev1.TLSCertKey], s.Data[corev1.TLSPrivateKeyKey]); err != nil {
				c.logger.ErrorContext(ctx, "the certificate cannot be used: the one before stays", "secret", secret, "error", err)
			}
		}
	}
	_, err := factory.Core().V1().Secrets().Informer().AddEventHandler(cache.ResourceEventHandlerFuncs{
		AddFunc: take, UpdateFunc: func(_, o any) { take(o) },
	})
	if err != nil {
		return fmt.Errorf("watch the certificate: %w", err)
	}
	factory.Start(ctx.Done())
	return nil
}

func (c *Certificate) set(certificate, key []byte) error {
	pair, err := tls.X509KeyPair(certificate, key)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	c.advance(now)
	switch {
	case c.current != nil && c.current.Leaf.Equal(pair.Leaf):
		c.next = nil
		return nil
	case c.next != nil && c.next.Leaf.Equal(pair.Leaf):
		return nil
	}
	from := now
	if c.current != nil && now.Before(c.current.Leaf.NotAfter) {
		from = now.Add(SwitchAfter)
		if c.current.Leaf.NotAfter.Before(from) {
			from = c.current.Leaf.NotAfter
		}
	}
	c.next, c.from = &pair, from
	c.advance(now)
	c.logger.Info("certificate read", "until", pair.Leaf.NotAfter.UTC(), "used from", from.UTC())
	return nil
}

// advance puts the new certificate in use once its time has come.
func (c *Certificate) advance(now time.Time) {
	if c.next != nil && !now.Before(c.from) {
		c.current, c.next = c.next, nil
	}
}

func (c *Certificate) get() *tls.Certificate {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.advance(c.now())
	return c.current
}

// Ready tells whether there is a certificate. One that has expired counts: it is
// the Gateway that refuses it.
func (c *Certificate) Ready() bool { return c.get() != nil }

// TLS is how to answer with it.
func (c *Certificate) TLS() *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
			if pair := c.get(); pair != nil {
				return pair, nil
			}
			return nil, errors.New("no certificate yet")
		},
	}
}

// trust takes the authority of who may ask.
func (c *Certificate) trust(bundle []byte) {
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(bundle) {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.callers = pool
}

// Callers is as TLS, for a service that only one with a certificate of the authority in
// the ca.crt of the Secret may ask, and with the common name given.
func (c *Certificate) Callers(name string) *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS13,
		GetConfigForClient: func(*tls.ClientHelloInfo) (*tls.Config, error) {
			c.mu.Lock()
			callers := c.callers
			c.mu.Unlock()
			if callers == nil {
				return nil, errors.New("no authority of who may ask yet")
			}
			config := c.TLS()
			config.MinVersion = tls.VersionTLS13
			config.ClientAuth, config.ClientCAs = tls.RequireAndVerifyClientCert, callers
			// A session of before would not be looked at again with a new authority.
			config.SessionTicketsDisabled = true
			config.VerifyConnection = func(state tls.ConnectionState) error {
				if len(state.VerifiedChains) == 0 || state.VerifiedChains[0][0].Subject.CommonName != name {
					return errors.New("the certificate is not of one who may ask")
				}
				return nil
			}
			return config, nil
		},
	}
}
