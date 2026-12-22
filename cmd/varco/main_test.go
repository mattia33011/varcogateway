// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mattia33011/varcogateway/internal/oidctest"
	"github.com/mattia33011/varcogateway/internal/permissions/permissionstest"
)

// configFor is a valid configuration with its secret and database in a
// temporary directory.
func configFor(t *testing.T, publicURL, listen, issuer, database string) string {
	t.Helper()
	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secret, []byte(oidctest.ClientSecret), 0o600); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf(`
publicURL: %s
listenAddress: %q
namespace: apim
oidc:
  issuerURL: %s
  clientID: %s
  clientSecretFile: %q
database:
  path: %q
`, publicURL, listen, issuer, oidctest.ClientID, secret, database)
}

// validConfig points to a provider where nobody listens.
func validConfig(t *testing.T) string {
	t.Helper()
	return configFor(t, "http://varco.example.com", "127.0.0.1:0", "http://127.0.0.1:1",
		filepath.Join(t.TempDir(), "varco.db"))
}

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil { //nolint:gosec // a file of the test, in its temporary directory
		t.Fatal(err)
	}
	return path
}

func TestInvalidConfigStopsStartup(t *testing.T) {
	var logs bytes.Buffer
	code := run(context.Background(), []string{"-config", writeConfig(t, validConfig(t)+"colour: blue\n")}, &logs)
	if code != 1 {
		t.Errorf("exit code = %d", code)
	}
	if !strings.Contains(logs.String(), "colour") || strings.Contains(logs.String(), `"msg":"listening"`) {
		t.Errorf("logs = %s", &logs)
	}
}

func TestVersion(t *testing.T) {
	var out, logs bytes.Buffer
	t.Cleanup(func(v string, w io.Writer) func() {
		return func() { version, stdout = v, w }
	}(version, stdout))
	version, stdout = "1.2.3", &out
	if code := run(context.Background(), []string{"-version"}, &logs); code != 0 {
		t.Errorf("exit code = %d", code)
	}
	if out.String() != "varco 1.2.3\n" || logs.Len() != 0 {
		t.Errorf("stdout = %q, logs = %q", &out, &logs)
	}
}

func TestBadArguments(t *testing.T) {
	for name, args := range map[string][]string{
		"unknown flag":        {"-nothing"},
		"unexpected argument": {"extra"},
	} {
		t.Run(name, func(t *testing.T) {
			if code := run(context.Background(), args, io.Discard); code != 2 {
				t.Errorf("exit code = %d", code)
			}
		})
	}
	if code := run(context.Background(), []string{"-h"}, io.Discard); code != 0 {
		t.Errorf("help: exit code = %d", code)
	}
}

// instanceLifetime is how long an instance runs before it is stopped.
var instanceLifetime = defaultInstanceLifetime

const defaultInstanceLifetime = 30 * time.Second

// instance is Varco running inside the test.
type instance struct {
	t       *testing.T
	address string
	client  *http.Client

	mu   sync.Mutex
	logs bytes.Buffer
	stop func()
}

func (i *instance) Logs() string {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.logs.String()
}

// start runs Varco on a cluster that allows everything.
func start(t *testing.T, config string) *instance {
	t.Helper()
	return startOn(t, config, fakeCluster(t, permissionstest.Granting(permissionstest.Edit...)))
}

// startOn runs Varco on the API server at cluster, finds its address in the logs
// and stops it at the end of the test.
func startOn(t *testing.T, config, cluster string) *instance {
	t.Helper()
	useCluster(t, cluster)
	return startHere(t, config)
}

