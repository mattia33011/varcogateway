//go:build cluster

// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	coordinationv1 "k8s.io/api/coordination/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/database"
	"github.com/mattia33011/varcogateway/internal/httpapi"
	"github.com/mattia33011/varcogateway/internal/recording"
	"github.com/mattia33011/varcogateway/internal/session"
)

const (
	// The release is not named like the Gateway, whose Deployment has that name.
	panelRelease = "panel"
	panelName    = "panel-varco"
	panelHost    = "panel.example.test"
	panelValues  = `
config:
  publicURL: http://` + panelHost + `
  oidc: {issuerURL: "http://127.0.0.1:1", clientID: varco}
  updates: {check: false}
  gatewayClasses:
    - name: agentgateway
      driver: agentgateway
      gateways:
        - namespace: apim
          name: varco
          probeAddress: varco.apim.svc
          hosts: [{name: api.example.test, protocol: HTTP}]
oidcClientSecret: {name: panel-oidc}
image: {repository: varco}
`
	panelPostgreSQL = `
postgresql:
  address: postgresql.apim.svc:5432
  database: varco
  passwordSecret: {name: postgresql}
  caSecret: {name: postgresql}
recording: {enabled: true}
`
	panelObjects = `
apiVersion: v1
kind: Secret
metadata: {name: panel-oidc, namespace: apim}
stringData: {clientSecret: not-used}
---
apiVersion: gateway.networking.k8s.io/v1
kind: HTTPRoute
metadata: {name: panel, namespace: apim}
spec:
  parentRefs: [{name: varco}]
  hostnames: [` + panelHost + `]
  rules: [{backendRefs: [{name: ` + panelName + `, port: 80}]}]
`
	// It has the volume of the chart while Varco is stopped.
	panelVolumePod = `
apiVersion: v1
kind: Pod
metadata: {name: panel-volume, namespace: apim}
spec:
  terminationGracePeriodSeconds: 0
  securityContext: {runAsUser: 65532, runAsGroup: 65532, fsGroup: 65532}
  containers:
    - name: shell
      image: postgres:18-alpine
      command: [sleep, "3600"]
      volumeMounts: [{name: data, mountPath: /data}]
  volumes: [{name: data, persistentVolumeClaim: {claimName: ` + panelName + `}}]
`
)

// panelE2E is Varco installed in the cluster with the chart.
type panelE2E struct {
	t    *testing.T
	kube client.Client
	port string
	// token is the session of who asks.
	token string
}

