// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

// Package v1alpha1 holds the resources of Varco: Api, Consumer, Key and
// AccessRequest. The
// values of their enumerations and the reason codes are those of the contract in
// api/openapi.yaml.
//
// The definitions are written under the templates of the Helm chart: they must
// stay plain YAML, so no comment on a type or field may contain two opening
// braces.
//
// +kubebuilder:object:generate=true
// +groupName=varcogateway.dev
package v1alpha1

//go:generate go tool controller-gen object:headerFile=boilerplate.go.txt paths=.
//go:generate go tool controller-gen crd paths=. output:crd:artifacts:config=../../deploy/chart/templates/crds
