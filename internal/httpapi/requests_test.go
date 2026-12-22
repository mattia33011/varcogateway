// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/history"
	"github.com/mattia33011/varcogateway/internal/permissions/permissionstest"
)

// Without the permission of the operation the operations are refused as the
// rest, before anything else.
func TestAccessRequestOperationsAreCheckedFirst(t *testing.T) {
	h := newHandlerWith(t, somebody, permissionstest.Granting(permissionstest.Read...))
	for _, id := range []string{"approveRequest", "rejectRequest", "updateConsumer"} {
		tt := validRequests[id]
		if _, p := do(t, h, request(tt.method, BasePath+tt.path, tt.body)); p.Status != http.StatusForbidden {
			t.Errorf("%s: status %d", id, p.Status)
		}
	}
}

func TestCreateRequest(t *testing.T) {
	c := newCrowd(t)
	got := c.ask("dana", "orders", "web-shop")
	if got.State != RequestStatePending || got.Requester != email("dana") || got.ApiName != "orders" ||
		got.Application != "web-shop" || *got.Reason != "for tests" || got.DecidedAt != nil || got.DecidedBy != nil ||
		!strings.HasPrefix(got.Id, "req-") || got.CreatedAt.IsZero() {
		t.Errorf("request = %+v", got)
	}
	// What the cluster holds: the verified identity, the author, no decision.
	r := c.stored(got.Id)
	if r.Spec.Requester != email("dana") || r.Spec.Decision != nil || r.Spec.APIName != "orders" || r.Spec.Application != "web-shop" ||
		r.Annotations[history.AnnotationLastAuthor] != email("dana") || r.GenerateName != "req-" {
		t.Errorf("stored = %+v", r)
	}
	// The name is generated, and a name of the contract.
	other := c.ask("dana", "orders", "mobile-app")
	if other.Id == got.Id || len(other.Id) > 63 || !resourceName.MatchString(other.Id) {
		t.Errorf("names %q and %q", got.Id, other.Id)
	}
	// The requester is not something the client says: what it sends is ignored.
	var spoofed AccessRequest
	c.serve("dana", "POST", "/requests", `{"apiName":"orders","application":"extra","requester":"oidc:erin@example.com"}`,
		http.StatusCreated, &spoofed)
	if spoofed.Requester != email("dana") || c.stored(spoofed.Id).Spec.Requester != email("dana") {
		t.Errorf("requester = %q", spoofed.Requester)
	}
	// The request is in the history, with its author.
	if got := entries(t, c.db); !slices.Contains(got, email("dana")+" request.create request name= related= success") {
		t.Errorf("history = %q", got)
	}
}

func TestCreateRequestRefusals(t *testing.T) {
	c := newCrowd(t)
	c.retire()
	// Not seen: as if it were not there. A draft and one that is not there too.
	c.post("dana", "billing", "shop", http.StatusNotFound, ProblemCodeNotFound)
	c.post("erin", "open", "shop", http.StatusNotFound, ProblemCodeNotFound)
	c.see("dana", "sketch", "ghost", "retiring")
	c.post("dana", "sketch", "shop", http.StatusNotFound, ProblemCodeNotFound)
	c.post("dana", "ghost", "shop", http.StatusNotFound, ProblemCodeNotFound)
	// Public and on its way out take no request.
	c.post("dana", "open", "shop", http.StatusConflict, ProblemCodeApiNotRequestable)
	c.post("dana", "retiring", "shop", http.StatusConflict, ProblemCodeApiNotRequestable)
	// An Operator creates Keys directly and owns nothing.
	c.post("olga", "orders", "shop", http.StatusForbidden, ProblemCodeForbidden)
	c.post("nora", "orders", "shop", http.StatusForbidden, ProblemCodeForbidden)
	// Nobody at all.
	c.post("zed", "orders", "shop", http.StatusForbidden, ProblemCodeForbidden)
	// The contract.
	c.post("dana", "orders", "Not_Valid", http.StatusUnprocessableEntity, ProblemCodeValidationFailed)
	c.refused("dana", "POST", "/requests", `{"apiName":"orders","application":"shop","reason":"`+strings.Repeat("a", 501)+`"}`,
		http.StatusUnprocessableEntity, ProblemCodeValidationFailed)
	c.refused("dana", "POST", "/requests", `{"apiName":"orders"}`, http.StatusUnprocessableEntity, ProblemCodeValidationFailed)

	if items, _ := c.list("dana", ""); len(items) != 0 {
		t.Errorf("refused requests were written: %v", ids(items))
	}
}

