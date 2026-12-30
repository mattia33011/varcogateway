// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package recorder

import (
	"bufio"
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
	// maxField bounds what is read whole of a message, which is all but the bodies.
	maxField = 128 << 10
	// maxStreams is how many calls are copied at the same time.
	maxStreams = 2000
	// beginWithin is how long a stream may stay without a message.
	beginWithin = 10 * time.Second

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
	// body is the beginning of a piece of a body, and size how long the piece is.
	body []byte
	size int
	last bool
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

// unread is what is left of a message while it is read.
type unread struct {
	in   *bufio.Reader
	left int
}

var errShort = errors.New("a message ends before its fields do")

func (m *unread) ReadByte() (byte, error) {
	if m.left == 0 {
		return 0, errShort
	}
	b, err := m.in.ReadByte()
	if err != nil {
		return 0, fmt.Errorf("%w: %w", errGone, err)
	}
	m.left--
	return b, nil
}

// take reads the first n bytes, or as many as keep, and passes over the others.
func (m *unread) take(n, keep int) ([]byte, error) {
	if n > m.left {
		return nil, errShort
	}
	m.left -= n
	data := make([]byte, min(n, keep))
	if _, err := io.ReadFull(m.in, data); err != nil {
		return nil, fmt.Errorf("%w: %w", errGone, err)
	}
	if _, err := m.in.Discard(n - len(data)); err != nil {
		return nil, fmt.Errorf("%w: %w", errGone, err)
	}
	return data, nil
}

// next reads the number of a field, and its value: how many bytes follow when it has any.
func (m *unread) next() (n protowire.Number, kind protowire.Type, value int, err error) {
	tag, err := binary.ReadUvarint(m)
	if err != nil {
		return 0, 0, 0, err
	}
	n, kind = protowire.DecodeTag(tag)
	var number uint64
	switch kind {
	case protowire.VarintType, protowire.BytesType:
		if number, err = binary.ReadUvarint(m); err != nil {
			return 0, 0, 0, err
		}
	case protowire.Fixed32Type:
		_, err = m.take(4, 0)
	case protowire.Fixed64Type:
		_, err = m.take(8, 0)
	default:
		err = errors.New("a field of no known type")
	}
	if kind == protowire.BytesType && number > uint64(m.left) { //nolint:gosec // never negative
		return 0, 0, 0, errShort
	}
	return n, kind, int(number), err //nolint:gosec // a length that fits, or a flag
}

// pieceOf reads a message as it arrives. Of a body only the beginning is kept, and no
// stream waits for another: the proxy would hold back the calls of all of them.
func pieceOf(in *bufio.Reader, size int) (piece, error) {
	p := piece{attributes: map[string]string{}}
	m := &unread{in: in, left: size}
	for m.left > 0 {
		n, kind, length, err := m.next()
		if err != nil {
			return p, err
		}
		if kind != protowire.BytesType {
			continue
		}
		if n == fieldRequestBody || n == fieldResponseBody {
			p.field = n
			m.left -= length
			if err := p.readBody(&unread{in: in, left: length}); err != nil {
				return p, err
			}
			continue
		}
		if length > maxField {
			return p, errors.New("a message that is too large")
		}
		data, err := m.take(length, length)
		if err != nil {
			return p, err
		}
		switch n {
		case fieldRequestHeaders, fieldResponseHeaders:
			p.field = n
			err = p.readHeaders(data)
		case fieldResponseTrailers:
			p.field, p.last = n, true
		case fieldAttributes:
			err = attributesOf(data, p.attributes)
		}
		if err != nil {
			return p, err
		}
	}
	return p, nil
}

// readBody reads a HttpBody.
func (p *piece) readBody(m *unread) error {
	for m.left > 0 {
		n, kind, value, err := m.next()
		if err != nil {
			return err
		}
		switch {
		case n == 1 && kind == protowire.BytesType:
			p.size = value
			if p.body, err = m.take(value, driver.MaxRecordedBody); err != nil {
				return err
			}
		case kind == protowire.BytesType:
			if _, err := m.take(value, 0); err != nil {
				return err
			}
		case n == 2:
			p.last = value != 0
		}
	}
	return nil
}

// readHeaders reads a HttpHeaders.
func (p *piece) readHeaders(data []byte) error {
	return fields(data, func(n protowire.Number, bytes []byte, number uint64) error {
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
		e.requestSize += p.size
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
		e.responseSize += p.size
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
	// The deadline wakes up who is reading.
	wake := func() { _ = control.SetReadDeadline(time.Now()) }
	silent := time.AfterFunc(beginWithin, wake)
	defer silent.Stop()
	in := bufio.NewReader(req.Body)
	for {
		done, err := read(in, func(p piece) bool {
			silent.Stop()
			if e == nil {
				if e = r.open(p.attributes["xds.route_name"], wake); e == nil {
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

// read reads one message of gRPC and gives it to take.
func read(in *bufio.Reader, take func(piece) bool) (bool, error) {
	var head [5]byte
	if _, err := io.ReadFull(in, head[:]); err != nil {
		return false, fmt.Errorf("%w: %w", errGone, err)
	}
	if head[0] != 0 {
		return false, errors.New("a message that is compressed")
	}
	p, err := pieceOf(in, int(binary.BigEndian.Uint32(head[1:])))
	if err != nil {
		return false, fmt.Errorf("read a message of ext_proc: %w", err)
	}
	return take(p), nil
}
