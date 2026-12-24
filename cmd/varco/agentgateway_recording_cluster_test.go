// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

//go:build cluster

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/driver/agentgateway"
	"github.com/mattia33011/varcogateway/internal/httpapi"
	"github.com/mattia33011/varcogateway/internal/recording"
)

// The calls of an API while somebody records it: what was sent and answered, the
// refusals too, without the Key and the cookies; nothing of the other APIs of the
// Gateway; and nothing left on the Gateway at the end.
func TestRecordingOnAgentgateway(t *testing.T) {
	host := os.Getenv("VARCO_E2E_HOST")
	if host == "" {
		t.Fatal("VARCO_E2E_HOST is not set: run dev/cluster/e2e.sh")
	}
	_, port, err := net.SplitHostPort(freeAddress(t))
	if err != nil {
		t.Fatal(err)
	}
	e := newE2EWith(t, func(gateway string) string {
		return fmt.Sprintf(e2eGatewayConfig, gateway) + fmt.Sprintf("\nrecording:\n  listenAddress: \":%s\"\n  url: http://%s:%s\n", port, host, port)
	})
	e.eventually("the Gateway to be available", func() (bool, string) {
		res := e.i.request("GET", "http://"+e.i.address+"/api/v1/gateways", "")
		return res.status == http.StatusOK && strings.Contains(res.body, `"available":true`), fmt.Sprintf("%d %.200s", res.status, res.body)
	})

	policy := func() (*unstructured.Unstructured, error) {
		o := &unstructured.Unstructured{}
		o.SetGroupVersionKind(agentgateway.PolicyGVK)
		err := e.kube.Get(t.Context(), client.ObjectKey{Namespace: "apim", Name: recording.ResourceName("apim", "varco")}, o)
		return o, err
	}
	gone := func() (bool, string) {
		_, err := policy()
		return apierrors.IsNotFound(err), fmt.Sprint(err)
	}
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
	read := func() httpapi.Recording {
		var out httpapi.Recording
		e.i.sendJSON("GET", "/api/v1/apis/recorded/recording", "", http.StatusOK, &out)
		return out
	}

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
		if ok, seen := gone(); !ok {
			t.Fatalf("a policy is there: %s", seen)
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
		e.i.sendJSON("POST", "/api/v1/apis/recorded/recording", "", http.StatusOK, nil)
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
		if allowed.Method != "POST" || allowed.Consumer == nil || *allowed.Consumer != "caller" || allowed.DurationMs <= 0 {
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
		if allowed.BackendPath == nil || *allowed.BackendPath != "/send" {
			t.Errorf("backend path = %v", allowed.BackendPath)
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
		e.eventually("the policy to be gone", gone)
		post("/recorded/after", sent, key)
		if got := read(); got.State != httpapi.RecordingStateEnded || len(got.Calls) == 0 || find(got, "/recorded/after", http.StatusOK) != nil {
			t.Errorf("recording = %+v", got)
		}
	})
	e.step("Varco stopping takes the recording off", func() {
		e.i.sendJSON("POST", "/api/v1/apis/recorded/recording", "", http.StatusOK, nil)
		if _, err := policy(); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"recorded", "silent"} {
			e.i.sendJSON("DELETE", "/api/v1/apis/"+name, "", http.StatusAccepted, nil)
		}
		e.i.sendJSON("DELETE", "/api/v1/consumers/caller", "", http.StatusAccepted, nil)
		e.eventually("the APIs to be gone", func() (bool, string) {
			var apis v1alpha1.ApiList
			err := e.kube.List(t.Context(), &apis, client.InNamespace(e2eNamespace))
			return err == nil && len(apis.Items) == 0, fmt.Sprint(len(apis.Items), err)
		})
		e.i.stop()
		e.eventually("the policy to be gone", gone)
	})
}
