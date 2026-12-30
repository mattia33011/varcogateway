// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/mattia33011/varcogateway/internal/history"
	"github.com/mattia33011/varcogateway/internal/httpapi"
	"github.com/mattia33011/varcogateway/internal/session"
)

// errUnreachable marks failures that are not the fault of whoever logs in.
var errUnreachable = errors.New("identity provider unreachable")

// errorCode is the shape of the OAuth error codes; anything else is not repeated
// in the logs.
var errorCode = regexp.MustCompile(`^[a-z_]{1,64}$`)

const (
	invalidAttempt = "The login attempt is not valid or has expired. Start again."
	loginRefused   = "The login has been refused."
)

// loginError is a refused login: detail is for the person, err for the logs.
type loginError struct {
	detail string
	err    error
}

func (e *loginError) Error() string { return e.err.Error() }
func (e *loginError) Unwrap() error { return e.err }

func refuse(detail, format string, args ...any) error {
	return &loginError{detail: detail, err: fmt.Errorf(format, args...)}
}

// provider returns the provider, discovering it the first time it is reachable.
func (s *Service) provider() (*oidc.Provider, error) {
	if p := s.discovered.Load(); p != nil {
		return p, nil
	}
	// Not the context of a request: the provider keeps it to fetch its keys. The
	// client bounds the time taken.
	p, err := oidc.NewProvider(oidc.ClientContext(context.Background(), s.client), s.oidc.IssuerURL)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errUnreachable, err)
	}
	s.discovered.Store(p)
	return p, nil
}

// oauth returns the provider and the OAuth configuration to talk to it.
func (s *Service) oauth() (*oidc.Provider, *oauth2.Config, error) {
	p, err := s.provider()
	if err != nil {
		return nil, nil, err
	}
	var metadata struct {
		Scopes []string `json:"scopes_supported"`
	}
	if err := p.Claims(&metadata); err != nil {
		return nil, nil, fmt.Errorf("read provider metadata: %w", err)
	}
	scopes := []string{oidc.ScopeOpenID, "profile", "email"}
	// Some providers refuse scopes they do not know.
	if slices.Contains(metadata.Scopes, "groups") {
		scopes = append(scopes, "groups")
	}
	return p, &oauth2.Config{
		ClientID:     s.oidc.ClientID,
		ClientSecret: s.clientSecret,
		Endpoint:     p.Endpoint(),
		RedirectURL:  s.publicURL + callbackPath,
		Scopes:       scopes,
	}, nil
}

// login sends the browser to the provider.
func (s *Service) login(w http.ResponseWriter, r *http.Request) {
	_, client, err := s.oauth()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	state, err := randomValue()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	nonce, err := randomValue()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	pending := pendingLogin{
		State:    state,
		Nonce:    nonce,
		Verifier: oauth2.GenerateVerifier(),
		ReturnTo: safeReturnTo(r.URL.Query().Get("returnTo")),
		Expires:  s.now().Add(loginTimeout),
	}
	sealed, err := s.sealLogin(r.Context(), pending)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.setCookie(w, loginCookie, sealed, "/auth", int(loginTimeout.Seconds()))
	http.Redirect(w, r, client.AuthCodeURL(state,
		oidc.Nonce(nonce), oauth2.S256ChallengeOption(pending.Verifier)), http.StatusFound)
}

