// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

// AnnotationDeployRequest is set on an Api by every deploy the person asks for,
// to a value that is new each time, even when the deployed version is the same.
// The controller compares it with status.observedDeployRequest: a request it has
// not honoured yet lets a route that was taken away be written once more. It
// lives on the Api, so a restart forgets nothing, and a resync alone changes
// nothing. An annotation does not change the generation.
const AnnotationDeployRequest = "varcogateway.dev/deploy-request"

// ConsumerName is the name of a Consumer resource.
//
// +kubebuilder:validation:MaxLength=63
// +kubebuilder:validation:Pattern=`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`
type ConsumerName string

// EnvironmentName is the name of an environment of the configuration, such as
// `staging`.
//
// +kubebuilder:validation:MaxLength=63
// +kubebuilder:validation:Pattern=`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`
type EnvironmentName string

// ReasonCode is the stable code of a reason, as listed in the contract.
//
// +kubebuilder:validation:Enum=incomplete;invalidResource;notDeployed;noDeployedApi;apiPublic;waitingForController;gatewayUnavailable;gatewayUnreachable;certificateInvalid;hostNotAllowed;backendNamespaceNotAllowed;backendNotFound;referenceGrantMissing;capabilityUnsupported;addressConflict;hostInUse;foreignPolicy;policyRejected;policyPartiallyValid;probeFailed;publicSubpath;apiUnavailable;nameInUse;apiNotRequestable
type ReasonCode string

// The reason codes of the contract.
const (
	ReasonIncomplete                 ReasonCode = "incomplete"
	ReasonInvalidResource            ReasonCode = "invalidResource"
	ReasonNotDeployed                ReasonCode = "notDeployed"
	ReasonNoDeployedAPI              ReasonCode = "noDeployedApi"
	ReasonAPIPublic                  ReasonCode = "apiPublic"
	ReasonWaitingForController       ReasonCode = "waitingForController"
	ReasonGatewayUnavailable         ReasonCode = "gatewayUnavailable"
	ReasonGatewayUnreachable         ReasonCode = "gatewayUnreachable"
	ReasonCertificateInvalid         ReasonCode = "certificateInvalid"
	ReasonHostNotAllowed             ReasonCode = "hostNotAllowed"
	ReasonBackendNamespaceNotAllowed ReasonCode = "backendNamespaceNotAllowed"
	ReasonBackendNotFound            ReasonCode = "backendNotFound"
	ReasonReferenceGrantMissing      ReasonCode = "referenceGrantMissing"
	ReasonCapabilityUnsupported      ReasonCode = "capabilityUnsupported"
	ReasonAddressConflict            ReasonCode = "addressConflict"
	ReasonHostInUse                  ReasonCode = "hostInUse"
	ReasonForeignPolicy              ReasonCode = "foreignPolicy"
	ReasonPolicyRejected             ReasonCode = "policyRejected"
	ReasonPolicyPartiallyValid       ReasonCode = "policyPartiallyValid"
	ReasonProbeFailed                ReasonCode = "probeFailed"
	ReasonPublicSubpath              ReasonCode = "publicSubpath"
	ReasonAPIUnavailable             ReasonCode = "apiUnavailable"
	ReasonNameInUse                  ReasonCode = "nameInUse"
	ReasonAPINotRequestable          ReasonCode = "apiNotRequestable"
)

// Reason explains a state.
type Reason struct {
	Code ReasonCode `json:"code"`
	// Message is meant for people.
	//
	// +kubebuilder:validation:MinLength=1
	Message string `json:"message"`
	// Field is a path inside the exposure settings, such as
	// backend.service.port.
	//
	// +optional
	Field string `json:"field,omitempty"`
	// ReferenceGrantYAML is the manifest to apply, with referenceGrantMissing.
	//
	// +optional
	ReferenceGrantYAML string `json:"referenceGrantYaml,omitempty"`
	// Conditions are details read from the cluster.
	//
	// +listType=atomic
	// +optional
	Conditions []ClusterCondition `json:"conditions,omitempty"`
}

// ClusterCondition is a condition read from another resource of the cluster.
type ClusterCondition struct {
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Type      string `json:"type"`
	Status    string `json:"status"`
	// +optional
	Reason string `json:"reason,omitempty"`
	// +optional
	Message string `json:"message,omitempty"`
}
