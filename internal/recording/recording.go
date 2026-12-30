// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

// Package recording shows, for a few minutes and only when a person asks, the calls
// that an API receives. While somebody records, resources on the Gateway make it send
// the recorder a copy of the calls to the routes of that API; the driver describes
// them. The recorder (internal/recorder) is a service of its own: it hides the secrets
// and keeps the calls, in memory and nowhere else. This package is the side of the
// panel: it writes the resources, asks the recorder for the calls, and stops a
// recording that cannot go on as it should. It holds nothing that another replica of
// the panel would need. See docs/adr/0005.
package recording

import (
	"errors"
	"time"

	"k8s.io/apimachinery/pkg/types"

	"github.com/mattia33011/varcogateway/internal/driver"
)

const (
	// Length is how long a recording lasts, unless it is stopped before.
	Length = 15 * time.Minute
	// MaxCalls is how many calls of an API are kept: the last ones.
	MaxCalls = 200

	// MarkLabel marks the resources of this package. They are not among those the
	// controller manages, which it would delete.
	MarkLabel = "varcogateway.dev/recording"
	// RoutesAnnotation says which routes a resource was written for.
	RoutesAnnotation = "varcogateway.dev/recorded-routes"
)

// Why a recording cannot start.
var (
	ErrDisabled    = errors.New("recording is not enabled")
	ErrUnsupported = errors.New("the implementation of the Gateway cannot record calls")
	ErrForbidden   = errors.New("not allowed to write what makes the Gateway send the calls")
	ErrTooMany     = errors.New("too many APIs are being recorded")
	ErrAway        = errors.New("the recorder does not answer")
	ErrNotSecure   = errors.New("the calls to the recorder are not encrypted yet")
)

// RivalError says that a resource of others is in the way.
type RivalError struct{ Name string }

func (e *RivalError) Error() string { return "in the way of the recording: " + e.Name }

// API is what is recorded. The UID tells an API from a later one of the same name,
// which must not show the calls of the first.
type API struct {
	UID types.UID
	// Routes are the names its HTTPRoute can have, and ListenerSet that of its host.
	Routes      []string
	ListenerSet string
}

// End is why a recording ended before its time.
type End string

// The reasons of an end. Empty is its time, or a person who stopped it.
const (
	// EndNotEncrypted is what encrypts the copies that was missing.
	EndNotEncrypted End = "notEncrypted"
	// EndNotInPlace is what makes the Gateway send the copies, gone or changed by
	// others.
	EndNotInPlace End = "notInPlace"
	// EndAlone is no replica of the panel that asked for a while.
	EndAlone End = "alone"
)

// Header is a header of a call. Hidden is set when only its name is known.
type Header struct {
	Name   string
	Value  string
	Hidden bool
}

// Message is a request or a response.
type Message struct {
	Headers []Header
	// Size is that of the body, as far as the Gateway sent it.
	Size int
	// Body is the beginning of the body when it is text.
	Body string
	// Text tells that Body holds the text, all of it unless Cut.
	Text bool
	Cut  bool
	// Unseen tells that the Gateway sent no copy of it: it refused the call before.
	Unseen bool
}

// Call is one call, as the Gateway saw it.
type Call struct {
	ID       int64
	Time     time.Time
	Duration time.Duration
	Method   string
	// Path is that of the request, with the query; BackendPath that of what was
	// forwarded, without it, when the two differ.
	Path        string
	BackendPath string
	// Status is zero when nothing was answered.
	Status   int
	Consumer string
	// Error is what the Gateway says of a call it could not serve.
	Error    string
	Request  Message
	Response Message
}

// View is a recording as it is shown.
type View struct {
	Active  bool
	Why     End
	By      string
	Started time.Time
	Ends    time.Time
	// Total counts the calls that arrived, those no longer kept included.
	Total int
	// Calls are the last ones, the newest first. In a list they have no headers and no
	// bodies.
	Calls []Call
}

// What the panel and the recorder tell each other, as JSON, over TLS with a
// certificate of the internal authority on both ends.

// The paths of the recorder for the panel; a recording is under RecordingsPath with
// the UID of its API.
const (
	StatePath      = "/v1/state"
	RecordingsPath = "/v1/recordings/"
	// PanelHeader tells one replica of the panel from another.
	PanelHeader = "X-Varco-Panel"
	// PanelName is the name in the certificate of the panel.
	PanelName = "varco-panel"
)

// State is what is being recorded now. Asking for it tells the recorder that somebody
// looks after the recordings.
type State struct {
	// Path is where OTLP logs are accepted.
	Path string
	// Version changes with whatever a View shows. It is of one process: Instance tells
	// which.
	Version  int64
	Instance string
	// Panels is how many replicas of the panel asked in the last seconds.
	Panels     int
	Recordings []Recorded
}

// Recorded is a recording that has not ended.
type Recorded struct {
	UID types.UID
	// Number tells one recording of an API from the next.
	Number  int64
	Gateway types.NamespacedName
	Routes  []driver.RecordedRoute
	// Confirmed is set once the resources on the Gateway are written.
	Confirmed bool
}

// Asked is what the panel asks to record.
type Asked struct {
	Gateway types.NamespacedName
	Routes  []driver.RecordedRoute
	// Copied are the names of the routes in the copies (driver.Recorder).
	Copied []string
	By     string
	// Idle are the resources that stay on the Gateway, as they are while nothing is
	// recorded: the recorder writes them if the panel is gone.
	Idle []map[string]any
}

// ResourceName is the name of a resource in the namespace of a Gateway. The chart gives
// Varco permissions on this name alone (rbac.yaml).
func ResourceName(namespace, gateway string) string {
	return "varco-recording-" + namespace + "-" + gateway
}

// LocalName is the name of a resource in the namespace of Varco, where those of the
// Gateways of every namespace meet: a dot is in no name of a namespace.
func LocalName(gateway types.NamespacedName) string {
	return "varco-recording-" + gateway.Namespace + "." + gateway.Name
}
