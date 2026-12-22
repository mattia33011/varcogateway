// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/mattia33011/varcogateway/internal/httpapi"
)

// originOf is the origin of an address as browsers send it: lower case and
// without the default port. It is empty for an address that has none.
func originOf(address string) string {
	u, err := url.Parse(address)
	if err != nil || u.Scheme == "" || u.Hostname() == "" {
		return ""
	}
	scheme, host, port := strings.ToLower(u.Scheme), strings.ToLower(u.Hostname()), u.Port()
	if port == "" || scheme == "http" && port == "80" || scheme == "https" && port == "443" {
		if strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
		return scheme + "://" + host
	}
	return scheme + "://" + net.JoinHostPort(host, port)
}

// sameOrigin lets a request that may change something through only when it comes
// from the panel at its public address: its Origin header must be exactly that
// one. Every method counts, but those that only read.
func sameOrigin(logger *slog.Logger, origin string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
		default:
			sent := r.Header.Values("Origin")
			if origin == "" || len(sent) != 1 || sent[0] != origin {
				logger.WarnContext(r.Context(), "request from another origin refused",
					"method", r.Method, "path", r.URL.Path, "origin", sent, "expected", origin)
				httpapi.WriteProblem(w, httpapi.NewProblem(http.StatusForbidden, httpapi.ProblemCodeOriginRejected,
					"Changes are only accepted from the public address of the panel."))
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
