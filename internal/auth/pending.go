// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode"
)

const (
	loginCookie = "varco_login"
	// loginTimeout is the time given to log in at the provider.
	loginTimeout = 10 * time.Minute
	// maxReturnTo keeps the login cookie within what browsers store.
	maxReturnTo = 1024
)

// pendingLogin is what the callback needs to know about the login that started
// it. It travels in an encrypted cookie, which binds the login to the browser
// without storing anything for people who are not logged in.
type pendingLogin struct {
	State    string    `json:"s"`
	Nonce    string    `json:"n"`
	Verifier string    `json:"v"`
	ReturnTo string    `json:"r"`
	Expires  time.Time `json:"e"`
}

// loginKeyBytes makes AES-256.
const loginKeyBytes = 32

// errNoLoginKey marks a login that cannot go on because the shared key was not
// read.
var errNoLoginKey = errors.New("the key of the logins in progress was not read")

// cookieSeal returns what protects the cookie, asking for the key the first time.
func (s *Service) cookieSeal(ctx context.Context) (cipher.AEAD, error) {
	if seal := s.seal.Load(); seal != nil {
		return *seal, nil
	}
	key, err := s.loginKey(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errNoLoginKey, err)
	}
	if len(key) != loginKeyBytes {
		return nil, fmt.Errorf("%w: it has %d bytes", errNoLoginKey, len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("prepare cipher: %w", err)
	}
	seal, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, fmt.Errorf("prepare cipher: %w", err)
	}
	s.seal.Store(&seal)
	return seal, nil
}

// randomValue returns 256 random bits as text.
func randomValue() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate random value: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func (s *Service) sealLogin(ctx context.Context, p pendingLogin) (string, error) {
	seal, err := s.cookieSeal(ctx)
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(p)
	if err != nil {
		return "", fmt.Errorf("encode pending login: %w", err)
	}
	// The nil nonce is required: the cipher picks a random one for every message.
	return base64.RawURLEncoding.EncodeToString(seal.Seal(nil, nil, data, []byte(loginCookie))), nil //nolint:gosec
}

func (s *Service) openLogin(ctx context.Context, value string) (pendingLogin, error) {
	var p pendingLogin
	seal, err := s.cookieSeal(ctx)
	if err != nil {
		return p, err
	}
	sealed, err := base64.RawURLEncoding.Strict().DecodeString(value)
	if err != nil {
		return p, errors.New("login cookie not decoded")
	}
	data, err := seal.Open(nil, nil, sealed, []byte(loginCookie))
	if err != nil {
		return p, errors.New("login cookie not authentic")
	}
	if err := json.Unmarshal(data, &p); err != nil {
		return p, errors.New("login cookie not decoded")
	}
	if !s.now().Before(p.Expires) {
		return p, errors.New("login expired")
	}
	return p, nil
}

// safeReturnTo accepts only a path of the panel, so that the login cannot be
// used to send people elsewhere. Anything else becomes the root.
func safeReturnTo(raw string) string {
	const root = "/"
	switch {
	case len(raw) > maxReturnTo,
		!strings.HasPrefix(raw, "/"),
		// Two slashes start the address of another host.
		strings.HasPrefix(raw, "//"),
		// Browsers read a backslash as a slash and drop some control characters.
		strings.ContainsRune(raw, '\\'),
		strings.ContainsFunc(raw, unicode.IsControl):
		return root
	}
	u, err := url.Parse(raw)
	if err != nil || u.IsAbs() || u.Host != "" || u.User != nil {
		return root
	}
	return raw
}
