// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package driver

import (
	"regexp"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// Recorder is a driver whose implementation can send Varco a copy of the calls to
// some routes, as OTLP logs over HTTP with the attributes below. Like every
// driver it only describes: who writes and removes the resource is
// internal/recording. See docs/adr/0005.
type Recorder interface {
	// Record returns the resource that makes the Gateway send the calls. It is in
	// the namespace of the Gateway. After the end of a route nothing of it may be
	// sent, even if the resource stays.
	Record(r Recording) *unstructured.Unstructured
	// RecordRival returns the namespace and name of a resource of others that asks
	// the same of the same Gateway, and that would make one of the two ignored;
	// empty when there is none. existing are the resources of the kind of Record
	// in the namespace of the Gateway.
	RecordRival(r Recording, existing []*unstructured.Unstructured) string
}

// Recording is what the calls of a Gateway are recorded for.
type Recording struct {
	Gateway Gateway
	// Name is that of the resource.
	Name string
	// Namespace is that of the routes, which is that of Varco.
	Namespace string
	Routes    []RecordedRoute
	// URL is where the copies go.
	URL string
}

// RecordedRoute is a route and until when its calls are sent.
type RecordedRoute struct {
	Name  string
	Until time.Time
}

// MaxRecordedBody is how much of each body a Gateway sends, in bytes. A copy that
// cannot be delivered waits in the memory of the proxy, hence so little.
const MaxRecordedBody = 16 << 10

// The attributes of a call. The path and the query as the caller wrote them are the
// standard url.path and url.query, when the implementation sends them. Headers are
// a JSON object of name to value, or to a list of values; bodies are in base64.
const (
	CallRoute  = "varco.route"
	CallMethod = "varco.method"
	// CallPath is the path, with the query, after the rewrite if there was one.
	CallPath            = "varco.path"
	CallURLPath         = "url.path"
	CallURLQuery        = "url.query"
	CallStatus          = "varco.status"
	CallStart           = "varco.start"
	CallEnd             = "varco.end"
	CallConsumer        = "varco.consumer"
	CallError           = "varco.error"
	CallRequestHeaders  = "varco.request.headers"
	CallRequestHidden   = "varco.request.hidden"
	CallRequestSize     = "varco.request.size"
	CallRequestBody     = "varco.request.body"
	CallResponseHeaders = "varco.response.headers"
	CallResponseHidden  = "varco.response.hidden"
	CallResponseSize    = "varco.response.size"
	CallResponseBody    = "varco.response.body"
)

// SecretNames matches, in lower case, the names of the headers and of the query
// parameters whose values are never shown. The headers are left out by the Gateway
// already: only their names leave it.
const SecretNames = `authorization|cookie|token|secret|passw|credential|session|signature|jwt|api[-_]?key|^key$`

var secretNames = regexp.MustCompile(SecretNames)

// SecretName tells whether the value of a header, or of a query parameter, with this
// name, in lower case, is never shown.
func SecretName(name string) bool { return secretNames.MatchString(name) }
