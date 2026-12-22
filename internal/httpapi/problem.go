// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"encoding/json"
	"net/http"
)

// FieldError locates a problem inside a request.
type FieldError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

// NewProblem builds a problem with the given HTTP status, stable code and text.
// The title defaults to the text of the status.
func NewProblem(status int, code ProblemCode, detail string, errs ...FieldError) Problem {
	p := Problem{Status: status, Code: code, Title: http.StatusText(status)}
	if detail != "" {
		p.Detail = &detail
	}
	if len(errs) > 0 {
		// The generated type declares the items as an anonymous struct.
		list := make([]struct {
			Field   string `json:"field"`
			Message string `json:"message"`
		}, len(errs))
		for i, e := range errs {
			list[i].Field, list[i].Message = e.Field, e.Message
		}
		p.Errors = &list
	}
	return p
}

// WriteProblem answers a request with a problem document.
func WriteProblem(w http.ResponseWriter, p Problem) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(p.Status)
	// The status is already sent: a failed write only means the client is gone.
	_ = json.NewEncoder(w).Encode(p)
}

func writeDatabaseUnavailable(w http.ResponseWriter) {
	WriteProblem(w, NewProblem(http.StatusServiceUnavailable, ProblemCodeDatabaseUnavailable,
		"The database is unavailable."))
}
