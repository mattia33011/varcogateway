// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"errors"
	"net/http"
	"testing"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/gateways"
	"github.com/mattia33011/varcogateway/internal/recording"
)

func TestARecordingThatIsOff(t *testing.T) {
	p := newPanel(t)
	p.api("orders", v1alpha1.ApiSpec{})
	var got Recording
	p.call("GET", "/apis/orders/recording", "", http.StatusOK, &got)
	if got.State != RecordingStateNone || got.Calls == nil {
		t.Errorf("not deployed: %+v", got)
	}
	p.refused("POST", "/apis/orders/recording", "", http.StatusConflict, ProblemCodeNotDeployed)
	p.refused("GET", "/apis/nothing/recording", "", http.StatusNotFound, ProblemCodeNotFound)
	p.refused("GET", "/apis/orders/recording/calls/1", "", http.StatusNotFound, ProblemCodeNotFound)
	p.call("DELETE", "/apis/orders/recording", "", http.StatusNoContent, nil)

	p.api("live", v1alpha1.ApiSpec{Deployed: p.exposure("/live", v1alpha1.ProtectionPublic)})
	p.call("GET", "/apis/live/recording", "", http.StatusOK, &got)
	if got.State != RecordingStateUnsupported {
		t.Errorf("deployed on a Gateway that cannot: %+v", got)
	}
	p.refused("POST", "/apis/live/recording", "", http.StatusConflict, ProblemCodeRecordingRefused)
}

func TestWhyARecordingIsRefused(t *testing.T) {
	g := gateways.Gateway{Namespace: "infra", Name: "public"}
	seen := map[string]bool{}
	for _, err := range []error{
		recording.ErrDisabled, recording.ErrUnsupported, recording.ErrTooMany, recording.ErrForbidden, recording.ErrAway, recording.ErrNotSecure,
		&recording.RivalError{Name: "infra/logs"},
	} {
		var r *refusal
		if !errors.As(recordingRefusal(err, g), &r) || r.problem.Code != ProblemCodeRecordingRefused || r.problem.Detail == nil {
			t.Fatalf("%v: %+v", err, r)
		}
		if seen[*r.problem.Detail] {
			t.Errorf("%v says the same as another: %s", err, *r.problem.Detail)
		}
		seen[*r.problem.Detail] = true
	}
	if !errors.Is(recordingRefusal(errors.New("away"), g), errClusterFailed) {
		t.Error("a cluster that fails is not a refusal")
	}
}
