// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

//go:build cluster

package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/authority"
	"github.com/mattia33011/varcogateway/internal/driver/agentgateway"
	"github.com/mattia33011/varcogateway/internal/driver/envoygateway"
	"github.com/mattia33011/varcogateway/internal/httpapi"
	"github.com/mattia33011/varcogateway/internal/recording"
)

const recorderPolicy = "varco-recording-apim.varco"

// newRecordingE2E is Varco with the recorder that dev/cluster/e2e.sh installs in the
// cluster. Varco runs here, and reaches it through a port that is forwarded.
func newRecordingE2E(t *testing.T) *e2e {
	t.Helper()
	address := freeAddress(t)
	_, port, err := net.SplitHostPort(address)
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	var forwarding sync.WaitGroup
	forwarding.Go(func() {
		for ctx.Err() == nil {
			// It ends with the pod it is for.
			_ = exec.CommandContext(ctx, "kubectl", "--kubeconfig", os.Getenv("VARCO_E2E_KUBECONFIG"), "-n", e2eNamespace, //nolint:gosec // kubectl with the kubeconfig of this test
				"port-forward", "--address", "127.0.0.1", "service/varco-recorder", port+":9444").Run()
			time.Sleep(200 * time.Millisecond)
		}
	})
	t.Cleanup(func() { stop(); forwarding.Wait() })
	e := newE2EWith(t, func(gateway string) string {
		return fmt.Sprintf(e2eGatewayConfig, gateway) + "recording: {service: varco-recorder, port: 4318, panelPort: 9444, address: \"" + address +
			"\", clusterDomain: cluster.local, certificateSecret: varco-recorder-tls, authoritySecret: varco-authority}\n"
	})
	t.Cleanup(func() {
		// What stays while recording is turned on. The other tests have it off.
		if o := e.recordingPolicy(); o != nil && onEnvoy() {
			_ = e.kube.Delete(context.Background(), o)
		}
	})
	e.recorder = address
	e.eventually("the Gateway to be available", func() (bool, string) {
		res := e.i.request("GET", "http://"+e.i.address+"/api/v1/gateways", "")
		return res.status == http.StatusOK && strings.Contains(res.body, `"available":true`), fmt.Sprintf("%d %.200s", res.status, res.body)
	})
	return e
}

// recordingPolicy is what makes the Gateway send the copies, nil when it is not there.
func (e *e2e) recordingPolicy() *unstructured.Unstructured {
	o := &unstructured.Unstructured{}
	name := recording.ResourceName(e2eNamespace, "varco")
	o.SetGroupVersionKind(agentgateway.PolicyGVK)
	if onEnvoy() {
		o.SetGroupVersionKind(envoygateway.ExtensionPolicyGVK)
		name = recorderPolicy
	}
	if err := e.kube.Get(context.Background(), client.ObjectKey{Namespace: e2eNamespace, Name: name}, o); err != nil {
		if !apierrors.IsNotFound(err) {
			e.t.Errorf("read the policy of the recordings: %v", err)
		}
		return nil
	}
	return o
}

// sending tells whether the Gateway is told to send copies of calls.
func (e *e2e) sending() bool {
	o := e.recordingPolicy()
	if o == nil || !onEnvoy() {
		return o != nil
	}
	refs, _, _ := unstructured.NestedSlice(o.Object, "spec", "targetRefs")
	return len(refs) > 0
}

func (e *e2e) nothingSent() (bool, string) { return !e.sending(), "it still sends" }

func (e *e2e) recording(api string) httpapi.Recording {
	e.t.Helper()
	var out httpapi.Recording
	e.i.sendJSON("GET", "/api/v1/apis/"+api+"/recording", "", http.StatusOK, &out)
	return out
}

// startRecording starts one, as soon as the recorder can be reached encrypted.
func (e *e2e) startRecording(api string) {
	e.t.Helper()
	e.eventually("the recording to start", func() (bool, string) {
		res := e.i.request("POST", "http://"+e.i.address+"/api/v1/apis/"+api+"/recording", "")
		return res.status == http.StatusOK, fmt.Sprintf("%d %.300s", res.status, res.body)
	})
}

func (e *e2e) stopRecording(api string) {
	e.t.Helper()
	e.i.sendJSON("DELETE", "/api/v1/apis/"+api+"/recording", "", http.StatusNoContent, nil)
}

