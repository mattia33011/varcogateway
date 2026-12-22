// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package v1alpha1_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
)

func newRequest(name string) *v1alpha1.AccessRequest {
	r := &v1alpha1.AccessRequest{Spec: v1alpha1.AccessRequestSpec{
		APIName: "payments", Application: "billing", Requester: "oidc:alice@example.com",
	}}
	r.Namespace, r.Name = namespace, name
	return r
}

func TestConsumerSpec(t *testing.T) {
	// Without a spec, as before.
	mustCreate(t.Context(), t, object(t, "Consumer", "no-spec", `{}`))
	mustCreate(t.Context(), t, object(t, "Consumer", "owned", `spec: {owner: "oidc:alice@example.com", maxKeys: 3}`))
	mustCreate(t.Context(), t, object(t, "Consumer", "owner-only", `spec: {owner: "oidc:alice@example.com"}`))
	mustCreate(t.Context(), t, object(t, "Consumer", "empty-spec", `spec: {}`))

	tests := map[string]struct{ body, want string }{
		"zero keys":      {`spec: {maxKeys: 0}`, "spec.maxKeys"},
		"negative keys":  {`spec: {maxKeys: -1}`, "spec.maxKeys"},
		"keys not a int": {`spec: {maxKeys: many}`, "spec.maxKeys"},
		"empty owner":    {`spec: {owner: ""}`, "spec.owner"},
		"long owner":     {fmt.Sprintf("spec: {owner: %q}", strings.Repeat("a", 1025)), "spec.owner"},
		"unknown field":  {`spec: {team: ops}`, "spec.team"},
	}
	i := 0
	for name, tt := range tests {
		i++
		t.Run(name, func(t *testing.T) {
			rejected(t, create(t.Context(), t, kube, object(t, "Consumer", fmt.Sprintf("rejected-%d", i), tt.body)), tt.want)
		})
	}
}

func TestConsumerSpecIsMutable(t *testing.T) {
	ctx := t.Context()
	c := &v1alpha1.Consumer{Spec: v1alpha1.ConsumerSpec{Owner: "oidc:alice@example.com"}}
	c.Namespace, c.Name = namespace, "mutable"
	mustCreate(ctx, t, c)
	maxKeys := int32(7)
	c.Spec = v1alpha1.ConsumerSpec{Owner: "oidc:bob@example.com", MaxKeys: &maxKeys}
	if err := kube.Update(ctx, c); err != nil {
		t.Fatalf("an Operator reassigns the owner: %v", err)
	}
}

func TestAccessRequestAccepted(t *testing.T) {
	mustCreate(t.Context(), t, newRequest("minimal"))

	full := newRequest("full")
	full.Spec.Application = v1alpha1.ConsumerName("0-" + strings.Repeat("a", 61))
	full.Spec.Reason = strings.Repeat("è", 500)
	mustCreate(t.Context(), t, full)

	decided := newRequest("decided")
	decided.Spec.Decision = &v1alpha1.Decision{
		Value: v1alpha1.DecisionApproved, DecidedBy: "oidc:bob@example.com", Reason: strings.Repeat("a", 500),
	}
	mustCreate(t.Context(), t, decided)

	// Varco asks for a generated name.
	generated := newRequest("")
	generated.Name, generated.GenerateName = "", "request-"
	mustCreate(t.Context(), t, generated)
	if generated.Name == "" {
		t.Error("no generated name")
	}
}

