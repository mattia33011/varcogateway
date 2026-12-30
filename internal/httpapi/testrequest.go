// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"cmp"
	"context"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/http/httpguts"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/config"
	"github.com/mattia33011/varcogateway/internal/history"
	"github.com/mattia33011/varcogateway/internal/probe"
)

// A test request is sent by Varco to the configured address of the Gateway, with
// the host of a deployed API and a path below its prefix: the person chooses
// neither where the connection goes nor another API. It may carry a Key. The Key,
// the headers, the query and the bodies are used once: they are in no error, no
// log line and no entry of the history.

// Sender sends a request to a Gateway, as probe.HTTP does.
type Sender interface {
	Send(ctx context.Context, t probe.Target, r probe.Request) probe.Answer
}

// maxTestBody bounds the body of a test request.
const maxTestBody = 64 << 10

// refusedHeaders are those that say how the request travels, or where: Varco sets
// them, or they would let the request be read in two ways.
var refusedHeaders = map[string]bool{
	"Host": true, "Content-Length": true, "Transfer-Encoding": true, "Connection": true, "Upgrade": true,
	"Keep-Alive": true, "Te": true, "Trailer": true, "Expect": true, "Http2-Settings": true,
	"Proxy-Connection": true, "Proxy-Authorization": true, "Proxy-Authenticate": true,
}

// SendTestRequest sends a request to a deployed API and tells what came back.
func (o operations) SendTestRequest(ctx context.Context, request SendTestRequestRequestObject) (SendTestRequestResponseObject, error) {
	who, body := admissionFrom(ctx).who, request.Body
	cluster, err := o.reader()
	if err != nil {
		return nil, err
	}
	api, err := o.readAPI(ctx, cluster, request.ApiName)
	if err != nil {
		return nil, err
	}
	if api.Spec.Deployed == nil {
		return nil, refuse(http.StatusConflict, ProblemCodeNotDeployed, "The API is not deployed: deploy it first.")
	}
	address := api.Spec.Deployed.Address
	if value(body.PreviousAddress) {
		if address = api.Status.PreviousAddress; address == nil {
			return nil, refuse(http.StatusConflict, ProblemCodeNotDeployed, "The previous address no longer answers.")
		}
	}
	protected := protectionOf(*api.Spec.Deployed) == Protected
	path, header, errs := testRequestParts(body, address, protected)
	if len(errs) > 0 {
		return nil, refuse(http.StatusUnprocessableEntity, ProblemCodeValidationFailed, "The request is not valid.", errs...)
	}

	done, ok, err := o.locks.TestRequest(ctx, who.User)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errNotLocked, err)
	}
	if !ok {
		return nil, refuse(http.StatusConflict, ProblemCodeTestInProgress, "Another test request of yours is still waiting for its answer.")
	}
	defer done()

	target, scheme, problem := o.testTarget(address)
	out := TestResult{
		Url:         fmt.Sprintf("%s://%s%s", scheme, address.Host, path),
		BackendPath: optional(backendPath(path, string(address.PathPrefix), string(api.Spec.Deployed.RewritePrefix))),
		Headers:     []TestHeader{},
	}
	// Only the version that is deployed says how it rewrites.
	if value(body.PreviousAddress) {
		out.BackendPath = nil
	}
	answer := probe.Answer{Failure: probe.FailedConnection, Detail: problem}
	if problem == "" {
		answer = o.sender.Send(ctx, target, probe.Request{
			Method: string(body.Method), Path: path, Query: value(body.Query), Header: header, Body: value(body.Body),
		})
	}
	change, recorded := history.FromContext(ctx)
	if answer.Failure != "" {
		out.failed(answer)
		if recorded {
			change.Failed(history.APITest)
		}
	} else {
		out.answered(answer, target, protected)
		if recorded {
			change.Answered(answer.Status)
		}
	}
	return SendTestRequest200JSONResponse{
		Body: out, Headers: SendTestRequest200ResponseHeaders{CacheControl: new("no-store")},
	}, nil
}

