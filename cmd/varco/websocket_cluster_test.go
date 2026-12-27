// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

//go:build cluster

package main

// A connection that a client keeps open, such as a WebSocket, does not end because
// an API that is not its own comes, changes or goes.

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/mattia33011/varcogateway/internal/certtest"
	"github.com/mattia33011/varcogateway/internal/httpapi"
)

// socket is a WebSocket on the backend of the tests, which sends back what it is
// sent (/echo of whoami).
type socket struct {
	opened time.Time
	stop   chan struct{}
	end    sync.WaitGroup
	// died is why and when it ended before it was told to, and sent how many
	// messages came back. They are read after close.
	died string
	sent int
}

// openSocket opens a WebSocket with a Key, and sends a message every quarter of a
// second until it is closed.
func openSocket(t *testing.T, dial func() (net.Conn, error), host, path, key string) *socket {
	t.Helper()
	conn, err := dial()
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	_, _ = fmt.Fprintf(conn, "GET %s HTTP/1.1\r\nHost: %s\r\nAuthorization: Bearer %s\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n"+
		"Sec-WebSocket-Version: 13\r\nSec-WebSocket-Key: %s\r\n\r\n", path, host, key, base64.StdEncoding.EncodeToString([]byte("varco-e2e-varco!")))
	r := bufio.NewReader(conn)
	res, err := http.ReadResponse(r, nil) //nolint:bodyclose // the connection is closed below
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("no WebSocket: %s", res.Status)
	}
	s := &socket{opened: time.Now(), stop: make(chan struct{})}
	s.end.Go(func() {
		defer func() { _ = conn.Close() }()
		for {
			select {
			case <-s.stop:
				return
			case <-time.After(250 * time.Millisecond):
			}
			if err := echo(conn, r); err != nil {
				s.died = fmt.Sprintf("after %s: %v", time.Since(s.opened).Round(time.Second), err)
				return
			}
			s.sent++
		}
	})
	return s
}

// echo sends a text of 5 bytes, masked with zeros as a client may, and reads it back.
func echo(conn net.Conn, r *bufio.Reader) error {
	const text = "varco"
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := conn.Write(append([]byte{0x81, 0x80 | byte(len(text)), 0, 0, 0, 0}, text...)); err != nil {
		return err
	}
	back := make([]byte, 2+len(text))
	if _, err := io.ReadFull(r, back); err != nil {
		return err
	}
	if back[0] != 0x81 || string(back[2:]) != text {
		return fmt.Errorf("it sent back %q", back)
	}
	return nil
}

func (s *socket) close() {
	close(s.stop)
	s.end.Wait()
}

var listenerChanges = regexp.MustCompile(`(?m)^listener_manager\.listener_(?:modified|in_place_updated|added|removed): \d+$`)

// listeners is how many times each replica of an Envoy proxy changed a listener,
// empty on another implementation.
func listeners(t *testing.T) string {
	t.Helper()
	if !onEnvoy() {
		return ""
	}
	kubectl := func(ctx context.Context, args ...string) *exec.Cmd {
		return exec.CommandContext(ctx, "kubectl", append([]string{ //nolint:gosec // kubectl with the kubeconfig of this test
			"--kubeconfig", os.Getenv("VARCO_E2E_KUBECONFIG"), "-n", "envoy-gateway-system",
		}, args...)...)
	}
	out, err := kubectl(t.Context(), "get", "pods", "-o", "name", "-l", "gateway.envoyproxy.io/owning-gateway-name=varco").Output()
	if err != nil {
		t.Fatal(err)
	}
	var all []string
	for _, pod := range strings.Fields(string(out)) {
		stats, err := func() (string, error) {
			ctx, stop := context.WithCancel(t.Context())
			forward := kubectl(ctx, "port-forward", "--address", "127.0.0.1", pod, ":19000")
			defer func() {
				stop()
				_ = forward.Wait()
			}()
			said, err := forward.StdoutPipe()
			if err != nil {
				return "", err
			}
			if err := forward.Start(); err != nil {
				return "", err
			}
			// "Forwarding from 127.0.0.1:41234 -> 19000"
			line, err := bufio.NewReader(said).ReadString('\n')
			if err != nil {
				return "", err
			}
			address := strings.Fields(strings.TrimPrefix(line, "Forwarding from "))[0]
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+address+"/stats?filter=listener_manager", nil)
			if err != nil {
				return "", err
			}
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				return "", err
			}
			defer func() { _ = res.Body.Close() }()
			body, err := io.ReadAll(res.Body)
			return string(body), err
		}()
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, pod+": "+strings.Join(listenerChanges.FindAllString(stats, -1), ", "))
	}
	return strings.Join(all, "\n")
}

// deployDraft creates an API with a draft of its own, and deploys it.
func (e *e2e) deployDraft(name, host, prefix, protection, more string) {
	e.t.Helper()
	var a httpapi.Api
	e.i.sendJSON("POST", "/api/v1/apis", `{"name":"`+name+`"}`, http.StatusCreated, &a)
	e.i.sendJSON("PUT", "/api/v1/apis/"+name+"/draft", fmt.Sprintf(`{"draftRevision":%q,"draft":{"protection":%q,
		"address":{"gateway":{"namespace":"apim","name":"varco"},"host":%q,"pathPrefix":%q},
		"backend":{"type":"service","service":{"name":"echo","port":80}},%s"rewritePrefix":"/","timeoutSeconds":5}}`,
		a.DraftRevision, protection, host, prefix, more), http.StatusOK, &a)
	e.i.sendJSON("POST", "/api/v1/apis/"+name+"/deploy", `{"draftRevision":"`+a.DraftRevision+`"}`, http.StatusAccepted, nil)
}

