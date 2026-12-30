// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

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
	// ExpiresAt is when the key stops being accepted. It can be added or brought
	// forward, never postponed or taken away. Absent means no expiry.
	//
	// +optional
	ExpiresAt *metav1.Time `json:"expiresAt,omitempty"`
	// Replaces is the name of the key this one was made in the place of.
	//
	// +kubebuilder:validation:MaxLength=253
	// +optional
	Replaces string `json:"replaces,omitempty"`
	// Environment is the only environment whose APIs accept the key. Absent means
	// that those of every environment do.
	//
	// +optional
	Environment EnvironmentName `json:"environment,omitempty"`
}

// KeyState tells whether a key is accepted by the deployed protected APIs of its
// Consumer.
//
// +kubebuilder:validation:Enum=waiting;active;error;revoking;expired
type KeyState string

// The states of a key.
const (
	KeyStateWaiting  KeyState = "waiting"
	KeyStateActive   KeyState = "active"
	KeyStateError    KeyState = "error"
	KeyStateRevoking KeyState = "revoking"
	// KeyStateExpired is final: no Gateway accepts the key any more.
	KeyStateExpired KeyState = "expired"
)

// KeyStatus is what the controller observed.
type KeyStatus struct {
	// State is absent until the controller has seen the key.
	//
	// +optional
	State KeyState `json:"state,omitempty"`
	// +optional
	Reason *Reason `json:"reason,omitempty"`
	// LastUsedOn is the last day, in UTC, on which a Gateway let a request with the
	// key in: the day alone, and no history. The verifier writes it.
	//
	// +kubebuilder:validation:Pattern=`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`
	// +optional
	LastUsedOn string `json:"lastUsedOn,omitempty"`
	// UseKnownSince is the day, in UTC, from which every Gateway that accepts the
	// key tells its use. Absent when one of them does not: the key may then be in
	// use whatever lastUsedOn says.
	//
	// +kubebuilder:validation:Pattern=`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`
	// +optional
	UseKnownSince string `json:"useKnownSince,omitempty"`
}

// Key is a credential of a Consumer. It can be revoked, by deleting it, and its
// expiry can be brought forward: nothing else of it can be changed.
//
// +kubebuilder:object:root=true
// +kubebuilder:resource:scope=Namespaced
// +kubebuilder:subresource:status
// +kubebuilder:metadata:annotations="helm.sh/resource-policy=keep"
// +kubebuilder:printcolumn:name="Consumer",type=string,JSONPath=`.spec.consumerName`
// +kubebuilder:printcolumn:name="Prefix",type=string,JSONPath=`.spec.prefix`
// +kubebuilder:printcolumn:name="State",type=string,JSONPath=`.status.state`
// +kubebuilder:printcolumn:name="Expires",type=string,format=date-time,JSONPath=`.spec.expiresAt`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
type Key struct {
	metav1.TypeMeta `json:",inline"`
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// +kubebuilder:validation:XValidation:rule="self.consumerName == oldSelf.consumerName && self.hash == oldSelf.hash && self.prefix == oldSelf.prefix",message="a key cannot be changed"
	// +kubebuilder:validation:XValidation:rule="has(self.note) == has(oldSelf.note) && (!has(self.note) || self.note == oldSelf.note)",message="a key cannot be changed"
	// +kubebuilder:validation:XValidation:rule="has(self.createdBy) == has(oldSelf.createdBy) && (!has(self.createdBy) || self.createdBy == oldSelf.createdBy)",message="a key cannot be changed"
	// +kubebuilder:validation:XValidation:rule="has(self.replaces) == has(oldSelf.replaces) && (!has(self.replaces) || self.replaces == oldSelf.replaces)",message="a key cannot be changed"
	// +kubebuilder:validation:XValidation:rule="has(self.environment) == has(oldSelf.environment) && (!has(self.environment) || self.environment == oldSelf.environment)",message="a key cannot be changed"
	// +kubebuilder:validation:XValidation:rule="!has(oldSelf.expiresAt) || (has(self.expiresAt) && self.expiresAt <= oldSelf.expiresAt)",message="the expiry of a key can only be brought forward"
	Spec KeySpec `json:"spec"`
	// +optional
	Status KeyStatus `json:"status,omitzero"`
}

// Expired tells whether the expiry of a key has passed.
func (k *Key) Expired(now time.Time) bool {
	return k.Spec.ExpiresAt != nil && !now.Before(k.Spec.ExpiresAt.Time)
}

// Opens tells whether the key is for the APIs of an environment, empty for a
// Gateway that belongs to none.
func (k *Key) Opens(environment string) bool {
	return k.Spec.Environment == "" || string(k.Spec.Environment) == environment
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
