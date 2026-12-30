// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller_test

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// A Key revoked while Varco was stopped, and one revoked while it looks at every API for
// the first time, do not wait for the others, which all have a status to be written. And
// the others are not forgotten.
func TestARevokedKeyDoesNotWaitForTheOtherAPIs(t *testing.T) {
	const many = 60
	f := newAgentgatewayFixture(t)
	f.consumer("shop")
	f.key("before", "shop", "a")
	f.key("during", "shop", "b")
	f.key("valid", "shop", "c")
	f.deployProtected("orders", protectedExposure("/orders"))
	f.grant("orders", "shop")
	f.mustReconcile("orders")
	for i := range many {
		name := fmt.Sprintf("api-%03d", i)
		f.api(name, protectedExposure("/"+name))
	}
	version := func(o client.Object) int {
		t.Helper()
		n, err := strconv.Atoi(o.GetResourceVersion())
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	// looked counts the others whose Keys, none, were written between two moments: that is
	// done once.
	looked := func(from, to int) (count int) {
		t.Helper()
		var keys corev1.ConfigMapList
		if err := kube.List(t.Context(), &keys, client.InNamespace(f.namespace)); err != nil {
			t.Fatal(err)
		}
		for i := range keys.Items {
			if one := &keys.Items[i]; strings.HasPrefix(one.Name, "varco-api-") && from < version(one) && version(one) < to {
				count++
			}
		}
		return count
	}
	const end = int(^uint(0) >> 1)
	var written int
	without := func(digits ...string) func() bool {
		var want []string
		for _, d := range digits {
			want = append(want, hash(d))
		}
		return func() bool {
			keys := f.mustObject(configMapGVK, keysOf("orders"))
			written = version(keys)
			return slices.Equal(hashesOf(t, f.keysData("orders")), want)
		}
	}

	// Varco stopped right after it said that the Key is being revoked: the start finds
	// nothing to change in it that would put its API in the queue again.
	f.deleteKey("before")
	f.consumerRound("shop")
	for _, key := range []string{"before", "during", "valid"} {
		f.keyRound(key)
	}
	start(t, restConfig, f.options)
	// As at every start: what is found of the Gateways puts every API in the queue again,
	// in the order of their names.
	gone := without("b", "c")
	eventually(t, "the Key revoked before the start to go", func() bool {
		f.gateways.replace(f.gateways.List()[0])
		return gone()
	})
	if n := looked(0, written); n > 0 {
		t.Errorf("%d APIs were looked at before the one of the revoked Key", n)
	}

	eventually(t, "some of the others", func() bool { return looked(0, end) >= 5 })
	f.deleteKey("during")
	k, there := f.keyExists("during")
	if !there {
		t.Fatal("the Key went before the Gateway was told")
	}
	revoked := version(k)
	if left := many - looked(0, end); left < many/2 {
		t.Fatalf("only %d APIs were left to look at: it proves nothing", left)
	}
	eventually(t, "the Key revoked meanwhile to go", without("c"))
	if n := looked(revoked, written); n > 10 {
		t.Errorf("%d APIs were looked at between the revocation and its effect", n)
	}
	for done := looked(0, end); done < many; done = looked(0, end) {
		eventually(t, "the others", func() bool { return looked(0, end) >= min(many, done+5) })
	}
}
