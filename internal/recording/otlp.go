// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package recording

import (
	"cmp"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	"google.golang.org/protobuf/proto"

	"github.com/mattia33011/varcogateway/internal/driver"
)

const (
	// maxHeaders and maxText bound what is kept of the headers of a message, and of
	// each text of a call that is not a body.
	maxHeaders = 100
	maxText    = 4 << 10
	// hiddenValue stands for a value that is not shown in a path.
	hiddenValue = "hidden"
)

// keyValue is the value of a Key, wherever it is written.
var keyValue = regexp.MustCompile(`vk_[A-Za-z0-9_-]+`)

// Header is a header of a call. Hidden is set when only its name is known.
type Header struct {
	Name   string
	Value  string
	Hidden bool
}

// Message is a request or a response.
type Message struct {
	Headers []Header
	// Size is that of the body, as far as the Gateway read it: up to 2 MB.
	Size int
	// Body is the beginning of the body when it is text.
	Body string
	// Text tells that Body holds the text, all of it unless Cut.
	Text bool
	Cut  bool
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

	route string
}

// decode reads the calls of an export of logs. What is not a call is skipped.
func decode(data []byte) ([]Call, error) {
	// ExportLogsServiceRequest and LogsData are the same on the wire; the first is in
	// a package that brings gRPC.
	var export logspb.LogsData
	if err := proto.Unmarshal(data, &export); err != nil {
		return nil, fmt.Errorf("read the logs: %w", err)
	}
	var calls []Call
	for _, resource := range export.GetResourceLogs() {
		for _, scope := range resource.GetScopeLogs() {
			for _, record := range scope.GetLogRecords() {
				if call, ok := callOf(record.GetAttributes()); ok {
					calls = append(calls, call)
				}
			}
		}
	}
	return calls, nil
}

func callOf(attributes []*commonpb.KeyValue) (Call, bool) {
	values := make(map[string]string, len(attributes))
	for _, a := range attributes {
		if strings.HasPrefix(a.GetKey(), "varco.") || a.GetKey() == driver.CallURLPath || a.GetKey() == driver.CallURLQuery {
			values[a.GetKey()] = textOf(a.GetValue())
		}
	}
	start, err := time.Parse(time.RFC3339Nano, values[driver.CallStart])
	if err != nil || values[driver.CallRoute] == "" {
		return Call{}, false
	}
	forwarded, query, _ := strings.Cut(values[driver.CallPath], "?")
	path := cmp.Or(values[driver.CallURLPath], forwarded)
	call := Call{
		Time: start, route: values[driver.CallRoute],
		Method: short(values[driver.CallMethod]), Path: hidePath(path, cmp.Or(values[driver.CallURLQuery], query)),
		Consumer: short(values[driver.CallConsumer]), Error: short(values[driver.CallError]),
		Request: message(values[driver.CallRequestHeaders], values[driver.CallRequestHidden],
			values[driver.CallRequestSize], values[driver.CallRequestBody]),
		Response: message(values[driver.CallResponseHeaders], values[driver.CallResponseHidden],
			values[driver.CallResponseSize], values[driver.CallResponseBody]),
	}
	call.Status, _ = strconv.Atoi(values[driver.CallStatus])
	if forwarded != "" && forwarded != path {
		call.BackendPath = hidePath(forwarded, "")
	}
	if end, err := time.Parse(time.RFC3339Nano, values[driver.CallEnd]); err == nil {
		call.Duration = max(0, end.Sub(start))
	}
	return call, true
}

func textOf(v *commonpb.AnyValue) string {
	switch v := v.GetValue().(type) {
	case *commonpb.AnyValue_StringValue:
		return v.StringValue
	case *commonpb.AnyValue_IntValue:
		return strconv.FormatInt(v.IntValue, 10)
	case *commonpb.AnyValue_DoubleValue:
		return strconv.FormatFloat(v.DoubleValue, 'f', -1, 64)
	default:
		return ""
	}
}

func message(headers, hidden, size, body string) Message {
	m := Message{Headers: headersOf(headers, hidden)}
	m.Size, _ = strconv.Atoi(size)
	data, err := base64.StdEncoding.DecodeString(body)
	if err != nil || (len(data) == 0 && m.Size > 0) {
		return m
	}
	m.Cut = m.Size > len(data)
	if len(data) > driver.MaxRecordedBody {
		data, m.Cut = data[:driver.MaxRecordedBody], true
	}
	// The cut may fall inside a character.
	for i := 0; m.Cut && i < utf8.UTFMax && len(data) > 0 && !utf8.Valid(data[max(0, len(data)-utf8.UTFMax):]); i++ {
		data = data[:len(data)-1]
	}
	if !utf8.Valid(data) || slices.Contains(data, 0) {
		m.Cut = false
		return m
	}
	m.Text, m.Body = true, hideKeys(string(data))
	return m
}

// headersOf joins the headers with a value and those of which only the name was
// sent, sorted. The Gateway has left the secret ones out: this is a second time.
func headersOf(shown, hidden string) []Header {
	var values, names map[string]any
	_ = json.Unmarshal([]byte(shown), &values)
	_ = json.Unmarshal([]byte(hidden), &names)
	var out []Header
	for name, value := range values {
		name = short(strings.ToLower(name))
		if driver.SecretName(name) {
			out = append(out, Header{Name: name, Hidden: true})
			continue
		}
		list, ok := value.([]any)
		if !ok {
			list = []any{value}
		}
		for _, v := range list {
			if text, ok := v.(string); ok {
				out = append(out, Header{Name: name, Value: short(hideKeys(text))})
			}
		}
	}
	for name := range names {
		out = append(out, Header{Name: short(strings.ToLower(name)), Hidden: true})
	}
	slices.SortStableFunc(out, func(a, b Header) int { return strings.Compare(a.Name, b.Name) })
	out = slices.CompactFunc(out, func(a, b Header) bool { return a.Hidden && b.Hidden && a.Name == b.Name })
	return out[:min(len(out), maxHeaders)]
}

// hidePath hides the values of the parameters that hold a secret, and leaves the rest
// as it was written.
func hidePath(path, query string) string {
	if query != "" {
		pairs := strings.Split(query, "&")
		for i, pair := range pairs {
			name, _, _ := strings.Cut(pair, "=")
			plain, err := url.QueryUnescape(name)
			if err != nil || driver.SecretName(strings.ToLower(plain)) {
				pairs[i] = name + "=" + hiddenValue
			}
		}
		path += "?" + strings.Join(pairs, "&")
	}
	return short(hideKeys(path))
}

func hideKeys(text string) string { return keyValue.ReplaceAllString(text, "vk_"+hiddenValue) }

// short keeps a text of others small and readable.
func short(text string) string {
	if len(text) > maxText {
		text = text[:maxText] + "…"
	}
	return strings.ToValidUTF8(text, "\uFFFD")
}
