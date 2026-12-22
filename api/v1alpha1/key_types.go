// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

// KeySpec identifies a credential without holding it. The value of a key is
// never stored.
type KeySpec struct {
	// ConsumerName is the Consumer the key belongs to.
	ConsumerName ConsumerName `json:"consumerName"`
	// Hash is the SHA-256 of the exact bytes of the value.
	//
	// +kubebuilder:validation:Pattern=`^sha256:[0-9a-f]{64}$`
	Hash string `json:"hash"`
	// Prefix holds the first characters of the value, to recognise it. It is
	// kept short so that it can never hold a whole key.
	//
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=12
	// +kubebuilder:validation:Pattern=`^[!-~]+$`
	Prefix string `json:"prefix"`
	// +kubebuilder:validation:MaxLength=200
	// +optional
	Note string `json:"note,omitempty"`
	// CreatedBy is the person who created the key through the panel.
	//
	// +kubebuilder:validation:MaxLength=1024
	// +optional
	CreatedBy string `json:"createdBy,omitempty"`
}

// KeyState tells whether a key is accepted by the deployed protected APIs of its
// Consumer.
//
// +kubebuilder:validation:Enum=waiting;active;error;revoking
type KeyState string

// The states of a key.
const (
	KeyStateWaiting  KeyState = "waiting"
	KeyStateActive   KeyState = "active"
	KeyStateError    KeyState = "error"
	KeyStateRevoking KeyState = "revoking"
)

// KeyStatus is what the controller observed.
type KeyStatus struct {
	// State is absent until the controller has seen the key.
	//
	// +optional
	State KeyState `json:"state,omitempty"`
	// +optional
	Reason *Reason `json:"reason,omitempty"`
}

// Key is a credential of a Consumer. It can be revoked, by deleting it, but not
// changed.
//
// +kubebuilder:object:root=true
// +kubebuilder:resource:scope=Namespaced
// +kubebuilder:subresource:status
// +kubebuilder:metadata:annotations="helm.sh/resource-policy=keep"
// +kubebuilder:printcolumn:name="Consumer",type=string,JSONPath=`.spec.consumerName`
// +kubebuilder:printcolumn:name="Prefix",type=string,JSONPath=`.spec.prefix`
// +kubebuilder:printcolumn:name="State",type=string,JSONPath=`.status.state`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
type Key struct {
	metav1.TypeMeta `json:",inline"`
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="a key cannot be changed"
	Spec KeySpec `json:"spec"`
	// +optional
	Status KeyStatus `json:"status,omitzero"`
}

// KeyList is a list of Keys.
//
// +kubebuilder:object:root=true
type KeyList struct {
	metav1.TypeMeta `json:",inline"`
	// +optional
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []Key `json:"items"`
}