func TestDuplicateRequests(t *testing.T) {
	c := newCrowd(t)
	e := c.exposure("/shipping", v1alpha1.ProtectionProtected)
	c.api("shipping", v1alpha1.ApiSpec{Draft: *e, Deployed: e})
	c.see("dana", "shipping")

	first := c.ask("dana", "orders", "web-shop")
	// The same ask, while pending.
	c.post("dana", "orders", "web-shop", http.StatusConflict, ProblemCodeDuplicateRequest)
	// Another API, or another application, is not a duplicate.
	c.ask("dana", "shipping", "web-shop")
	c.ask("dana", "orders", "mobile-app")
	// What is being withdrawn does not stand in the way, applied or not.
	c.serve("dana", "POST", "/requests/"+first.Id+"/withdraw", "", http.StatusAccepted, nil)
	c.ask("dana", "orders", "web-shop")
}

func TestRejectedAndWithdrawnRequestsDoNotCount(t *testing.T) {
	c := newCrowd(t)
	for i, d := range []v1alpha1.Decision{
		{Value: v1alpha1.DecisionRejected, DecidedBy: email("olga")},
		{Value: v1alpha1.DecisionWithdrawn, DecidedBy: email("dana")},
	} {
		app := fmt.Sprintf("app-%d", i)
		c.close(c.ask("dana", "orders", app).Id, d)
		c.ask("dana", "orders", app)
	}
}

func TestApprovedRequestCountsWhileTheAccessIsThere(t *testing.T) {
	c := newCrowd(t)
	c.grant(c.ask("dana", "orders", "web-shop").Id)
	c.post("dana", "orders", "web-shop", http.StatusConflict, ProblemCodeDuplicateRequest)
	// An Operator removes the Access: she may ask again.
	api := c.resource("orders")
	api.Spec.Access = nil
	if err := c.kube.Update(t.Context(), api); err != nil {
		t.Fatal(err)
	}
	c.ask("dana", "orders", "web-shop")
}

func TestApplicationNames(t *testing.T) {
	c := newCrowd(t)
	c.consumer("ops-app", "")
	c.consumer("erin-app", email("erin"))
	c.consumer("dana-app", email("dana"))
	c.ask("erin", "orders", "erin-pending")

	// An Operator's Consumer, another owner's, another person's pending request.
	c.post("dana", "orders", "ops-app", http.StatusConflict, ProblemCodeNameInUse)
	c.post("dana", "orders", "erin-app", http.StatusConflict, ProblemCodeNameInUse)
	c.post("dana", "orders", "erin-pending", http.StatusConflict, ProblemCodeNameInUse)
	// A Consumer that is being deleted still holds its name.
	held := c.consumer("going", email("dana"))
	held.SetFinalizers([]string{"example.com/hold"})
	if err := c.kube.Update(t.Context(), held); err != nil {
		t.Fatal(err)
	}
	if err := c.kube.Delete(t.Context(), held); err != nil {
		t.Fatal(err)
	}
	c.post("dana", "orders", "going", http.StatusConflict, ProblemCodeNameInUse)
	// Her own Consumer is reused.
	c.ask("dana", "orders", "dana-app")
	// A request that was rejected frees the name.
	pending := c.ask("erin", "orders", "erin-freed")
	c.post("dana", "orders", "erin-freed", http.StatusConflict, ProblemCodeNameInUse)
	c.close(pending.Id, v1alpha1.Decision{Value: v1alpha1.DecisionRejected, DecidedBy: email("olga")})
	c.ask("dana", "orders", "erin-freed")
}

func TestPendingRequestsOfAPersonAreLimited(t *testing.T) {
	c := newCrowd(t, func(o *Options) { o.MaxPendingRequests = 2 })
	first := c.ask("dana", "orders", "one")
	c.ask("dana", "orders", "two")
	c.post("dana", "orders", "three", http.StatusConflict, ProblemCodeRequestLimitReached)
	// The others are not concerned.
	c.ask("erin", "orders", "one-too")
	// A repeated ask is a duplicate, not a limit.
	c.post("dana", "orders", "one", http.StatusConflict, ProblemCodeDuplicateRequest)
	// Withdrawing one makes room, also while the controller has not applied it.
	c.serve("dana", "POST", "/requests/"+first.Id+"/withdraw", "", http.StatusAccepted, nil)
	c.ask("dana", "orders", "three")
	// A decided request does not count.
	c.close(c.ask("erin", "orders", "second").Id, v1alpha1.Decision{Value: v1alpha1.DecisionRejected, DecidedBy: email("olga")})
	c.ask("erin", "orders", "third")
}

