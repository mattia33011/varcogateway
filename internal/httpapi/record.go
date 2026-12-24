// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/mattia33011/varcogateway/internal/history"
)

var (
	errNotRecorded      = errors.New("the change cannot be recorded")
	errUndeclaredChange = errors.New("operation changes something but declares nothing to record")
)

// recordedChanges declares, for every operation of the contract that changes
// something, what the history records of it. One that is not listed here is
// refused to everybody. Only names are taken from the requests.
var recordedChanges = map[string]func(request any) ([]history.Event, bool){
	"createApi": records(func(r CreateApiRequestObject) []history.Event {
		return []history.Event{{Action: history.APICreate, Name: r.Body.Name}}
	}),
	"duplicateApi": records(func(r DuplicateApiRequestObject) []history.Event {
		return []history.Event{{Action: history.APIDuplicate, Name: r.Body.Name, Related: r.ApiName}}
	}),
	"promoteApi": records(func(r PromoteApiRequestObject) []history.Event {
		return []history.Event{{Action: history.APIPromote, Name: r.Body.Name, Related: r.ApiName}}
	}),
	// The method is one of those of the contract: nothing else of the request is
	// recorded.
	"sendTestRequest": records(func(r SendTestRequestRequestObject) []history.Event {
		return []history.Event{{Action: history.APITest, Name: r.ApiName, Method: string(r.Body.Method)}}
	}),
	"startRecording": records(func(r StartRecordingRequestObject) []history.Event {
		return []history.Event{{Action: history.APIStartRecording, Name: r.ApiName}}
	}),
	"stopRecording": records(func(r StopRecordingRequestObject) []history.Event {
		return []history.Event{{Action: history.APIStopRecording, Name: r.ApiName}}
	}),
	"saveDraft": records(func(r SaveDraftRequestObject) []history.Event {
		return []history.Event{{Action: history.APISaveDraft, Name: r.ApiName}}
	}),
	"deployApi": records(func(r DeployApiRequestObject) []history.Event {
		return []history.Event{{Action: history.APIDeploy, Name: r.ApiName}}
	}),
	"withdrawApi": records(func(r WithdrawApiRequestObject) []history.Event {
		return []history.Event{{Action: history.APIWithdraw, Name: r.ApiName}}
	}),
	"discardChanges": records(func(r DiscardChangesRequestObject) []history.Event {
		return []history.Event{{Action: history.APIDiscardChanges, Name: r.ApiName}}
	}),
	"deleteApi": records(func(r DeleteApiRequestObject) []history.Event {
		return []history.Event{{Action: history.APIDelete, Name: r.ApiName}}
	}),
	"grantAccess": records(func(r GrantAccessRequestObject) []history.Event {
		return []history.Event{{Action: history.AccessGrant, Name: r.ApiName, Related: r.ConsumerName}}
	}),
	"removeAccess": records(func(r RemoveAccessRequestObject) []history.Event {
		return []history.Event{{Action: history.AccessRemove, Name: r.ApiName, Related: r.ConsumerName}}
	}),
	// The contract has no action of its own for the three steps in one.
	"addKeyToApi": records(func(r AddKeyToApiRequestObject) []history.Event {
		return []history.Event{
			{Action: history.ConsumerCreate, Name: r.Body.Name},
			{Action: history.KeyCreate, Related: r.Body.Name},
			{Action: history.AccessGrant, Name: r.ApiName, Related: r.Body.Name},
		}
	}),
	"createConsumer": records(func(r CreateConsumerRequestObject) []history.Event {
		return []history.Event{{Action: history.ConsumerCreate, Name: r.Body.Name}}
	}),
	"updateConsumer": records(func(r UpdateConsumerRequestObject) []history.Event {
		return []history.Event{{Action: history.ConsumerUpdate, Name: r.ConsumerName}}
	}),
	// A request has no name until it is written.
	"createRequest": records(func(CreateRequestRequestObject) []history.Event {
		return []history.Event{{Action: history.RequestCreate}}
	}),
	"withdrawRequest": records(func(r WithdrawRequestRequestObject) []history.Event {
		return []history.Event{{Action: history.RequestWithdraw, Name: r.RequestId}}
	}),
	"approveRequest": records(func(r ApproveRequestRequestObject) []history.Event {
		return []history.Event{{Action: history.RequestApprove, Name: r.RequestId}}
	}),
	"rejectRequest": records(func(r RejectRequestRequestObject) []history.Event {
		return []history.Event{{Action: history.RequestReject, Name: r.RequestId}}
	}),
	"deleteConsumer": records(func(r DeleteConsumerRequestObject) []history.Event {
		return []history.Event{{Action: history.ConsumerDelete, Name: r.ConsumerName}}
	}),
	// The key has no name until it is written: history.Client gives it one.
	"createKey": records(func(r CreateKeyRequestObject) []history.Event {
		return []history.Event{{Action: history.KeyCreate, Related: r.ConsumerName}}
	}),
	"replaceKey": records(func(r ReplaceKeyRequestObject) []history.Event {
		events := []history.Event{
			{Action: history.KeyReplace, Name: r.KeyId, Related: r.ConsumerName},
			{Action: history.KeyCreate, Related: r.ConsumerName},
		}
		if r.Body.OldExpiresAt != nil {
			events = append(events, history.Event{Action: history.KeyChangeExpiry, Name: r.KeyId, Related: r.ConsumerName})
		}
		return events
	}),
	"updateKey": records(func(r UpdateKeyRequestObject) []history.Event {
		return []history.Event{{Action: history.KeyChangeExpiry, Name: r.KeyId, Related: r.ConsumerName}}
	}),
	"revokeKey": records(func(r RevokeKeyRequestObject) []history.Event {
		return []history.Event{{Action: history.KeyRevoke, Name: r.KeyId, Related: r.ConsumerName}}
	}),
}

