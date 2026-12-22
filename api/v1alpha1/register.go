// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// GroupVersion is the group and version of the resources of this package.
var GroupVersion = schema.GroupVersion{Group: "varcogateway.dev", Version: "v1alpha1"}

var schemeBuilder = runtime.NewSchemeBuilder(func(s *runtime.Scheme) error {
	s.AddKnownTypes(GroupVersion,
		&AccessRequest{}, &AccessRequestList{},
		&Api{}, &ApiList{},
		&Consumer{}, &ConsumerList{},
		&Key{}, &KeyList{},
	)
	metav1.AddToGroupVersion(s, GroupVersion)
	return nil
})

// AddToScheme registers the resources in a scheme.
var AddToScheme = schemeBuilder.AddToScheme