func TestDefaultLimitOfPendingRequests(t *testing.T) {
	c := newCrowd(t)
	for i := range 10 {
		c.ask("dana", "orders", fmt.Sprintf("app-%d", i))
	}
	c.post("dana", "orders", "app-10", http.StatusConflict, ProblemCodeRequestLimitReached)
}

func TestListRequests(t *testing.T) {
	c := newCrowd(t)
	d1 := c.ask("dana", "orders", "web-shop")
	d2 := c.ask("dana", "orders", "mobile-app")
	e1 := c.ask("erin", "orders", "erin-app")
	billing := c.seed(email("erin"), "billing", "erin-billing")

	// A Developer lists their own, and nothing else.
	if got := c.listed("dana", ""); !slices.Equal(got, sorted(d1.Id, d2.Id)) {
		t.Errorf("dana lists %v", got)
	}
	if items, undecidable := c.list("dana", ""); undecidable != 0 || len(items) != 2 {
		t.Errorf("dana: %d items, %d undecidable", len(items), undecidable)
	}
	if got := c.listed("erin", ""); !slices.Equal(got, sorted(e1.Id, billing)) {
		t.Errorf("erin lists %v", got)
	}
	// Newest first.
	items, _ := c.list("dana", "")
	if items[0].CreatedAt.Before(items[1].CreatedAt) {
		t.Errorf("not newest first: %v", items)
	}

	// An approver lists those of the APIs they can decide, and counts the rest.
	items, undecidable := c.list("olaf", "")
	if got := ids(items); !slices.Equal(sorted(got...), sorted(d1.Id, d2.Id, e1.Id)) || undecidable != 1 {
		t.Errorf("olaf lists %v and %d undecidable", got, undecidable)
	}
	if got := c.listed("olga", ""); !slices.Equal(got, sorted(d1.Id, d2.Id, e1.Id, billing)) {
		t.Errorf("olga lists %v", got)
	}
	if _, undecidable := c.list("olga", ""); undecidable != 0 {
		t.Errorf("olga: %d undecidable", undecidable)
	}
	// Update on every API is update on each by name.
	if items, undecidable := c.list("pat", ""); len(items) != 4 || undecidable != 0 {
		t.Errorf("pat: %d items, %d undecidable", len(items), undecidable)
	}
	// Without `create keys` nothing is decidable, and the count says how many.
	if items, undecidable := c.list("nora", ""); len(items) != 0 || undecidable != 4 {
		t.Errorf("nora: %d items, %d undecidable", len(items), undecidable)
	}
	c.refused("zed", "GET", "/requests", "", http.StatusForbidden, ProblemCodeForbidden)
}

func TestListRequestsByState(t *testing.T) {
	c := newCrowd(t)
	waiting := c.ask("dana", "orders", "waiting")
	rejected := c.ask("dana", "orders", "rejected")
	c.close(rejected.Id, v1alpha1.Decision{Value: v1alpha1.DecisionRejected, DecidedBy: email("olga")})
	granted := c.ask("dana", "orders", "granted")
	c.grant(granted.Id)
	withdrawn := c.ask("dana", "orders", "withdrawn")
	c.close(withdrawn.Id, v1alpha1.Decision{Value: v1alpha1.DecisionWithdrawn, DecidedBy: email("dana")})
	c.seed(email("erin"), "billing", "other")

	for state, want := range map[string][]string{
		"pending":   {waiting.Id},
		"rejected":  {rejected.Id},
		"approved":  {granted.Id},
		"withdrawn": {withdrawn.Id},
	} {
		if got := c.listed("dana", "?state="+state); !slices.Equal(got, want) {
			t.Errorf("dana ?state=%s: %v, want %v", state, got, want)
		}
		if got := c.listed("olaf", "?state="+state); !slices.Equal(got, want) {
			t.Errorf("olaf ?state=%s: %v, want %v", state, got, want)
		}
	}
	// The count is of the same state.
	if _, undecidable := c.list("olaf", "?state=pending"); undecidable != 1 {
		t.Errorf("pending undecidable = %d", undecidable)
	}
	if _, undecidable := c.list("olaf", "?state=approved"); undecidable != 0 {
		t.Errorf("approved undecidable = %d", undecidable)
	}
	c.refused("dana", "GET", "/requests?state=bogus", "", http.StatusUnprocessableEntity, ProblemCodeValidationFailed)
}

