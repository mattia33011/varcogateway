// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mattia33011/varcogateway/internal/config"
	"github.com/mattia33011/varcogateway/internal/database"
	"github.com/mattia33011/varcogateway/internal/history"
	"github.com/mattia33011/varcogateway/internal/httpapi"
	"github.com/mattia33011/varcogateway/internal/oidctest"
	"github.com/mattia33011/varcogateway/internal/session"
)

const publicURL = "https://varco.example.com"

type env struct {
	t        *testing.T
	provider *oidctest.Provider
	service  *Service
	sessions *session.Store
	database *database.Database
	logs     *bytes.Buffer
	options  Options
}

func secretFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func oidcConfig(t *testing.T, issuer string) config.OIDC {
	t.Helper()
	return config.OIDC{
		IssuerURL: issuer,
		ClientID:  oidctest.ClientID,
		// A trailing newline is what editors leave behind.
		ClientSecretFile: secretFile(t, oidctest.ClientSecret+"\n"),
		UsernameClaim:    "email",
		GroupsClaim:      "groups",
		ClaimPrefix:      "oidc:",
	}
}

// newEnv builds a service against a fresh provider; change may alter the
// options before.
func newEnv(t *testing.T, change ...func(*Options)) *env {
	t.Helper()
	provider := oidctest.New(t)
	logs := &bytes.Buffer{}
	logger := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	db := database.New(filepath.Join(t.TempDir(), "varco.db"), logger)
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	e := &env{t: t, provider: provider, sessions: session.NewStore(db.Conn), database: db, logs: logs}
	e.options = Options{
		Logger:    logger,
		PublicURL: publicURL,
		OIDC:      oidcConfig(t, provider.Issuer()),
		Sessions:  e.sessions,
		History:   history.NewStore(db.Conn, logger),
	}
	for _, c := range change {
		c(&e.options)
	}
	service, err := New(e.options)
	if err != nil {
		t.Fatal(err)
	}
	e.service = service
	return e
}

func (e *env) do(method, target string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(context.Background(), method, target, nil)
	for _, c := range cookies {
		req.AddCookie(&http.Cookie{Name: c.Name, Value: c.Value}) //nolint:gosec // a request cookie
	}
	rec := httptest.NewRecorder()
	e.service.ServeHTTP(rec, req)
	return rec
}

func cookie(rec *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// attempt is a login that has reached the provider and is about to come back.
type attempt struct {
	authorization *url.URL
	login         *http.Cookie
	callback      url.Values
}

func (e *env) start(query string) attempt {
	e.t.Helper()
	rec := e.do("GET", "/auth/login"+query)
	if rec.Code != http.StatusFound {
		e.t.Fatalf("login: status %d, body %s", rec.Code, rec.Body)
	}
	authorization, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		e.t.Fatal(err)
	}
	back := e.provider.Authorize(e.t, authorization.String())
	if got := back.Scheme + "://" + back.Host + back.Path; got != e.options.PublicURL+"/auth/callback" {
		e.t.Fatalf("redirect URI = %s", got)
	}
	login := cookie(rec, loginCookie)
	if login == nil {
		e.t.Fatal("no login cookie")
	}
	return attempt{authorization: authorization, login: login, callback: back.Query()}
}

func (e *env) finish(a attempt, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	return e.do("GET", "/auth/callback?"+a.callback.Encode(), append(cookies, a.login)...)
}

func (e *env) login() *http.Cookie {
	e.t.Helper()
	rec := e.finish(e.start(""))
	c := cookie(rec, CookieName)
	if rec.Code != http.StatusSeeOther || c == nil {
		e.t.Fatalf("callback: status %d, body %s", rec.Code, rec.Body)
	}
	return c
}

