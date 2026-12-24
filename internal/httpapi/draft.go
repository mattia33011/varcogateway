// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/gateways"
)

// The format rules of the Api resource (api/v1alpha1), which are stricter than
// the schemas of the contract. A value they refuse, and an empty string, are
// reported on their field before anything is written; a test compares them with
// what the API server accepts.
var (
	labelPattern    = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)
	resourcePattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*$`)
	hostPattern     = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)
	originPattern   = regexp.MustCompile(`^(\*|https?://[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*(:[0-9]{1,5})?)$`)
	headerPattern   = regexp.MustCompile("^[A-Za-z0-9!#$%&'*+.^_|~-]+$")
	pathPattern     = regexp.MustCompile(`^/([-A-Za-z0-9/._~!$&'()*+,;=:@]|%[0-9a-fA-F]{2})*$`)
)

const (
	maxLabel    = 63
	maxHostName = 253
	maxPath     = 1024
	maxPort     = 65535
	maxHeader   = 256
	// maxTimeout is the longest duration in seconds of an HTTPRoute.
	maxTimeout  = 99999
	maxRequests = math.MaxInt32
)

// fieldErrorList collects what keeps a draft from being saved.
type fieldErrorList []FieldError

func (l *fieldErrorList) add(field, format string, args ...any) {
	*l = append(*l, FieldError{Field: field, Message: fmt.Sprintf(format, args...)})
}

// text checks a string that is filled in, and tells whether it is valid.
func (l *fieldErrorList) text(field string, v *string, limit int, check func(string) string) bool {
	if v == nil {
		return false
	}
	var message string
	switch {
	case *v == "":
		message = "Leave it out instead of sending an empty value."
	case utf8.RuneCountInString(*v) > limit:
		message = fmt.Sprintf("Use at most %d characters.", limit)
	default:
		message = check(*v)
	}
	if message != "" {
		l.add(field, "%s", message)
	}
	return message == ""
}

// list checks texts that mean the same in any order: each one valid and there
// once, and * alone. The first that is not is reported.
func (l *fieldErrorList) list(field string, values []string, limit int, check func(string) string) {
	seen := map[string]bool{}
	for _, v := range values {
		switch {
		case !l.text(field, &v, limit, check):
			return
		case seen[v]:
			l.add(field, "%s is there twice.", v)
			return
		case v == "*" && len(values) > 1:
			l.add(field, "* allows all of them: use it alone.")
			return
		}
		seen[v] = true
	}
}

func (l *fieldErrorList) number(field string, v *int, highest int) {
	if v != nil && (*v < 1 || *v > highest) {
		l.add(field, "Enter a whole number from 1 to %d.", highest)
	}
}

func matching(pattern *regexp.Regexp, message string) func(string) string {
	return func(v string) string {
		if pattern.MatchString(v) {
			return ""
		}
		return message
	}
}

var (
	// What a Backend may decode before it looks at the segments.
	encodedDots    = regexp.MustCompile(`/([.]|%2[eE]){1,2}(/|$)`)
	encodedControl = regexp.MustCompile(`%([01][0-9a-fA-F]|7[fF]|5[cC])`)

	checkLabel = matching(labelPattern,
		"Use lowercase letters, digits and hyphens, starting and ending with a letter or digit.")
	checkResourceName = matching(resourcePattern, "This is not the name of a resource.")
	checkOrigin       = matching(originPattern,
		"Use an origin such as https://app.example.com, without a path, or * for every origin.")
	checkHeaderName = matching(headerPattern, "This is not the name of a header.")
	checkHostName   = matching(hostPattern, "Use an exact lowercase host name, without wildcard, scheme or port.")
)