// A decision that the controller has not applied yet is not a state: the
// request is pending as far as everybody can tell.
func TestStateIsTheOneTheControllerConfirmed(t *testing.T) {
	c := newCrowd(t)
	got := c.ask("dana", "orders", "web-shop")
	c.serve("olga", "POST", "/requests/"+got.Id+"/approve", "", http.StatusAccepted, nil)
	items, _ := c.list("dana", "?state=pending")
	if len(items) != 1 || items[0].State != RequestStatePending || items[0].DecidedBy == nil {
		t.Errorf("items = %+v", items)
	}
	if items, _ := c.list("dana", "?state=approved"); len(items) != 0 {
		t.Errorf("approved before the controller said so: %+v", items)
	}
}

func TestRequestsTellTheOutcomeBeforeAndTheRemovedApplication(t *testing.T) {
	c := newCrowd(t)
	first := c.ask("dana", "orders", "web-shop")
	c.close(first.Id, v1alpha1.Decision{Value: v1alpha1.DecisionRejected, DecidedBy: email("olga"), Reason: "too soon"})
	again := c.ask("dana", "orders", "web-shop")
	// Another ask by another person for the same names is not an outcome of hers.
	c.ask("erin", "orders", "erin-app")

	items, _ := c.list("olga", "")
	by := map[string]AccessRequest{}
	for _, r := range items {
		by[r.Id] = r
	}
	prev := by[again.Id].PreviousOutcome
	if prev == nil || prev.State != RequestStateRejected || prev.DecisionReason == nil || *prev.DecisionReason != "too soon" || prev.DecidedAt.IsZero() {
		t.Errorf("previous outcome = %+v", prev)
	}
	if by[first.Id].PreviousOutcome != nil {
		t.Errorf("the first has a previous outcome: %+v", by[first.Id].PreviousOutcome)
	}
	for _, r := range items {
		if r.Requester == email("erin") && r.PreviousOutcome != nil {
			t.Errorf("erin: %+v", r.PreviousOutcome)
		}
	}
	if by[first.Id].StatusReason != nil || by[first.Id].ApplicationRemoved != nil {
		t.Errorf("first = %+v", by[first.Id])
	}

	// An approved request whose Consumer is gone stays as a receipt.
	granted := c.ask("dana", "orders", "batch")
	c.grant(granted.Id)
	items, _ = c.list("dana", "?state=approved")
	if len(items) != 1 || items[0].ApplicationRemoved != nil {
		t.Errorf("approved = %+v", items)
	}
	var gone v1alpha1.Consumer
	if err := c.kube.Get(t.Context(), client.ObjectKey{Namespace: c.namespace, Name: "batch"}, &gone); err != nil {
		t.Fatal(err)
	}
	if err := c.kube.Delete(t.Context(), &gone); err != nil {
		t.Fatal(err)
	}
	items, _ = c.list("dana", "?state=approved")
	if len(items) != 1 || items[0].ApplicationRemoved == nil || !*items[0].ApplicationRemoved {
		t.Errorf("approved = %+v", items)
	}
}

