// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/getkin/kin-openapi/openapi3filter"
	middleware "github.com/oapi-codegen/nethttp-middleware"

	"github.com/mattia33011/varcogateway/internal/history"
	"github.com/mattia33011/varcogateway/internal/live"
	"github.com/mattia33011/varcogateway/internal/permissions"
	"github.com/mattia33011/varcogateway/internal/recording"
	"github.com/mattia33011/varcogateway/internal/updates"
)

// BasePath is where the operations of the contract are served.
const BasePath = "/api/v1"

// maxBodyBytes bounds request bodies, which validation reads into memory.
const maxBodyBytes = 1 << 20

// Options configures the API handler.
type Options struct {
	Logger *slog.Logger
	// Authenticate tells whose session a request carries. When nil every request
	// is refused.
	Authenticate Authenticator
	// Permissions checks what that person may do. When nil nothing is allowed.
	Permissions *permissions.Checker
	// History records every change before it runs. When nil every change is
	// refused.
	History *history.Store
	// Cluster reads the resources of the cluster, and writes them within a
	// recorded change: the operations have no other way to write. When nil the
	// operations that need the cluster find it unavailable.
	Cluster *history.Client
	// Namespace is that of Varco, where its resources are.
	Namespace string
	// BackendNamespaces are those a backend may be in.
	BackendNamespaces []string
	// Gateways tells what is known about the configured Gateways. When nil
	// none is configured.
	Gateways Gateways
	// Controller tells what the controller knows. When nil no status of the
	// cluster is taken as current.
	Controller Controller
	// MaxPendingRequests is how many access requests a person may have pending
	// at once. Zero or less means the default of the configuration.
	MaxPendingRequests int
	// DefaultKeyLimit is the Key limit of a Consumer that sets none. Zero or
	// less means the default of the configuration.
	DefaultKeyLimit int
	// KeyMaxLifetimeDays is the longest life of a Key. Zero means no maximum.
	KeyMaxLifetimeDays int
	// Environments are the names of the environments, in the order of promotion.
	Environments []string
	// Version is that of Varco.
	Version string
	// Updates knows of a newer version. Nil when nobody looks for one.
	Updates *updates.Checker
	// Sender sends the test requests. When nil none can be sent.
	Sender Sender
	// Traffic reads the traffic of an API. When nil none is configured.
	Traffic TrafficReader
	// Live tells what changes. When nil nothing is ever told.
	Live *live.Hub
	// Recordings records the calls of APIs; nil when that is off.
	Recordings *recording.Keeper
	// Locks are those that the replicas share. When nil there is one replica.
	Locks Locks
	// Now is the clock, that of the machine when nil.
	Now func() time.Time
}

// NewHandler serves the contract below BasePath. Requests are validated against
// the embedded specification and every error is a problem document.
func NewHandler(o Options) (http.Handler, error) {
	return newHandler(o, newOperations(o))
}

// newHandler serves the given operations as NewHandler serves those of Varco.
// The inner middlewares run closest to the operation.
func newHandler(o Options, served StrictServerInterface, inner ...StrictMiddlewareFunc) (http.Handler, error) {
	spec, err := GetSpec()
	if err != nil {
		return nil, fmt.Errorf("load embedded specification: %w", err)
	}
	respond := responder{logger: o.Logger}

	access := gate{logger: o.Logger, authenticate: o.Authenticate, permissions: o.Permissions}

	// The last runs first: only what has been admitted is recorded.
	middlewares := append(inner, recordChanges(o.History), requireAdmission)
	strict := NewStrictHandlerWithOptions(served, middlewares, StrictHTTPServerOptions{
		RequestErrorHandlerFunc:  respond.bindError,
		ResponseErrorHandlerFunc: respond.handlerError,
	})
	routes := HandlerWithOptions(strict, StdHTTPServerOptions{
		BaseURL:          BasePath,
		ErrorHandlerFunc: respond.bindError,
	})

	validate := middleware.OapiRequestValidatorWithOptions(spec, &middleware.Options{
		// The panel is reached through any host name: match paths only.
		DoNotValidateServers: true,
		Prefix:               BasePath,
		Options: openapi3filter.Options{
			// Runs before the request is validated, so that who is not allowed
			// learns nothing else.
			AuthenticationFunc: access.check,
			MultiError:         true,
			// Otherwise a missing required property with a default would pass.
			SkipSettingDefaults: true,
		},
		ErrorHandlerWithOpts: respond.validationError,
	})
	return onlyBelow(BasePath, limitBody(withAdmission(finishChanges(validate(routes))))), nil
}