func TestAccessRequestRejected(t *testing.T) {
	spec := func(api, application, requester, more string) string {
		return fmt.Sprintf("spec: {apiName: %q, application: %q, requester: %q%s}", api, application, requester, more)
	}
	who := "oidc:alice@example.com"
	tests := map[string]struct{ body, want string }{
		"no spec":              {`{}`, "spec"},
		"no api":               {fmt.Sprintf("spec: {application: billing, requester: %q}", who), "spec.apiName"},
		"no application":       {fmt.Sprintf("spec: {apiName: payments, requester: %q}", who), "spec.application"},
		"no requester":         {`spec: {apiName: payments, application: billing}`, "spec.requester"},
		"empty requester":      {spec("payments", "billing", "", ""), "spec.requester"},
		"uppercase":            {spec("payments", "Billing", who, ""), "spec.application"},
		"underscore":           {spec("payments", "my_app", who, ""), "spec.application"},
		"dot":                  {spec("payments", "my.app", who, ""), "spec.application"},
		"leading dash":         {spec("payments", "-billing", who, ""), "spec.application"},
		"trailing dash":        {spec("payments", "billing-", who, ""), "spec.application"},
		"space":                {spec("payments", "my app", who, ""), "spec.application"},
		"empty application":    {spec("payments", "", who, ""), "spec.application"},
		"long application":     {spec("payments", strings.Repeat("a", 64), who, ""), "spec.application"},
		"api name":             {spec("Payments", "billing", who, ""), "spec.apiName"},
		"long api name":        {spec(strings.Repeat("a", 64), "billing", who, ""), "spec.apiName"},
		"long reason":          {spec("payments", "billing", who, ", reason: "+strings.Repeat("a", 501)), "spec.reason"},
		"invalid decision":     {spec("payments", "billing", who, ", decision: {value: maybe, decidedBy: bob}"), "spec.decision.value"},
		"decision no value":    {spec("payments", "billing", who, ", decision: {decidedBy: bob}"), "spec.decision.value"},
		"decision no author":   {spec("payments", "billing", who, ", decision: {value: approved}"), "spec.decision.decidedBy"},
		"long decision reason": {spec("payments", "billing", who, ", decision: {value: rejected, decidedBy: bob, reason: "+strings.Repeat("a", 501)+"}"), "spec.decision.reason"},
		"unknown field":        {spec("payments", "billing", who, ", owner: me"), "spec.owner"},
	}
	i := 0
	for name, tt := range tests {
		i++
		resource := fmt.Sprintf("rejected-%d", i)
		t.Run(name, func(t *testing.T) {
			rejected(t, create(t.Context(), t, kube, object(t, "AccessRequest", resource, tt.body)), tt.want)
		})
	}
}

func TestAccessRequestIsImmutable(t *testing.T) {
	ctx := t.Context()
	bare := newRequest("immutable-bare")
	mustCreate(ctx, t, bare)
	full := newRequest("immutable-full")
	full.Spec.Reason = "needed"
	mustCreate(ctx, t, full)

	changes := map[string]struct {
		request *v1alpha1.AccessRequest
		change  func(*v1alpha1.AccessRequestSpec)
		want    string
	}{
		"api":              {bare, func(s *v1alpha1.AccessRequestSpec) { s.APIName = "other" }, "the API of a request"},
		"application":      {bare, func(s *v1alpha1.AccessRequestSpec) { s.Application = "other" }, "the application of a request"},
		"requester":        {bare, func(s *v1alpha1.AccessRequestSpec) { s.Requester = "oidc:eve@example.com" }, "the requester of a request"},
		"added reason":     {bare, func(s *v1alpha1.AccessRequestSpec) { s.Reason = "new" }, "the reason of a request"},
		"changed reason":   {full, func(s *v1alpha1.AccessRequestSpec) { s.Reason = "new" }, "the reason of a request"},
		"removed reason":   {full, func(s *v1alpha1.AccessRequestSpec) { s.Reason = "" }, "the reason of a request"},
		"invalid decision": {bare, func(s *v1alpha1.AccessRequestSpec) { s.Decision = &v1alpha1.Decision{Value: "maybe", DecidedBy: "bob"} }, "spec.decision.value"},
	}
	for name, tt := range changes {
		t.Run(name, func(t *testing.T) {
			changed := tt.request.DeepCopy()
			tt.change(&changed.Spec)
			rejected(t, kube.Update(t.Context(), changed), tt.want)
		})
	}

	// The controller still has to manage metadata.
	bare.Labels = map[string]string{"app.kubernetes.io/managed-by": "varco"}
	bare.Finalizers = []string{v1alpha1.GroupVersion.Group + "/test"}
	if err := kube.Update(ctx, bare); err != nil {
		t.Fatal(err)
	}
	bare.Finalizers = nil
	if err := kube.Update(ctx, bare); err != nil {
		t.Fatal(err)
	}
}

