// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

// Package oidctest runs a minimal OpenID Connect provider inside tests. It logs
// everybody in without asking, and can be told to misbehave.
package oidctest

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
)

// Credentials of the only client of the provider.
const (
	ClientID     = "varco"
	ClientSecret = "test-client-secret"
)

// Behaviour describes who logs in and what goes wrong.
type Behaviour struct {
	// Claims are merged over the default claims of the ID token; a nil value
	// removes a claim.
	Claims map[string]any
	// WrongKey signs the ID token with a key the provider does not publish.
	WrongKey bool
	// NoIDToken leaves the ID token out of the token response.
	NoIDToken bool
	// TokenStatus, when set, is how the token endpoint fails.
	TokenStatus int
	// Unreachable makes every endpoint fail.
	Unreachable bool
}

type grant struct {
	nonce, challenge, redirectURI string
}

// Provider is a running provider.
type Provider struct {
	server *httptest.Server
	key    *rsa.PrivateKey
	wrong  *rsa.PrivateKey

	mu        sync.Mutex
	behaviour Behaviour
	grants    map[string]grant
	issued    []string
}

// New starts a provider on plain http, stopped at the end of the test.
func New(t testing.TB) *Provider {
	t.Helper()
	p := newProvider(t)
	p.server = httptest.NewServer(p.routes())
	t.Cleanup(p.server.Close)
	return p
}

// NewTLS starts a provider on https with a certificate of its own authority.
func NewTLS(t testing.TB) *Provider {
	t.Helper()
	p := newProvider(t)
	p.server = httptest.NewTLSServer(p.routes())
	t.Cleanup(p.server.Close)
	return p
}

func newProvider(t testing.TB) *Provider {
	t.Helper()
	p := &Provider{grants: map[string]grant{}}
	for _, key := range []**rsa.PrivateKey{&p.key, &p.wrong} {
		k, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			t.Fatal(err)
		}
		*key = k
	}
	return p
}

// Issuer is the address of the provider.
func (p *Provider) Issuer() string { return p.server.URL }

// CA is the PEM certificate of a provider on https.
func (p *Provider) CA() string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: p.server.Certificate().Raw}))
}

// Set changes the behaviour of the provider.
func (p *Provider) Set(b Behaviour) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.behaviour = b
}

// Issued returns every secret value the provider has handed out: codes and
// tokens.
func (p *Provider) Issued() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.issued...)
}

// Authorize follows an authorization request as the browser of a person who
// agrees, and returns the address the provider sends the browser back to.
func (p *Provider) Authorize(t testing.TB, authorizationURL string) *url.URL {
	t.Helper()
	client := p.server.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, authorizationURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusFound {
		t.Fatalf("authorization refused: %s", res.Status)
	}
	location, err := res.Location()
	if err != nil {
		t.Fatal(err)
	}
	return location
}

func (p *Provider) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", p.discovery)
	mux.HandleFunc("GET /keys", p.keys)
	mux.HandleFunc("GET /authorize", p.authorize)
	mux.HandleFunc("POST /token", p.token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p.current().Unreachable {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func (p *Provider) current() Behaviour {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.behaviour
}

func (p *Provider) discovery(w http.ResponseWriter, _ *http.Request) {
	issuer := p.Issuer()
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                issuer,
		"authorization_endpoint":                issuer + "/authorize",
		"token_endpoint":                        issuer + "/token",
		"jwks_uri":                              issuer + "/keys",
		"scopes_supported":                      []string{"openid", "email", "profile", "groups"},
		"id_token_signing_alg_values_supported": []string{"RS256"},
	})
}

func (p *Provider) keys(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, jose.JSONWebKeySet{Keys: []jose.JSONWebKey{
		{Key: &p.key.PublicKey, KeyID: "test", Algorithm: "RS256", Use: "sig"},
	}})
}

func (p *Provider) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("client_id") != ClientID || q.Get("response_type") != "code" ||
		q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	back, err := url.Parse(q.Get("redirect_uri"))
	if err != nil {
		http.Error(w, "invalid redirect_uri", http.StatusBadRequest)
		return
	}
	code := rand.Text()
	p.mu.Lock()
	p.grants[code] = grant{nonce: q.Get("nonce"), challenge: q.Get("code_challenge"), redirectURI: q.Get("redirect_uri")}
	p.issued = append(p.issued, code)
	p.mu.Unlock()
	back.RawQuery = url.Values{"code": {code}, "state": {q.Get("state")}}.Encode()
	http.Redirect(w, r, back.String(), http.StatusFound) //nolint:gosec // a provider redirects where asked
}

func (p *Provider) token(w http.ResponseWriter, r *http.Request) {
	behaviour := p.current()
	if behaviour.TokenStatus != 0 {
		writeJSON(w, behaviour.TokenStatus, map[string]string{"error": "server_error"})
		return
	}
	id, secret, ok := r.BasicAuth()
	if !ok {
		id, secret = r.PostFormValue("client_id"), r.PostFormValue("client_secret")
	}
	if id != ClientID || secret != ClientSecret {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_client"})
		return
	}

	// A code works once.
	p.mu.Lock()
	g, found := p.grants[r.PostFormValue("code")]
	delete(p.grants, r.PostFormValue("code"))
	p.mu.Unlock()
	sum := sha256.Sum256([]byte(r.PostFormValue("code_verifier")))
	if !found || r.PostFormValue("grant_type") != "authorization_code" ||
		r.PostFormValue("redirect_uri") != g.redirectURI ||
		base64.RawURLEncoding.EncodeToString(sum[:]) != g.challenge {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant"})
		return
	}

	accessToken := rand.Text()
	response := map[string]any{"access_token": accessToken, "token_type": "Bearer", "expires_in": 3600}
	issued := []string{accessToken, r.PostFormValue("code_verifier")}
	if !behaviour.NoIDToken {
		idToken, err := p.sign(g.nonce, behaviour)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		response["id_token"] = idToken
		issued = append(issued, idToken)
	}
	p.mu.Lock()
	p.issued = append(p.issued, issued...)
	p.mu.Unlock()
	writeJSON(w, http.StatusOK, response)
}

func (p *Provider) sign(nonce string, b Behaviour) (string, error) {
	now := time.Now()
	claims := map[string]any{
		"iss": p.Issuer(), "aud": ClientID, "sub": "1234",
		"iat": now.Unix(), "exp": now.Add(time.Hour).Unix(), "nonce": nonce,
		"email": "editor@example.com", "email_verified": true,
		"groups": []string{"ops", "dev"},
	}
	maps.Copy(claims, b.Claims)
	maps.DeleteFunc(claims, func(_ string, v any) bool { return v == nil })

	key := p.key
	if b.WrongKey {
		key = p.wrong
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key},
		(&jose.SignerOptions{}).WithHeader("kid", "test"))
	if err != nil {
		return "", err
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	signed, err := signer.Sign(payload)
	if err != nil {
		return "", err
	}
	return signed.CompactSerialize()
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