// startHere runs Varco on the cluster of KUBECONFIG.
func startHere(t *testing.T, config string) *instance {
	t.Helper()
	reader, writer := io.Pipe()
	ctx, cancel := context.WithTimeout(context.Background(), instanceLifetime)
	done := make(chan int, 1)
	path := writeConfig(t, config)
	go func() {
		done <- run(ctx, []string{"-config", path}, writer)
		_ = writer.Close()
	}()

	i := &instance{t: t}
	listening := make(chan string, 1)
	read := make(chan struct{})
	go func() {
		defer close(read)
		defer close(listening)
		lines := bufio.NewScanner(reader)
		for lines.Scan() {
			i.mu.Lock()
			i.logs.Write(append(lines.Bytes(), '\n'))
			i.mu.Unlock()
			var entry struct{ Msg, Address string }
			if json.Unmarshal(lines.Bytes(), &entry) == nil && entry.Msg == "listening" {
				listening <- entry.Address
			}
		}
	}()
	i.stop = sync.OnceFunc(func() {
		cancel()
		if code := <-done; code != 0 {
			t.Errorf("exit code = %d, logs %s", code, i.Logs())
		}
		<-read
	})
	address, ok := <-listening
	if !ok {
		t.Fatalf("not started: %s", i.Logs())
	}
	t.Cleanup(i.stop)
	i.address = address

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	i.client = &http.Client{
		Jar:           jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return i
}

// answer is a response whose body has been read.
type answer struct {
	status int
	header http.Header
	body   string
}

// request sends a request, with the cookies of the instance and possibly a
// forged session. A change carries the origin of the panel served at that
// address, as a browser would.
func (i *instance) request(method, target, forged string) answer {
	i.t.Helper()
	origin := ""
	if method != http.MethodGet {
		origin = "http://" + i.address
	}
	req := i.newRequest(method, target, origin)
	if forged != "" {
		req.Header.Set("Cookie", "varco_session="+forged)
	}
	return i.send(req)
}

func (i *instance) newRequest(method, target, origin string) *http.Request {
	i.t.Helper()
	req, err := http.NewRequestWithContext(i.t.Context(), method, target, nil)
	if err != nil {
		i.t.Fatal(err)
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	return req
}

func (i *instance) send(req *http.Request) answer {
	i.t.Helper()
	res, err := i.client.Do(req)
	if err != nil {
		i.t.Fatal(err)
	}
	body, err := io.ReadAll(res.Body)
	if err := errors.Join(err, res.Body.Close()); err != nil {
		i.t.Fatal(err)
	}
	return answer{res.StatusCode, res.Header, string(body)}
}

// post sends a request that changes something from the given origin.
func (i *instance) post(path, origin string) answer {
	i.t.Helper()
	return i.send(i.newRequest(http.MethodPost, "http://"+i.address+path, origin))
}

func (i *instance) expect(method, path string, status int) answer {
	i.t.Helper()
	return i.expectWith(method, path, "", status)
}

func (i *instance) expectWith(method, path, forged string, status int) answer {
	i.t.Helper()
	res := i.request(method, "http://"+i.address+path, forged)
	if res.status != status {
		i.t.Fatalf("%s %s: status %d, want %d, body %s", method, path, res.status, status, res.body)
	}
	return res
}

// With the provider unreachable only the login fails.
func TestRunWithUnreachableProvider(t *testing.T) {
	i := start(t, validConfig(t))
	i.expect("GET", "/healthz", http.StatusOK)
	i.expect("GET", "/readyz", http.StatusOK)
	i.expect("GET", "/auth/login", http.StatusServiceUnavailable)
	i.expect("GET", "/api/v1/apis", http.StatusUnauthorized)
	i.expectWith("GET", "/api/v1/apis", "forged", http.StatusUnauthorized)
	if !strings.Contains(i.Logs(), `"level":"WARN"`) {
		t.Error("no warning for a public address in plain http")
	}
}

func TestRunWithUnusableDatabase(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing", "varco.db")
	i := start(t, configFor(t, "http://localhost:8080", "127.0.0.1:0", "http://127.0.0.1:1", missing))
	i.expect("GET", "/healthz", http.StatusOK)
	i.expectWith("GET", "/api/v1/apis", "forged", http.StatusServiceUnavailable)
	// The panel answers before the background attempt has logged its reason.
	for deadline := time.Now().Add(5 * time.Second); !strings.Contains(i.Logs(), "the database cannot be opened"); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the reason is not logged: %s", i.Logs())
		}
	}
}

