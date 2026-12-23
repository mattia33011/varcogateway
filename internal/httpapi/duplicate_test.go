// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"net/http"
	"slices"
	"testing"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
)

func TestDuplicateAPI(t *testing.T) {
	p := newPanel(t)
	saved := p.exposure("/orders", v1alpha1.ProtectionPublic)
	saved.RewritePrefix, saved.TimeoutSeconds = "/v1", 20
	deployed := p.exposure("/old", v1alpha1.ProtectionPublic)
	p.api("orders", v1alpha1.ApiSpec{
		Draft: *saved, Deployed: deployed, Access: []v1alpha1.Access{{ConsumerName: "shop"}},
	})

	var got Api
	p.call("POST", "/apis/orders/duplicate", `{"name":"orders-v2"}`, http.StatusCreated, &got)
	if got.Name != "orders-v2" || got.Deployed {
		t.Errorf("answer = %+v", got)
	}
	// The saved settings, not those deployed, without what opens an API.
	spec := p.resource("orders-v2").Spec
	if spec.Deployed != nil || len(spec.Access) != 0 || spec.Draft.Protection != v1alpha1.ProtectionProtected ||
		spec.Draft.Address.PathPrefix != "" || spec.Draft.Address.Host != "api.example.test" ||
		spec.Draft.RewritePrefix != "/v1" || spec.Draft.TimeoutSeconds != 20 || spec.Draft.Backend.Service.Name != "orders" {
		t.Errorf("spec = %+v", spec)
	}
	if original := p.resource("orders").Spec; original.Draft.Address.PathPrefix != "/orders" || original.Draft.Protection != v1alpha1.ProtectionPublic {
		t.Errorf("the original changed: %+v", original)
	}
	p.refused("POST", "/apis/orders/duplicate", `{"name":"orders-v2"}`, http.StatusConflict, ProblemCodeNameTaken)
	p.refused("POST", "/apis/orders/duplicate", `{"name":"orders"}`, http.StatusConflict, ProblemCodeNameTaken)
	p.refused("POST", "/apis/nothing/duplicate", `{"name":"other"}`, http.StatusNotFound, ProblemCodeNotFound)
	if log := entries(t, p.db); !slices.Contains(log, "api.duplicate api name=orders-v2 related=orders success") {
		t.Errorf("history = %q", log)
	}

	// An empty draft can be duplicated too.
	p.api("sketch", v1alpha1.ApiSpec{Draft: v1alpha1.Exposure{Protection: v1alpha1.ProtectionProtected}})
	p.call("POST", "/apis/sketch/duplicate", `{"name":"sketch-2"}`, http.StatusCreated, nil)
}

func TestAnAPIBeingDeletedIsNotDuplicated(t *testing.T) {
	c := newCrowd(t)
	c.retire()
	c.refused("olga", "POST", "/apis/retiring/duplicate", `{"name":"again"}`, http.StatusConflict, ProblemCodeResourceDeleting)
}
