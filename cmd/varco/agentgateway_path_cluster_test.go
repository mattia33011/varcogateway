// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

//go:build cluster

package main

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/mattia33011/varcogateway/internal/httpapi"
)

// The three choices about the path, as the Backend sees them: whoami writes the
// request line it received. The test request of Varco has to say the same, since
// it works the path out instead of seeing it.
func TestThePathTheBackendReceivesOnAgentgateway(t *testing.T) {
	e := newE2E(t)
	e.eventually("the Gateway to be available", func() (bool, string) {
		res := e.i.request("GET", "http://"+e.i.address+"/api/v1/gateways", "")
		return res.status == http.StatusOK && strings.Contains(res.body, `"available":true`), fmt.Sprintf("%d %.200s", res.status, res.body)
	})
	before := e.inventory()

	cases := []struct {
		name, rewrite string
		// What arrives for the prefix alone, and for the prefix and "/send".
		exact, below string
	}{
		{"path-keep", "", "/meta/path-keep", "/meta/path-keep/send"},
		{"path-remove", "/", "/", "/send"},
		{"path-replace", "/whatsapp", "/whatsapp", "/whatsapp/send"},
	}
	t.Cleanup(func() {
		if t.Failed() {
			for _, c := range cases {
				e.i.request("DELETE", "http://"+e.i.address+"/api/v1/apis/"+c.name, "http://"+e.i.address)
			}
		}
	})

	for _, c := range cases {
		e.step("deploy "+c.name, func() {
			rewrite := ""
			if c.rewrite != "" {
				rewrite = fmt.Sprintf(`"rewritePrefix":%q,`, c.rewrite)
			}
			var created, saved httpapi.Api
			e.i.sendJSON("POST", "/api/v1/apis", `{"name":"`+c.name+`"}`, http.StatusCreated, &created)
			e.i.sendJSON("PUT", "/api/v1/apis/"+c.name+"/draft", fmt.Sprintf(`{"draftRevision":%q,"draft":{"protection":"public",
				"address":{"gateway":{"namespace":"apim","name":"varco"},"host":%q,"pathPrefix":"/meta/%s"},
				%s"backend":{"type":"service","service":{"name":"echo","port":80}}}}`,
				created.DraftRevision, e2eHost, c.name, rewrite), http.StatusOK, &saved)
			e.i.sendJSON("POST", "/api/v1/apis/"+c.name+"/deploy", `{"draftRevision":"`+saved.DraftRevision+`"}`,
				http.StatusAccepted, nil)
		})
	}
	for _, c := range cases {
		e.step("requests to "+c.name, func() {
			e.awaitReady(c.name)
			for after, want := range map[string]string{"": c.exact, "/send": c.below} {
				path := "/meta/" + c.name + after
				e.awaitStatus(path, "", http.StatusOK)
				if _, body := e.request(path, ""); !strings.Contains(body, "\nGET "+want+" HTTP/1.1") {
					t.Errorf("GET %s: want the backend to receive %s, it says %s", path, want, body)
				}
				var tried httpapi.TestResult
				e.i.sendJSON("POST", "/api/v1/apis/"+c.name+"/test-request", `{"method":"GET","path":"`+after+`"}`, http.StatusOK, &tried)
				if tried.BackendPath == nil || *tried.BackendPath != want || tried.Body == nil ||
					!strings.Contains(*tried.Body, "\nGET "+want+" HTTP/1.1") {
					t.Errorf("test request to %s: %+v, want the path %s", path, tried, want)
				}
			}
		})
	}
	e.step("deleting the APIs leaves nothing behind", func() {
		for _, c := range cases {
			e.i.sendJSON("DELETE", "/api/v1/apis/"+c.name, "", http.StatusAccepted, nil)
		}
		e.eventually("the cluster to be as it was", func() (bool, string) {
			after := e.inventory()
			return slices.Equal(before, after), fmt.Sprintf("before %v, now %v", before, after)
		})
	})
}