// freeAddress finds a port, because the public address must be known before
// Varco starts.
func freeAddress(t *testing.T) string {
	t.Helper()
	var lc net.ListenConfig
	l, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := l.Addr().String()
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	return address
}

// logIn follows the redirects of a login, as a browser would.
func (i *instance) logIn(provider *oidctest.Provider) {
	i.t.Helper()
	res := i.expect("GET", "/auth/login?returnTo=/history", http.StatusFound)
	back := provider.Authorize(i.t, res.header.Get("Location"))
	res = i.request("GET", back.String(), "")
	if res.status != http.StatusSeeOther || res.header.Get("Location") != "http://"+i.address+"/history" {
		i.t.Fatalf("callback: %d %s %s", res.status, res.header.Get("Location"), res.body)
	}
}

func TestLoginLogoutAndRevocation(t *testing.T) {
	provider := oidctest.New(t)
	address := freeAddress(t)
	config := configFor(t, "http://"+address, address, provider.Issuer(), filepath.Join(t.TempDir(), "varco.db"))
	i := start(t, config)

	i.expect("GET", "/api/v1/apis", http.StatusUnauthorized)
	i.logIn(provider)
	i.expect("GET", "/api/v1/history", http.StatusOK)
	i.expect("POST", "/auth/logout", http.StatusNoContent)
	i.expect("GET", "/api/v1/apis", http.StatusUnauthorized)

	i.logIn(provider)
	i.expect("GET", "/api/v1/history", http.StatusOK)
	var logs bytes.Buffer
	if code := run(t.Context(), []string{"-config", writeConfig(t, config), "sessions", "revoke", "--all"}, &logs); code != 0 {
		t.Fatalf("revoke: exit code = %d, %s", code, &logs)
	}
	if !strings.Contains(logs.String(), `"count":1`) {
		t.Errorf("logs = %s", &logs)
	}
	i.expect("GET", "/api/v1/apis", http.StatusUnauthorized)

	// Sessions survive a restart.
	i.logIn(provider)
	i.stop()
	again := start(t, config)
	again.client = i.client
	again.expect("GET", "/api/v1/history", http.StatusOK)
}

func TestStartupNeedsOIDC(t *testing.T) {
	valid := validConfig(t)
	for name, tt := range map[string]struct{ content, want string }{
		"no OIDC at all": {"publicURL: http://localhost:8080\nnamespace: apim\n", "oidc.issuerURL"},
		"no secret file": {strings.Replace(valid, "clientSecretFile: \"", "clientSecretFile: \"/nowhere", 1), "oidc.clientSecretFile"},
	} {
		t.Run(name, func(t *testing.T) {
			var logs bytes.Buffer
			code := run(t.Context(), []string{"-config", writeConfig(t, tt.content)}, &logs)
			if code != 1 || !strings.Contains(logs.String(), tt.want) || strings.Contains(logs.String(), `"msg":"listening"`) {
				t.Errorf("exit code = %d, logs %s", code, &logs)
			}
		})
	}
}

func TestRevokeRefusals(t *testing.T) {
	path := writeConfig(t, validConfig(t))
	for name, tt := range map[string]struct {
		args []string
		code int
	}{
		"without --all":    {[]string{"-config", path, "sessions", "revoke"}, 2},
		"unknown command":  {[]string{"-config", path, "sessions", "list"}, 2},
		"extra argument":   {[]string{"-config", path, "sessions", "revoke", "--all", "extra"}, 2},
		"help":             {[]string{"sessions", "revoke", "-h"}, 0},
		"missing database": {[]string{"sessions", "revoke", "--all", "-config", path}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			if code := run(t.Context(), tt.args, io.Discard); code != tt.code {
				t.Errorf("exit code = %d, want %d", code, tt.code)
			}
		})
	}
}