func (p *panelE2E) command(input, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(p.t.Context(), name, args...) //nolint:gosec // kubectl, helm and docker, with the arguments of this test
	cmd.Env = append(os.Environ(), "KUBECONFIG="+os.Getenv("VARCO_E2E_KUBECONFIG"))
	cmd.Stdin = strings.NewReader(input)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (p *panelE2E) must(input, name string, args ...string) string {
	p.t.Helper()
	out, err := p.command(input, name, args...)
	if err != nil {
		p.t.Fatalf("%s %s: %v: %s", name, strings.Join(args, " "), err, out)
	}
	return out
}

func (p *panelE2E) kubectl(args ...string) string {
	p.t.Helper()
	return p.must("", "kubectl", append([]string{"-n", "apim"}, args...)...)
}

// upgrade installs the chart with more values, or changes them.
func (p *panelE2E) upgrade(values string, args ...string) (string, error) {
	// Helm 4 does not take back by itself the number of replicas that kubectl changed.
	if version, err := p.command("", "helm", "version", "--short"); err != nil {
		return version, err
	} else if !strings.HasPrefix(version, "v3.") {
		args = append(args, "--force-conflicts")
	}
	return p.command(panelValues+values, "helm", append([]string{
		"upgrade", "--install", panelRelease, "../../deploy/chart", "-n", "apim", "-f", "-", "--take-ownership",
		"--set", "image.tag=" + os.Getenv("VARCO_E2E_IMAGE_TAG"), "--wait", "--timeout", "3m",
	}, args...)...)
}

func (p *panelE2E) upgraded(values string, args ...string) {
	p.t.Helper()
	if out, err := p.upgrade(values, args...); err != nil {
		p.t.Fatalf("helm: %v: %s", err, out)
	}
}

func (p *panelE2E) eventually(what string, limit time.Duration, done func() bool) time.Duration {
	p.t.Helper()
	began := time.Now()
	for !done() {
		if time.Since(began) > limit {
			p.t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(100 * time.Millisecond)
	}
	return time.Since(began)
}

func (p *panelE2E) pods() []corev1.Pod {
	p.t.Helper()
	var list corev1.PodList
	if err := p.kube.List(p.t.Context(), &list, client.InNamespace("apim"),
		client.MatchingLabels{"app.kubernetes.io/name": "varco", "app.kubernetes.io/instance": panelRelease}); err != nil {
		p.t.Fatal(err)
	}
	return list.Items
}

// leader is the pod that has the Lease, empty when nobody has it.
func (p *panelE2E) leader() string {
	var lease coordinationv1.Lease
	if p.kube.Get(p.t.Context(), client.ObjectKey{Namespace: "apim", Name: panelName}, &lease) != nil || lease.Spec.HolderIdentity == nil {
		return ""
	}
	pod, _, _ := strings.Cut(*lease.Spec.HolderIdentity, "_")
	return pod
}

func (p *panelE2E) follower() string {
	p.t.Helper()
	leader := p.leader()
	for _, pod := range p.pods() {
		if pod.Name != leader && pod.DeletionTimestamp == nil && pod.Status.Phase == corev1.PodRunning {
			return pod.Name
		}
	}
	p.t.Fatal("no replica besides the one that leads")
	return ""
}

// stop scales to zero, as the README says, and waits.
func (p *panelE2E) stop() {
	p.t.Helper()
	p.kubectl("scale", "deployment/"+panelName, "--replicas=0")
	p.eventually("no pod", time.Minute, func() bool { return len(p.pods()) == 0 })
}

var forwarded = regexp.MustCompile(`127\.0\.0\.1:(\d+)`)

// forward opens a port of this machine to one of a pod, until the test ends or close.
func (p *panelE2E) forward(target, port string) (address string, closing func()) {
	p.t.Helper()
	ctx, cancel := context.WithCancel(p.t.Context())
	cmd := exec.CommandContext(ctx, "kubectl", "--kubeconfig", os.Getenv("VARCO_E2E_KUBECONFIG"), "-n", "apim", "port-forward", target, ":"+port) //nolint:gosec // kubectl with the kubeconfig of this test
	out, err := cmd.StdoutPipe()
	if err != nil {
		p.t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		p.t.Fatal(err)
	}
	line, _ := bufio.NewReader(out).ReadString('\n')
	found := forwarded.FindStringSubmatch(line)
	if found == nil {
		cancel()
		p.t.Fatalf("port-forward: %q", line)
	}
	closing = sync.OnceFunc(func() { cancel(); _ = cmd.Wait() })
	p.t.Cleanup(closing)
	return "127.0.0.1:" + found[1], closing
}

// ask sends a request to the panel at an address: the Gateway, or a pod.
func (p *panelE2E) ask(address, method, path, body string) (int, string, error) {
	req, err := http.NewRequestWithContext(p.t.Context(), method, "http://"+address+path, strings.NewReader(body))
	if err != nil {
		return 0, "", err
	}
	req.Host = panelHost
	req.Header.Set("Cookie", "varco_session="+p.token)
	if method != http.MethodGet {
		req.Header.Set("Origin", "http://"+panelHost)
		req.Header.Set("Content-Type", "application/json")
	}
	c := http.Client{Timeout: 20 * time.Second}
	res, err := c.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(res.Body)
	return res.StatusCode, string(data), err
}

func (p *panelE2E) send(address, method, path, body string, status int, into any) {
	p.t.Helper()
	got, answer, err := p.ask(address, method, path, body)
	if err != nil || got != status {
		p.t.Fatalf("%s %s: %d, want %d, %v, %s", method, path, got, status, err, answer)
	}
	if into != nil {
		if err := json.Unmarshal([]byte(answer), into); err != nil {
			p.t.Fatalf("%v: %s", err, answer)
		}
	}
}

// load reads and writes through the Gateway until it is stopped, and tells what went
// wrong and for how long at most nothing was answered.
func (p *panelE2E) load(writes string) (stop func() (reads, made, bad int, gap time.Duration)) {
	ctx, cancel := context.WithCancel(p.t.Context())
	var mu sync.Mutex
	var all sync.WaitGroup
	var reads, made, bad int
	var gap time.Duration
	last, seen := time.Now(), map[string]int{}
	note := func(status, want int, err error, count *int) {
		mu.Lock()
		defer mu.Unlock()
		if err == nil && status == want {
			*count++
			gap, last = max(gap, time.Since(last)), time.Now()
			return
		}
		bad++
		seen[fmt.Sprint(status, " ", err != nil)]++
	}
	for range 8 {
		all.Go(func() {
			for ctx.Err() == nil {
				status, _, err := p.ask("127.0.0.1:"+p.port, "GET", "/api/v1/history", "")
				note(status, http.StatusOK, err, &reads)
				time.Sleep(10 * time.Millisecond)
			}
		})
	}
	if writes != "" {
		all.Go(func() {
			for n := 0; ctx.Err() == nil; n++ {
				status, _, err := p.ask("127.0.0.1:"+p.port, "POST", "/api/v1/apis", fmt.Sprintf(`{"name":"%s-%d"}`, writes, n))
				note(status, http.StatusCreated, err, &made)
				time.Sleep(100 * time.Millisecond)
			}
		})
	}
	return func() (int, int, int, time.Duration) {
		cancel()
		all.Wait()
		if len(seen) > 0 {
			p.t.Logf("what went wrong, by status and whether there was no answer: %v", seen)
		}
		return reads, made, bad, max(gap, time.Since(last))
	}
}

// hashes counts the Keys of an API that the Gateway accepts.
func (p *panelE2E) hashes(api string) int {
	var m corev1.ConfigMap
	if err := p.kube.Get(p.t.Context(), client.ObjectKey{Namespace: "apim", Name: "varco-" + api + "-keys"}, &m); err != nil {
		p.t.Fatal(err)
	}
	return len(m.Data)
}

func newSession(t *testing.T, conn session.Conn) string {
	t.Helper()
	token, err := session.NewStore(conn).Create(t.Context(), session.Identity{User: "oidc:editor@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	return token
}

// The panel installed with the chart: on SQLite, moved to PostgreSQL with its history
// and two replicas, disturbed in every way, and back.
func TestThePanelInSeveralReplicas(t *testing.T) {
	files := os.Getenv("VARCO_E2E_POSTGRESQL")
	if files == "" {
		t.Skip("no PostgreSQL: E2E_POSTGRESQL=1 dev/cluster/e2e.sh")
	}
	config, err := clientcmd.BuildConfigFromFlags("", os.Getenv("VARCO_E2E_KUBECONFIG"))
	if err != nil {
		t.Fatal(err)
	}
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{v1alpha1.AddToScheme, corev1.AddToScheme, coordinationv1.AddToScheme} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	kube, err := client.New(config, client.Options{Scheme: scheme})
	if err != nil {
		t.Fatal(err)
	}
	p := &panelE2E{t: t, kube: kube, port: os.Getenv("VARCO_E2E_GATEWAY_PORT")}
	gateway := "127.0.0.1:" + p.port
	answers := func() {
		t.Helper()
		p.eventually("the panel through the Gateway", time.Minute, func() bool {
			status, _, err := p.ask(gateway, "GET", "/api/v1/history", "")
			return err == nil && status == http.StatusOK
		})
	}
	quiet := slog.New(slog.DiscardHandler)

	// SQLite, with a history of some size and a session.
	p.must(panelObjects, "kubectl", "apply", "-f", "-")
	p.upgraded("")
	path := filepath.Join(t.TempDir(), "varco.db")
	local := database.New(path, quiet)
	inSQLite := newSession(t, local.Conn)
	db, err := local.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	const entries = 20000
	if _, err := db.ExecContext(t.Context(), fmt.Sprintf(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < %d)
		INSERT INTO history (created_at, actor, action, resource_type, resource_name, outcome, completed_at)
		SELECT unixepoch() * 1000 - %d + i, 'oidc:before@example.com', 'api.save', 'api', 'old', 'success', unixepoch() * 1000 FROM n`, entries, entries)); err != nil {
		t.Fatal(err)
	}
	if err := local.Close(); err != nil {
		t.Fatal(err)
	}
	p.stop()
	data, err := os.ReadFile(path) //nolint:gosec // the database of this test
	if err != nil {
		t.Fatal(err)
	}
	p.must(panelVolumePod, "kubectl", "apply", "-f", "-")
	p.kubectl("wait", "pod/panel-volume", "--for=condition=Ready", "--timeout=120s")
	// kubectl can end what it sends too early: it is sent until all of it is there.
	p.eventually("the database on the volume", time.Minute, func() bool {
		out, err := p.command(string(data), "kubectl", "-n", "apim", "exec", "-i", "panel-volume", "--", "sh", "-c", "cat >/data/varco.db; wc -c </data/varco.db")
		return err == nil && strings.TrimSpace(out) == fmt.Sprint(len(data))
	})
	p.kubectl("delete", "pod/panel-volume", "--wait")
	p.kubectl("scale", "deployment/"+panelName, "--replicas=1")
	p.kubectl("rollout", "status", "deployment/"+panelName, "--timeout=120s")
	p.token = inSQLite
	answers()

	stop := p.load("")
	p.kubectl("rollout", "restart", "deployment/"+panelName)
	p.kubectl("rollout", "status", "deployment/"+panelName, "--timeout=120s")
	answers()
	time.Sleep(2 * time.Second)
	reads, _, bad, gap := stop()
	t.Logf("SQLite, an update under load: %d answers, %d failed, %s without one", reads, bad, gap)

	// The move, which is refused while Varco runs.
	if out, err := p.upgrade(panelPostgreSQL); err == nil || !strings.Contains(out, "stop it before moving to PostgreSQL") {
		t.Fatalf("moved while it runs: %v: %s", err, out)
	}
	p.stop()
	began := time.Now()
	p.upgraded(panelPostgreSQL, "--set", "postgresql.copyHistory=true")
	t.Logf("moved, with %d entries of history, in %s", entries, time.Since(began))
	if out, err := p.upgrade(panelPostgreSQL, "--set", "postgresql.copyHistory=true"); err == nil {
		t.Errorf("copied twice: %s", out)
	} else if logs := p.kubectl("logs", "job/"+panelName+"-copy-history"); !strings.Contains(logs, "turn postgresql.copyHistory off") {
		t.Errorf("the reason is not told: %s", logs)
	}
	p.upgraded(panelPostgreSQL)
	if status, _, err := p.ask(gateway, "GET", "/api/v1/history", ""); err != nil || status != http.StatusUnauthorized {
		t.Errorf("a session of SQLite: %d, %v", status, err)
	}

	address, disconnect := p.forward("service/postgresql", "5432")
	shared := database.NewPostgreSQL(database.PostgreSQL{
		Address: address, Database: "varco", Username: "varco", TLS: true,
		PasswordFile: filepath.Join(files, "password"), CAFile: filepath.Join(files, "ca.crt"),
	}, quiet)
	p.token = newSession(t, shared.Conn)
	db, err = shared.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var copied, last int
	if err := db.QueryRowContext(t.Context(), "SELECT count(*), max(id) FROM history WHERE actor = 'oidc:before@example.com'").Scan(&copied, &last); err != nil || copied != entries || last != entries {
		t.Errorf("copied %d entries up to %d, %v", copied, last, err)
	}
	_ = shared.Close()
	disconnect()
	answers()

	// Everything is asked of the replica that does not lead.
	first := p.leader()
	other, close1 := p.forward("pod/"+p.follower(), "8080")
	var api httpapi.Api
	p.send(other, "POST", "/api/v1/apis", `{"name":"orders"}`, http.StatusCreated, &api)
	p.send(other, "PUT", "/api/v1/apis/orders/draft", `{"draftRevision":"`+api.DraftRevision+`","draft":{"protection":"protected",
		"address":{"gateway":{"namespace":"apim","name":"varco"},"host":"api.example.test","pathPrefix":"/orders"},
		"backend":{"type":"service","service":{"namespace":"apim","name":"echo","port":80}}}}`, http.StatusOK, &api)
	p.send(other, "POST", "/api/v1/apis/orders/deploy", `{"draftRevision":"`+api.DraftRevision+`"}`, http.StatusAccepted, nil)
	took := p.eventually("ready, as told by the replica that does not lead", time.Minute, func() bool {
		var got httpapi.Api
		status, body, err := p.ask(other, "GET", "/api/v1/apis/orders", "")
		return err == nil && status == http.StatusOK && json.Unmarshal([]byte(body), &got) == nil && got.Status != nil && *got.Status == httpapi.ApiStatusReady
	})
	t.Log("deployed from the replica that does not lead, ready there after", took)
	var issued []httpapi.KeyCreated
	for range 3 {
		var key httpapi.KeyCreated
		path, body := "/api/v1/consumers/web-shop/keys", `{}`
		if len(issued) == 0 {
			path, body = "/api/v1/apis/orders/keys", `{"name":"web-shop"}`
		}
		p.send(other, "POST", path, body, http.StatusCreated, &key)
		issued = append(issued, key)
	}
	p.eventually("the Keys on the Gateway", time.Minute, func() bool { return p.hashes("orders") == 3 })
	revoke := func(address string, n int) {
		t.Helper()
		p.send(address, "DELETE", "/api/v1/consumers/web-shop/keys/"+issued[n].Key.Id, "", http.StatusAccepted, nil)
	}

	// A recording is the same on every replica, whichever of them is asked.
	call := func(path string) bool {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+gateway+"/orders"+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = "api.example.test"
		req.Header.Set("Authorization", "Bearer "+issued[2].Value)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return false
		}
		_ = res.Body.Close()
		return res.StatusCode == http.StatusOK
	}
	const recordingPath = "/api/v1/apis/orders/recording"
	shows := func(address string, state httpapi.RecordingState, paths ...string) bool {
		var got httpapi.Recording
		status, body, err := p.ask(address, "GET", recordingPath, "")
		if err != nil || status != http.StatusOK || json.Unmarshal([]byte(body), &got) != nil || got.State != state {
			return false
		}
		for _, path := range paths {
			if !slices.ContainsFunc(got.Calls, func(c httpapi.RecordedCall) bool { return c.Path == "/orders"+path }) {
				return false
			}
		}
		return true
	}
	// The last of the paths is called until it is shown: the Gateway takes a moment to
	// send the copies.
	recorded := func(when string, paths ...string) {
		t.Helper()
		for _, pod := range p.pods() {
			if pod.DeletionTimestamp != nil {
				continue
			}
			at, closing := p.forward("pod/"+pod.Name, "8080")
			took := p.eventually(pod.Name+" to show the calls "+when, time.Minute, func() bool {
				return call(paths[len(paths)-1]) && shows(at, httpapi.RecordingStateRecording, paths...)
			})
			t.Logf("a call recorded %s is shown by a replica after %s", when, took)
			closing()
		}
	}
	record := func(address string) {
		t.Helper()
		p.eventually("the recording to start", time.Minute, func() bool {
			status, _, err := p.ask(address, "POST", recordingPath, "")
			return err == nil && status == http.StatusOK
		})
	}
	// Stopped on one replica, it is over on both, with what was recorded.
	stopped := func(address, another string, paths ...string) {
		t.Helper()
		p.send(address, "DELETE", recordingPath, "", http.StatusNoContent, nil)
		for _, at := range []string{address, another} {
			if !shows(at, httpapi.RecordingStateEnded, paths...) {
				t.Error("a replica does not show that the recording was stopped")
			}
		}
		took := p.eventually("the Gateway to be told to send nothing", 30*time.Second, func() bool {
			return p.kubectl("get", "agentgatewaypolicies", "-o", "name", "-l", recording.MarkLabel+"=true") == ""
		})
		t.Logf("stopped on another replica than the one that started it, off the Gateway after %s", took)
		if !call("/after") {
			t.Error("the API does not answer after a recording")
		}
		time.Sleep(3 * time.Second)
		if shows(another, httpapi.RecordingStateEnded, "/after") {
			t.Error("a call after the end was recorded")
		}
	}
	leading, closeLeading := p.forward("pod/"+p.leader(), "8080")
	record(other)
	recorded("at the start", "/zero")
	stopped(leading, other, "/zero")
	record(leading)
	recorded("at the start", "/one")
	closeLeading()

	// An update under load: no answer is lost, and never two lead.
	stop = p.load("load")
	time.Sleep(2 * time.Second)
	p.kubectl("rollout", "restart", "deployment/"+panelName)
	p.kubectl("rollout", "status", "deployment/"+panelName, "--timeout=180s")
	p.eventually("the old pods to go", time.Minute, func() bool { return len(p.pods()) == 2 })
	time.Sleep(3 * time.Second)
	reads, made, bad, gap := stop()
	t.Logf("PostgreSQL, an update under load: %d reads, %d writes, %d failed, at most %s without an answer", reads, made, bad, gap)
	if bad != 0 {
		t.Error("the update was noticed")
	}
	close1()
	if first == p.leader() {
		t.Error("the old pod still leads")
	}
	recorded("after an update", "/one", "/two")

	node := "k3d-" + strings.TrimPrefix(strings.TrimSpace(p.must("", "kubectl", "config", "current-context")), "k3d-") + "-server-0"
	// Sent by the machine, so that the process cannot give its Lease back.
	signal := func(name, pod string) {
		t.Helper()
		uid := strings.ReplaceAll(p.kubectl("get", "pod/"+pod, "-o", "jsonpath={.metadata.uid}"), "-", "[-_]")
		p.must("", "docker", "exec", node, "sh", "-c", fmt.Sprintf(
			`n=0; for d in /proc/[0-9]*; do if grep -q '%s' $d/cgroup 2>/dev/null && grep -q -- '-config=' $d/cmdline; then kill -%s ${d#/proc/}; n=1; fi; done; test $n = 1`, uid, name))
	}
	restarted := func(pod string) func() bool {
		return func() bool {
			return p.kubectl("get", "pod/"+pod, "-o", "jsonpath={.status.containerStatuses[0].restartCount}") == "1"
		}
	}

	// The one that leads is killed, and a Key is revoked at once on the other.
	killed := p.leader()
	other, close2 := p.forward("pod/"+p.follower(), "8080")
	signal("KILL", killed)
	began = time.Now()
	revoke(other, 0)
	p.eventually("a call recorded while nobody leads", 10*time.Second, func() bool {
		return call("/alone") && shows(other, httpapi.RecordingStateRecording, "/one", "/two", "/alone")
	})
	if p.leader() != killed {
		t.Error("another led already: the recording was not tried without a leader")
	}
	p.eventually("the revocation", time.Minute, func() bool { return p.hashes("orders") == 2 })
	t.Logf("the leader killed: a Key revoked at once is off the Gateway after %s", time.Since(began))
	close2()
	p.eventually("the one that was killed to start again", 30*time.Second, restarted(killed))
	p.kubectl("rollout", "status", "deployment/"+panelName, "--timeout=120s")
	recorded("after the leader was killed", "/one", "/two", "/alone", "/three")
	// Started on a replica that is gone.
	leading, closeLeading = p.forward("pod/"+p.leader(), "8080")
	other, close2 = p.forward("pod/"+p.follower(), "8080")
	stopped(other, leading, "/one", "/two", "/alone", "/three")
	closeLeading()
	close2()

	// The one that leads is deleted, as when its node is emptied: it gives the Lease back.
	deleted := p.leader()
	p.kubectl("delete", "pod/"+deleted, "--wait=false")
	took = p.eventually("another to lead", time.Minute, func() bool { l := p.leader(); return l != "" && l != deleted })
	t.Logf("the leader deleted: another leads after %s", took)
	p.eventually("the deleted pod to go", time.Minute, func() bool { return len(p.pods()) == 2 })
	p.kubectl("rollout", "status", "deployment/"+panelName, "--timeout=120s")

	// The one that leads is suspended for longer than its Lease, and goes on after.
	suspended := p.leader()
	already := p.kubectl("get", "pod/"+suspended, "-o", "jsonpath={.status.containerStatuses[0].restartCount}")
	other, close3 := p.forward("pod/"+p.follower(), "8080")
	signal("STOP", suspended)
	revoke(other, 1)
	took = p.eventually("the revocation", time.Minute, func() bool { return p.hashes("orders") == 1 })
	t.Logf("the leader suspended: a Key revoked at once is off the Gateway after %s", took)
	signal("CONT", suspended)
	p.eventually("the suspended one to start again", 30*time.Second, func() bool {
		return p.kubectl("get", "pod/"+suspended, "-o", "jsonpath={.status.containerStatuses[0].restartCount}") != already
	})
	if logs := p.kubectl("logs", "pod/"+suspended, "--previous"); !strings.Contains(logs, "the Lease was lost") {
		t.Errorf("why it stopped is not told: %s", logs)
	}
	close3()
	p.kubectl("rollout", "status", "deployment/"+panelName, "--timeout=120s")

	// PostgreSQL goes: the controller works on, and the panel says it cannot.
	p.kubectl("scale", "deployment/postgresql", "--replicas=0")
	p.eventually("the panel to say so", 30*time.Second, func() bool {
		status, _, err := p.ask(gateway, "GET", "/api/v1/history", "")
		return err == nil && status == http.StatusServiceUnavailable
	})
	p.kubectl("delete", "key.varcogateway.dev/"+issued[2].Key.Id, "--wait=false")
	took = p.eventually("the revocation without PostgreSQL", 30*time.Second, func() bool { return p.hashes("orders") == 0 })
	t.Logf("without PostgreSQL a Key deleted in the cluster is off the Gateway after %s", took)
	leads := p.leader()
	time.Sleep(20 * time.Second)
	for _, pod := range p.pods() {
		if len(pod.Status.ContainerStatuses) == 1 && !pod.Status.ContainerStatuses[0].Ready {
			t.Errorf("%s is no longer ready without PostgreSQL", pod.Name)
		}
	}
	p.kubectl("scale", "deployment/postgresql", "--replicas=1")
	p.kubectl("rollout", "status", "deployment/postgresql", "--timeout=120s")
	began = time.Now()
	answers()
	t.Logf("PostgreSQL is back, and the panel after %s", time.Since(began))
	if p.leader() != leads {
		t.Error("another leads because PostgreSQL went away")
	}

	// Back to SQLite, on the volume that was left.
	p.upgraded("")
	p.token = inSQLite
	answers()
	var page struct {
		Items []httpapi.HistoryEntry `json:"items"`
	}
	p.send(gateway, "GET", "/api/v1/history", "", http.StatusOK, &page)
	if len(page.Items) == 0 || !slices.ContainsFunc(page.Items, func(e httpapi.HistoryEntry) bool { return e.Actor == "oidc:before@example.com" }) {
		t.Errorf("the history of the volume: %+v", page.Items)
	}
	p.eventually("one pod", time.Minute, func() bool { return len(p.pods()) == 1 })
}
