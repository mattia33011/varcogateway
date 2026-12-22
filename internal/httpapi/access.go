// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/getkin/kin-openapi/openapi3filter"

	"github.com/mattia33011/varcogateway/internal/history"
	"github.com/mattia33011/varcogateway/internal/permissions"
	"github.com/mattia33011/varcogateway/internal/session"
)

// Authenticator returns whose valid session a request carries. It returns
// ErrSessionsUnavailable when it cannot tell.
type Authenticator func(*http.Request) (session.Identity, error)

var (
	errNoAuthentication   = errors.New("no authentication is configured")
	errClusterUnavailable = errors.New("the cluster cannot be asked")
	errNotAdmitted        = errors.New("request not admitted")
)

// admission records that the person behind a request may call an operation, and
// the change that the request makes, once recorded.
type admission struct {
	operation string
	who       session.Identity
	change    *history.Change
}

type admissionKey struct{}

// withAdmission gives every request an admission, empty until the gate fills it.
func withAdmission(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), admissionKey{}, &admission{})))
	})
}

func admissionFrom(ctx context.Context) *admission {
	a, _ := ctx.Value(admissionKey{}).(*admission)
	return a
}

// gate checks the session and the permissions of a request.
type gate struct {
	logger       *slog.Logger
	authenticate Authenticator
	permissions  *permissions.Checker
}

// check is the AuthenticationFunc of the validator: it runs for the session
// required by the contract, once the operation is known.
func (g gate) check(_ context.Context, input *openapi3filter.AuthenticationInput) error {
	if g.authenticate == nil {
		return errNoAuthentication
	}
	r := input.RequestValidationInput.Request
	ctx := r.Context()
	who, err := g.authenticate(r)
	if err != nil {
		return err
	}
	operation := contractName(input.RequestValidationInput.Route.Operation.OperationID)
	err = g.permissions.Authorize(ctx, who, operation)
	switch {
	case errors.Is(err, permissions.ErrDenied):
		g.logger.InfoContext(ctx, "request refused", "user", who.User, "operation", operation, "reason", err.Error())
		return err
	case err != nil:
		logUnchecked(ctx, g.logger, err, "operation", operation)
		return fmt.Errorf("%w: %w", errClusterUnavailable, err)
	}
	a := admissionFrom(ctx)
	if a == nil {
		return errNotAdmitted
	}
	*a = admission{operation: operation, who: who}
	return nil
}

// contractName gives back the identifier written in the contract: the embedded
// specification capitalises it, as the generated code does.
func contractName(operationID string) string {
	if operationID == "" {
		return ""
	}
	return strings.ToLower(operationID[:1]) + operationID[1:]
}

// requireAdmission refuses to run an operation whose permissions have not been
// checked, for example one that the contract declares without a session.
func requireAdmission(next StrictHandlerFunc, operationID string) StrictHandlerFunc {
	return func(ctx context.Context, w http.ResponseWriter, r *http.Request, request any) (any, error) {
		if a := admissionFrom(ctx); a == nil || a.operation != contractName(operationID) {
			return nil, errNotAdmitted
		}
		return next(ctx, w, r, request)
	}
}

// logUnchecked reports permissions that could not be checked. A request given up
// by who sent it, as a browser does when leaving a page, is not a fault.
func logUnchecked(request context.Context, logger *slog.Logger, err error, args ...any) {
	level := slog.LevelError
	if errors.Is(request.Err(), context.Canceled) {
		level = slog.LevelDebug
	}
	logger.Log(request, level, "permissions not checked", append(args, "error", err)...)
}

func writeForbidden(w http.ResponseWriter) {
	WriteProblem(w, NewProblem(http.StatusForbidden, ProblemCodeForbidden, "You do not have permission to do this."))
}

func writeClusterUnavailable(w http.ResponseWriter) {
	WriteProblem(w, NewProblem(http.StatusServiceUnavailable, ProblemCodeClusterUnavailable,
		"The cluster is unavailable."))
}