// authenticate checks a request with the given cookie as the API does.
func (e *env) authenticate(cookies ...*http.Cookie) error {
	req := httptest.NewRequestWithContext(context.Background(), "GET", "/api/v1/apis", nil)
	for _, c := range cookies {
		req.AddCookie(&http.Cookie{Name: c.Name, Value: c.Value}) //nolint:gosec // a request cookie
	}
	_, err := e.service.Authenticate(req)
	return err
}

func (e *env) identity(c *http.Cookie) session.Identity {
	e.t.Helper()
	s, err := e.sessions.Lookup(context.Background(), c.Value)
	if err != nil {
		e.t.Fatal(err)
	}
	return s.Identity
}

// assertRefused checks that a login ended in a problem and left no session.
func (e *env) assertRefused(rec *httptest.ResponseRecorder, status int, code httpapi.ProblemCode) {
	e.t.Helper()
	var p httpapi.Problem
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		e.t.Fatalf("body %q: %v", rec.Body, err)
	}
	if rec.Code != status || p.Code != code {
		e.t.Errorf("status %d, code %s, body %s; want %d %s", rec.Code, p.Code, rec.Body, status, code)
	}
	if c := cookie(rec, CookieName); c != nil {
		e.t.Errorf("a session cookie has been set: %v", c)
	}
	if n, err := e.sessions.RevokeAll(context.Background()); err != nil || n != 0 {
		e.t.Errorf("sessions created: %d, %v", n, err)
	}
}

func TestLoginRedirect(t *testing.T) {
	e := newEnv(t)
	a := e.start("")
	q := a.authorization.Query()
	for name, want := range map[string]string{
		"response_type":         "code",
		"client_id":             oidctest.ClientID,
		"redirect_uri":          publicURL + "/auth/callback",
		"code_challenge_method": "S256",
		"scope":                 "openid profile email groups",
	} {
		if got := q.Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	for _, name := range []string{"state", "nonce", "code_challenge"} {
		if len(q.Get(name)) < 43 {
			t.Errorf("%s = %q", name, q.Get(name))
		}
	}
	if q.Has("code_verifier") || q.Has("client_secret") {
		t.Error("a secret is sent through the browser")
	}
	c := a.login
	if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/auth" || c.MaxAge != 600 {
		t.Errorf("login cookie = %+v", c)
	}
	// The browser holds the pending login but cannot read it.
	for _, name := range []string{"state", "nonce"} {
		if strings.Contains(c.Value, q.Get(name)) {
			t.Errorf("the cookie shows the %s", name)
		}
	}
	b := e.start("")
	for _, name := range []string{"state", "nonce", "code_challenge"} {
		if b.authorization.Query().Get(name) == q.Get(name) {
			t.Errorf("%s is reused", name)
		}
	}
}

func TestSuccessfulLogin(t *testing.T) {
	e := newEnv(t)
	a := e.start("?returnTo=" + url.QueryEscape("/apis/orders?tab=access#top"))
	rec := e.finish(a)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status %d, body %s", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("Location"); got != publicURL+"/apis/orders?tab=access#top" {
		t.Errorf("Location = %q", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q", got)
	}
	if got := rec.Header().Get("Referrer-Policy"); got != "no-referrer" {
		t.Errorf("Referrer-Policy = %q", got)
	}
	c := cookie(rec, "varco_session")
	if c == nil {
		t.Fatal("no session cookie")
	}
	if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/" ||
		c.Domain != "" || c.MaxAge != 8*60*60 {
		t.Errorf("session cookie = %+v", c)
	}
	if cleared := cookie(rec, loginCookie); cleared == nil || cleared.MaxAge >= 0 {
		t.Errorf("the login cookie stays: %+v", cleared)
	}
	want := session.Identity{User: "oidc:editor@example.com", Groups: []string{"oidc:ops", "oidc:dev"}}
	if got := e.identity(c); !reflect.DeepEqual(got, want) {
		t.Errorf("identity = %+v", got)
	}
	if err := e.authenticate(c); err != nil {
		t.Errorf("authenticate: %v", err)
	}
}

