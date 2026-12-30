// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

// Package auth logs people into the panel with OpenID Connect, authorization
// code with PKCE, and checks the session of API requests. The browser never sees
// a token: it only holds the identifier of its session.
package auth

import (
	"context"
	"crypto/cipher"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"

	"github.com/mattia33011/varcogateway/internal/config"
	"github.com/mattia33011/varcogateway/internal/history"
	"github.com/mattia33011/varcogateway/internal/httpapi"
	"github.com/mattia33011/varcogateway/internal/session"
)

// CookieName is the session cookie of the API contract.
const CookieName = "varco_session"

const (
	loginPath    = "/auth/login"
	callbackPath = "/auth/callback"
	logoutPath   = "/auth/logout"

	// providerTimeout bounds every request to the provider.
	providerTimeout = 10 * time.Second
)

// Options configures the login.
type Options struct {
	Logger *slog.Logger
	// PublicURL is the only address of the panel, without a trailing slash.
	PublicURL string
	OIDC      config.OIDC
	Sessions  *session.Store
	// History records logins and logouts. When nil every login is refused.
	History *history.Store
	// LoginKey is the key of 32 bytes that the replicas share for the cookie of a
	// login in progress, which may end on another. When nil there is one replica,
	// with a key of its own.
	LoginKey func(context.Context) ([]byte, error)
}

// Service serves the routes below /auth and authenticates API requests.
type Service struct {
	logger       *slog.Logger
	publicURL    string
	secureCookie bool
	oidc         config.OIDC
	clientSecret string
	sessions     *session.Store
	history      *history.Store
	client       *http.Client
	// seal protects the cookie of a login in progress. Without a shared key it
	// lives as long as the process: a restart cancels the logins in progress.
	seal     atomic.Pointer[cipher.AEAD]
	loginKey func(context.Context) ([]byte, error)
	// discovered caches the provider once it has been reached.
	discovered atomic.Pointer[oidc.Provider]
	now        func() time.Time
}

// New checks what can be checked without the provider, which is only contacted
// when somebody logs in.
func New(o Options) (*Service, error) {
	secret, err := readSecret(o.OIDC.ClientSecretFile)
	if err != nil {
		return nil, fmt.Errorf("oidc.clientSecretFile: %w", err)
	}
	client, err := httpClient(o.OIDC.CABundle)
	if err != nil {
		return nil, fmt.Errorf("oidc.caBundle: %w", err)
	}
	s := &Service{
		logger:       o.Logger,
		publicURL:    o.PublicURL,
		secureCookie: strings.HasPrefix(o.PublicURL, "https:"),
		oidc:         o.OIDC,
		clientSecret: secret,
		sessions:     o.Sessions,
		history:      o.History,
		client:       client,
		loginKey:     o.LoginKey,
		now:          time.Now,
	}
	if s.loginKey == nil {
		key := make([]byte, loginKeyBytes)
		if _, err := rand.Read(key); err != nil {
			return nil, fmt.Errorf("generate key: %w", err)
		}
		s.loginKey = func(context.Context) ([]byte, error) { return key, nil }
	}
	return s, nil
}

func readSecret(path string) (string, error) {
	data, err := os.ReadFile(path) //nolint:gosec // the path comes from the configuration
	if err != nil {
		return "", err
	}
	secret := strings.TrimSpace(string(data))
	if secret == "" {
		return "", fmt.Errorf("%s is empty", path)
	}
	return secret, nil
}

// httpClient trusts the system authorities and those of the bundle.
func httpClient(bundle string) (*http.Client, error) {
	transport, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return nil, errors.New("unexpected default transport")
	}
	transport = transport.Clone()
	if bundle != "" {
		pool, err := x509.SystemCertPool()
		if err != nil {
			return nil, fmt.Errorf("load system certificates: %w", err)
		}
		if !pool.AppendCertsFromPEM([]byte(bundle)) {
			return nil, errors.New("no certificate found")
		}
		transport.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	}
	return &http.Client{Transport: transport, Timeout: providerTimeout}, nil
}