// The calls of an API while somebody records it: what was sent and answered, the
// refusals too, without the Key and the cookies; nothing of the other APIs of the
// Gateway; and nothing sent at the end.
func TestRecordingOnAGateway(t *testing.T) {
	e := newRecordingE2E(t)
	before := e.settled()
	post := func(path, body, key string) int {
		req, err := http.NewRequestWithContext(t.Context(), "POST", "http://"+e.gateway+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Host = e2eHost
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Order", "42")
		req.Header.Set("X-Api-Key", "a-secret-of-the-backend")
		req.Header.Set("Cookie", "session=a-secret-cookie")
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		res, err := e.http.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		_, _ = io.Copy(io.Discard, res.Body)
		return res.StatusCode
	}
	read := func() httpapi.Recording { return e.recording("recorded") }

	var key string
	e.step("deploy a Protected and a Public API", func() {
		e.deploy("recorded", "protected", "/recorded")
		e.deploy("silent", "public", "/silent")
		e.awaitReady("recorded")
		e.awaitReady("silent")
		key = e.createKey("/api/v1/apis/recorded/keys", `{"name":"caller"}`).Value
		e.awaitStatus("/recorded", key, http.StatusOK)
	})
	e.step("before a recording nothing is known", func() {
		if got := read(); got.State != httpapi.RecordingStateNone || len(got.Calls) != 0 {
			t.Fatalf("recording = %+v", got)
		}
		if e.sending() {
			t.Fatal("the Gateway sends copies")
		}
	})

	find := func(of httpapi.Recording, path string, status int) *httpapi.RecordedCall {
		for i, c := range of.Calls {
			if c.Path == path && c.Status != nil && *c.Status == status {
				return &of.Calls[i]
			}
		}
		return nil
	}
	const sent = `{"order":42,"note":"perché no"}`
	e.step("the calls are seen while it records", func() {
		e.startRecording("recorded")
		var allowed *httpapi.RecordedCall
		e.eventually("a call to be seen", func() (bool, string) {
			if status := post("/recorded/send?color=red&token=a-secret-parameter", sent, key); status != http.StatusOK {
				return false, fmt.Sprint(status)
			}
			post("/silent/send", sent, "")
			post("/recorded/refused", sent, "")
			got := read()
			allowed = find(got, "/recorded/send?color=red&token=hidden", http.StatusOK)
			return allowed != nil && find(got, "/recorded/refused", http.StatusUnauthorized) != nil, fmt.Sprintf("%+v", got)
		})
		for _, c := range read().Calls {
			if strings.Contains(c.Path, "silent") {
				t.Errorf("a call of another API: %+v", c)
			}
		}
		if allowed.Method != "POST" || allowed.DurationMs <= 0 {
			t.Errorf("call = %+v", allowed)
		}
		// Envoy does not say whose Key it was, nor what it forwarded.
		if !onEnvoy() && (allowed.Consumer == nil || *allowed.Consumer != "caller" || allowed.BackendPath == nil || *allowed.BackendPath != "/send") {
			t.Errorf("call = %+v", allowed)
		}
		var detail httpapi.RecordedCallDetail
		e.i.sendJSON("GET", fmt.Sprintf("/api/v1/apis/recorded/recording/calls/%d", allowed.Id), "", http.StatusOK, &detail)
		// The backend of the test repeats what it received in its answer, which is
		// shown as it is: everything else must hold no secret.
		answer := detail.Response.Body
		detail.Response.Body = nil
		all, err := json.Marshal(detail)
		if err != nil {
			t.Fatal(err)
		}
		for _, secret := range []string{key, "a-secret"} {
			if strings.Contains(string(all), secret) {
				t.Errorf("the detail holds %q: %s", secret, all)
			}
		}
		var refused httpapi.RecordedCallDetail
		e.i.sendJSON("GET", fmt.Sprintf("/api/v1/apis/recorded/recording/calls/%d", find(read(), "/recorded/refused", http.StatusUnauthorized).Id), "", http.StatusOK, &refused)
		if unseen := refused.Request.Unseen != nil && *refused.Request.Unseen; unseen != onEnvoy() || refused.Call.Method != "POST" {
			t.Errorf("a refused call: %+v", refused)
		}
		headers := map[string]string{}
		for _, h := range detail.Request.Headers {
			headers[h.Name] = "(hidden)"
			if h.Value != nil {
				headers[h.Name] = *h.Value
			}
		}
		for name, want := range map[string]string{"x-order": "42", "cookie": "(hidden)", "x-api-key": "(hidden)", "content-type": "application/json"} {
			if headers[name] != want {
				t.Errorf("request header %s = %q, want %q", name, headers[name], want)
			}
		}
		if detail.Request.Body == nil || *detail.Request.Body != sent || detail.Request.BodySize != len(sent) {
			t.Errorf("request body = %+v", detail.Request)
		}
		// The backend repeats the request line it received.
		if answer == nil || !strings.Contains(*answer, "POST /send") || strings.Contains(*answer, key) || len(detail.Response.Headers) == 0 {
			t.Errorf("response = %+v", detail.Response)
		}
	})
	e.step("every proxy sends its calls", func() {
		proxies := e.proxies()
		n := enough(proxies, 5)
		// Every request is a new connection, which can reach another proxy. One of them
		// can be told to send a moment after the others: then all are sent again.
		for try := 1; ; try++ {
			path, seen := fmt.Sprintf("/recorded/every/%d", try), 0
			for range n {
				if status, body := e.request(path, key); status != http.StatusOK {
					t.Fatalf("%d %s", status, body)
				}
			}
			for deadline := time.Now().Add(10 * time.Second); seen < n && time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
				seen = 0
				for _, c := range read().Calls {
					if c.Path == path {
						seen++
					}
				}
			}
			t.Logf("%d proxies, %d calls, %d seen", proxies, n, seen)
			if seen == n {
				return
			}
			if try == 3 {
				t.Fatal("not every proxy sends its calls")
			}
		}
	})
	e.step("a long body is cut, one that is not text is not shown", func() {
		post("/recorded/long", strings.Repeat("è", 40_000), key)
		post("/recorded/binary", "\x00\xff\xfe", key)
		var long, binary *httpapi.RecordedCall
		e.eventually("both to be seen", func() (bool, string) {
			got := read()
			long, binary = find(got, "/recorded/long", http.StatusOK), find(got, "/recorded/binary", http.StatusOK)
			return long != nil && binary != nil, fmt.Sprintf("%+v", got)
		})
		var detail httpapi.RecordedCallDetail
		e.i.sendJSON("GET", fmt.Sprintf("/api/v1/apis/recorded/recording/calls/%d", long.Id), "", http.StatusOK, &detail)
		if b := detail.Request.Body; b == nil || !detail.Request.BodyCut || detail.Request.BodySize != 80_000 || strings.Trim(*b, "è") != "" {
			t.Errorf("long: size %d, cut %v, shown %v", detail.Request.BodySize, detail.Request.BodyCut, b != nil)
		}
		var other httpapi.RecordedCallDetail
		e.i.sendJSON("GET", fmt.Sprintf("/api/v1/apis/recorded/recording/calls/%d", binary.Id), "", http.StatusOK, &other)
		if other.Request.Body != nil || other.Request.BodySize != 3 {
			t.Errorf("binary: %+v", other.Request)
		}
	})
	e.step("stopped, nothing more is kept and the Gateway is as it was", func() {
		e.i.sendJSON("DELETE", "/api/v1/apis/recorded/recording", "", http.StatusNoContent, nil)
		e.eventually("nothing to be sent", e.nothingSent)
		post("/recorded/after", sent, key)
		if got := read(); got.State != httpapi.RecordingStateEnded || len(got.Calls) == 0 || find(got, "/recorded/after", http.StatusOK) != nil {
			t.Errorf("recording = %+v", got)
		}
	})
	e.step("a policy of others is not switched off", func() {
		target := []any{map[string]any{"group": "gateway.networking.k8s.io", "kind": "Gateway", "name": "varco"}}
		kind, spec := agentgateway.PolicyGVK, map[string]any{"targetRefs": target, "frontend": map[string]any{"accessLog": map[string]any{"filter": "true"}}}
		if onEnvoy() {
			kind, spec = envoygateway.ExtensionPolicyGVK, map[string]any{"targetRefs": target, "lua": []any{map[string]any{"type": "Inline", "inline": "function envoy_on_request(h) end"}}}
		}
		theirs := &unstructured.Unstructured{Object: map[string]any{"spec": spec}}
		theirs.SetGroupVersionKind(kind)
		theirs.SetNamespace(e2eNamespace)
		theirs.SetName("theirs")
		if err := e.kube.Create(t.Context(), theirs); err != nil {
			t.Fatal(err)
		}
		defer e.remove(theirs)
		res := e.i.request("POST", "http://"+e.i.address+"/api/v1/apis/recorded/recording", "")
		if res.status != http.StatusConflict || !strings.Contains(res.body, "apim/theirs") || e.sending() {
			t.Errorf("start = %d %s", res.status, res.body)
		}
	})
	e.step("without what encrypts it, a recording ends at once", func() {
		e.startRecording("recorded")
		var gone client.Object = &gatewayv1.BackendTLSPolicy{ObjectMeta: metav1.ObjectMeta{Namespace: e2eNamespace, Name: "varco-recorder"}}
		why := httpapi.NotEncrypted
		if !onEnvoy() {
			o := &unstructured.Unstructured{}
			o.SetGroupVersionKind(agentgateway.BackendGVK)
			o.SetNamespace(e2eNamespace)
			o.SetName(recorderPolicy)
			gone, why = o, httpapi.NotInPlace
		}
		start := time.Now()
		if err := e.kube.Delete(t.Context(), gone); err != nil {
			t.Fatal(err)
		}
		e.eventually("nothing to be sent", e.nothingSent)
		t.Logf("the Gateway was told %s after", time.Since(start).Round(10*time.Millisecond))
		e.eventually("the recording to end", func() (bool, string) {
			got := read()
			return got.State == httpapi.RecordingStateEnded && got.EndedBecause != nil && *got.EndedBecause == why, fmt.Sprintf("%v %v", got.State, got.EndedBecause)
		})
	})
	e.step("the APIs go", func() { e.leave(before, []string{"recorded", "silent"}, []string{"caller"}) })
	e.step("Varco stopping takes the recording off", func() {
		e.deploy("silent", "public", "/silent")
		e.awaitReady("silent")
		e.startRecording("silent")
		if !e.sending() {
			t.Fatal("no copies are sent")
		}
		// It can go meanwhile, so that nothing of it is left for the next test.
		e.i.sendJSON("DELETE", "/api/v1/apis/silent", "", http.StatusAccepted, nil)
		e.eventually("the API to be gone", func() (bool, string) {
			var apis v1alpha1.ApiList
			err := e.kube.List(t.Context(), &apis, client.InNamespace(e2eNamespace))
			return err == nil && len(apis.Items) == 0, fmt.Sprint(len(apis.Items), err)
		})
		// As a pod that is replaced: it is told to stop.
		e.i.stop()
		if e.sending() {
			t.Error("Varco stopped and the Gateway still sends")
		}
	})
	if onEnvoy() {
		e.step("Varco killed while it records, the recorder takes the recording off", func() { e.panelKilled() })
	}
}

