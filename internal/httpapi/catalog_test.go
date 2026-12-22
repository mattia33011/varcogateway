// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
)

func TestCatalogShowsWhatThePersonSees(t *testing.T) {
	c := newCrowd(t)
	c.retire()

	// A Developer sees the APIs that the cluster names for them, Public ones
	// too, and never a draft.
	if got := catalogNames(c.catalog("dana")); !slices.Equal(got, []string{"open", "orders"}) {
		t.Errorf("dana sees %v", got)
	}
	if got := catalogNames(c.catalog("erin")); !slices.Equal(got, []string{"orders"}) {
		t.Errorf("erin sees %v", got)
	}
	// An Operator sees every deployed API, also one on its way out.
	all := c.catalog("olga")
	if got := catalogNames(all); !slices.Equal(got, []string{"billing", "open", "orders", "retiring"}) {
		t.Errorf("olga sees %v", got)
	}

	by := map[string]CatalogApi{}
	for _, a := range all {
		by[a.Name] = a
	}
	if o := by["orders"]; !o.Requestable || o.NotRequestable != nil || o.Protection != Protected ||
		o.Url != "http://api.example.test/orders" || o.Applications == nil || len(o.Applications) != 0 {
		t.Errorf("orders = %+v", o)
	}
	if o := by["open"]; o.Requestable || o.NotRequestable == nil || o.NotRequestable.Code != NotRequestableCodeApiPublic || o.Protection != Public {
		t.Errorf("open = %+v", o)
	}
	if o := by["retiring"]; o.Requestable || o.NotRequestable == nil || o.NotRequestable.Code != NotRequestableCodeApiRetiring {
		t.Errorf("retiring = %+v", o)
	}

	// Nothing of the inside leaves.
	body := strings.ToLower(c.serve("dana", "GET", "/catalog", "", http.StatusOK, nil).Body.String())
	for _, word := range []string{"backend", "gateway", "draft", "infra", "service"} {
		if strings.Contains(body, word) {
			t.Errorf("the catalog shows %q: %s", word, body)
		}
	}

	// A person who sees nothing is not let in at all.
	c.refused("zed", "GET", "/catalog", "", http.StatusForbidden, ProblemCodeForbidden)
}

func TestCatalogShowsTheRateLimit(t *testing.T) {
	c := newCrowd(t)
	limited := c.resource("orders")
	limited.Spec.Deployed.RateLimit = &v1alpha1.RateLimit{Requests: 30, Unit: v1alpha1.RateLimitPerMinute}
	if err := c.kube.Update(t.Context(), limited); err != nil {
		t.Fatal(err)
	}
	var got CatalogApi
	c.serve("erin", "GET", "/catalog/orders", "", http.StatusOK, &got)
	if got.RateLimit == nil || got.RateLimit.Requests != 30 {
		t.Errorf("rate limit = %+v", got.RateLimit)
	}
}

func TestOneApiOfTheCatalogIsCheckedLive(t *testing.T) {
	c := newCrowd(t)
	c.retire()
	var got CatalogApi
	c.serve("dana", "GET", "/catalog/orders", "", http.StatusOK, &got)
	if got.Name != "orders" || !got.Requestable {
		t.Errorf("orders = %+v", got)
	}
	c.serve("dana", "GET", "/catalog/open", "", http.StatusOK, &got)
	if got.Requestable || got.NotRequestable.Code != NotRequestableCodeApiPublic {
		t.Errorf("open = %+v", got)
	}
	c.serve("olga", "GET", "/catalog/retiring", "", http.StatusOK, &got)
	if got.NotRequestable == nil || got.NotRequestable.Code != NotRequestableCodeApiRetiring {
		t.Errorf("retiring = %+v", got)
	}

	// An API that is not seen answers as one that does not exist, and so does a
	// draft: to the letter, whoever asks.
	missing := c.serve("dana", "GET", "/catalog/nothing", "", http.StatusNotFound, nil).Body.String()
	if body := c.serve("dana", "GET", "/catalog/billing", "", http.StatusNotFound, nil).Body.String(); body != missing {
		t.Errorf("billing: %s, want %s", body, missing)
	}
	c.see("dana", "sketch")
	for _, user := range []string{"dana", "olga"} {
		c.serve(user, "GET", "/catalog/sketch", "", http.StatusNotFound, nil)
	}
	c.serve("olga", "GET", "/catalog/nothing", "", http.StatusNotFound, nil)

	// The permission is taken away at once: a list may be old, this is not.
	c.blind("dana")
	c.refused("dana", "GET", "/catalog/orders", "", http.StatusForbidden, ProblemCodeForbidden)
	c.see("dana", "billing")
	c.refused("dana", "GET", "/catalog/orders", "", http.StatusNotFound, ProblemCodeNotFound)
}