// othersComeAndGo deploys APIs with every setting beside one with an open
// WebSocket, changes them and deletes them. otherHost is empty for no second host.
func (e *e2e) othersComeAndGo(host, otherHost string, dial func() (net.Conn, error)) {
	e.t.Helper()
	e.deployDraft("orders", host, "/orders", "protected", "")
	e.awaitReady("orders")
	key := e.createKey("/api/v1/apis/orders/keys", `{"name":"web-shop"}`)
	// The Key is there a moment after it is made, for each replica of the proxy.
	time.Sleep(8 * time.Second)
	s := openSocket(e.t, dial, host, "/orders/echo", key.Value)
	before := listeners(e.t)

	names := []string{"catalog", "guarded", "plain", "browsed"}
	e.step("others come", func() {
		e.deployDraft("catalog", host, "/orders/v2", "protected", "")
		e.deployDraft("guarded", host, "/guarded", "protected", `"rateLimit":{"requests":50,"unit":"second"},`)
		e.deployDraft("plain", host, "/plain", "public", `"cors":{"allowedOrigins":["https://app.example.test"]},`)
		e.deployDraft("browsed", host, "/browsed", "protected", `"cors":{"allowedOrigins":["https://app.example.test"]},`)
		start := time.Now()
		for _, name := range names {
			e.awaitReady(name)
			e.t.Logf("%s ready after %s", name, time.Since(start).Round(100*time.Millisecond))
		}
		if otherHost != "" {
			e.deployDraft("payments", otherHost, "/", "protected", `"rateLimit":{"requests":50,"unit":"second"},`)
			names = append(names, "payments")
			e.awaitReady("payments")
		}
	})
	e.step("others change", func() {
		e.change("catalog", func(d *httpapi.ApiSpec) { d.Protection = httpapi.Protection("public") })
		e.change("plain", func(d *httpapi.ApiSpec) { d.Protection = httpapi.Protection("protected") })
		time.Sleep(2 * time.Second)
		e.awaitReady("catalog")
		e.awaitReady("plain")
	})
	e.step("others go", func() {
		for _, name := range names {
			e.i.sendJSON("DELETE", "/api/v1/apis/"+name, "", http.StatusAccepted, nil)
		}
		e.eventually("the others to be gone", func() (bool, string) {
			var list struct{ Items []httpapi.ApiSummary }
			e.i.sendJSON("GET", "/api/v1/apis", "", http.StatusOK, &list)
			return len(list.Items) == 1, fmt.Sprint(len(list.Items), " APIs")
		})
	})
	if after := listeners(e.t); after != before {
		e.t.Errorf("the proxy changed its listeners:\n%s\nbefore\n%s", after, before)
	}
	e.step("the WebSocket outlives a proxy that drains", func() {
		// An Envoy that replaced a listener closes its connections after a minute.
		time.Sleep(70 * time.Second)
	})
	s.close()
	e.t.Logf("the WebSocket was open for %s, %d messages came back", time.Since(s.opened).Round(time.Second), s.sent)
	if s.died != "" {
		e.t.Errorf("the WebSocket ended %s", s.died)
	}
}

func TestOpenWebSocketsOnAGateway(t *testing.T) {
	e := newE2E(t)
	before := e.settled()
	e.othersComeAndGo(e2eHost, e2eOtherHost, func() (net.Conn, error) {
		return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(t.Context(), "tcp", e.gateway)
	})
	e.leave(before, []string{"orders"}, []string{"web-shop"})
}

func TestOpenWebSocketsOverHTTPS(t *testing.T) {
	authority := certtest.NewAuthority(t, "varco e2e authority")
	port := forwardTLS(t)
	indented := "    " + strings.ReplaceAll(strings.TrimSpace(string(authority.PEM())), "\n", "\n    ")
	e := newE2EWith(t, func(string) string {
		return fmt.Sprintf(e2eHTTPSGatewayConfig, indented, e2eCertificateInterval, port)
	})
	e.certificateSecret(authority.Issue(t, certtest.Options{Names: []string{e2eSecureHost}}))
	t.Cleanup(func() {
		_ = e.kube.Delete(context.Background(), &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: e2eNamespace, Name: e2eSecret}})
	})
	e.eventually("the Gateway to be available", func() (bool, string) {
		res := e.i.request("GET", "http://"+e.i.address+"/api/v1/gateways", "")
		return res.status == http.StatusOK && strings.Contains(res.body, `"available":true`), fmt.Sprintf("%d %.200s", res.status, res.body)
	})
	before := e.settled()
	e.othersComeAndGo(e2eSecureHost, "", func() (net.Conn, error) {
		d := &tls.Dialer{Config: &tls.Config{MinVersion: tls.VersionTLS12, ServerName: e2eSecureHost, RootCAs: authority.Pool(), NextProtos: []string{"http/1.1"}}}
		return d.DialContext(t.Context(), "tcp", fmt.Sprintf("127.0.0.1:%d", port))
	})
	e.leave(before, []string{"orders"}, []string{"web-shop"})
}
