// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

// Package authority is the internal authority of Varco: it makes the
// certificates of the services of Varco that the Gateways call, and nothing
// else. No host of an API is served with one of them, and nobody but those
// Gateways is asked to trust it.
package authority

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"time"
)

const (
	// Life is how long the authority lasts. It is long because the Gateways have
	// to be told of a new one.
	Life = 10 * 365 * 24 * time.Hour
	// Renew is how long before its end it is replaced.
	Renew = 365 * 24 * time.Hour
	// CertificateLife is how long a certificate lasts.
	CertificateLife = 90 * 24 * time.Hour
	// CertificateRenew is how long before its end it is replaced: Varco can be off
	// for that long. No Gateway has to be told of a new one.
	CertificateRenew = 60 * 24 * time.Hour
	// clientLife is how long the certificate of a caller lasts.
	clientLife = 24 * time.Hour
	// skew is how far behind the clock of a Gateway may be.
	skew = time.Hour
)

// Pair is a certificate with its key, as PEM.
type Pair struct{ Certificate, Key []byte }

// Authority issues certificates.
type Authority struct {
	Pair
	certificate *x509.Certificate
	key         *ecdsa.PrivateKey
}

// New makes an authority.
func New(now time.Time) (*Authority, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("make the key of the authority: %w", err)
	}
	number, err := serial()
	if err != nil {
		return nil, err
	}
	template := &x509.Certificate{
		SerialNumber: number,
		// The number keeps two authorities of Varco apart for who looks one up by name.
		Subject:   pkix.Name{CommonName: "Varco internal authority " + number.Text(36)[:8]},
		NotBefore: now.Add(-skew), NotAfter: now.Add(Life),
		IsCA: true, BasicConstraintsValid: true, MaxPathLenZero: true,
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}
	pair, err := sign(template, template, key, key)
	if err != nil {
		return nil, err
	}
	return Load(pair, now)
}

// Load reads an authority that New made. It refuses one that cannot issue: not
// an authority, about to end, or with the key of another.
func Load(pair Pair, now time.Time) (*Authority, error) {
	both, err := tls.X509KeyPair(pair.Certificate, pair.Key)
	if err != nil {
		return nil, fmt.Errorf("read the authority: %w", err)
	}
	key, ok := both.PrivateKey.(*ecdsa.PrivateKey)
	switch {
	case !ok:
		return nil, errors.New("the key of the authority is not one that Varco makes")
	case !both.Leaf.IsCA:
		return nil, errors.New("the certificate is not that of an authority")
	case !now.Before(both.Leaf.NotAfter.Add(-Renew)):
		return nil, fmt.Errorf("the authority ends on %s", both.Leaf.NotAfter.UTC().Format(time.DateOnly))
	}
	return &Authority{Pair: pair, certificate: both.Leaf, key: key}, nil
}

// Issue makes the certificate of a service, for the names it is called by.
func (a *Authority) Issue(now time.Time, names ...string) (Pair, error) {
	return a.issue(now, CertificateLife, x509.ExtKeyUsageServerAuth, "Varco", names)
}

// IssueClient makes the certificate with which one who has the authority proves it to
// a service of Varco. It is kept in memory, and lasts little. The certificate of a
// service is not good for that.
func (a *Authority) IssueClient(now time.Time, name string) (Pair, error) {
	return a.issue(now, clientLife, x509.ExtKeyUsageClientAuth, name, nil)
}

func (a *Authority) issue(now time.Time, life time.Duration, use x509.ExtKeyUsage, name string, names []string) (Pair, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return Pair{}, fmt.Errorf("make the key of a certificate: %w", err)
	}
	number, err := serial()
	if err != nil {
		return Pair{}, err
	}
	return sign(&x509.Certificate{
		SerialNumber: number, Subject: pkix.Name{CommonName: name}, DNSNames: names,
		NotBefore: now.Add(-skew), NotAfter: now.Add(life),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{use},
	}, a.certificate, key, a.key)
}

// Good tells whether a certificate that Issue made can be left as it is: of this
// authority, for the name, and not to be renewed yet.
func (a *Authority) Good(pair Pair, name string, now time.Time) bool {
	leaf, err := Check(pair, a.Certificate, name, now)
	return err == nil && now.Before(leaf.NotAfter.Add(-CertificateRenew))
}

// Check says what is wrong with the certificate of a service for who trusts the
// authorities of a bundle and calls it by name. The certificate is given back
// whenever it can be read, also with an error.
func Check(pair Pair, bundle []byte, name string, now time.Time) (*x509.Certificate, error) {
	both, err := tls.X509KeyPair(pair.Certificate, pair.Key)
	if err != nil {
		return nil, fmt.Errorf("it has no certificate with its key: %w", err)
	}
	trusted, others := x509.NewCertPool(), x509.NewCertPool()
	if !trusted.AppendCertsFromPEM(bundle) {
		return both.Leaf, errors.New("it has no certificate of an authority")
	}
	for _, der := range both.Certificate[1:] {
		if c, err := x509.ParseCertificate(der); err == nil {
			others.AddCert(c)
		}
	}
	_, err = both.Leaf.Verify(x509.VerifyOptions{
		DNSName: name, Roots: trusted, Intermediates: others, CurrentTime: now,
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	})
	return both.Leaf, err
}

// Join puts bundles together: each certificate once, in the order they are
// found, without those that have ended and without what is not a certificate.
func Join(now time.Time, bundles ...[]byte) []byte {
	var out bytes.Buffer
	seen := map[string]bool{}
	for _, rest := range bundles {
		for {
			var block *pem.Block
			if block, rest = pem.Decode(rest); block == nil {
				break
			}
			c, err := x509.ParseCertificate(block.Bytes)
			if block.Type != "CERTIFICATE" || err != nil || seen[string(c.Raw)] || now.After(c.NotAfter) {
				continue
			}
			seen[string(c.Raw)] = true
			out.Write(pem.EncodeToMemory(&pem.Block{Type: block.Type, Bytes: c.Raw}))
		}
	}
	return out.Bytes()
}

func serial() (*big.Int, error) {
	n, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		return nil, fmt.Errorf("make a serial number: %w", err)
	}
	// Never zero, and never too short to name an authority with.
	return n.SetBit(n, 120, 1), nil
}

func sign(template, parent *x509.Certificate, key, signer *ecdsa.PrivateKey) (Pair, error) {
	der, err := x509.CreateCertificate(rand.Reader, template, parent, &key.PublicKey, signer)
	if err != nil {
		return Pair{}, fmt.Errorf("sign a certificate: %w", err)
	}
	secret, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return Pair{}, fmt.Errorf("write a key: %w", err)
	}
	return Pair{
		Certificate: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		Key:         pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: secret}),
	}, nil
}