// records adapts the description of one kind of request.
func records[R any](describe func(R) []history.Event) func(any) ([]history.Event, bool) {
	return func(request any) ([]history.Event, bool) {
		r, ok := request.(R)
		if !ok {
			return nil, false
		}
		return describe(r), true
	}
}

// recordChanges records every operation that changes something before it runs,
// and does not run it when that fails. The operation finds the change in its
// context.
func recordChanges(store *history.Store) StrictMiddlewareFunc {
	return func(next StrictHandlerFunc, operationID string) StrictHandlerFunc {
		describe := recordedChanges[contractName(operationID)]
		return func(ctx context.Context, w http.ResponseWriter, r *http.Request, request any) (any, error) {
			if r.Method == http.MethodGet || r.Method == http.MethodHead {
				return next(ctx, w, r, request)
			}
			a := admissionFrom(ctx)
			if describe == nil || a == nil {
				return nil, errUndeclaredChange
			}
			events, ok := describe(request)
			if !ok {
				return nil, errUndeclaredChange
			}
			change, err := store.Begin(ctx, a.who.User, events...)
			if err != nil {
				return nil, fmt.Errorf("%w: %w", errNotRecorded, err)
			}
			a.change = change
			return next(history.WithChange(ctx, change), w, r, request)
		}
	}
}

// statusWriter remembers the status that has been answered.
type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// finishChanges gives its outcome to the change of a request once it has been
// answered: success when the answer says so, failure otherwise, also after a
// panic.
func finishChanges(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		answer := &statusWriter{ResponseWriter: w}
		returned := false
		defer func() {
			a := admissionFrom(r.Context())
			if a == nil || a.change == nil {
				return
			}
			outcome := history.Failure
			// A status never set is sent as success.
			if returned && answer.status < http.StatusMultipleChoices {
				outcome = history.Success
			}
			a.change.Finish(r.Context(), outcome)
		}()
		next.ServeHTTP(answer, r)
		returned = true
	})
}