type rawBodyKey struct{}

// rawBody is the body of the request as it was sent.
func rawBody(ctx context.Context) []byte {
	data, _ := ctx.Value(rawBodyKey{}).([]byte)
	return data
}

// onlyBelow answers not found for paths outside base, which the validator would
// otherwise match without their prefix.
func onlyBelow(base string, next http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.Handle(base+"/", next)
	notFound := func(w http.ResponseWriter, _ *http.Request) { writeNotFound(w) }
	mux.HandleFunc(base, notFound) // or the mux would redirect to base + "/"
	mux.HandleFunc("/", notFound)
	return mux
}

// limitBody refuses large bodies before anything else reads them: the validator
// would report a truncated body as a missing session.
func limitBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
		var tooLarge *http.MaxBytesError
		switch {
		case errors.As(err, &tooLarge):
			WriteProblem(w, NewProblem(http.StatusRequestEntityTooLarge, ProblemCodeValidationFailed,
				"The request body is too large."))
			return
		case err != nil:
			WriteProblem(w, NewProblem(http.StatusUnprocessableEntity, ProblemCodeValidationFailed,
				"The request body could not be read."))
			return
		}
		if len(data) == 0 {
			r.Body = http.NoBody
		} else {
			r.Body = io.NopCloser(bytes.NewReader(data))
		}
		// Kept for what must tell `null` from absent, which the decoded body cannot.
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), rawBodyKey{}, data)))
	})
}

func writeNotFound(w http.ResponseWriter) {
	WriteProblem(w, NewProblem(http.StatusNotFound, ProblemCodeNotFound, "There is no such operation."))
}

// errDatabaseUnavailable marks a read of the database that failed.
var errDatabaseUnavailable = errors.New("the database cannot be read")

var errNotImplemented = errors.New("operation not implemented")

// responder turns the errors of the layers below into problem documents.
type responder struct {
	logger *slog.Logger
}

// bindError handles requests that the generated code cannot decode.
func (r responder) bindError(w http.ResponseWriter, req *http.Request, err error) {
	r.logger.DebugContext(req.Context(), "request not decoded", "error", err)
	WriteProblem(w, NewProblem(http.StatusUnprocessableEntity, ProblemCodeValidationFailed,
		"The request could not be decoded."))
}

// handlerError handles the errors returned by the operations.
func (r responder) handlerError(w http.ResponseWriter, req *http.Request, err error) {
	switch {
	case errors.Is(err, errNotAdmitted):
		r.logger.ErrorContext(req.Context(), "operation reached without a permission check",
			"method", req.Method, "path", req.URL.Path)
		writeForbidden(w)
		return
	case errors.Is(err, errClusterUnavailable):
		logUnchecked(req.Context(), r.logger, err, "method", req.Method, "path", req.URL.Path)
		writeClusterUnavailable(w)
		return
	case errors.Is(err, errClusterFailed):
		logClusterFailure(req.Context(), r.logger, err, "method", req.Method, "path", req.URL.Path)
		writeClusterUnavailable(w)
		return
	case errors.Is(err, errDatabaseUnavailable):
		r.logger.ErrorContext(req.Context(), "history not read",
			"method", req.Method, "path", req.URL.Path, "error", err)
		writeDatabaseUnavailable(w)
		return
	case errors.Is(err, errNotLocked):
		r.logger.ErrorContext(req.Context(), "change refused: it cannot be kept apart from others",
			"method", req.Method, "path", req.URL.Path, "error", err)
		writeDatabaseUnavailable(w)
		return
	case errors.Is(err, errNotRecorded), errors.Is(err, history.ErrNotRecorded):
		r.logger.ErrorContext(req.Context(), "change refused: it cannot be recorded in the history",
			"method", req.Method, "path", req.URL.Path, "error", err)
		writeDatabaseUnavailable(w)
		return
	}
	var refused *refusal
	if errors.As(err, &refused) {
		if refused.cause != nil {
			r.logger.WarnContext(req.Context(), "request refused by the cluster",
				"method", req.Method, "path", req.URL.Path, "error", refused.cause)
		}
		WriteProblem(w, refused.problem)
		return
	}
	if errors.Is(err, errNotImplemented) {
		WriteProblem(w, NewProblem(http.StatusNotImplemented, ProblemCodeInternal,
			"This operation is not implemented yet."))
		return
	}
	r.logger.ErrorContext(req.Context(), "operation failed",
		"method", req.Method, "path", req.URL.Path, "error", err)
	WriteProblem(w, NewProblem(http.StatusInternalServerError, ProblemCodeInternal, ""))
}