func checkPathValue(v string) string {
	switch {
	case !strings.HasPrefix(v, "/"):
		return "Start with a slash."
	case !pathPattern.MatchString(v):
		return "Use only the characters of a URL path, without spaces, query or fragment."
	case strings.Contains(v, "//") || strings.Contains(v, "/./") || strings.Contains(v, "/../") ||
		strings.HasSuffix(v, "/.") || strings.HasSuffix(v, "/.."):
		return `Empty, "." and ".." segments are not allowed.`
	case strings.Contains(strings.ToLower(v), "%2f"):
		return "An encoded slash is not allowed."
	case encodedDots.MatchString(v):
		return `Encoded "." and ".." segments are not allowed.`
	case encodedControl.MatchString(v):
		return "An encoded backslash or control character is not allowed."
	}
	return ""
}

// checkDraft returns what keeps a draft from being saved, with the paths inside
// the body of the request. Completeness is not asked for: only what is filled
// in is judged, by its format and by what the configuration allows. What a
// Gateway cannot honour does not keep a draft from being saved: it blocks the
// deploy.
func (o operations) checkDraft(s ApiSpec) []FieldError {
	var l fieldErrorList
	o.checkAddress(&l, s.Address)
	o.checkBackend(&l, s.Backend)
	if r := s.RateLimit; r != nil {
		l.number("draft.rateLimit.requests", &r.Requests, maxRequests)
	}
	if c := s.Cors; c != nil {
		l.list("draft.cors.allowedOrigins", c.AllowedOrigins, maxHostName, checkOrigin)
		l.list("draft.cors.allowedMethods", converted[string](value(c.AllowedMethods)), maxHeader, func(string) string { return "" })
		l.list("draft.cors.allowedHeaders", value(c.AllowedHeaders), maxHeader, checkHeaderName)
	}
	l.text("draft.rewritePrefix", s.RewritePrefix, maxPath, checkPathValue)
	l.number("draft.timeoutSeconds", s.TimeoutSeconds, maxTimeout)
	return l
}

func (o operations) checkAddress(l *fieldErrorList, a *Address) {
	if a == nil {
		return
	}
	var chosen *gateways.Gateway
	if ref := a.Gateway; ref != nil {
		namespace := l.text("draft.address.gateway.namespace", &ref.Namespace, maxLabel, checkLabel)
		name := l.text("draft.address.gateway.name", &ref.Name, maxHostName, checkResourceName)
		if namespace && name {
			if g, ok := o.gateways.Get(ref.Namespace, ref.Name); ok {
				chosen = &g
			} else {
				l.add("draft.address.gateway", "This Gateway is not in the configuration of Varco.")
			}
		}
	}
	if l.text("draft.address.host", a.Host, maxHostName, checkHostName) {
		switch {
		case chosen != nil && !allows(*chosen, *a.Host):
			l.add("draft.address.host", "This host is not allowed on the Gateway.")
		case a.Gateway == nil && !slices.ContainsFunc(o.gateways.List(), func(g gateways.Gateway) bool {
			return allows(g, *a.Host)
		}):
			l.add("draft.address.host", "This host is not allowed on any Gateway.")
		}
	}
	l.text("draft.address.pathPrefix", a.PathPrefix, maxPath, checkPathValue)
}

func (o operations) checkBackend(l *fieldErrorList, b *Backend) {
	if b == nil {
		return
	}
	if s := b.Service; s != nil {
		// Only the object matching the type is used: the other one has to have
		// a valid format, as the resource asks, but no permission.
		if l.text("draft.backend.service.namespace", s.Namespace, maxLabel, checkLabel) &&
			b.Type == Service && !slices.Contains(o.backendNamespaces, *s.Namespace) {
			l.add("draft.backend.service.namespace", "Backends in this namespace are not allowed.")
		}
		l.text("draft.backend.service.name", s.Name, maxLabel, checkLabel)
		l.number("draft.backend.service.port", s.Port, maxPort)
	}
	if e := b.External; e != nil {
		// Only the object that is used is held to the rule that keeps the proxy off
		// itself: the other one only has to have a valid format.
		check := checkHostName
		if b.Type == External {
			check = func(v string) string {
				if message := checkHostName(v); message != "" {
					return message
				}
				return v1alpha1.ExternalHostRefusal(v)
			}
		}
		l.text("draft.backend.external.host", e.Host, maxHostName, check)
		l.number("draft.backend.external.port", e.Port, maxPort)
	}
}
