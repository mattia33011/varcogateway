// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/config"
	"github.com/mattia33011/varcogateway/internal/driver"
	"github.com/mattia33011/varcogateway/internal/gateways"
	"github.com/mattia33011/varcogateway/internal/updates"
)

// chain is a panel with three environments, each on a Gateway of the same name.
func chain(t *testing.T) *panel {
	t.Helper()
	names := []string{"test", "staging", "production"}
	var found fakeGateways
	for _, name := range names {
		found = append(found, gateways.Gateway{
			Namespace: "infra", Name: name, Environment: name, Available: true,
			Hosts: []config.Host{{Name: name + ".example.test", Protocol: config.ProtocolHTTP}},
			Capabilities: driver.Capabilities{
				ProtectedAPIs: true, RateLimitUnits: []v1alpha1.RateLimitUnit{v1alpha1.RateLimitPerMinute},
			},
		})
	}
	return newPanel(t, func(o *Options) {
		o.Gateways, o.Environments = found, names
		o.Version, o.Updates = "0.4.1", updates.Known(updates.Release{Version: "0.5.0", URL: "https://example.test"})
	})
}

func (p *panel) at(environment, prefix string) *v1alpha1.Exposure {
	e := p.exposure(prefix, v1alpha1.ProtectionProtected)
	e.Address.Gateway = &v1alpha1.GatewayRef{Namespace: "infra", Name: environment}
	e.Address.Host = v1alpha1.Hostname(environment + ".example.test")
	return e
}

// ready creates an API that is deployed and works.
func (p *panel) ready(name string, e *v1alpha1.Exposure) {
	api := p.api(name, v1alpha1.ApiSpec{Draft: *e, Deployed: e})
	p.observe(name, v1alpha1.ApiStatus{ObservedGeneration: api.Generation, State: v1alpha1.ApiStateReady})
}

func TestPromoteToANewAPI(t *testing.T) {
	p := chain(t)
	deployed := p.at("staging", "/orders")
	deployed.RateLimit = &v1alpha1.RateLimit{Requests: 5, Unit: v1alpha1.RateLimitPerMinute}
	deployed.TimeoutSeconds, deployed.RewritePrefix = 20, "/v1"
	deployed.CORS = &v1alpha1.CORS{AllowedOrigins: []v1alpha1.CORSOrigin{"https://staging.example.test"}}
	p.ready("orders", deployed)
	// Saved and not deployed: it is not what gets promoted.
	resource := p.resource("orders")
	resource.Spec.Draft.TimeoutSeconds = 99
	resource.Spec.Access = []v1alpha1.Access{{ConsumerName: "shop"}}
	if err := p.kube.Update(t.Context(), resource); err != nil {
		t.Fatal(err)
	}
	p.observe("orders", v1alpha1.ApiStatus{ObservedGeneration: p.resource("orders").Generation, State: v1alpha1.ApiStateReady})

	source := p.get("orders")
	if value(source.Environment) != "staging" || source.Promotion == nil || source.Promotion.Environment != "production" ||
		source.Promotion.SourceRevision == nil || len(source.Promotion.Targets) != 0 {
		t.Fatalf("promotion = %+v", source.Promotion)
	}
	body := func(name, revision, gateway, host string) string {
		return fmt.Sprintf(`{"name":%q,"sourceRevision":%q,"gateway":{"namespace":"infra","name":%q},"host":%q}`,
			name, revision, gateway, host)
	}
	revision := *source.Promotion.SourceRevision
	p.refused("POST", "/apis/orders/promote", body("orders-prod", "old", "production", "production.example.test"),
		http.StatusConflict, ProblemCodeRevisionMismatch)
	p.refused("POST", "/apis/orders/promote", body("orders-prod", revision, "test", "test.example.test"),
		http.StatusUnprocessableEntity, ProblemCodeValidationFailed)
	p.refused("POST", "/apis/orders/promote", body("orders-prod", revision, "production", "other.example.test"),
		http.StatusUnprocessableEntity, ProblemCodeValidationFailed)
	p.refused("POST", "/apis/orders/promote", body("orders", revision, "production", "production.example.test"),
		http.StatusConflict, ProblemCodeNameTaken)

	var got Api
	p.call("POST", "/apis/orders/promote", body("orders-prod", revision, "production", "production.example.test"), http.StatusOK, &got)
	if got.Deployed || value(got.Environment) != "production" || got.PromotedFrom == nil || got.PromotedFrom.ApiName != "orders" ||
		value(got.PromotedFrom.Environment) != "staging" || len(got.PromotedFrom.Differences) != 0 || got.Promotion != nil {
		t.Errorf("answer = %+v", got)
	}
	spec := p.resource("orders-prod").Spec
	d := spec.Draft
	if d.Address.PathPrefix != "/orders" || d.Address.Host != "production.example.test" || d.TimeoutSeconds != 20 ||
		d.RewritePrefix != "/v1" || d.RateLimit == nil || d.RateLimit.Requests != 5 || d.Protection != v1alpha1.ProtectionProtected {
		t.Errorf("draft = %+v", d)
	}
	if d.Backend != nil || d.CORS != nil || len(spec.Access) != 0 || spec.Deployed != nil {
		t.Errorf("copied what belongs to an environment: %+v", spec)
	}
	if log := entries(t, p.db); !slices.Contains(log, "api.promote api name=orders-prod related=orders success") {
		t.Errorf("history = %q", log)
	}
	// It has a follower now: another is not made by mistake.
	p.refused("POST", "/apis/orders/promote", body("orders-again", revision, "production", "production.example.test"),
		http.StatusConflict, ProblemCodeRevisionMismatch)
}