func TestAccessRequestDecisionIsSetOnce(t *testing.T) {
	ctx := t.Context()
	r := newRequest("decide")
	mustCreate(ctx, t, r)

	decision := &v1alpha1.Decision{Value: v1alpha1.DecisionApproved, DecidedBy: "oidc:bob@example.com", Reason: "ok"}
	r.Spec.Decision = decision.DeepCopy()
	if err := kube.Update(ctx, r); err != nil {
		t.Fatalf("the first decision: %v", err)
	}

	// The same decision again changes nothing.
	if err := kube.Update(ctx, r); err != nil {
		t.Fatalf("the same decision: %v", err)
	}

	again := map[string]func(*v1alpha1.Decision){
		"another value":  func(d *v1alpha1.Decision) { d.Value = v1alpha1.DecisionRejected },
		"another author": func(d *v1alpha1.Decision) { d.DecidedBy = "oidc:eve@example.com" },
		"another reason": func(d *v1alpha1.Decision) { d.Reason = "no" },
		"removed reason": func(d *v1alpha1.Decision) { d.Reason = "" },
	}
	for name, change := range again {
		t.Run(name, func(t *testing.T) {
			changed := r.DeepCopy()
			change(changed.Spec.Decision)
			rejected(t, kube.Update(t.Context(), changed), "cannot be decided again")
		})
	}
	t.Run("removed", func(t *testing.T) {
		changed := r.DeepCopy()
		changed.Spec.Decision = nil
		rejected(t, kube.Update(t.Context(), changed), "cannot be decided again")
	})
}

func TestAccessRequestStatus(t *testing.T) {
	ctx := t.Context()
	r := newRequest("status")
	mustCreate(ctx, t, r)

	for _, state := range []v1alpha1.RequestState{
		v1alpha1.RequestStatePending, v1alpha1.RequestStateApproved, v1alpha1.RequestStateRejected, v1alpha1.RequestStateWithdrawn,
	} {
		r.Status = v1alpha1.AccessRequestStatus{
			State:        state,
			ConsumerName: "billing",
			DecidedAt:    &metav1.Time{Time: time.Now()},
			Reason: &v1alpha1.Reason{
				Code: v1alpha1.ReasonNameInUse, Message: "No deployed API.",
				Conditions: []v1alpha1.ClusterCondition{{Kind: "Api", Namespace: namespace, Name: "payments", Type: "Ready", Status: "False"}},
			},
		}
		if err := kube.Status().Update(ctx, r); err != nil {
			t.Fatalf("state %q: %v", state, err)
		}
	}

	// The status is a subresource: the spec is not written through it, and the
	// status is not written through the resource.
	r.Status.State = v1alpha1.RequestStateApproved
	r.Spec.Decision = &v1alpha1.Decision{Value: v1alpha1.DecisionApproved, DecidedBy: "bob"}
	if err := kube.Update(ctx, r); err != nil {
		t.Fatal(err)
	}
	if r.Status.State != v1alpha1.RequestStateWithdrawn {
		t.Errorf("the status changed through the resource: %q", r.Status.State)
	}

	r.Status.State = "removing"
	rejected(t, kube.Status().Update(ctx, r), "status.state")
	r.Status.State = v1alpha1.RequestStatePending
	r.Status.ConsumerName = "Billing"
	rejected(t, kube.Status().Update(ctx, r), "status.consumerName")
	r.Status.ConsumerName = "billing"
	r.Status.Reason.Message = ""
	rejected(t, kube.Status().Update(ctx, r), "status.reason.message")
}
