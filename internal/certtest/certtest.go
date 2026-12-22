// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

// Package certtest makes throwaway certificates for tests, with Go's crypto and
// nothing else: an authority, and certificates that are valid, expired, not yet
// valid, for another name, signed by an authority nobody knows, or whose chain
// misses its intermediate. They are made when a test runs and never written to
// the repository; the keys live in memory and in the Secrets of the test.
package certtest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"testing"
	"time"
)

// Authority issues certificates. The zero value is not usable: see NewAuthority.
type Authority struct {
	Cert *x509.Certificate
	key  *ecdsa.PrivateKey
	// pemCert is the certificate of the authority.
	pemCert []byte
	// parent is the authority that issued this one, nil for a root.
	parent *Authority
}

// Leaf is a certificate with its key, as PEM.
type Leaf struct {
	// Chain is the certificate followed by the intermediate ones, as a server
	// sends them (what a Secret holds in tls.crt).
	Chain []byte
	// Key is the private key (tls.key).
	Key []byte
	// Cert is the certificate alone.
	Cert *x509.Certificate
}

// Options say what a certificate is like. The zero value is good for a day, for
// no name: set Names.
type Options struct {
	Names []string
	// NotBefore and NotAfter default to a day around now.
	NotBefore, NotAfter time.Time
	// WithoutIntermediates leaves the intermediate authorities out of Chain.
	WithoutIntermediates bool
}

func newKey(t testing.TB) *ecdsa.PrivateKey {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func serial(t testing.TB) *big.Int {
	t.Helper()
	n, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 100))
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// NewAuthority makes a root authority.
func NewAuthority(t testing.TB, name string) *Authority {
	t.Helper()
	return issue(t, nil, name)
}

// Intermediate makes an authority that this one issues.
func (a *Authority) Intermediate(t testing.TB, name string) *Authority {
	t.Helper()
	return issue(t, a, name)
}

func issue(t testing.TB, parent *Authority, name string) *Authority {
	t.Helper()
	key := newKey(t)
	template := &x509.Certificate{
		SerialNumber: serial(t), Subject: pkix.Name{CommonName: name},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}
	signer, signerKey := template, key
	if parent != nil {
		signer, signerKey = parent.Cert, parent.key
	}
	der, err := x509.CreateCertificate(rand.Reader, template, signer, &key.PublicKey, signerKey)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return &Authority{Cert: cert, key: key, parent: parent, pemCert: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})}
}

// PEM is the certificate of the authority, for a bundle of trusted ones.
func (a *Authority) PEM() []byte { return a.pemCert }

// Pool trusts this authority alone.
func (a *Authority) Pool() *x509.CertPool {
	pool := x509.NewCertPool()
	pool.AddCert(a.Cert)
	return pool
}

// Issue makes a certificate.
func (a *Authority) Issue(t testing.TB, o Options) Leaf {
	t.Helper()
	if o.NotBefore.IsZero() {
		o.NotBefore = time.Now().Add(-time.Hour)
	}
	if o.NotAfter.IsZero() {
		o.NotAfter = time.Now().Add(24 * time.Hour)
	}
	key := newKey(t)
	template := &x509.Certificate{
		SerialNumber: serial(t), Subject: pkix.Name{CommonName: "varco-test"}, DNSNames: o.Names,
		NotBefore: o.NotBefore, NotAfter: o.NotAfter,
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, a.Cert, &key.PublicKey, a.key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	chain := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	if !o.WithoutIntermediates {
		for issuer := a; issuer.parent != nil; issuer = issuer.parent {
			chain = append(chain, issuer.pemCert...)
		}
	}
	return Leaf{
		Chain: chain, Cert: cert,
		Key: pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}),
	}
}

// KeyPair is the certificate and key in the form a TLS server takes.
func (l Leaf) KeyPair(t testing.TB) tls.Certificate {
	t.Helper()
	pair, err := tls.X509KeyPair(l.Chain, l.Key)
	if err != nil {
		t.Fatal(err)
	}
	return pair
}