func TestWithdrawRequest(t *testing.T) {
	c := newCrowd(t)
	got := c.ask("dana", "orders", "web-shop")
	path := "/requests/" + got.Id + "/withdraw"

	// Only who asked, and only the one who asked: not even an Operator.
	c.refused("erin", "POST", path, "", http.StatusForbidden, ProblemCodeNotOwner)
	c.refused("olga", "POST", path, "", http.StatusForbidden, ProblemCodeNotOwner)
	c.refused("zed", "POST", path, "", http.StatusForbidden, ProblemCodeForbidden)
	c.refused("dana", "POST", "/requests/req-nothing/withdraw", "", http.StatusNotFound, ProblemCodeNotFound)
	if c.stored(got.Id).Spec.Decision != nil {
		t.Fatal("refused withdrawals wrote a decision")
	}

	var out AccessRequest
	c.serve("dana", "POST", path, "", http.StatusAccepted, &out)
	// Written for the controller to apply: the state is still the confirmed one.
	r := c.stored(got.Id)
	if d := r.Spec.Decision; out.State != RequestStatePending || d == nil || d.Value != v1alpha1.DecisionWithdrawn ||
		d.DecidedBy != email("dana") || r.Annotations[history.AnnotationLastAuthor] != email("dana") {
		t.Errorf("out = %+v, decision = %+v", out, d)
	}
	c.refused("dana", "POST", path, "", http.StatusConflict, ProblemCodeAlreadyDecided)

	// Nor after the controller applied an approval.
	done := c.ask("dana", "orders", "batch")
	c.grant(done.Id)
	c.refused("dana", "POST", "/requests/"+done.Id+"/withdraw", "", http.StatusConflict, ProblemCodeAlreadyDecided)

	entry := email("dana") + " request.withdraw request name=" + got.Id + " related= "
	if got := entries(t, c.db); !slices.Contains(got, entry+"success") || !slices.Contains(got, entry+"failure") {
		t.Errorf("history = %q", got)
	}
}

func TestApproveAndRejectNeedTheRightsOfAnApprover(t *testing.T) {
	c := newCrowd(t)
	waiting := c.ask("dana", "orders", "web-shop")
	billing := c.seed(email("erin"), "billing", "erin-billing")
	for _, action := range []string{"approve", "reject"} {
		path := "/requests/" + waiting.Id + "/" + action
		// Not an approver at all: the gate.
		for _, user := range []string{"dana", "erin", "nora", "zed"} {
			c.refused(user, "POST", path, "", http.StatusForbidden, ProblemCodeForbidden)
		}
		// An approver, but not of that API: checked now, by name.
		c.refused("pat", "POST", "/requests/"+billing+"/"+action, "", http.StatusForbidden, ProblemCodeForbidden)
		// Update on some APIs by name alone is enough for those, and for no other.
		c.refused("olaf", "POST", "/requests/"+billing+"/"+action, "", http.StatusForbidden, ProblemCodeForbidden)
		c.refused("olga", "POST", "/requests/req-nothing/"+action, "", http.StatusNotFound, ProblemCodeNotFound)
	}
	if c.stored(waiting.Id).Spec.Decision != nil || c.stored(billing).Spec.Decision != nil {
		t.Fatal("refused decisions were written")
	}
}

// An approver whose Role names the APIs they update decides those requests.
func TestApproverOfNamedApisDecidesThem(t *testing.T) {
	c := newCrowd(t)
	waiting := c.ask("dana", "orders", "web-shop")
	c.serve("olaf", "POST", "/requests/"+waiting.Id+"/approve", "", http.StatusAccepted, nil)
	if d := c.stored(waiting.Id).Spec.Decision; d == nil || d.DecidedBy != email("olaf") {
		t.Errorf("decision = %+v", d)
	}
	// A Developer who also may create Keys, and updates one API by name.
	c.people["dana"] = grants("get apis/orders", "create keys", "update apis/orders")
	other := c.ask("erin", "orders", "erin-app")
	c.serve("dana", "POST", "/requests/"+other.Id+"/reject", "", http.StatusAccepted, nil)
	var me Me
	c.serve("dana", "GET", "/me", "", http.StatusOK, &me)
	if me.Level != Developer || !slices.Contains(me.Actions, Action("requests.decide")) {
		t.Errorf("me = %+v", me)
	}
}