// callback receives the browser back from the provider and starts a session.
func (s *Service) callback(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	query := r.URL.Query()
	pending, err := s.pendingFor(r, query.Get("state"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// Only the matching callback consumes the attempt.
	s.setCookie(w, loginCookie, "", "/auth", -1)

	identity, err := s.identify(ctx, query, pending)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// Nobody gets in without the login being recorded.
	change, err := s.history.Begin(ctx, identity.User, history.Event{Action: history.SessionLogin})
	if err != nil {
		s.databaseUnavailable(w, r, "login refused: it cannot be recorded in the history", err)
		return
	}
	token, err := s.sessions.Create(ctx, identity)
	if err != nil {
		change.Finish(ctx, history.Failure)
		s.databaseUnavailable(w, r, "login failed", err)
		return
	}
	// The browser forgets its previous session: end it too.
	if old, err := r.Cookie(CookieName); err == nil {
		if err := s.sessions.Delete(ctx, old.Value); err != nil {
			s.logger.WarnContext(ctx, "previous session not ended", "error", err)
		}
	}
	change.Finish(ctx, history.Success)
	s.logger.InfoContext(ctx, "login", "user", identity.User)
	s.setCookie(w, CookieName, token, "/", int(session.Lifetime.Seconds()))
	// Absolute, so that the path cannot be read as another address.
	http.Redirect(w, r, s.publicURL+safeReturnTo(pending.ReturnTo), http.StatusSeeOther)
}

// pendingFor returns the login in progress in this browser, if the state is its.
func (s *Service) pendingFor(r *http.Request, state string) (pendingLogin, error) {
	cookie, err := r.Cookie(loginCookie)
	if err != nil {
		return pendingLogin{}, refuse(invalidAttempt, "no login cookie")
	}
	pending, err := s.openLogin(r.Context(), cookie.Value)
	if errors.Is(err, errNoLoginKey) {
		return pendingLogin{}, err
	}
	if err != nil {
		return pendingLogin{}, refuse(invalidAttempt, "%w", err)
	}
	if subtle.ConstantTimeCompare([]byte(state), []byte(pending.State)) != 1 {
		return pendingLogin{}, refuse(invalidAttempt, "state does not match")
	}
	return pending, nil
}

// identify redeems the code and reads who logged in from the verified ID token.
func (s *Service) identify(ctx context.Context, query url.Values, pending pendingLogin) (session.Identity, error) {
	var none session.Identity
	if code := query.Get("error"); code != "" {
		return none, refuse(loginRefused, "the provider answered with error %q", printable(code))
	}
	code := query.Get("code")
	if code == "" {
		return none, refuse(invalidAttempt, "no code")
	}
	provider, client, err := s.oauth()
	if err != nil {
		return none, err
	}
	ctx = oidc.ClientContext(ctx, s.client)
	tokens, err := client.Exchange(ctx, code, oauth2.VerifierOption(pending.Verifier))
	if err != nil {
		return none, exchangeError(err)
	}
	raw, ok := tokens.Extra("id_token").(string)
	if !ok || raw == "" {
		return none, refuse(loginRefused, "no ID token in the token response")
	}
	// Signature, issuer, audience and expiry.
	idToken, err := provider.Verifier(&oidc.Config{ClientID: s.oidc.ClientID}).Verify(ctx, raw)
	if err != nil {
		return none, refuse(loginRefused, "ID token refused: %w", err)
	}
	if subtle.ConstantTimeCompare([]byte(idToken.Nonce), []byte(pending.Nonce)) != 1 {
		return none, refuse(loginRefused, "ID token refused: nonce does not match")
	}
	var claims map[string]any
	if err := idToken.Claims(&claims); err != nil {
		return none, refuse(loginRefused, "read claims: %w", err)
	}
	if party, present := claims["azp"]; present && party != s.oidc.ClientID {
		return none, refuse(loginRefused, "ID token refused: issued for another party")
	}
	return s.identityFrom(claims)
}

func printable(code string) string {
	if !errorCode.MatchString(code) {
		return "unrecognised"
	}
	return code
}

// exchangeError tells a refused code from an unreachable provider. The response
// of the provider is left out: only its status and error code are kept.
func exchangeError(err error) error {
	var answer *oauth2.RetrieveError
	var network *url.Error
	switch {
	case errors.As(err, &answer):
		status := 0
		if answer.Response != nil {
			status = answer.Response.StatusCode
		}
		if status >= http.StatusInternalServerError {
			return fmt.Errorf("%w: the token endpoint answered %d", errUnreachable, status)
		}
		return refuse(loginRefused, "code refused: status %d, error %q", status, printable(answer.ErrorCode))
	case errors.As(err, &network):
		return fmt.Errorf("%w: %w", errUnreachable, network)
	}
	return refuse(loginRefused, "token response not understood")
}

// identityFrom applies the configured claims and prefix.
func (s *Service) identityFrom(claims map[string]any) (session.Identity, error) {
	var none session.Identity
	user, ok := claims[s.oidc.UsernameClaim].(string)
	if !ok || user == "" {
		return none, refuse("The identity provider did not say who you are.",
			"claim %q is missing or not a text", s.oidc.UsernameClaim)
	}
	if s.oidc.UsernameClaim == "email" && claims["email_verified"] != true {
		return none, refuse("The email address is not verified by the identity provider.",
			"claim \"email_verified\" is not true")
	}

	var names []any
	switch v := claims[s.oidc.GroupsClaim].(type) {
	case nil:
	case string:
		names = []any{v}
	case []any:
		names = v
	default:
		return none, refuse(loginRefused, "claim %q is not a list of texts", s.oidc.GroupsClaim)
	}
	groups := make([]string, 0, len(names))
	for _, n := range names {
		name, ok := n.(string)
		if !ok {
			return none, refuse(loginRefused, "claim %q is not a list of texts", s.oidc.GroupsClaim)
		}
		if name != "" {
			groups = append(groups, s.oidc.ClaimPrefix+name)
		}
	}
	return session.Identity{User: s.oidc.ClaimPrefix + user, Groups: groups}, nil
}

// fail answers a login that did not succeed.
func (s *Service) fail(w http.ResponseWriter, r *http.Request, err error) {
	var refused *loginError
	switch {
	case errors.As(err, &refused):
		s.logger.WarnContext(r.Context(), "login refused", "reason", err.Error())
		httpapi.WriteProblem(w, httpapi.NewProblem(http.StatusUnauthorized,
			httpapi.ProblemCodeUnauthenticated, refused.detail))
	case errors.Is(err, errNoLoginKey):
		s.databaseUnavailable(w, r, "login not possible", err)
	case errors.Is(err, errUnreachable):
		s.logger.ErrorContext(r.Context(), "login not possible", "error", err)
		httpapi.WriteProblem(w, httpapi.NewProblem(http.StatusServiceUnavailable,
			httpapi.ProblemCodeInternal, "The identity provider cannot be reached. Try again later."))
	default:
		s.logger.ErrorContext(r.Context(), "login failed", "error", err)
		httpapi.WriteProblem(w, httpapi.NewProblem(http.StatusInternalServerError, httpapi.ProblemCodeInternal, ""))
	}
}