func TestPlainHTTPCookies(t *testing.T) {
	e := newEnv(t, func(o *Options) { o.PublicURL = "http://localhost:8080" })
	a := e.start("")
	if a.login.Secure || !a.login.HttpOnly {
		t.Errorf("login cookie = %+v", a.login)
	}
	rec := e.finish(a)
	s := cookie(rec, CookieName)
	if s == nil || s.Secure || !s.HttpOnly || s.SameSite != http.SameSiteLaxMode {
		t.Errorf("session cookie = %+v (%s)", s, rec.Body)
	}
}

// A login begun on a replica ends on another, when they share the key.
func TestALoginEndsOnAnotherReplica(t *testing.T) {
	key, failure := bytes.Repeat([]byte{7}, 32), error(nil)
	e := newEnv(t, func(o *Options) {
		o.LoginKey = func(context.Context) ([]byte, error) { return key, failure }
	})
	another := func() {
		t.Helper()
		service, err := New(e.options)
		if err != nil {
			t.Fatal(err)
		}
		e.service = service
	}
	begun := e.start("")
	another()
	if rec := e.finish(begun); rec.Code != http.StatusSeeOther {
		t.Errorf("status %d, body %s", rec.Code, rec.Body)
	}
	// The key that cannot be read is no fault of the person, nor of the cookie.
	begun = e.start("")
	another()
	failure = errors.New("away")
	for name, rec := range map[string]*httptest.ResponseRecorder{"login": e.do("GET", "/auth/login"), "callback": e.finish(begun)} {
		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s: status %d, body %s", name, rec.Code, rec.Body)
		}
	}
	failure = nil
	if rec := e.finish(begun); rec.Code != http.StatusSeeOther {
		t.Errorf("after the database is back: status %d, body %s", rec.Code, rec.Body)
	}
}