// panelKilled starts a recording as the panel does, and then is not heard of again.
func (e *e2e) panelKilled() {
	t := e.t
	t.Helper()
	idle := e.recordingPolicy()
	if idle == nil {
		t.Fatal("the policy that stays is not there")
	}
	issuer, err := authority.Load(e.pair("varco-authority"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	own, err := issuer.IssueClient(time.Now(), recording.PanelName)
	if err != nil {
		t.Fatal(err)
	}
	identity, err := tls.X509KeyPair(own.Certificate, own.Key)
	if err != nil {
		t.Fatal(err)
	}
	trusted := x509.NewCertPool()
	trusted.AppendCertsFromPEM(issuer.Certificate)
	ask := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{
		MinVersion: tls.VersionTLS13, ServerName: "varco-recorder.apim.svc", RootCAs: trusted, Certificates: []tls.Certificate{identity},
	}}}
	asked, err := json.Marshal(recording.Asked{Copied: []string{"httproute/apim/gone/"}, By: "e2e", Idle: []map[string]any{idle.Object}})
	if err != nil {
		t.Fatal(err)
	}
	one := "https://" + e.recorder + recording.RecordingsPath + "killed"
	for _, to := range []struct{ method, url string }{{http.MethodPut, one}, {http.MethodPost, one + "/confirm"}} {
		e.eventually(to.method+" to the recorder", func() (bool, string) {
			req, err := http.NewRequestWithContext(t.Context(), to.method, to.url, bytes.NewReader(asked))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set(recording.PanelHeader, "e2e")
			res, err := ask.Do(req)
			if err != nil {
				return false, err.Error()
			}
			_ = res.Body.Close()
			return res.StatusCode == http.StatusNoContent, res.Status
		})
	}
	e.patch(envoygateway.ExtensionPolicyGVK, recorderPolicy,
		`{"spec":{"targetRefs":[{"group":"gateway.networking.k8s.io","kind":"HTTPRoute","name":"gone"}]}}`)
	if !e.sending() {
		t.Fatal("no copies are sent")
	}
	start := time.Now()
	e.eventually("nothing to be sent", e.nothingSent)
	t.Logf("the recorder took the recording off %s after", time.Since(start).Round(time.Second))
}