// testTarget finds where the requests for an address go; problem says why there
// is nowhere.
func (o operations) testTarget(a *v1alpha1.Address) (target probe.Target, scheme, problem string) {
	scheme = "http"
	if a.Gateway == nil {
		return target, scheme, "The API has no Gateway."
	}
	g, ok := o.gateways.Get(string(a.Gateway.Namespace), a.Gateway.Name)
	if !ok {
		return target, scheme, "The Gateway is not in the configuration of Varco."
	}
	i := slices.IndexFunc(g.Hosts, func(h config.Host) bool { return h.Name == string(a.Host) })
	if i < 0 {
		return target, scheme, "The host is not in the configuration of the Gateway."
	}
	if g.Hosts[i].Protocol == config.ProtocolHTTPS {
		scheme = "https"
	}
	switch {
	case g.ProbeAddress == "":
		return target, scheme, "The configuration gives no address to reach this Gateway at (probeAddress)."
	case o.sender == nil:
		return target, scheme, "Varco cannot send requests: see its log."
	}
	return probe.Target{
		Address: g.ProbeAddress, Port: g.ProbePort, TLS: scheme == "https", Host: string(a.Host),
		RefusalBody: g.Capabilities.RefusalBody, ThrottleBody: g.Capabilities.ThrottleBody,
	}, scheme, ""
}

// testRequestParts checks what the person wrote. The messages never repeat it.
func testRequestParts(body *TestRequest, a *v1alpha1.Address, protected bool) (string, http.Header, []FieldError) {
	var errs []FieldError
	add := func(field, message string) { errs = append(errs, FieldError{Field: field, Message: message}) }

	path, message := testPath(string(a.PathPrefix), value(body.Path))
	if message != "" {
		add("path", message)
	}
	if q := value(body.Query); strings.ContainsFunc(q, func(r rune) bool { return r <= ' ' || r > '~' || r == '#' }) {
		add("query", "Holds a space or another character that must be encoded.")
	}
	if len(value(body.Body)) > maxTestBody {
		add("body", "Is longer than 64 KB.")
	}
	header := http.Header{}
	for i, h := range value(body.Headers) {
		name, field := http.CanonicalHeaderKey(h.Name), fmt.Sprintf("headers.%d", i)
		switch {
		case !httpguts.ValidHeaderFieldName(h.Name):
			add(field+".name", "Is not the name of a header.")
		case refusedHeaders[name]:
			add(field+".name", "Is set by Varco: it cannot be chosen.")
		case protected && name == "Authorization":
			add(field+".name", "Use the Key field: this API is Protected.")
		case !httpguts.ValidHeaderFieldValue(h.Value):
			add(field+".value", "Holds a character that a header cannot have.")
		default:
			header.Add(name, h.Value)
		}
	}
	if key := value(body.Key); key != "" {
		switch {
		case !protected:
			add("key", "This API is Public: it reads no Key.")
		case strings.ContainsFunc(key, func(r rune) bool { return r <= ' ' || r > '~' }):
			add("key", "Holds a space or another character that a Key cannot have.")
		default:
			header.Set("Authorization", "Bearer "+key)
		}
	}
	return path, header, errs
}

