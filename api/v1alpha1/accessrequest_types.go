// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

// DecisionValue is how a request was decided.
//
// +kubebuilder:validation:Enum=approved;rejected;withdrawn
type DecisionValue string

// The decisions on a request.
const (
	DecisionApproved  DecisionValue = "approved"
	DecisionRejected  DecisionValue = "rejected"
	DecisionWithdrawn DecisionValue = "withdrawn"
)

// Decision is what an approver or the requester decided. It is written once.
type Decision struct {
	Value DecisionValue `json:"value"`
	// DecidedBy is the identity of the person who decided.
	//
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=1024
	DecidedBy string `json:"decidedBy"`
	// Reason is the explanation of the person who decided.
	//
	// +kubebuilder:validation:MaxLength=500
	// +optional
	Reason string `json:"reason,omitempty"`
}

// AccessRequestSpec is written by Varco only. Everything is fixed at creation,
// except the decision, which is set once.
//
// +kubebuilder:validation:XValidation:rule="self.apiName == oldSelf.apiName",message="the API of a request cannot be changed"
// +kubebuilder:validation:XValidation:rule="self.application == oldSelf.application",message="the application of a request cannot be changed"
// +kubebuilder:validation:XValidation:rule="self.requester == oldSelf.requester",message="the requester of a request cannot be changed"
// +kubebuilder:validation:XValidation:rule="has(self.reason) == has(oldSelf.reason) && (!has(self.reason) || self.reason == oldSelf.reason)",message="the reason of a request cannot be changed"
// +kubebuilder:validation:XValidation:rule="!has(oldSelf.decision) || (has(self.decision) && self.decision == oldSelf.decision)",message="a request that was decided cannot be decided again"
type AccessRequestSpec struct {
	// APIName is the Api the application asks to call.
	APIName ConsumerName `json:"apiName"`
	// Application is the name of the Consumer that the approval creates or
	// reuses, in the form of the name of a Consumer.
	Application ConsumerName `json:"application"`
	// Reason is why the requester asks.
	//
	// +kubebuilder:validation:MaxLength=500
	// +optional
	Reason string `json:"reason,omitempty"`
	// Requester is the identity of the person who asks, which becomes the owner
	// of the Consumer. Varco sets it, never the client.
	//
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=1024
	Requester string `json:"requester"`
	// Decision is absent while the request is pending.
	//
	// +optional
	Decision *Decision `json:"decision,omitempty"`
}

// RequestState is the state of a request.
//
// +kubebuilder:validation:Enum=pending;approved;rejected;withdrawn
type RequestState string

// The states of a request.
const (
	RequestStatePending   RequestState = "pending"
	RequestStateApproved  RequestState = "approved"
	RequestStateRejected  RequestState = "rejected"
	RequestStateWithdrawn RequestState = "withdrawn"
)

// AccessRequestStatus is what the controller observed.
type AccessRequestStatus struct {
	// State is absent until the controller has seen the request.
	//
	// +optional
	State RequestState `json:"state,omitempty"`
	// ConsumerName is the Consumer that the approval created or reused.
	//
	// +optional
	ConsumerName ConsumerName `json:"consumerName,omitempty"`
	// DecidedAt is when the controller first saw the request decided and
	// applied: the retention of decided requests counts from it.
	//
	// +optional
	DecidedAt *metav1.Time `json:"decidedAt,omitempty"`
	// Reason explains an error that the controller retries, with the same
	// conditions as the status of an Api.
	//
	// +optional
	Reason *Reason `json:"reason,omitempty"`
}

// AccessRequest is the request of a Developer to call an API with an
// application. Varco writes it, the controller applies the approval.
//
// +kubebuilder:object:root=true
// +kubebuilder:resource:scope=Namespaced
// +kubebuilder:subresource:status
// +kubebuilder:metadata:annotations="helm.sh/resource-policy=keep"
// +kubebuilder:printcolumn:name="Api",type=string,JSONPath=`.spec.apiName`
// +kubebuilder:printcolumn:name="Application",type=string,JSONPath=`.spec.application`
// +kubebuilder:printcolumn:name="State",type=string,JSONPath=`.status.state`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
type AccessRequest struct {
	metav1.TypeMeta `json:",inline"`
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	Spec AccessRequestSpec `json:"spec"`
	// +optional
	Status AccessRequestStatus `json:"status,omitzero"`
}

// AccessRequestList is a list of AccessRequests.
//
// +kubebuilder:object:root=true
type AccessRequestList struct {
	metav1.TypeMeta `json:",inline"`
	// +optional
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []AccessRequest `json:"items"`
}