// signalRecorder sends a signal to the process of the recorder, from the nodes of the
// cluster, which are containers. They have no pkill.
func signalRecorder(t *testing.T, signal string) {
	t.Helper()
	found := ""
	for _, node := range strings.Fields(os.Getenv("VARCO_E2E_NODES")) {
		script := `for p in /proc/[0-9]*; do
  case "$(tr '\0' ' ' <"$p/cmdline" 2>/dev/null)" in */varco\ recorder\ *) kill -` + signal + ` "${p#/proc/}" && echo "${p#/proc/}";; esac
done`
		out, err := exec.CommandContext(context.Background(), "docker", "exec", node, "sh", "-c", script).CombinedOutput() //nolint:gosec // a node of the cluster of this test
		if err != nil {
			t.Logf("%s on %s: %v %s", signal, node, err, out)
		}
		found += strings.TrimSpace(string(out))
	}
	if found == "" {
		t.Fatalf("no recorder to send %s to: run dev/cluster/e2e.sh, which sets VARCO_E2E_NODES", signal)
	}
}

// largeAnswer asks for 2 MB, on a connection of its own.
func (e *e2e) largeAnswer(key string) (int, int64, error) {
	req, err := http.NewRequestWithContext(e.t.Context(), http.MethodGet, "http://"+e.gateway+"/recorded/data?size=2&unit=MB", nil)
	if err != nil {
		return 0, 0, err
	}
	req.Host = e2eHost
	req.Header.Set("Authorization", "Bearer "+key)
	res, err := (&http.Client{Timeout: 60 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}).Do(req)
	if err != nil {
		return 0, 0, err
	}
	defer func() { _ = res.Body.Close() }()
	n, err := io.Copy(io.Discard, res.Body)
	return res.StatusCode, n, err
}

