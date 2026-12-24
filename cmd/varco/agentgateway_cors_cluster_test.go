// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

//go:build cluster

package main

import (
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/mattia33011/varcogateway/internal/httpapi"
)

// A Protected API with CORS settings: the Gateway answers the preflight without
// a Key, and still asks for one for the request itself, whose answer the page can
// read even when it is a refusal.
func TestCORSOnAgentgateway(t *testing.T) {
	e := newE2E(t)
	e.eventually("the Gateway to be available", func() (bool, string) {
		res := e.i.request("GET", "http://"+e.i.address+"/api/v1/gateways", "")
		return res.status == http.StatusOK && strings.Contains(res.body, `"cors":true`), fmt.Sprintf("%d %.200s", res.status, res.body)
	})
	before := e.inventory()
	const name, path, origin = "browsed", "/browsed", "https://app.example.com"

	send := func(method, from string, headers map[string]string) (int, http.Header) {
		req, err := http.NewRequestWithContext(t.Context(), method, "http://"+e.gateway+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = e2eHost
		req.Header.Set("Origin", from)
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return 0, http.Header{}
		}
		defer func() { _ = res.Body.Close() }()
		_, _ = io.Copy(io.Discard, res.Body)
		return res.StatusCode, res.Header
	}
	preflight := func(from string) (int, http.Header) {
		return send("OPTIONS", from, map[string]string{
			"Access-Control-Request-Method": "POST", "Access-Control-Request-Headers": "authorization",
		})
	}
	deploy := func(revision, cors string) string {
		var saved httpapi.Api
		e.i.sendJSON("PUT", "/api/v1/apis/"+name+"/draft", fmt.Sprintf(`{"draftRevision":%q,"draft":{"protection":"protected",%s
			"address":{"gateway":{"namespace":"apim","name":"varco"},"host":%q,"pathPrefix":%q},
			"backend":{"type":"service","service":{"name":"echo","port":80}}}}`,
			revision, cors, e2eHost, path), http.StatusOK, &saved)
		e.i.sendJSON("POST", "/api/v1/apis/"+name+"/deploy", `{"draftRevision":"`+saved.DraftRevision+`"}`, http.StatusAccepted, nil)
		e.awaitReady(name)
		return saved.DraftRevision
	}

	var revision string
	e.step("without the setting the preflight needs a Key", func() {
		var created httpapi.Api
		e.i.sendJSON("POST", "/api/v1/apis", `{"name":"`+name+`"}`, http.StatusCreated, &created)
		revision = deploy(created.DraftRevision, "")
		e.eventually("the preflight to be refused", func() (bool, string) {
			status, _ := preflight(origin)
			return status == http.StatusUnauthorized, fmt.Sprint(status)
		})
	})
	e.step("with it the Gateway answers by itself", func() {
		revision = deploy(revision, `"cors":{"allowedOrigins":["`+origin+`"],"allowedMethods":["GET","POST"]},`)
		e.eventually("the preflight to be answered", func() (bool, string) {
			status, h := preflight(origin)
			return status == http.StatusOK && h.Get("Access-Control-Allow-Origin") == origin &&
				strings.Contains(h.Get("Access-Control-Allow-Methods"), "POST") &&
				strings.Contains(strings.ToLower(h.Get("Access-Control-Allow-Headers")), "authorization"), fmt.Sprintf("%d %v", status, h)
		})
		if _, h := preflight("https://other.example.com"); h.Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("another origin is allowed: %v", h)
		}
		status, h := send("GET", origin, nil)
		if status != http.StatusUnauthorized || h.Get("Access-Control-Allow-Origin") != origin {
			t.Errorf("a request without a Key: %d %v", status, h)
		}
	})
	e.step("removed, the preflight needs a Key again", func() {
		deploy(revision, "")
		e.eventually("the preflight to be refused", func() (bool, string) {
			status, _ := preflight(origin)
			return status == http.StatusUnauthorized, fmt.Sprint(status)
		})
	})
	e.step("deleting the API leaves nothing behind", func() {
		e.i.sendJSON("DELETE", "/api/v1/apis/"+name, "", http.StatusAccepted, nil)
		e.eventually("the cluster to be as it was", func() (bool, string) {
			after := e.inventory()
			return slices.Equal(before, after), fmt.Sprintf("before %v, now %v", before, after)
		})
	})
}
