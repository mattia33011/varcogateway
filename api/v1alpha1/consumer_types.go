// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

// ConsumerSpec is what Varco records about the person behind a Consumer. Both
// fields are optional: a Consumer without a spec, such as those made by
// Operators and those that existed before, keeps working and has no owner.
type ConsumerSpec struct {
	// Owner is the identity of the Developer who owns the application, as the
	// panel checks it: the prefix of the login (oidc: by default) and the
	// verified email. Varco sets it, never the client.
	//
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=1024
	// +optional
	Owner string `json:"owner,omitempty"`
	// MaxKeys is the number of Keys that an owner may hold at once for this
	// Consumer, not counting revoked ones. When absent, the default of the
	// configuration applies.
	//
	// +kubebuilder:validation:Minimum=1
	// +optional
	MaxKeys *int32 `json:"maxKeys,omitempty"`
}

// Consumer is an application that calls APIs with a Key. Its Keys refer to it,
// and each Api lists it among its accesses. It may record its owner and its
// limit of Keys.
//
// +kubebuilder:object:root=true
// +kubebuilder:resource:scope=Namespaced
// +kubebuilder:metadata:annotations="helm.sh/resource-policy=keep"
// +kubebuilder:validation:XValidation:rule="size(self.metadata.name) <= 63 && self.metadata.name.matches('^[a-z0-9]([a-z0-9-]*[a-z0-9])?$')",message="the name must be lowercase letters, digits and dashes, at most 63 characters"
type Consumer struct {
	metav1.TypeMeta `json:",inline"`
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// +optional
	Spec ConsumerSpec `json:"spec,omitzero"`
}

// ConsumerList is a list of Consumers.
//
// +kubebuilder:object:root=true
type ConsumerList struct {
	metav1.TypeMeta `json:",inline"`
	// +optional
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []Consumer `json:"items"`
}
