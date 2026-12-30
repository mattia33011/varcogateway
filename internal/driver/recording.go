// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package driver

import (
	"regexp"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// Recorder is a driver whose implementation can send the recorder of Varco a copy
// of the calls to some routes, in one of the two forms that it reads: OTLP logs over
// HTTP with the attributes below, or the messages of ext_proc of Envoy. Like every
// driver it only describes: who writes and removes the resources is
// internal/recording, and who reads the copies is internal/recorder. See
// docs/adr/0005.
type Recorder interface {
	// Record returns the resources that make the Gateway send the calls, in the order
	// they are written; they are removed in the opposite one. The last is the one that
	// sends. With no Routes only those that stay are written, and they send nothing.
	Record(r Recording) []RecordResource
	// RecordRival returns the namespace and name of a resource of others because of
	// which nothing can be recorded: it asks the same of the same Gateway, or the one
	// of Varco would switch it off; empty when there is none. existing are the
	// resources of the kind of the last of Record, in the namespace of the Gateway and
	// in that of Varco.
	RecordRival(r Recording, existing []*unstructured.Unstructured) string
	// CopiedRoute is how the copies name a route in the namespace of Varco. One that
	// ends with a slash is the beginning of the name.
	CopiedRoute(namespace, route string) string
}

// RecordResource is a resource that makes a Gateway send copies.
type RecordResource struct {
	Object *unstructured.Unstructured
	// Stays is for one that is there also while nothing is recorded, as long as
	// recording is turned on: its coming and going would cut the open connections.
	Stays bool
}

// Recording is what the calls of a Gateway are recorded for.
type Recording struct {
	Gateway Gateway
	// Name is that of a resource in the namespace of the Gateway, LocalName that of
	// one in the namespace of Varco. Varco may write no other.
	Name, LocalName string
	// Namespace is that of the routes, which is that of Varco.
	Namespace string
	Routes    []RecordedRoute
	To        RecorderAddress
}

// RecorderAddress is where the copies go, always over TLS.
type RecorderAddress struct {
	// Service is in the namespace of Varco, and Port its encrypted port.
	Service string
	Port    int32
	// Host is a name of the Service that resolves in the whole cluster, and Certified
	// the one its certificate is for.
	Host, Certified string
	// Trust is the ConfigMap, in the namespace of Varco, with the authority of the
	// certificate in its ca.crt.
	Trust string
	// Path is where OTLP logs are accepted. It holds a secret of the recorder.
	Path string
}

// RecordedRoute is a route and until when its calls are sent.
type RecordedRoute struct {
	Name string
	// ListenerSet is that of its host.
	ListenerSet string
	Until       time.Time
}

// MaxRecordedBody is how much of each body is kept, in bytes. A Gateway that can sends
// no more: a copy that cannot be delivered waits in the memory of the proxy.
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
// parameters whose values are never shown. The recorder hides them before anybody can
// read a call; a Gateway that can leaves them out already, and sends the names alone.
// What Varco adds for itself (x-varco-pass) opens a route.
const SecretNames = `^x-varco-|authorization|cookie|token|secret|passw|credential|session|signature|jwt|api[-_]?key|^key$` //nolint:gosec // names, not secrets

var secretNames = regexp.MustCompile(SecretNames)

// SecretName tells whether the value of a header, or of a query parameter, with this
// name, in lower case, is never shown.
func SecretName(name string) bool { return secretNames.MatchString(name) }
