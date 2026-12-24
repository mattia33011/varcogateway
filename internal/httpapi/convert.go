// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
)

// optional returns nil for a value that is not set.
func optional[T comparable](v T) *T {
	var zero T
	if v == zero {
		return nil
	}
	return &v
}

func value[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

// toExposure translates a draft of the contract that has passed checkDraft:
// nothing is lost or cut.
func toExposure(s ApiSpec) v1alpha1.Exposure {
	e := v1alpha1.Exposure{
		Protection:     v1alpha1.Protection(s.Protection),
		RewritePrefix:  v1alpha1.Path(value(s.RewritePrefix)),
		TimeoutSeconds: int32(value(s.TimeoutSeconds)), //nolint:gosec // checkDraft bounds it
	}
	if a := s.Address; a != nil {
		e.Address = &v1alpha1.Address{
			Host:       v1alpha1.Hostname(value(a.Host)),
			PathPrefix: v1alpha1.Path(value(a.PathPrefix)),
		}
		if g := a.Gateway; g != nil {
			e.Address.Gateway = &v1alpha1.GatewayRef{Namespace: v1alpha1.NamespaceName(g.Namespace), Name: g.Name}
		}
	}
	if b := s.Backend; b != nil {
		e.Backend = &v1alpha1.Backend{Type: v1alpha1.BackendType(b.Type)}
		if v := b.Service; v != nil {
			e.Backend.Service = &v1alpha1.ServiceBackend{
				Namespace: v1alpha1.NamespaceName(value(v.Namespace)),
				Name:      value(v.Name),
				Port:      v1alpha1.Port(value(v.Port)), //nolint:gosec // checkDraft bounds it
			}
		}
		if v := b.External; v != nil {
			e.Backend.External = &v1alpha1.ExternalBackend{
				Host: v1alpha1.Hostname(value(v.Host)),
				Port: v1alpha1.Port(value(v.Port)), //nolint:gosec // checkDraft bounds it
				TLS:  &v.Tls,
			}
		}
	}
	if l := s.RateLimit; l != nil {
		e.RateLimit = &v1alpha1.RateLimit{
			Requests: int32(l.Requests), //nolint:gosec // checkDraft bounds it
			Unit:     v1alpha1.RateLimitUnit(l.Unit),
		}
	}
	if c := s.Cors; c != nil {
		e.CORS = &v1alpha1.CORS{
			AllowedOrigins: converted[v1alpha1.CORSOrigin](c.AllowedOrigins),
			AllowedMethods: converted[v1alpha1.CORSMethod](value(c.AllowedMethods)),
			AllowedHeaders: converted[v1alpha1.CORSHeader](value(c.AllowedHeaders)),
		}
	}
	return e
}

// converted turns a list of one kind of text into another, nil when empty.
func converted[To, From ~string](list []From) []To {
	var out []To
	for _, v := range list {
		out = append(out, To(v))
	}
	return out
}

// protectionOf reads a protection: anything but an explicit choice to be public
// is protected.
func protectionOf(e v1alpha1.Exposure) Protection {
	if e.Protection == v1alpha1.ProtectionPublic {
		return Public
	}
	return Protected
}

func toAddress(a *v1alpha1.Address) *Address {
	if a == nil {
		return nil
	}
	out := &Address{Host: optional(string(a.Host)), PathPrefix: optional(string(a.PathPrefix))}
	if g := a.Gateway; g != nil {
		out.Gateway = &GatewayRef{Namespace: string(g.Namespace), Name: g.Name}
	}
	return out
}

func toSpec(e v1alpha1.Exposure) ApiSpec {
	// The generated types of a backend are anonymous structs: JSON, which both
	// sides describe alike, is the way between them.
	out := ApiSpec{
		Protection:    protectionOf(e),
		Address:       toAddress(e.Address),
		RewritePrefix: optional(string(e.RewritePrefix)),
	}
	if e.TimeoutSeconds != 0 {
		out.TimeoutSeconds = new(int(e.TimeoutSeconds))
	}
	if b := normalized(e).Backend; b != nil {
		out.Backend = &Backend{}
		// Neither can fail: strings, numbers and booleans on both sides.
		data, _ := json.Marshal(b)
		_ = json.Unmarshal(data, out.Backend)
	}
	if l := e.RateLimit; l != nil {
		out.RateLimit = &RateLimit{Requests: int(l.Requests), Unit: RateLimitUnit(l.Unit)}
	}
	if c := e.CORS; c != nil {
		out.Cors = &Cors{AllowedOrigins: converted[string](c.AllowedOrigins)}
		if len(c.AllowedMethods) > 0 {
			out.Cors.AllowedMethods = new(converted[CorsAllowedMethods](c.AllowedMethods))
		}
		if len(c.AllowedHeaders) > 0 {
			out.Cors.AllowedHeaders = new(converted[string](c.AllowedHeaders))
		}
	}
	return out
}

// normalized states what an exposure leaves to a default and drops what says
// nothing, so that two ways of writing the same compare as equal.
func normalized(e v1alpha1.Exposure) v1alpha1.Exposure {
	out := *e.DeepCopy()
	out.Protection = v1alpha1.Protection(protectionOf(e))
	if a := out.Address; a != nil && *a == (v1alpha1.Address{}) {
		out.Address = nil
	}
	if b := out.Backend; b != nil {
		if b.Service != nil && *b.Service == (v1alpha1.ServiceBackend{}) {
			b.Service = nil
		}
		if b.External != nil && b.External.TLS == nil {
			b.External.TLS = new(true)
		}
	}
	return out
}

// fingerprint depends on the settings of an exposure alone.
func fingerprint(e v1alpha1.Exposure) string {
	// Strings, numbers and booleans, in the order of the fields.
	data, _ := json.Marshal(normalized(e))
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:16])
}

func toReason(r v1alpha1.Reason) Reason {
	out := Reason{
		Code: ReasonCode(r.Code), Message: r.Message,
		Field: optional(r.Field), ReferenceGrantYaml: optional(r.ReferenceGrantYAML),
	}
	if len(r.Conditions) > 0 {
		conditions := make([]ClusterCondition, len(r.Conditions))
		for i, c := range r.Conditions {
			conditions[i] = ClusterCondition{
				Kind: c.Kind, Namespace: c.Namespace, Name: c.Name, Type: c.Type, Status: c.Status,
				Reason: optional(c.Reason), Message: optional(c.Message),
			}
		}
		out.Conditions = &conditions
	}
	return out
}

func toReasonPointer(r *v1alpha1.Reason) *Reason {
	if r == nil {
		return nil
	}
	return new(toReason(*r))
}

// toReasons returns a list, also without reasons.
func toReasons(reasons []v1alpha1.Reason) []Reason {
	out := make([]Reason, len(reasons))
	for i, r := range reasons {
		out[i] = toReason(r)
	}
	return out
}
