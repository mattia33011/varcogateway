// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"testing"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/driver"
	"github.com/mattia33011/varcogateway/internal/driver/keysmap"
)

// The server does not keep the empty data of the ConfigMap of an API without
// Keys: that is no reason to write it again at every round. A hash that is there
// and should not be is.
func TestRevertGeneratedOfAnEmptyConfigMap(t *testing.T) {
	api := &v1alpha1.Api{}
	api.Name, api.Namespace, api.UID = "orders", "apim", "11111111-2222-3333-4444-555555555555"
	want := wanted(api, driver.Resource{Object: keysmap.Build("apim", "varco-orders", nil, nil)}, ofRoute, "varco-orders")

	live := want.DeepCopy()
	// The first time it adds what is not of a driver, as the finalizer.
	revertGenerated(api, live, want, ofRoute)
	delete(live.Object, "data")
	if revertGenerated(api, live, want, ofRoute) {
		t.Error("an empty ConfigMap is written again")
	}

	live.Object["data"] = map[string]any{"old": "a revoked Key"}
	if !revertGenerated(api, live, want, ofRoute) {
		t.Fatal("the last Key is not taken away")
	}
	if data, _ := live.Object["data"].(map[string]any); len(data) != 0 {
		t.Errorf("data = %v", data)
	}
}
