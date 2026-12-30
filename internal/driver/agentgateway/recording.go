// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package agentgateway

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/mattia33011/varcogateway/internal/driver"
)

var _ driver.Recorder = agentgateway{}

// Record returns a policy on the Gateway with an access log of its own over OTLP
// and nothing else: the log on the standard output stays as it is. The filter lets
// out the calls of the recorded routes alone, each until its end.
//
// The address and its TLS are in a backend of their own. With one deleted there is
// nowhere to send to; a BackendTLSPolicy that is deleted would leave clear HTTP.
//
// Expressions of the log alone make the proxy keep a copy of the bodies as they
// pass, without holding them back, but for every route of the Gateway: the filter is
// applied at the end. That is why a recording is short.
func (agentgateway) Record(r driver.Recording) []driver.RecordResource {
	routes := make([]string, len(r.Routes))
	for i, route := range r.Routes {
		routes[i] = fmt.Sprintf("(proxy.route.name == %s && timestamp(request.startTime) < timestamp(%s))",
			strconv.Quote(route.Name), strconv.Quote(route.Until.UTC().Format(time.RFC3339)))
	}
	filter := fmt.Sprintf("proxy.route.namespace == %s && (%s)", strconv.Quote(r.Namespace), strings.Join(routes, " || "))
	secret := strconv.Quote(driver.SecretNames)
	headers := func(of string) string {
		return fmt.Sprintf("toJson(%s.headers.redacted().raw().filterKeys(k, !k.matches(%s)))", of, secret)
	}
	hidden := func(of string) string {
		return fmt.Sprintf(`toJson(%s.headers.filterKeys(k, k.matches(%s)).mapValues(v, ""))`, of, secret)
	}
	// A body that is longer is cut only if it is text; the pair is left out if not.
	body := func(of string) string {
		return fmt.Sprintf("size(%[1]s.bodyPrefix) <= %[2]d ? base64.encode(%[1]s.bodyPrefix) : base64.encode(string(%[1]s.bodyPrefix).substring(0, %[2]d))",
			of, driver.MaxRecordedBody)
	}
	add := []any{}
	for _, pair := range [][2]string{
		{driver.CallRoute, "proxy.route.name"},
		{driver.CallMethod, "request.method"},
		{driver.CallPath, "request.pathAndQuery"},
		{driver.CallStatus, "response.code"},
		{driver.CallStart, "string(request.startTime)"},
		{driver.CallEnd, "string(request.endTime)"},
		{driver.CallConsumer, "apiKey.consumer"},
		{driver.CallError, "proxy.error.message"},
		{driver.CallRequestHeaders, headers("request")},
		{driver.CallRequestHidden, hidden("request")},
		{driver.CallRequestSize, "size(request.bodyPrefix)"},
		{driver.CallRequestBody, body("request")},
		{driver.CallResponseHeaders, headers("response")},
		{driver.CallResponseHidden, hidden("response")},
		{driver.CallResponseSize, "size(response.bodyPrefix)"},
		{driver.CallResponseBody, body("response")},
	} {
		add = append(add, map[string]any{"name": pair[0], "expression": pair[1]})
	}
	backend := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": BackendGVK.GroupVersion().String(), "kind": BackendGVK.Kind,
		"metadata": map[string]any{"name": r.LocalName, "namespace": r.Namespace},
		"spec": map[string]any{
			"static": map[string]any{"host": r.To.Host, "port": int64(r.To.Port)},
			"policies": map[string]any{"tls": map[string]any{
				"caCertificateRefs":     []any{map[string]any{"kind": "ConfigMap", "name": r.To.Trust}},
				"sni":                   r.To.Certified,
				"verifySubjectAltNames": []any{r.To.Certified},
			}},
		},
	}}
	policy := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": PolicyGVK.GroupVersion().String(), "kind": PolicyKind,
		"metadata": map[string]any{"name": r.Name, "namespace": r.Gateway.Namespace},
		"spec": map[string]any{
			"targetRefs": []any{map[string]any{"group": gatewayAPI, "kind": gatewayKind, "name": r.Gateway.Name}},
			"frontend": map[string]any{"accessLog": map[string]any{"otlp": map[string]any{
				"backendRef": map[string]any{
					"group": BackendGVK.Group, "kind": BackendGVK.Kind, "name": r.LocalName, "namespace": r.Namespace,
				},
				"path": r.To.Path, "protocol": "HTTP", "filter": filter,
				"attributes": map[string]any{"add": add},
			}}},
		},
	}}
	return []driver.RecordResource{{Object: backend}, {Object: policy}}
}

// CopiedRoute is the name of the route, as proxy.route.name says it.
func (agentgateway) CopiedRoute(_, route string) string { return route }

// RecordRival returns a policy of others with an access log on the Gateway: only
// one of the two would be applied. A selector is taken to select the Gateway.
func (agentgateway) RecordRival(r driver.Recording, existing []*unstructured.Unstructured) string {
	for _, o := range existing {
		if o.GetNamespace() != r.Gateway.Namespace || o.GetName() == r.Name {
			continue
		}
		if _, logs, _ := unstructured.NestedMap(o.Object, "spec", "frontend", "accessLog"); !logs {
			continue
		}
		for _, t := range targetsOf(o) {
			if t.kind == gatewayKind && (t.selector || t.name == r.Gateway.Name) {
				return o.GetNamespace() + "/" + o.GetName()
			}
		}
	}
	return ""
}
