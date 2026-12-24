// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/controller"
	"github.com/mattia33011/varcogateway/internal/gateways"
	"github.com/mattia33011/varcogateway/internal/recording"
)

// recordedAPI reads the API that a request about its recording names.
func (o operations) recordedAPI(ctx context.Context, name string) (*v1alpha1.Api, error) {
	cluster, err := o.reader()
	if err != nil {
		return nil, err
	}
	return o.readAPI(ctx, cluster, name)
}

// GetRecording shows the calls recorded of an API, without headers and bodies.
func (o operations) GetRecording(ctx context.Context, request GetRecordingRequestObject) (GetRecordingResponseObject, error) {
	api, err := o.recordedAPI(ctx, request.ApiName)
	if err != nil {
		return nil, err
	}
	return GetRecording200JSONResponse{
		Body: o.recordingOf(api), Headers: GetRecording200ResponseHeaders{CacheControl: new("no-store")},
	}, nil
}

func (o operations) recordingOf(api *v1alpha1.Api) Recording {
	out := Recording{State: RecordingStateNone, Calls: []RecordedCall{}}
	if view, ok := o.recorder.View(api.UID); ok {
		out.State = RecordingStateEnded
		if view.Active {
			out.State = RecordingStateRecording
		}
		out.StartedBy, out.StartedAt, out.EndsAt, out.Total = &view.By, &view.Started, &view.Ends, view.Total
		for _, call := range view.Calls {
			out.Calls = append(out.Calls, toRecordedCall(call))
		}
		return out
	}
	if api.Spec.Deployed == nil {
		return out
	}
	g, configured := o.chosenGateway(*api.Spec.Deployed)
	switch err := o.recorder.Supported(g); {
	case !configured, errors.Is(err, recording.ErrUnsupported):
		out.State = RecordingStateUnsupported
	case err != nil:
		out.State = RecordingStateDisabled
	}
	return out
}

// StartRecording records the calls of a deployed API from now on.
func (o operations) StartRecording(ctx context.Context, request StartRecordingRequestObject) (StartRecordingResponseObject, error) {
	api, err := o.recordedAPI(ctx, request.ApiName)
	if err != nil {
		return nil, err
	}
	if api.Spec.Deployed == nil {
		return nil, refuse(http.StatusConflict, ProblemCodeNotDeployed, "The API is not deployed: deploy it first.")
	}
	g, configured := o.chosenGateway(*api.Spec.Deployed)
	if !configured {
		return nil, refuse(http.StatusConflict, ProblemCodeRecordingRefused, "The Gateway is not in the configuration of Varco.")
	}
	err = o.recorder.Start(ctx, recording.API{
		Name: api.Name, UID: api.UID,
		// Both names: an API that moves answers on either.
		Routes: []string{controller.RouteName(api.Name), controller.SpareRouteName(api.Name)},
	}, g, admissionFrom(ctx).who.User)
	if err != nil {
		return nil, recordingRefusal(err, g)
	}
	return StartRecording200JSONResponse{
		Body: o.recordingOf(api), Headers: StartRecording200ResponseHeaders{CacheControl: new("no-store")},
	}, nil
}

func recordingRefusal(err error, g gateways.Gateway) error {
	var (
		rival  *recording.RivalError
		detail string
	)
	switch {
	case errors.Is(err, recording.ErrDisabled):
		detail = "Recording is turned off in the configuration of Varco."
	case errors.Is(err, recording.ErrUnsupported):
		detail = "The implementation of this Gateway cannot record calls."
	case errors.Is(err, recording.ErrTooMany):
		detail = "Too many APIs are being recorded: stop another recording first."
	case errors.Is(err, recording.ErrForbidden):
		detail = fmt.Sprintf("Varco may not write in the namespace %s of the Gateway: its permissions come from recording.enabled of the chart.", g.Namespace)
	case errors.As(err, &rival):
		detail = fmt.Sprintf("The policy %s already configures the access log of this Gateway, and only one can: Varco leaves it as it is.", rival.Name)
	default:
		return clusterFailure("start the recording", err)
	}
	return &refusal{problem: NewProblem(http.StatusConflict, ProblemCodeRecordingRefused, detail), cause: err}
}

// StopRecording ends the recording of an API before its time.
func (o operations) StopRecording(ctx context.Context, request StopRecordingRequestObject) (StopRecordingResponseObject, error) {
	api, err := o.recordedAPI(ctx, request.ApiName)
	if err != nil {
		return nil, err
	}
	o.recorder.Stop(ctx, api.UID)
	return StopRecording204Response{}, nil
}

// GetRecordedCall shows one call with its headers and bodies.
func (o operations) GetRecordedCall(ctx context.Context, request GetRecordedCallRequestObject) (GetRecordedCallResponseObject, error) {
	api, err := o.recordedAPI(ctx, request.ApiName)
	if err != nil {
		return nil, err
	}
	call, ok := o.recorder.Call(api.UID, request.CallId)
	if !ok {
		return nil, refuse(http.StatusNotFound, ProblemCodeNotFound, "This call is no longer kept.")
	}
	return GetRecordedCall200JSONResponse{
		Body: RecordedCallDetail{
			Call: toRecordedCall(call), Request: toRecordedMessage(call.Request), Response: toRecordedMessage(call.Response),
		},
		Headers: GetRecordedCall200ResponseHeaders{CacheControl: new("no-store")},
	}, nil
}

func toRecordedCall(c recording.Call) RecordedCall {
	out := RecordedCall{
		Id: c.ID, Time: c.Time, DurationMs: float32(c.Duration.Microseconds()) / 1000, Method: c.Method, Path: c.Path,
		Consumer: optional(c.Consumer), Error: optional(c.Error), BackendPath: optional(c.BackendPath),
	}
	if c.Status != 0 {
		out.Status = &c.Status
	}
	return out
}

func toRecordedMessage(m recording.Message) RecordedMessage {
	out := RecordedMessage{BodySize: m.Size, BodyCut: m.Cut}
	if m.Text {
		out.Body = &m.Body
	}
	// The generated type declares the items as an anonymous struct.
	out.Headers = make([]struct {
		Name  string  `json:"name"`
		Value *string `json:"value,omitempty"`
	}, len(m.Headers))
	for i, h := range m.Headers {
		out.Headers[i].Name = h.Name
		if !h.Hidden {
			out.Headers[i].Value = &h.Value
		}
	}
	return out
}