func TestReturnTo(t *testing.T) {
	tests := map[string]string{
		"":                                     "/",
		"/":                                    "/",
		"/apis":                                "/apis",
		"/apis?x=1&y=%2F#z":                    "/apis?x=1&y=%2F#z",
		"apis":                                 "/",
		"https://evil.example.com":             "/",
		"//evil.example.com":                   "/",
		"///evil.example.com":                  "/",
		`/\evil.example.com`:                   "/",
		`\/evil.example.com`:                   "/",
		`/apis\..\x`:                           "/",
		"/\t/evil.example.com":                 "/",
		"/\r\n/evil.example.com":               "/",
		"/apis\x00":                            "/",
		" /apis":                               "/",
		"javascript:alert(1)":                  "/",
		"http:/evil.example.com":               "/",
		"@evil.example.com":                    "/",
		".evil.example.com":                    "/",
		"/%zz":                                 "/",
		"/" + strings.Repeat("a", maxReturnTo): "/",
	}
	for in, want := range tests {
		if got := safeReturnTo(in); got != want {
			t.Errorf("safeReturnTo(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestOpenRedirectIsNotFollowed(t *testing.T) {
	e := newEnv(t)
	for _, target := range []string{"//evil.example.com/x", "https://evil.example.com", `/\evil.example.com`} {
		rec := e.finish(e.start("?returnTo=" + url.QueryEscape(target)))
		if got := rec.Header().Get("Location"); got != publicURL+"/" {
			t.Errorf("returnTo %q: Location = %q", target, got)
		}
	}
}

func TestCallbackRefusals(t *testing.T) {
	past := time.Now().Add(-time.Hour).Unix()
	claims := func(c map[string]any) oidctest.Behaviour { return oidctest.Behaviour{Claims: c} }
	tests := map[string]struct {
		behaviour oidctest.Behaviour
		change    func(e *env, a *attempt)
		status    int
	}{
		"no login cookie": {change: func(_ *env, a *attempt) { a.login = &http.Cookie{Name: "other", Value: "x"} }}, //nolint:gosec // a request cookie
		"tampered cookie": {change: func(_ *env, a *attempt) {
			v := []byte(a.login.Value)
			i := len(v) / 2
			if v[i] == 'A' {
				v[i] = 'B'
			} else {
				v[i] = 'A'
			}
			a.login.Value = string(v) //nolint:gosec // a request cookie
		}},
		"cookie of another process": {change: func(e *env, _ *attempt) {
			other, err := New(e.options)
			if err != nil {
				e.t.Fatal(err)
			}
			e.service = other
		}},
		"expired attempt": {change: func(e *env, _ *attempt) {
			e.service.now = func() time.Time { return time.Now().Add(loginTimeout + time.Minute) }
		}},
		"no state":    {change: func(_ *env, a *attempt) { a.callback.Del("state") }},
		"wrong state": {change: func(_ *env, a *attempt) { a.callback.Set("state", "forged") }},
		"state of another attempt": {change: func(e *env, a *attempt) {
			a.callback.Set("state", e.start("").callback.Get("state"))
		}},
		// A stolen code does not work in another login: the verifier differs.
		"code of another attempt": {change: func(e *env, a *attempt) {
			a.callback.Set("code", e.start("").callback.Get("code"))
		}},
		"no code":      {change: func(_ *env, a *attempt) { a.callback.Del("code") }},
		"unknown code": {change: func(_ *env, a *attempt) { a.callback.Set("code", "forged") }},
		"provider error": {change: func(_ *env, a *attempt) {
			a.callback.Del("code")
			a.callback.Set("error", "access_denied")
		}},
		"wrong nonce":    {behaviour: claims(map[string]any{"nonce": "replayed"})},
		"no nonce":       {behaviour: claims(map[string]any{"nonce": nil})},
		"wrong audience": {behaviour: claims(map[string]any{"aud": "someone-else"})},
		"wrong authorized party": {behaviour: claims(map[string]any{
			"aud": []string{oidctest.ClientID, "other"}, "azp": "other",
		})},
		"wrong issuer":       {behaviour: claims(map[string]any{"iss": "https://evil.example.com"})},
		"expired token":      {behaviour: claims(map[string]any{"exp": past})},
		"unpublished key":    {behaviour: oidctest.Behaviour{WrongKey: true}},
		"no ID token":        {behaviour: oidctest.Behaviour{NoIDToken: true}},
		"email unverified":   {behaviour: claims(map[string]any{"email_verified": false})},
		"email not declared": {behaviour: claims(map[string]any{"email_verified": nil})},
		"verified as text":   {behaviour: claims(map[string]any{"email_verified": "true"})},
		"no email":           {behaviour: claims(map[string]any{"email": nil})},
		"empty email":        {behaviour: claims(map[string]any{"email": ""})},
		"email not text":     {behaviour: claims(map[string]any{"email": 7})},
		"groups not a list":  {behaviour: claims(map[string]any{"groups": map[string]any{"a": 1}})},
		"group not text":     {behaviour: claims(map[string]any{"groups": []any{"a", 7}})},
		"token endpoint down": {
			behaviour: oidctest.Behaviour{TokenStatus: http.StatusBadGateway},
			status:    http.StatusServiceUnavailable,
		},
		"provider gone": {
			behaviour: oidctest.Behaviour{Unreachable: true},
			status:    http.StatusServiceUnavailable,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			a := e.start("")
			e.provider.Set(tt.behaviour)
			if tt.change != nil {
				tt.change(e, &a)
			}
			status, code := http.StatusUnauthorized, httpapi.ProblemCodeUnauthenticated
			if tt.status != 0 {
				status, code = tt.status, httpapi.ProblemCodeInternal
			}
			e.assertRefused(e.finish(a), status, code)
		})
	}
}

func TestWrongClientSecret(t *testing.T) {
	e := newEnv(t, func(o *Options) { o.OIDC.ClientSecretFile = secretFile(t, "not-the-secret") })
	e.assertRefused(e.finish(e.start("")), http.StatusUnauthorized, httpapi.ProblemCodeUnauthenticated)
	if !strings.Contains(e.logs.String(), "invalid_client") {
		t.Errorf("the reason is not logged: %s", e.logs)
	}
	if strings.Contains(e.logs.String(), "not-the-secret") {
		t.Error("the client secret is logged")
	}
}

func TestCallbackCannotBeReplayed(t *testing.T) {
	e := newEnv(t)
	a := e.start("")
	if rec := e.finish(a); rec.Code != http.StatusSeeOther {
		t.Fatalf("status %d", rec.Code)
	}
	if _, err := e.sessions.RevokeAll(context.Background()); err != nil {
		t.Fatal(err)
	}
	// Even a browser that kept the login cookie cannot use the code twice.
	e.assertRefused(e.finish(a), http.StatusUnauthorized, httpapi.ProblemCodeUnauthenticated)
}

// A forged address must not cancel the login in progress.
func TestForgedCallbackKeepsTheAttempt(t *testing.T) {
	e := newEnv(t)
	a := e.start("")
	rec := e.do("GET", "/auth/callback?state=forged&code=x", a.login)
	if len(rec.Result().Cookies()) != 0 {
		t.Errorf("cookies changed: %v", rec.Result().Cookies())
	}
	if rec := e.finish(a); rec.Code != http.StatusSeeOther {
		t.Errorf("status %d", rec.Code)
	}
}

func TestClaims(t *testing.T) {
	tests := map[string]struct {
		change func(*config.OIDC)
		claims map[string]any
		want   session.Identity
	}{
		"custom claims and prefix": {
			change: func(o *config.OIDC) {
				o.UsernameClaim, o.GroupsClaim, o.ClaimPrefix = "preferred_username", "roles", "corp:"
			},
			// Only the email needs to be verified.
			claims: map[string]any{"preferred_username": "ada", "roles": []string{"admin"}, "email_verified": false},
			want:   session.Identity{User: "corp:ada", Groups: []string{"corp:admin"}},
		},
		"no groups": {
			claims: map[string]any{"groups": nil},
			want:   session.Identity{User: "oidc:editor@example.com", Groups: []string{}},
		},
		"one group as text": {
			claims: map[string]any{"groups": "ops"},
			want:   session.Identity{User: "oidc:editor@example.com", Groups: []string{"oidc:ops"}},
		},
		"empty groups dropped": {
			claims: map[string]any{"groups": []string{"", "ops"}},
			want:   session.Identity{User: "oidc:editor@example.com", Groups: []string{"oidc:ops"}},
		},
		// The prefix keeps the groups of the provider apart from those of the
		// cluster.
		"reserved group": {
			claims: map[string]any{"groups": []string{"system:masters"}},
			want:   session.Identity{User: "oidc:editor@example.com", Groups: []string{"oidc:system:masters"}},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, func(o *Options) {
				if tt.change != nil {
					tt.change(&o.OIDC)
				}
			})
			e.provider.Set(oidctest.Behaviour{Claims: tt.claims})
			if got := e.identity(e.login()); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("identity = %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestNewLoginReplacesTheSession(t *testing.T) {
	e := newEnv(t)
	old := e.login()
	fresh := cookie(e.finish(e.start(""), old), CookieName)
	if fresh == nil || fresh.Value == old.Value {
		t.Fatalf("cookie = %v", fresh)
	}
	if err := e.authenticate(old); err == nil {
		t.Error("the previous session is still valid")
	}
}

func TestAuthenticateRefuses(t *testing.T) {
	e := newEnv(t)
	good := e.login()
	for name, cookies := range map[string][]*http.Cookie{
		"no cookie":    nil,
		"empty":        {{Name: CookieName, Value: ""}},        //nolint:gosec // a request cookie
		"forged":       {{Name: CookieName, Value: "forged"}},  //nolint:gosec // a request cookie
		"other cookie": {{Name: "session", Value: good.Value}}, //nolint:gosec // a request cookie
	} {
		err := e.authenticate(cookies...)
		if err == nil || errors.Is(err, httpapi.ErrSessionsUnavailable) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestLogout(t *testing.T) {
	e := newEnv(t)
	mine, other := e.login(), e.login()

	rec := e.do("POST", "/auth/logout", mine)
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Fatalf("status %d, body %s", rec.Code, rec.Body)
	}
	c := cookie(rec, CookieName)
	if c == nil || c.MaxAge >= 0 || c.Value != "" || !c.HttpOnly || !c.Secure || c.Path != "/" {
		t.Errorf("cookie = %+v", c)
	}
	if err := e.authenticate(mine); err == nil {
		t.Error("the session survives the logout")
	}
	if err := e.authenticate(other); err != nil {
		t.Errorf("another session: %v", err)
	}

	// Without a cookie nothing is touched, so that another site cannot make the
	// browser forget it.
	rec = e.do("POST", "/auth/logout")
	if rec.Code != http.StatusNoContent || len(rec.Result().Cookies()) != 0 {
		t.Errorf("without cookie: status %d, cookies %v", rec.Code, rec.Result().Cookies())
	}
}

func TestRoutes(t *testing.T) {
	e := newEnv(t)
	for _, tt := range []struct {
		method, target string
		status         int
		allow          string
	}{
		{"POST", "/auth/login", 405, "GET"},
		{"HEAD", "/auth/login", 405, "GET"},
		{"POST", "/auth/callback", 405, "GET"},
		{"HEAD", "/auth/callback", 405, "GET"},
		{"GET", "/auth/logout", 405, "POST"},
		{"GET", "/auth", 404, ""},
		{"GET", "/auth/nothing", 404, ""},
		{"GET", "/auth/login/", 404, ""},
	} {
		rec := e.do(tt.method, tt.target)
		if rec.Code != tt.status || rec.Header().Get("Allow") != tt.allow {
			t.Errorf("%s %s: status %d, Allow %q", tt.method, tt.target, rec.Code, rec.Header().Get("Allow"))
		}
	}
}

func TestUnreachableProvider(t *testing.T) {
	// Building the service does not need the provider.
	e := newEnv(t)
	e.provider.Set(oidctest.Behaviour{Unreachable: true})
	e.assertRefused(e.do("GET", "/auth/login"), http.StatusServiceUnavailable, httpapi.ProblemCodeInternal)

	// The next login finds it again.
	e.provider.Set(oidctest.Behaviour{})
	c := e.login()

	// Sessions do not depend on the provider.
	e.provider.Set(oidctest.Behaviour{Unreachable: true})
	if err := e.authenticate(c); err != nil {
		t.Errorf("authenticate: %v", err)
	}
	if rec := e.do("POST", "/auth/logout", c); rec.Code != http.StatusNoContent {
		t.Errorf("logout: status %d", rec.Code)
	}
}

func TestNobodyListening(t *testing.T) {
	e := newEnv(t, func(o *Options) { o.OIDC.IssuerURL = "http://127.0.0.1:1" })
	e.assertRefused(e.do("GET", "/auth/login"), http.StatusServiceUnavailable, httpapi.ProblemCodeInternal)
}

func TestUnavailableDatabase(t *testing.T) {
	broken := database.New(filepath.Join(t.TempDir(), "missing", "varco.db"), slog.New(slog.DiscardHandler))
	e := newEnv(t, func(o *Options) {
		o.Sessions = session.NewStore(broken.Conn)
		o.History = history.NewStore(broken.Conn, o.Logger)
	})
	some := &http.Cookie{Name: CookieName, Value: "token"} //nolint:gosec // a request cookie

	if err := e.authenticate(some); !errors.Is(err, httpapi.ErrSessionsUnavailable) {
		t.Errorf("authenticate: %v", err)
	}
	// Without a cookie there is nothing to look up.
	if err := e.authenticate(); err == nil || errors.Is(err, httpapi.ErrSessionsUnavailable) {
		t.Errorf("authenticate without cookie: %v", err)
	}
	rec := e.finish(e.start(""))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "databaseUnavailable") ||
		cookie(rec, CookieName) != nil {
		t.Errorf("callback: status %d, body %s", rec.Code, rec.Body)
	}
	// The cookie is kept, so that the logout can be tried again.
	rec = e.do("POST", "/auth/logout", some)
	if rec.Code != http.StatusServiceUnavailable || cookie(rec, CookieName) != nil {
		t.Errorf("logout: status %d, cookies %v", rec.Code, rec.Result().Cookies())
	}
}

func TestNothingSecretIsLogged(t *testing.T) {
	e := newEnv(t)
	a := e.start("")
	rec := e.finish(a)
	c := cookie(rec, CookieName)
	if c == nil {
		t.Fatal(rec.Body)
	}
	if err := e.authenticate(c); err != nil {
		t.Fatal(err)
	}
	e.do("POST", "/auth/logout", c)
	// Failures too.
	e.finish(a)
	b := e.start("")
	e.provider.Set(oidctest.Behaviour{WrongKey: true})
	e.finish(b)
	e.provider.Set(oidctest.Behaviour{})
	d := e.start("")
	e.provider.Set(oidctest.Behaviour{Claims: map[string]any{"nonce": "replayed"}})
	e.finish(d)

	secrets := append(e.provider.Issued(), oidctest.ClientSecret, c.Value, a.login.Value,
		a.callback.Get("state"), a.authorization.Query().Get("nonce"))
	if len(secrets) < 8 || slices.Contains(secrets, "") {
		t.Fatalf("secrets = %d", len(secrets))
	}
	for _, s := range secrets {
		if strings.Contains(e.logs.String(), s) {
			t.Errorf("logged: %s", s)
		}
	}
	recorded := strings.Join(e.history(), "\n")
	for _, s := range secrets {
		if strings.Contains(recorded, s) {
			t.Errorf("recorded: %s", s)
		}
	}
	if !strings.Contains(e.logs.String(), "oidc:editor@example.com") {
		t.Errorf("the login is not attributed: %s", e.logs)
	}
}

// sql runs a statement on the database of the service.
func (e *env) sql(statement string) {
	e.t.Helper()
	db, err := e.database.Conn(context.Background())
	if err != nil {
		e.t.Fatal(err)
	}
	if _, err := db.ExecContext(context.Background(), statement); err != nil {
		e.t.Fatal(err)
	}
}

// history reads every column of the history, one text per entry.
func (e *env) history() []string {
	e.t.Helper()
	db, err := e.database.Conn(context.Background())
	if err != nil {
		e.t.Fatal(err)
	}
	rows, err := db.QueryContext(context.Background(), `SELECT actor || ' ' || action || ' ' || resource_type ||
		COALESCE(' ' || resource_name, '') || COALESCE(' ' || related_name, '') || ' ' || outcome
		FROM history ORDER BY id`)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			e.t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		e.t.Fatal(err)
	}
	return out
}

func TestLoginsAndLogoutsAreRecorded(t *testing.T) {
	e := newEnv(t)
	c := e.login()
	e.do("POST", "/auth/logout", c)
	// Neither a second logout nor a refused login changes anything.
	e.do("POST", "/auth/logout", c)
	a := e.start("")
	a.callback.Del("code")
	e.finish(a)
	want := []string{
		"oidc:editor@example.com session.login session success",
		"oidc:editor@example.com session.logout session success",
	}
	if got := e.history(); !slices.Equal(got, want) {
		t.Errorf("history = %q", got)
	}
	if got := strings.Count(e.logs.String(), `"msg":"history"`); got != 2 {
		t.Errorf("%d audit lines: %s", got, e.logs)
	}
}

// Nobody gets in without the login being recorded.
func TestLoginThatCannotBeRecordedIsRefused(t *testing.T) {
	e := newEnv(t)
	e.login()
	e.sql("DELETE FROM sessions")
	e.sql("CREATE TRIGGER full BEFORE INSERT ON history BEGIN SELECT RAISE(ABORT, 'disk full'); END")
	e.assertRefused(e.finish(e.start("")), http.StatusServiceUnavailable, httpapi.ProblemCodeDatabaseUnavailable)
	if !strings.Contains(e.logs.String(), "cannot be recorded") {
		t.Errorf("the reason is not logged: %s", e.logs)
	}

	none := newEnv(t, func(o *Options) { o.History = nil })
	none.assertRefused(none.finish(none.start("")), http.StatusServiceUnavailable, httpapi.ProblemCodeDatabaseUnavailable)
}

func TestFailedLoginIsRecordedAsSuch(t *testing.T) {
	e := newEnv(t)
	e.sql("CREATE TRIGGER full BEFORE INSERT ON sessions BEGIN SELECT RAISE(ABORT, 'disk full'); END")
	e.assertRefused(e.finish(e.start("")), http.StatusServiceUnavailable, httpapi.ProblemCodeDatabaseUnavailable)
	want := []string{"oidc:editor@example.com session.login session failure"}
	if got := e.history(); !slices.Equal(got, want) {
		t.Errorf("history = %q", got)
	}
}

// Ending a session never waits for the history: it takes rights away.
func TestLogoutWorksWithoutHistory(t *testing.T) {
	e := newEnv(t)
	c := e.login()
	e.sql("CREATE TRIGGER full BEFORE INSERT ON history BEGIN SELECT RAISE(ABORT, 'disk full'); END")
	if rec := e.do("POST", "/auth/logout", c); rec.Code != http.StatusNoContent {
		t.Fatalf("status %d, body %s", rec.Code, rec.Body)
	}
	if err := e.authenticate(c); err == nil {
		t.Error("the session survives the logout")
	}
	if !strings.Contains(e.logs.String(), "logout not recorded") {
		t.Errorf("logs = %s", e.logs)
	}
}

func TestProviderErrorIsNotEchoed(t *testing.T) {
	e := newEnv(t)
	a := e.start("")
	a.callback.Del("code")
	a.callback.Set("error", "<script>")
	a.callback.Set("error_description", "attacker text")
	rec := e.finish(a)
	for _, s := range []string{"script", "attacker"} {
		if strings.Contains(rec.Body.String(), s) || strings.Contains(e.logs.String(), s) {
			t.Errorf("%q is repeated: %s %s", s, rec.Body, e.logs)
		}
	}
}

func TestCABundle(t *testing.T) {
	t.Run("trusted", func(t *testing.T) {
		provider := oidctest.NewTLS(t)
		e := newEnv(t, func(o *Options) {
			o.OIDC.IssuerURL = provider.Issuer()
			o.OIDC.CABundle = provider.CA()
		})
		e.provider = provider
		// The whole flow, token and keys included, uses the bundle.
		e.login()
	})
	t.Run("unknown", func(t *testing.T) {
		provider := oidctest.NewTLS(t)
		e := newEnv(t, func(o *Options) { o.OIDC.IssuerURL = provider.Issuer() })
		if rec := e.do("GET", "/auth/login"); rec.Code != http.StatusServiceUnavailable {
			t.Errorf("status %d", rec.Code)
		}
	})
}

func TestClientSecretRequired(t *testing.T) {
	for name, path := range map[string]string{
		"missing": filepath.Join(t.TempDir(), "absent"),
		"empty":   secretFile(t, "\n"),
	} {
		o := Options{
			Logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
			PublicURL: publicURL,
			OIDC:      oidcConfig(t, "https://id.example.com"),
		}
		o.OIDC.ClientSecretFile = path
		if _, err := New(o); err == nil || !strings.Contains(err.Error(), "oidc.clientSecretFile") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}