func TestApproveRequest(t *testing.T) {
	c := newCrowd(t)
	waiting := c.ask("dana", "orders", "web-shop")
	var out AccessRequest
	c.serve("pat", "POST", "/requests/"+waiting.Id+"/approve", `{"reason":"welcome"}`, http.StatusAccepted, &out)

	// The decision is written for the controller, with who decided and why.
	r := c.stored(waiting.Id)
	d := r.Spec.Decision
	if d == nil || d.Value != v1alpha1.DecisionApproved || d.DecidedBy != email("pat") || d.Reason != "welcome" ||
		r.Annotations[history.AnnotationLastAuthor] != email("pat") {
		t.Errorf("decision = %+v", d)
	}
	// Still pending, as far as anybody can tell, until it is applied.
	if out.State != RequestStatePending || out.DecidedBy == nil || *out.DecidedBy != email("pat") ||
		out.DecisionReason == nil || *out.DecisionReason != "welcome" || out.Requester != email("dana") {
		t.Errorf("out = %+v", out)
	}
	// The panel creates neither the Consumer nor the Access nor a Key.
	var consumer v1alpha1.Consumer
	if err := c.kube.Get(t.Context(), client.ObjectKey{Namespace: c.namespace, Name: "web-shop"}, &consumer); !apierrors.IsNotFound(err) {
		t.Errorf("consumer: %v", err)
	}
	if len(c.resource("orders").Spec.Access) != 0 {
		t.Errorf("access = %+v", c.resource("orders").Spec.Access)
	}
	var keys v1alpha1.KeyList
	if err := c.kube.List(t.Context(), &keys, client.InNamespace(c.namespace)); err != nil || len(keys.Items) != 0 {
		t.Errorf("keys = %+v, %v", keys.Items, err)
	}
	// The first decision wins.
	c.refused("olga", "POST", "/requests/"+waiting.Id+"/approve", "", http.StatusConflict, ProblemCodeAlreadyDecided)
	c.refused("olga", "POST", "/requests/"+waiting.Id+"/reject", "", http.StatusConflict, ProblemCodeAlreadyDecided)
	if c.stored(waiting.Id).Spec.Decision.DecidedBy != email("pat") {
		t.Error("the decision was changed")
	}

	// The history has who decided.
	if got := entries(t, c.db); !slices.Contains(got, email("pat")+" request.approve request name="+waiting.Id+" related= success") ||
		!slices.Contains(got, email("olga")+" request.approve request name="+waiting.Id+" related= failure") {
		t.Errorf("history = %q", got)
	}
}

func TestRejectRequest(t *testing.T) {
	c := newCrowd(t)
	waiting := c.ask("dana", "orders", "web-shop")
	var out AccessRequest
	c.serve("olga", "POST", "/requests/"+waiting.Id+"/reject", "", http.StatusAccepted, &out)
	d := c.stored(waiting.Id).Spec.Decision
	if out.State != RequestStatePending || d == nil || d.Value != v1alpha1.DecisionRejected || d.DecidedBy != email("olga") || d.Reason != "" {
		t.Errorf("out = %+v, decision = %+v", out, d)
	}
	c.refused("olga", "POST", "/requests/"+waiting.Id+"/reject", "", http.StatusConflict, ProblemCodeAlreadyDecided)
	// A reason is at most 500 characters.
	other := c.ask("dana", "orders", "mobile-app")
	c.refused("olga", "POST", "/requests/"+other.Id+"/reject", `{"reason":"`+strings.Repeat("a", 501)+`"}`,
		http.StatusUnprocessableEntity, ProblemCodeValidationFailed)
	c.serve("olga", "POST", "/requests/"+other.Id+"/reject", `{"reason":"no"}`, http.StatusAccepted, nil)
	if c.stored(other.Id).Spec.Decision.Reason != "no" {
		t.Errorf("decision = %+v", c.stored(other.Id).Spec.Decision)
	}
	if got := entries(t, c.db); !slices.Contains(got, email("olga")+" request.reject request name="+waiting.Id+" related= success") {
		t.Errorf("history = %q", got)
	}
}

// What the controller decided, or applied, is decided.
func TestRequestsDecidedByTheControllerAreDecided(t *testing.T) {
	c := newCrowd(t)
	closed := c.ask("dana", "orders", "web-shop")
	c.close(closed.Id, v1alpha1.Decision{Value: v1alpha1.DecisionRejected, DecidedBy: "varco-controller", Reason: "API no longer available"})
	for _, action := range []string{"approve", "reject"} {
		c.refused("olga", "POST", "/requests/"+closed.Id+"/"+action, "", http.StatusConflict, ProblemCodeAlreadyDecided)
	}
}

