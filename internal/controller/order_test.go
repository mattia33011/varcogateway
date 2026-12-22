// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/mattia33011/varcogateway/internal/driver"
)

func stored(kind, name string, cites ...driver.Reference) *unstructured.Unstructured {
	o := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "example.org/v1", "kind": kind, "metadata": map[string]any{"name": name, "namespace": "ns"},
	}}
	if len(cites) > 0 {
		o.SetAnnotations(map[string]string{ReferencesAnnotation: referencesOf(cites)})
	}
	return o
}

func namesOf(layers [][]*unstructured.Unstructured) [][]string {
	var result [][]string
	for _, layer := range layers {
		var one []string
		for _, o := range layer {
			one = append(one, o.GetName())
		}
		result = append(result, one)
	}
	return result
}

// Whatever order the cluster lists them in, what cites goes before what is
// cited, through any number of steps.
func TestDeletionOrderFollowsTheCitations(t *testing.T) {
	keys := stored("Keys", "keys")
	policy := stored("Policy", "policy", driver.Reference{GroupKind: keys.GroupVersionKind().GroupKind(), Name: "keys"})
	chain := stored("Chain", "chain", driver.Reference{GroupKind: policy.GroupVersionKind().GroupKind(), Name: "policy"})
	alone := stored("Alone", "alone")

	for _, in := range [][]*unstructured.Unstructured{
		{keys, policy, chain, alone}, {alone, chain, policy, keys}, {policy, keys, alone, chain},
	} {
		got := namesOf(inDeletionOrder(in))
		if len(got) != 3 || len(got[2]) != 1 || got[2][0] != "keys" || len(got[1]) != 1 || got[1][0] != "policy" {
			t.Errorf("layers = %v", got)
		}
		if len(got[0]) != 2 { // the chain, and what cites nothing and is cited by nothing
			t.Errorf("first layer = %v", got[0])
		}
	}
}

// A cycle that a driver may not declare does not make deletion wait forever.
func TestDeletionOrderEndsOnACycle(t *testing.T) {
	a := stored("A", "a", driver.Reference{GroupKind: stored("B", "b").GroupVersionKind().GroupKind(), Name: "b"})
	b := stored("B", "b", driver.Reference{GroupKind: a.GroupVersionKind().GroupKind(), Name: "a"})
	if got := namesOf(inDeletionOrder([]*unstructured.Unstructured{a, b})); len(got) != 1 || len(got[0]) != 2 {
		t.Errorf("layers = %v", got)
	}
}

// What nothing says it cites is deleted at once: resources written before
// citations were recorded.
func TestNothingCitedWithoutAnnotation(t *testing.T) {
	if got := namesOf(inDeletionOrder([]*unstructured.Unstructured{stored("A", "a"), stored("B", "b")})); len(got) != 1 {
		t.Errorf("layers = %v", got)
	}
}