// recorderPod is the one that is there, the newest while it is replaced.
func (e *e2e) recorderPod() *corev1.Pod {
	e.t.Helper()
	var pods corev1.PodList
	if err := e.kube.List(e.t.Context(), &pods, client.InNamespace(e2eNamespace), client.MatchingLabels{"app.kubernetes.io/name": "varco-recorder"}); err != nil {
		e.t.Fatal(err)
	}
	var found *corev1.Pod
	for i, p := range pods.Items {
		if p.DeletionTimestamp == nil && (found == nil || found.CreationTimestamp.Before(&p.CreationTimestamp)) {
			found = &pods.Items[i]
		}
	}
	return found
}

// A recording starts, ends and loses its recorder, and nobody who calls the API sees
// it: not even who has a connection open.
func TestARecordingDisturbsNobody(t *testing.T) {
	e := newRecordingE2E(t)
	before := e.settled()
	// An answer that stalls for longer than the timeout of its API is cut: here it is
	// seen for how long it stalls.
	e.timeout = 30
	e.deploy("recorded", "protected", "/recorded")
	e.awaitReady("recorded")
	key := e.createKey("/api/v1/apis/recorded/keys", `{"name":"caller"}`).Value
	e.awaitStatus("/recorded", key, http.StatusOK)
	// The first one waits for the recorder to be ready. On Envoy Gateway the policy that
	// stays is there from then on, and it changes the listeners once.
	e.startRecording("recorded")
	e.stopRecording("recorded")
	time.Sleep(10 * time.Second)

	dial := func() (net.Conn, error) {
		return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(t.Context(), "tcp", e.gateway)
	}
	idle := openSocket(t, dial, e2eHost, "/recorded/echo", key)
	was := listeners(t)
	callers := e.watch("the callers", e2eHost, "/recorded", key)
	sawCalls := func() {
		t.Helper()
		e.eventually("calls to be seen", func() (bool, string) {
			got := e.recording("recorded")
			return got.State == httpapi.RecordingStateRecording && got.Total > 0, fmt.Sprintf("%v, %d", got.State, got.Total)
		})
	}
	same := func(when string) {
		t.Helper()
		if now := listeners(t); now != was {
			t.Errorf("%s the proxy changed its listeners:\n%s\nbefore\n%s", when, now, was)
			was = now
		}
	}

	var recorded *socket
	e.step("start, with a WebSocket opened while it records, and stop", func() {
		e.startRecording("recorded")
		sawCalls()
		recorded = openSocket(t, dial, e2eHost, "/recorded/echo", key)
		time.Sleep(3 * time.Second)
		e.stopRecording("recorded")
		time.Sleep(3 * time.Second)
		same("after a start and a stop")
	})
	e.step("the recorder is replaced while it records", func() {
		e.startRecording("recorded")
		sawCalls()
		first := e.recorderPod()
		e.patch(schema.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"}, "varco-recorder",
			fmt.Sprintf(`{"spec":{"template":{"metadata":{"annotations":{"e2e":%q}}}}}`, time.Now().Format(time.RFC3339)))
		e.eventually("another recorder", func() (bool, string) {
			p := e.recorderPod()
			return p != nil && p.UID != first.UID && len(p.Status.ContainerStatuses) == 1 && p.Status.ContainerStatuses[0].Ready, "not yet"
		})
		e.eventually("nothing to be sent", e.nothingSent)
		e.startRecording("recorded")
		sawCalls()
		same("after the recorder was replaced")
	})
	e.step("the recorder crashes while it records", func() {
		signalRecorder(t, "KILL")
		start := time.Now()
		e.eventually("nothing to be sent", e.nothingSent)
		t.Logf("the Gateway was told %s after", time.Since(start).Round(10*time.Millisecond))
		e.startRecording("recorded")
		sawCalls()
		t.Logf("a recording starts again %s after", time.Since(start).Round(100*time.Millisecond))
		same("after the recorder crashed")
	})
	e.step("the recorder is stuck while it records", func() {
		// It has just started again. Until its startup probe has passed, the cluster gives
		// it a minute, and not the few seconds of one that is running.
		e.eventually("the recorder to be past its startup probe", func() (bool, string) {
			p := e.recorderPod()
			if p == nil || len(p.Status.ContainerStatuses) != 1 {
				return false, "no recorder"
			}
			c := p.Status.ContainerStatuses[0]
			return c.State.Running != nil && c.Started != nil && *c.Started, fmt.Sprintf("%+v", c)
		})
		signalRecorder(t, "STOP")
		start := time.Now()
		// One every half second, whatever became of those before.
		type answer struct {
			at, took time.Duration
			status   int
			size     int64
			err      error
		}
		answers := make([]answer, 50)
		var all sync.WaitGroup
		for i := range answers {
			all.Go(func() {
				a := answer{at: time.Since(start)}
				a.status, a.size, a.err = e.largeAnswer(key)
				a.took = time.Since(start) - a.at
				answers[i] = a
			})
			time.Sleep(500 * time.Millisecond)
		}
		all.Wait()
		slow := time.Duration(0)
		for _, a := range answers {
			slow = max(slow, a.took)
			if a.took > time.Second || a.err != nil {
				t.Logf("a large answer asked %s after: %d, %d bytes in %s, %v", a.at.Round(10*time.Millisecond), a.status, a.size, a.took.Round(10*time.Millisecond), a.err)
			}
			if a.err != nil || a.status != http.StatusOK || a.size < 2_000_000 {
				t.Error("a large answer was cut")
			}
			// Varco takes three seconds to find out, and the proxy some time to be told.
			if a.at > 6*time.Second && a.took > time.Second {
				t.Error("a large answer still stalls")
			}
		}
		t.Logf("the slowest large answer took %s", slow.Round(10*time.Millisecond))
		// Until the cluster kills the recorder: what is on its way does not go on before.
		if slow > 15*time.Second {
			t.Errorf("a large answer took %s", slow)
		}
		if e.sending() {
			t.Error("the Gateway still sends")
		}
		e.startRecording("recorded")
		sawCalls()
		same("after the recorder was stuck")
	})
	e.stopRecording("recorded")
	runs := callers.stop()
	t.Logf("the callers: %s", summary(runs))
	if ok := countOf(runs, http.StatusOK); ok != total(runs) {
		t.Errorf("%d of %d calls were not answered: %s", total(runs)-ok, total(runs), summary(runs))
	}
	e.step("the WebSockets outlive a proxy that drains", func() { time.Sleep(70 * time.Second) })
	for name, s := range map[string]*socket{"opened before": idle, "opened while it recorded": recorded} {
		s.close()
		t.Logf("%s: open for %s, %d messages came back", name, time.Since(s.opened).Round(time.Second), s.sent)
		if s.died != "" {
			t.Errorf("the WebSocket %s ended %s", name, s.died)
		}
	}
	e.leave(before, []string{"recorded"}, []string{"caller"})
}
