// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package recorder

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/mattia33011/varcogateway/internal/driver"
	"github.com/mattia33011/varcogateway/internal/recording"
)

// Envoy sends a copy of each call as a stream of gRPC, with the service
// envoy.service.ext_proc.v3.ExternalProcessor: a message for the headers and one for
// each piece of the bodies, as they pass. It waits for no answer (observability_mode),
// and gets none. gRPC is HTTP/2 with five bytes before each message, which is little
// enough to be read here without its library and that of Envoy.

const (
	extProcPath = "/envoy.service.ext_proc.v3.ExternalProcessor/Process"
	// maxFrame bounds a message. Beyond largeFrame only maxLarge are read at a time.
	maxFrame   = 4 << 20
	largeFrame = 64 << 10
	maxLarge   = 16
	// maxStreams is how many calls are copied at the same time.
	maxStreams = 2000

	statusOK        = "0"
	statusInvalid   = "3"
	statusExhausted = "8"
)

// The fields of envoy.service.ext_proc.v3.ProcessingRequest.
const (
	fieldRequestHeaders   = 2
	fieldResponseHeaders  = 3
	fieldRequestBody      = 4
	fieldResponseBody     = 5
	fieldResponseTrailers = 7
	fieldAttributes       = 9
)

// piece is what a message of a stream says.
type piece struct {
	field   protowire.Number
	headers []pair
	body    []byte
	last    bool
	// attributes are those that the policy asked for.
	attributes map[string]string
}

type pair struct{ name, value string }

// fields calls do for each field of a message. Bytes are given as they are, a number as
// such.
func fields(data []byte, do func(n protowire.Number, bytes []byte, number uint64) error) error {
	for len(data) > 0 {
		n, kind, size := protowire.ConsumeTag(data)
		if size < 0 {
			return protowire.ParseError(size)
		}
		data = data[size:]
		var bytes []byte
		var number uint64
		switch kind {
		case protowire.BytesType:
			bytes, size = protowire.ConsumeBytes(data)
		case protowire.VarintType:
			number, size = protowire.ConsumeVarint(data)
		default:
			size = protowire.ConsumeFieldValue(n, kind, data)
		}
		if size < 0 {
			return protowire.ParseError(size)
		}
		data = data[size:]
		if err := do(n, bytes, number); err != nil {
			return err
		}
	}
	return nil
}

func pieceOf(data []byte) (piece, error) {
	p := piece{attributes: map[string]string{}}
	err := fields(data, func(n protowire.Number, bytes []byte, _ uint64) error {
		switch n {
		case fieldRequestHeaders, fieldResponseHeaders:
			p.field = n
			return fields(bytes, func(n protowire.Number, bytes []byte, number uint64) error {
				switch n {
				case 1:
					return fields(bytes, func(n protowire.Number, bytes []byte, _ uint64) error {
						if n != 1 {
							return nil
						}
						h, err := pairOf(bytes)
						p.headers = append(p.headers, h)
						return err
					})
				case 3:
					p.last = number != 0
				}
				return nil
			})
		case fieldRequestBody, fieldResponseBody:
			p.field = n
			return fields(bytes, func(n protowire.Number, bytes []byte, number uint64) error {
				switch n {
				case 1:
					p.body = bytes
				case 2:
					p.last = number != 0
				}
				return nil
			})
		case fieldResponseTrailers:
			p.field, p.last = n, true
		case fieldAttributes:
			return attributesOf(bytes, p.attributes)
		}
		return nil
	})
	return p, err
}

// pairOf reads a HeaderValue. Envoy fills raw_value.
func pairOf(data []byte) (pair, error) {
	var h pair
	err := fields(data, func(n protowire.Number, bytes []byte, _ uint64) error {
		switch n {
		case 1:
			h.name = string(bytes)
		case 2, 3:
			if len(bytes) > 0 {
				h.value = string(bytes)
			}
		}
		return nil
	})
	return h, err
}

// attributesOf reads an entry of the attributes: the name of the filter and a Struct.
func attributesOf(entry []byte, into map[string]string) error {
	return fields(entry, func(n protowire.Number, bytes []byte, _ uint64) error {
		if n != 2 {
			return nil
		}
		var values structpb.Struct
		if err := proto.Unmarshal(bytes, &values); err != nil {
			return err
		}
		for name, value := range values.GetFields() {
			if text := value.GetStringValue(); text != "" {
				into[name] = text
			}
		}
		return nil
	})
}

// exchange is a call while it is copied.
type exchange struct {
	recorder *Recorder
	of       *kept
	stop     func()

	mu   sync.Mutex
	done bool
	call recording.Call
	// request and response are the beginning of the bodies.
	request, response           []byte
	requestSize, responseSize   int
	requestShown, responseShown bool
	details                     string
}