// Nobody decides what they asked for themselves, even if they became an
// approver after asking.
func TestNobodyDecidesTheirOwnRequest(t *testing.T) {
	c := newCrowd(t)
	own := c.seed(email("olga"), "orders", "olga-app")
	for _, action := range []string{"approve", "reject"} {
		c.refused("olga", "POST", "/requests/"+own+"/"+action, "", http.StatusForbidden, ProblemCodeForbidden)
	}
	if c.stored(own).Spec.Decision != nil {
		t.Error("decided")
	}
	// She can still withdraw it.
	c.serve("olga", "POST", "/requests/"+own+"/withdraw", "", http.StatusAccepted, nil)
}

// A name taken meanwhile stops the approval, not the rejection that frees it.
func TestApprovalChecksTheNameAgain(t *testing.T) {
	c := newCrowd(t)
	waiting := c.ask("dana", "orders", "late")
	c.consumer("late", "")
	c.refused("olga", "POST", "/requests/"+waiting.Id+"/approve", "", http.StatusConflict, ProblemCodeNameInUse)
	if c.stored(waiting.Id).Spec.Decision != nil {
		t.Fatal("the approval was written")
	}
	c.serve("olga", "POST", "/requests/"+waiting.Id+"/reject", "", http.StatusAccepted, nil)

	// A Consumer of the requester is reused.
	mine := c.ask("dana", "orders", "mine")
	c.consumer("mine", email("dana"))
	c.serve("olga", "POST", "/requests/"+mine.Id+"/approve", "", http.StatusAccepted, nil)
	// One owned by somebody else is not.
	other := c.ask("erin", "orders", "taken")
	c.consumer("taken", email("dana"))
	c.refused("olga", "POST", "/requests/"+other.Id+"/approve", "", http.StatusConflict, ProblemCodeNameInUse)
}

// Two decisions at once: the first wins, the other finds the request decided.
func TestOnlyOneOfSeveralDecisionsAtOnceWins(t *testing.T) {
	c := newCrowd(t)
	waiting := c.ask("dana", "orders", "web-shop")
	const people = 8
	var wg sync.WaitGroup
	statuses := make([]int, people)
	bodies := make([]string, people)
	for i := range people {
		wg.Go(func() {
			action, user := "approve", "olga"
			if i%2 == 1 {
				action, user = "reject", "pat"
			}
			rec := httptest.NewRecorder()
			req := request("POST", BasePath+"/requests/"+waiting.Id+"/"+action, "")
			req.Header.Set("X-User", user)
			c.handler.ServeHTTP(rec, req)
			statuses[i], bodies[i] = rec.Code, rec.Body.String()
		})
	}
	wg.Wait()
	accepted := 0
	for i, status := range statuses {
		switch status {
		case http.StatusAccepted:
			accepted++
		case http.StatusConflict:
			if !strings.Contains(bodies[i], string(ProblemCodeAlreadyDecided)) {
				t.Errorf("conflict with %s", bodies[i])
			}
		default:
			t.Errorf("status %d: %s", status, bodies[i])
		}
	}
	if accepted != 1 {
		t.Errorf("%d decisions accepted, statuses %v", accepted, statuses)
	}
}

// The status that the controller writes changes the version of the request: the
// decision still goes through.
func TestDecisionSurvivesTheStatusBeingWritten(t *testing.T) {
	c := newCrowd(t)
	waiting := c.ask("dana", "orders", "web-shop")
	for i := range 3 {
		r := c.stored(waiting.Id)
		r.Status = v1alpha1.AccessRequestStatus{
			State:  v1alpha1.RequestStatePending,
			Reason: &v1alpha1.Reason{Code: v1alpha1.ReasonWaitingForController, Message: fmt.Sprint("round ", i)},
		}
		if err := c.kube.Status().Update(t.Context(), r); err != nil {
			t.Fatal(err)
		}
	}
	c.serve("olga", "POST", "/requests/"+waiting.Id+"/approve", "", http.StatusAccepted, nil)
}