// testPath joins what the person wrote to the prefix of the API, escaped. It is
// refused if any reading of it could leave the prefix.
func testPath(prefix, rest string) (path, message string) {
	base := (&url.URL{Path: strings.TrimSuffix(prefix, "/")}).EscapedPath()
	switch {
	case rest == "" && base == "":
		return "/", ""
	case rest == "":
		return base, ""
	case rest[0] != '/':
		rest = "/" + rest
	}
	if strings.ContainsAny(rest, "?#\\") {
		return "", "Holds a ?, a # or a \\: the query has its own field."
	}
	// Whoever reads it on the way may decode it more than once.
	for decoded, again := rest, 0; again < 3; again++ {
		for segment := range strings.SplitSeq(decoded, "/") {
			segment, _, _ = strings.Cut(segment, ";")
			if segment == "." || segment == ".." {
				return "", "Cannot hold . or .. as a segment: it would leave the path of the API."
			}
		}
		next, err := url.PathUnescape(decoded)
		if err != nil {
			if again == 0 {
				return "", "Holds a % that is not an escape."
			}
			break
		}
		if strings.ContainsFunc(next, func(r rune) bool { return r < ' ' || r == 0x7f || r == '\\' }) ||
			strings.Count(next, "/") != strings.Count(decoded, "/") {
			return "", "Holds an encoded slash, backslash or control character."
		}
		if next == decoded {
			break
		}
		decoded = next
	}
	decoded, _ := url.PathUnescape(rest) // checked above
	return base + (&url.URL{Path: decoded, RawPath: rest}).EscapedPath(), ""
}

// backendPath is what the rewrite of the configuration makes of a path. It is
// worked out here, not seen.
func backendPath(path, prefix, rewrite string) string {
	if rewrite == "" {
		return path
	}
	rest := strings.TrimPrefix(path, (&url.URL{Path: strings.TrimSuffix(prefix, "/")}).EscapedPath())
	return cmp.Or(strings.TrimSuffix(rewrite, "/")+rest, "/")
}

func (r *TestResult) failed(a probe.Answer) {
	r.DurationMs = int(a.Duration.Milliseconds())
	r.Failure = &struct {
		Kind    TestResultFailureKind `json:"kind"`
		Message string                `json:"message"`
	}{Kind: TestResultFailureKind(a.Failure), Message: a.Detail}
}

func (r *TestResult) answered(a probe.Answer, t probe.Target, protected bool) {
	r.DurationMs, r.Status = int(a.Duration.Milliseconds()), &a.Status
	for _, name := range slices.Sorted(headerNames(a.Header)) {
		for _, v := range a.Header[name] {
			r.Headers = append(r.Headers, TestHeader{Name: name, Value: strings.ToValidUTF8(v, "\uFFFD")})
		}
	}
	r.ContentType, r.BodySize, r.BodyCut = optional(a.Header.Get("Content-Type")), new(len(a.Body)), &a.Cut
	if text, ok := textOf(a); ok {
		r.Body = &text
	}
	known := ""
	switch {
	case a.Status == http.StatusUnauthorized && protected:
		known = t.RefusalBody
	case a.Status == http.StatusTooManyRequests:
		known = t.ThrottleBody
	}
	if known == "" {
		return
	}
	r.AnsweredBy = new(TestResultAnsweredByOther)
	if strings.TrimSpace(string(a.Body)) == known || a.Status == http.StatusTooManyRequests && t.Throttles(a.Body) {
		r.AnsweredBy = new(TestResultAnsweredByGateway)
	}
}

func headerNames(h http.Header) func(func(string) bool) {
	return func(yield func(string) bool) {
		for name := range h {
			if !yield(name) {
				return
			}
		}
	}
}

// textOf returns the body if it is text: what its type says, and in any case only
// what can be read as UTF-8.
func textOf(a probe.Answer) (string, bool) {
	body := a.Body
	if a.Cut {
		// The cut may fall inside a character.
		for i := 0; i < utf8.UTFMax && len(body) > 0 && !utf8.Valid(body[max(0, len(body)-utf8.UTFMax):]); i++ {
			body = body[:len(body)-1]
		}
	}
	if !utf8.Valid(body) || slices.Contains(body, 0) {
		return "", false
	}
	if kind, _, err := mime.ParseMediaType(a.Header.Get("Content-Type")); err == nil {
		for _, binary := range []string{"image/", "audio/", "video/", "font/"} {
			if strings.HasPrefix(kind, binary) && kind != "image/svg+xml" {
				return "", false
			}
		}
		if kind == "application/octet-stream" || kind == "application/pdf" || kind == "application/zip" {
			return "", false
		}
	}
	return string(body), true
}
