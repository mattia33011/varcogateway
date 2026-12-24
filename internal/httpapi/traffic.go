// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"context"
	"errors"
	"math"
	"net/http"

	"github.com/mattia33011/varcogateway/internal/controller"
	"github.com/mattia33011/varcogateway/internal/traffic"
)

// TrafficReader reads the traffic of an API, as traffic.Reader does.
type TrafficReader interface {
	Read(ctx context.Context, t traffic.Target, p traffic.Period) (traffic.Traffic, error)
}

var trafficPeriods = map[TrafficPeriod]traffic.Period{N1h: traffic.Hour, N24h: traffic.Day, N7d: traffic.Week}

// GetApiTraffic tells what a deployed API was asked. Why there are no figures is
// an answer, not an error: Prometheus is optional.
func (o operations) GetApiTraffic(ctx context.Context, request GetApiTrafficRequestObject) (GetApiTrafficResponseObject, error) {
	cluster, err := o.reader()
	if err != nil {
		return nil, err
	}
	api, err := o.readAPI(ctx, cluster, request.ApiName)
	if err != nil {
		return nil, err
	}
	if api.Spec.Deployed == nil {
		return nil, refuse(http.StatusConflict, ProblemCodeNotDeployed, "The API is not deployed.")
	}
	period := N24h
	if request.Params.Period != nil {
		period = *request.Params.Period
	}
	length, ok := trafficPeriods[period]
	if !ok {
		return nil, refuse(http.StatusUnprocessableEntity, ProblemCodeValidationFailed, "The period is not valid.",
			FieldError{Field: "period", Message: "Must be 1h, 24h or 7d."})
	}
	out := Traffic{Period: period}
	g, configured := o.chosenGateway(*api.Spec.Deployed)
	switch {
	case !configured || g.Capabilities.Traffic == nil:
		out.State = TrafficStateUnsupported
		return GetApiTraffic200JSONResponse(out), nil
	case o.traffic == nil:
		out.State = TrafficStateNotConfigured
		return GetApiTraffic200JSONResponse(out), nil
	}
	found, err := o.traffic.Read(ctx, traffic.Target{
		Metrics: g.Capabilities.Traffic, Namespace: o.namespace,
		// Both names: an API that moved had its traffic on either.
		Routes:           []string{controller.RouteName(api.Name), controller.SpareRouteName(api.Name)},
		GatewayNamespace: g.Namespace, GatewayName: g.Name,
	}, length)
	switch {
	case errors.Is(err, traffic.ErrNoRequests):
		out.State = TrafficStateNoRequests
	case errors.Is(err, traffic.ErrNoMetrics):
		out.State = TrafficStateNoMetrics
	case err != nil:
		o.logger.WarnContext(ctx, "traffic not read", "api", api.Name, "error", err)
		out.State = TrafficStateUnreachable
	default:
		out.State = TrafficStateOk
		out.Figures = &TrafficFigures{
			Requests: rounded(found.Requests), BackendErrors: rounded(found.BackendErrors),
			RefusedNoKey: rounded(found.RefusedNoKey), RefusedRateLimit: rounded(found.RefusedRateLimit),
			LatencyP50Ms: milliseconds(found.P50), LatencyP95Ms: milliseconds(found.P95),
		}
		points := make([]TrafficPoint, len(found.Points))
		for i, p := range found.Points {
			points[i] = TrafficPoint{Time: p.Time, Requests: p.Requests, BackendErrors: p.BackendErrors}
		}
		out.Points = &points
	}
	return GetApiTraffic200JSONResponse(out), nil
}

func rounded(v float64) int { return int(math.Round(v)) }

// milliseconds is nil for a latency that is not known.
func milliseconds(seconds float64) *float64 {
	if math.IsNaN(seconds) || math.IsInf(seconds, 0) {
		return nil
	}
	return new(math.Round(seconds*1e4) / 10)
}