// What the CRD itself guarantees, which the panel relies on.
func TestTheClusterKeepsADecisionAndTheRequestAsTheyAre(t *testing.T) {
	c := newCrowd(t)
	waiting := c.ask("dana", "orders", "web-shop")
	c.serve("olga", "POST", "/requests/"+waiting.Id+"/approve", "", http.StatusAccepted, nil)

	for name, edit := range map[string]func(*v1alpha1.AccessRequestSpec){
		"decided again":   func(s *v1alpha1.AccessRequestSpec) { s.Decision.Value = v1alpha1.DecisionRejected },
		"decision gone":   func(s *v1alpha1.AccessRequestSpec) { s.Decision = nil },
		"other requester": func(s *v1alpha1.AccessRequestSpec) { s.Requester = email("erin") },
		"other API":       func(s *v1alpha1.AccessRequestSpec) { s.APIName = "billing" },
		"other name":      func(s *v1alpha1.AccessRequestSpec) { s.Application = "other" },
		"other reason":    func(s *v1alpha1.AccessRequestSpec) { s.Reason = "changed" },
	} {
		r := c.stored(waiting.Id)
		edit(&r.Spec)
		if err := c.kube.Update(t.Context(), r); !apierrors.IsInvalid(err) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A request that is not decided can be, once.
	again := c.ask("dana", "orders", "mobile-app")
	r := c.stored(again.Id)
	r.Spec.Decision = &v1alpha1.Decision{Value: v1alpha1.DecisionApproved, DecidedBy: email("olga")}
	if err := c.kube.Update(t.Context(), r); err != nil {
		t.Errorf("first decision: %v", err)
	}
	r.Spec.Decision = &v1alpha1.Decision{Value: v1alpha1.DecisionRejected, DecidedBy: email("olga")}
	if err := c.kube.Update(t.Context(), r); !apierrors.IsInvalid(err) {
		t.Errorf("second decision: %v", err)
	}
}

// Whoever may create Keys lists, besides their own requests, those of the APIs
// they may decide, at either level; whoever may not never sees another person's.
func TestRequestsToDecideAreListedAtEitherLevel(t *testing.T) {
	c := newCrowd(t)
	d1 := c.ask("dana", "orders", "web-shop")
	e1 := c.ask("erin", "orders", "erin-app")
	billing := c.seed(email("erin"), "billing", "erin-billing")

	// A Developer-level approver: `get` by name, `update` on the orders by name and
	// `create` on keys, as deploy/chart/examples/approver.yaml gives. No `list`.
	c.people["abe"] = grants("get apis/orders", "get apis/billing", "update apis/orders", "create keys")
	var me Me
	c.serve("abe", "GET", "/me", "", http.StatusOK, &me)
	if me.Level != Developer {
		t.Fatalf("abe is %s, want a Developer", me.Level)
	}
	items, undecidable := c.list("abe", "")
	if got := ids(items); !slices.Equal(sorted(got...), sorted(d1.Id, e1.Id)) || undecidable != 1 {
		t.Errorf("abe lists %v and %d undecidable, want the orders and 1", got, undecidable)
	}
	// Their own request is listed once, and what they decide is not counted.
	own := c.ask("abe", "orders", "abe-app")
	if got := c.listed("abe", ""); !slices.Equal(got, sorted(d1.Id, e1.Id, own.Id)) {
		t.Errorf("abe lists %v with their own", got)
	}
	if got := c.listed("abe", "?state=approved"); len(got) != 0 {
		t.Errorf("abe, approved: %v", got)
	}

	// An Operator-level approver: the same, as olaf shows (orders only).
	items, undecidable = c.list("olaf", "")
	if got := ids(items); !slices.Equal(sorted(got...), sorted(d1.Id, e1.Id, own.Id)) || undecidable != 1 {
		t.Errorf("olaf lists %v and %d undecidable", got, undecidable)
	}

	// A Developer who may not create Keys, even with `update` by name: only their
	// own, and nothing counted.
	c.people["dina"] = grants("get apis/orders", "update apis/orders")
	mine := c.ask("dina", "orders", "dina-app")
	items, undecidable = c.list("dina", "")
	if got := ids(items); !slices.Equal(got, []string{mine.Id}) || undecidable != 0 {
		t.Errorf("dina lists %v and %d undecidable", got, undecidable)
	}
	// A Developer with `create keys` and no `update`: their own, and the others
	// are counted.
	c.people["cal"] = grants("get apis/orders", "create keys")
	items, undecidable = c.list("cal", "")
	if len(items) != 0 || undecidable != 5 {
		t.Errorf("cal lists %d items and %d undecidable, want 0 and 5", len(items), undecidable)
	}
	// The ones of billing never reach those who do not decide billing.
	for _, user := range []string{"abe", "olaf", "dana", "dina"} {
		if slices.Contains(c.listed(user, ""), billing) {
			t.Errorf("%s lists a request of billing", user)
		}
	}
}