func TestPromoteAgainKeepsWhatBelongsToTheEnvironment(t *testing.T) {
	p := chain(t)
	old := p.at("staging", "/orders")
	p.ready("orders", old)
	target := p.at("production", "/old")
	target.Backend.Service.Name = "orders-prod"
	target.CORS = &v1alpha1.CORS{AllowedOrigins: []v1alpha1.CORSOrigin{"https://example.test"}}
	p.api("sales", v1alpha1.ApiSpec{Draft: *target, Deployed: target, Access: []v1alpha1.Access{{ConsumerName: "shop"}}})
	// Of another environment, so not offered.
	p.ready("elsewhere", p.at("test", "/elsewhere"))

	promotion := p.get("orders").Promotion
	if len(promotion.Targets) != 1 || promotion.Targets[0].ApiName != "sales" || promotion.Targets[0].Linked ||
		!slices.Equal(promotion.Targets[0].Differences, []PromotedField{PromotedFieldPathPrefix}) {
		t.Fatalf("targets = %+v", promotion.Targets)
	}
	body := func(name, target string) string {
		return fmt.Sprintf(`{"name":%q,"sourceRevision":%q,"targetRevision":%q}`, name, *promotion.SourceRevision, target)
	}
	p.refused("POST", "/apis/orders/promote", body("sales", "old"), http.StatusConflict, ProblemCodeRevisionMismatch)
	p.refused("POST", "/apis/orders/promote", body("elsewhere", p.get("elsewhere").DraftRevision),
		http.StatusConflict, ProblemCodeNotPromotable)
	p.call("POST", "/apis/orders/promote", body("sales", promotion.Targets[0].DraftRevision), http.StatusOK, nil)

	spec := p.resource("sales").Spec
	if spec.PromotedFrom != "orders" || spec.Draft.Address.PathPrefix != "/orders" || spec.Draft.Address.Host != "production.example.test" ||
		spec.Draft.Backend.Service.Name != "orders-prod" || spec.Draft.CORS == nil || len(spec.Access) != 1 {
		t.Errorf("spec = %+v", spec)
	}
	if spec.Deployed.Address.PathPrefix != "/old" {
		t.Error("a promotion deployed something")
	}
	// What runs still differs, the draft no longer does.
	linked := p.get("orders").Promotion.Targets
	if len(linked) != 1 || !linked[0].Linked || len(linked[0].Differences) != 1 || len(linked[0].DraftDifferences) != 0 {
		t.Errorf("targets = %+v", linked)
	}
	if from := p.get("sales").PromotedFrom; from == nil || !from.Exists || len(from.Differences) != 1 {
		t.Errorf("promotedFrom = %+v", from)
	}

	// Without the API it follows, the other one is free again.
	if err := p.kube.Delete(t.Context(), p.resource("orders")); err != nil {
		t.Fatal(err)
	}
	if from := p.get("sales").PromotedFrom; from == nil || from.Exists {
		t.Errorf("promotedFrom = %+v", from)
	}
}

