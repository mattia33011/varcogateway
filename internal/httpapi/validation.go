// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	middleware "github.com/oapi-codegen/nethttp-middleware"

	"github.com/mattia33011/varcogateway/internal/permissions"
)

// ErrSessionsUnavailable is returned by an Authenticator that cannot tell
// whether a session is valid. The answer is then not a missing session.
var ErrSessionsUnavailable = errors.New("sessions cannot be checked")

// validationError answers requests refused by the specification validator.
func (r responder) validationError(_ context.Context, err error, w http.ResponseWriter, req *http.Request, o middleware.ErrorHandlerOpts) {
	var security *openapi3filter.SecurityRequirementsError
	switch {
	case o.MatchedRoute == nil:
		writeNotFound(w)
	case errors.As(err, &security):
		switch {
		case failedWith(security, ErrSessionsUnavailable):
			writeDatabaseUnavailable(w)
		case failedWith(security, permissions.ErrDenied):
			writeForbidden(w)
		case failedWith(security, errClusterUnavailable):
			writeClusterUnavailable(w)
		default:
			WriteProblem(w, NewProblem(http.StatusUnauthorized, ProblemCodeUnauthenticated, "A session is required."))
		}
	case o.StatusCode >= http.StatusInternalServerError:
		r.handlerError(w, req, err)
	default:
		// The contract answers invalid data with 422.
		WriteProblem(w, NewProblem(http.StatusUnprocessableEntity, ProblemCodeValidationFailed,
			"The request does not satisfy the API contract.", fieldErrors("", err)...))
	}
}

// failedWith looks inside the error of the validator, which does not unwrap to
// the errors of the authentication.
func failedWith(e *openapi3filter.SecurityRequirementsError, target error) bool {
	return slices.ContainsFunc(e.Errors, func(err error) bool {
		return errors.Is(err, target)
	})
}

// fieldErrors flattens the error tree of the validator. Only the reasons are
// reported: the full messages repeat schemas and submitted values.
func fieldErrors(field string, err error) []FieldError {
	switch e := err.(type) { //nolint:errorlint // the tree is walked one level at a time
	case openapi3.MultiError:
		var out []FieldError
		for _, child := range e {
			out = append(out, fieldErrors(field, child)...)
		}
		return out
	case *openapi3filter.RequestError:
		name := "body"
		if e.Parameter != nil {
			name = e.Parameter.Name
		}
		if e.Err == nil {
			return []FieldError{newFieldError(name, e.Reason)}
		}
		return fieldErrors(name, e.Err)
	case *openapi3.SchemaError:
		return []FieldError{newFieldError(join(field, e.JSONPointer()), e.Reason)}
	case *openapi3filter.ParseError:
		root := e.RootCause()
		message := e.Reason
		if message == "" && root != nil {
			message = root.Error()
		}
		return []FieldError{newFieldError(field, message)}
	}
	return []FieldError{newFieldError(field, err.Error())}
}

// join builds the path of a value, such as `draft.address.pathPrefix`. The
// pointer is relative to the parameter or to the body.
func join(field string, pointer []string) string {
	if len(pointer) == 0 {
		return field
	}
	if field != "body" {
		pointer = slices.Insert(pointer, 0, field)
	}
	return strings.Join(pointer, ".")
}

func newFieldError(field, message string) FieldError {
	message, _, _ = strings.Cut(message, "\n")
	if message == "" {
		message = "invalid value"
	}
	return FieldError{Field: field, Message: message}
}