// take adds a piece of the call, and tells whether it was the last.
func (e *exchange) take(p piece) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	switch p.field {
	case fieldRequestHeaders:
		e.requestShown = true
		path := ""
		for _, h := range p.headers {
			switch h.name {
			case ":method":
				e.call.Method = short(h.value)
			case ":path":
				path = h.value
			}
		}
		plain, query, _ := strings.Cut(path, "?")
		e.call.Path = hidePath(plain, query)
		e.call.Request.Headers = shown(p.headers)
	case fieldRequestBody:
		e.requestSize += len(p.body)
		e.request = begin(e.request, p.body)
	case fieldResponseHeaders:
		e.responseShown = true
		for _, h := range p.headers {
			if h.name == ":status" {
				e.call.Status, _ = strconv.Atoi(h.value)
			}
		}
		e.call.Response.Headers = shown(p.headers)
		// What follows is not HTTP any more, and can last for hours.
		if e.call.Status == http.StatusSwitchingProtocols {
			return true
		}
	case fieldResponseBody:
		e.responseSize += len(p.body)
		e.response = begin(e.response, p.body)
	}
	for name, value := range p.attributes {
		switch name {
		case "request.method":
			if e.call.Method == "" {
				e.call.Method = short(value)
			}
		case "request.path":
			if e.call.Path == "" {
				plain, query, _ := strings.Cut(value, "?")
				e.call.Path = hidePath(plain, query)
			}
		case "response.code_details":
			e.details = value
		}
	}
	return p.last && (p.field == fieldResponseHeaders || p.field == fieldResponseBody || p.field == fieldResponseTrailers)
}

// begin adds to the beginning of a body, up to what is shown of it.
func begin(body, more []byte) []byte {
	return append(body, more[:min(len(more), driver.MaxRecordedBody-len(body))]...)
}

// shown are the headers of HTTP/1.1 of a message of HTTP/2.
func shown(headers []pair) []recording.Header {
	var out []recording.Header
	for _, h := range headers {
		switch {
		case h.name == ":authority":
			out = append(out, headerOf("host", h.value))
		case !strings.HasPrefix(h.name, ":"):
			out = append(out, headerOf(h.name, h.value))
		}
	}
	return tidy(out)
}

// finish keeps the call, once, with what was seen of it.
func (e *exchange) finish() {
	now := e.recorder.options.Now()
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.done {
		return
	}
	e.done = true
	e.call.Duration = max(0, now.Sub(e.call.Time))
	if e.requestShown {
		setBody(&e.call.Request, e.request, e.requestSize)
	} else {
		e.call.Request.Unseen = true
	}
	if e.responseShown {
		setBody(&e.call.Response, e.response, e.responseSize)
	}
	// What the backend answered needs no word of the proxy.
	if e.details != "via_upstream" {
		e.call.Error = short(e.details)
	}
	r := e.recorder
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(e.of.open, e)
	r.add(e.of, e.call)
}

// open begins the copy of a call, nil when its route is not recorded.
func (r *Recorder) open(route string, stop func()) *exchange {
	now := r.options.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	k := r.of(route, now)
	if k == nil {
		return nil
	}
	e := &exchange{recorder: r, of: k, stop: stop, call: recording.Call{Time: now}}
	k.open[e] = struct{}{}
	return e
}

// process reads the copy of one call. The stream ends at once for one that is not
// recorded: the proxy then sends no more of it.
func (r *Recorder) process(w http.ResponseWriter, req *http.Request) {
	status := statusOK
	defer func() { w.Header().Set(http.TrailerPrefix+"Grpc-Status", status) }()
	w.Header().Set("Content-Type", "application/grpc")
	w.WriteHeader(http.StatusOK)
	control := http.NewResponseController(w)
	_ = control.Flush()
	if r.streams.Add(1) > maxStreams {
		r.streams.Add(-1)
		status = statusExhausted
		return
	}
	defer r.streams.Add(-1)

	var e *exchange
	defer func() {
		if e != nil {
			e.finish()
		}
	}()
	for {
		done, err := r.read(req.Body, func(p piece) bool {
			if e == nil {
				// The deadline wakes up who is reading.
				if e = r.open(p.attributes["xds.route_name"], func() { _ = control.SetReadDeadline(time.Now()) }); e == nil {
					return true
				}
			}
			return e.take(p)
		})
		if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, errGone) {
			status = statusInvalid
		}
		if done || err != nil {
			return
		}
	}
}

// errGone is a stream that was cut.
var errGone = errors.New("the stream is over")

// read reads one message of gRPC and gives it to take, which must not keep it.
func (r *Recorder) read(body io.Reader, take func(piece) bool) (bool, error) {
	var head [5]byte
	if _, err := io.ReadFull(body, head[:]); err != nil {
		return false, fmt.Errorf("%w: %w", errGone, err)
	}
	size := binary.BigEndian.Uint32(head[1:])
	if head[0] != 0 || size > maxFrame {
		return false, errors.New("a message that is compressed or too large")
	}
	if size > largeFrame {
		r.large <- struct{}{}
		defer func() { <-r.large }()
	}
	data := make([]byte, size)
	if _, err := io.ReadFull(body, data); err != nil {
		return false, fmt.Errorf("%w: %w", errGone, err)
	}
	p, err := pieceOf(data)
	if err != nil {
		return false, fmt.Errorf("read a message of ext_proc: %w", err)
	}
	return take(p), nil
}
