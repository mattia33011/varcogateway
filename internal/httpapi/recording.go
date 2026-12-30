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
	shown, err := o.recordingOf(ctx, api)
	if err != nil {
		return nil, err
	}
	return GetRecording200JSONResponse{
		Body: shown, Headers: GetRecording200ResponseHeaders{CacheControl: new("no-store")},
	}, nil
}

func (o operations) recordingOf(ctx context.Context, api *v1alpha1.Api) (Recording, error) {
	out := Recording{State: RecordingStateNone, Calls: []RecordedCall{}}
	var g gateways.Gateway
	configured := false
	if api.Spec.Deployed != nil {
		if g, configured = o.chosenGateway(*api.Spec.Deployed); g.Capabilities.RecordingCanStall {
			out.CanStall = new(true)
		}
	}
	view, ok, err := o.recordings.View(ctx, api.UID)
	if errors.Is(err, recording.ErrAway) {
		out.State = RecordingStateUnavailable
	} else if err != nil {
		return out, err
	}
	if ok {
		out.State = RecordingStateEnded
		if view.Active {
			out.State = RecordingStateRecording
		}
		if view.Why != "" {
			out.EndedBecause = new(RecordingEndedBecause(view.Why))
		}
		out.StartedBy, out.StartedAt, out.EndsAt, out.Total = &view.By, &view.Started, &view.Ends, view.Total
		for _, call := range view.Calls {
			out.Calls = append(out.Calls, toRecordedCall(call))
		}
		return out, nil
	}
	if api.Spec.Deployed == nil {
		return out, nil
	}
	switch err := o.recordings.Supported(g); {
	case !configured, errors.Is(err, recording.ErrUnsupported):
		out.State = RecordingStateUnsupported
	case err != nil:
		out.State = RecordingStateDisabled
	}
	return out, nil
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
	err = o.recordings.Start(ctx, recording.API{
		UID: api.UID, ListenerSet: controller.ListenerSetName(g.Namespace, g.Name, string(api.Spec.Deployed.Address.Host)),
		// Both names: an API that moves answers on either.
		Routes: []string{controller.RouteName(api.Name), controller.SpareRouteName(api.Name)},
	}, g, admissionFrom(ctx).who.User)
	if err != nil {
		return nil, recordingRefusal(err, g)
	}
	shown, err := o.recordingOf(ctx, api)
	if err != nil {
		return nil, err
	}
	return StartRecording200JSONResponse{
		Body: shown, Headers: StartRecording200ResponseHeaders{CacheControl: new("no-store")},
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
		detail = fmt.Sprintf("Varco may not write what makes the Gateway %s send the calls: its permissions come from recording.enabled of the chart.", g.Name)
	case errors.As(err, &rival):
		detail = fmt.Sprintf("The policy %s is in the way: the Gateway applies only one of its kind here. Varco leaves it as it is.", rival.Name)
	case errors.Is(err, recording.ErrAway):
		detail = "The recorder of Varco does not answer. Try again in a while; its log and that of Varco say more."
	case errors.Is(err, recording.ErrNotSecure):
		detail = "What encrypts the copies of the calls is not in place yet. Try again in a while; the log of Varco says more."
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
	o.recordings.Stop(ctx, api.UID)
	return StopRecording204Response{}, nil
}

// GetRecordedCall shows one call with its headers and bodies.
func (o operations) GetRecordedCall(ctx context.Context, request GetRecordedCallRequestObject) (GetRecordedCallResponseObject, error) {
	api, err := o.recordedAPI(ctx, request.ApiName)
	if err != nil {
		return nil, err
	}
	call, ok, err := o.recordings.Call(ctx, api.UID, request.CallId)
	if errors.Is(err, recording.ErrAway) {
		return nil, refuse(http.StatusConflict, ProblemCodeRecordingRefused, "The recorder of Varco does not answer.")
	}
	if err != nil {
		return nil, err
	}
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
	if m.Unseen {
		out.Unseen = &m.Unseen
	}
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