func TestCatalogTellsTheStateOfEveryApplication(t *testing.T) {
	c := newCrowd(t)
	waiting := c.ask("dana", "orders", "web-shop")
	rejected := c.ask("dana", "orders", "mobile-app")
	c.close(rejected.Id, v1alpha1.Decision{Value: v1alpha1.DecisionRejected, DecidedBy: email("olga"), Reason: "not now"})
	granted := c.ask("dana", "orders", "batch")
	c.grant(granted.Id)
	withdrawn := c.ask("dana", "orders", "old-app")
	c.close(withdrawn.Id, v1alpha1.Decision{Value: v1alpha1.DecisionWithdrawn, DecidedBy: email("dana")})
	// Somebody else's requests are not hers.
	c.ask("erin", "orders", "erin-app")

	var got CatalogApi
	c.serve("dana", "GET", "/catalog/orders", "", http.StatusOK, &got)
	states := map[string]CatalogApplication{}
	for _, a := range got.Applications {
		states[a.Application] = a
	}
	if len(got.Applications) != 3 ||
		states["web-shop"].State != CatalogAccessStatePending || states["web-shop"].RequestId != waiting.Id ||
		states["mobile-app"].State != CatalogAccessStateRejected || *states["mobile-app"].DecisionReason != "not now" ||
		states["mobile-app"].DecidedAt == nil ||
		states["batch"].State != CatalogAccessStateGranted || states["batch"].RequestId != granted.Id {
		t.Errorf("applications = %+v", got.Applications)
	}
	// The same list comes with the catalog.
	for _, a := range c.catalog("dana") {
		if a.Name == "orders" && len(a.Applications) != 3 {
			t.Errorf("catalog applications = %+v", a.Applications)
		}
		if a.Name == "open" && len(a.Applications) != 0 {
			t.Errorf("open applications = %+v", a.Applications)
		}
	}
	// A Developer who sees nothing of the others has none of theirs.
	var mine CatalogApi
	c.serve("erin", "GET", "/catalog/orders", "", http.StatusOK, &mine)
	if len(mine.Applications) != 1 || mine.Applications[0].Application != "erin-app" {
		t.Errorf("erin = %+v", mine.Applications)
	}

	// A new ask after a rejection takes the place of the rejection.
	again := c.ask("dana", "orders", "mobile-app")
	c.serve("dana", "GET", "/catalog/orders", "", http.StatusOK, &got)
	if a := got.Applications; len(a) != 3 || a[1].Application != "mobile-app" || a[1].State != CatalogAccessStatePending || a[1].RequestId != again.Id {
		t.Errorf("applications = %+v", a)
	}
	// An approval whose Access is gone is not shown as granted.
	api := c.resource("orders")
	api.Spec.Access = nil
	if err := c.kube.Update(t.Context(), api); err != nil {
		t.Fatal(err)
	}
	c.serve("dana", "GET", "/catalog/orders", "", http.StatusOK, &got)
	if slices.ContainsFunc(got.Applications, func(a CatalogApplication) bool { return a.State == CatalogAccessStateGranted }) {
		t.Errorf("granted without the Access: %+v", got.Applications)
	}
}

// Operators have no application of their own: the catalog says only what can be
// asked.
func TestOperatorsHaveNoApplicationsInTheCatalog(t *testing.T) {
	c := newCrowd(t)
	c.ask("dana", "orders", "web-shop")
	for _, a := range c.catalog("olga") {
		if len(a.Applications) != 0 {
			t.Errorf("%s: %+v", a.Name, a.Applications)
		}
	}
}