// ServeHTTP serves the routes below /auth.
func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Responses carry cookies and addresses carry codes.
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")

	var method string
	var handle http.HandlerFunc
	switch r.URL.Path {
	case loginPath:
		method, handle = http.MethodGet, s.login
	case callbackPath:
		method, handle = http.MethodGet, s.callback
	case logoutPath:
		method, handle = http.MethodPost, s.logout
	default:
		httpapi.WriteProblem(w, httpapi.NewProblem(http.StatusNotFound, httpapi.ProblemCodeNotFound,
			"There is no such address."))
		return
	}
	if r.Method != method {
		w.Header().Set("Allow", method)
		httpapi.WriteProblem(w, httpapi.NewProblem(http.StatusMethodNotAllowed, httpapi.ProblemCodeNotFound,
			"This address only answers "+method+"."))
		return
	}
	handle(w, r)
}

var errNoSession = errors.New("no valid session")

// Authenticate tells whose valid session the cookie of an API request holds.
func (s *Service) Authenticate(r *http.Request) (session.Identity, error) {
	var none session.Identity
	cookie, err := r.Cookie(CookieName)
	if err != nil || cookie.Value == "" {
		return none, errNoSession
	}
	current, err := s.sessions.Lookup(r.Context(), cookie.Value)
	switch {
	case errors.Is(err, session.ErrNotFound):
		return none, errNoSession
	case err != nil:
		// Not a missing session: logging in again would not help.
		s.logger.ErrorContext(r.Context(), "session not checked", "error", err)
		return none, httpapi.ErrSessionsUnavailable
	}
	return current.Identity, nil
}

// logout ends the current session.
func (s *Service) logout(w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie(CookieName)
	if err != nil {
		// Answer without cookies: a request from another site does not carry
		// ours and must not be able to remove it.
		w.WriteHeader(http.StatusNoContent)
		return
	}
	ctx := r.Context()
	current, err := s.sessions.Lookup(ctx, cookie.Value)
	switch {
	case errors.Is(err, session.ErrNotFound):
	case err != nil:
		s.databaseUnavailable(w, r, "logout failed", err)
		return
	default:
		if err := s.sessions.Delete(ctx, cookie.Value); err != nil {
			s.databaseUnavailable(w, r, "logout failed", err)
			return
		}
		s.logger.InfoContext(ctx, "logout", "user", current.User)
		s.recordLogout(ctx, current.User)
	}
	s.setCookie(w, CookieName, "", "/", -1)
	w.WriteHeader(http.StatusNoContent)
}

// recordLogout records a logout that has happened. Unlike a change, a logout is
// never refused because it cannot be recorded: it only takes rights away.
func (s *Service) recordLogout(ctx context.Context, user string) {
	change, err := s.history.Begin(ctx, user, history.Event{Action: history.SessionLogout})
	if err != nil {
		s.logger.ErrorContext(ctx, "logout not recorded in the history", "user", user, "error", err)
		return
	}
	change.Finish(ctx, history.Success)
}

func (s *Service) databaseUnavailable(w http.ResponseWriter, r *http.Request, message string, err error) {
	s.logger.ErrorContext(r.Context(), message, "error", err)
	httpapi.WriteProblem(w, httpapi.NewProblem(http.StatusServiceUnavailable,
		httpapi.ProblemCodeDatabaseUnavailable, "The database is unavailable."))
}

// setCookie sets a cookie of Varco; a negative maxAge removes it.
func (s *Service) setCookie(w http.ResponseWriter, name, value, path string, maxAge int) {
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // Secure follows the public address, which may be plain http
		Name:     name,
		Value:    value,
		Path:     path,
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   s.secureCookie,
		SameSite: http.SameSiteLaxMode,
	})
}