func TestWhatIsNotPromoted(t *testing.T) {
	p := chain(t)
	p.api("draft", v1alpha1.ApiSpec{Draft: *p.at("test", "/draft")})
	failing := p.at("test", "/failing")
	api := p.api("failing", v1alpha1.ApiSpec{Draft: *failing, Deployed: failing})
	p.observe("failing", v1alpha1.ApiStatus{ObservedGeneration: api.Generation, State: v1alpha1.ApiStateError})
	p.ready("last", p.at("production", "/last"))
	for _, name := range []string{"draft", "failing"} {
		if got := p.get(name).Promotion; got == nil || got.Blocked == nil || got.SourceRevision != nil {
			t.Errorf("%s: promotion = %+v", name, got)
		}
	}
	if got := p.get("last").Promotion; got != nil {
		t.Errorf("the last environment has a next one: %+v", got)
	}
	for _, name := range []string{"draft", "failing", "last"} {
		p.refused("POST", "/apis/"+name+"/promote", `{"name":"other","sourceRevision":"x"}`, http.StatusConflict, ProblemCodeNotPromotable)
	}
}

func TestKeysOfAnEnvironment(t *testing.T) {
	p := chain(t)
	p.ready("orders", p.at("staging", "/orders"))
	p.api("bare", v1alpha1.ApiSpec{Draft: v1alpha1.Exposure{Protection: v1alpha1.ProtectionProtected}})

	// The first Key of an API is for its environment.
	var made KeyCreated
	p.call("POST", "/apis/orders/keys", `{"name":"shop"}`, http.StatusCreated, &made)
	if value(made.Key.Environment) != "staging" {
		t.Errorf("key = %+v", made.Key)
	}
	p.refused("POST", "/apis/bare/keys", `{"name":"lab"}`, http.StatusUnprocessableEntity, ProblemCodeValidationFailed)

	p.refused("POST", "/consumers/shop/keys", `{}`, http.StatusUnprocessableEntity, ProblemCodeValidationFailed)
	p.refused("POST", "/consumers/shop/keys", `{"environment":"moon"}`, http.StatusUnprocessableEntity, ProblemCodeValidationFailed)
	var production KeyCreated
	p.call("POST", "/consumers/shop/keys", `{"environment":"production"}`, http.StatusCreated, &production)

	// The API lists only the Keys that open it.
	access := p.get("orders").Access
	if len(access) != 1 || len(access[0].Keys) != 1 || access[0].Keys[0].Id != made.Key.Id {
		t.Errorf("access = %+v", access)
	}

	var replaced KeyCreated
	p.refused("POST", "/consumers/shop/keys/"+made.Key.Id+"/replace", `{"environment":"production"}`,
		http.StatusUnprocessableEntity, ProblemCodeValidationFailed)
	p.call("POST", "/consumers/shop/keys/"+made.Key.Id+"/replace", `{}`, http.StatusCreated, &replaced)
	if value(replaced.Key.Environment) != "staging" {
		t.Errorf("replacement = %+v", replaced.Key)
	}
	var me Me
	p.call("GET", "/me", "", http.StatusOK, &me)
	if me.Environments == nil || !slices.Equal(*me.Environments, []string{"test", "staging", "production"}) {
		t.Errorf("environments = %v", me.Environments)
	}

	if me.Version != "0.4.1" || me.Update == nil || me.Update.Version != "0.5.0" {
		t.Errorf("version = %s, update = %+v", me.Version, me.Update)
	}

	plain := newPanel(t)
	plain.call("POST", "/consumers", `{"name":"shop"}`, http.StatusCreated, nil)
	plain.refused("POST", "/consumers/shop/keys", `{"environment":"staging"}`, http.StatusUnprocessableEntity, ProblemCodeValidationFailed)
	plain.call("POST", "/consumers/shop/keys", `{}`, http.StatusCreated, nil)
}
