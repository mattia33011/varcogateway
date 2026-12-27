// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

// Protection tells who may call an API.
//
// +kubebuilder:validation:Enum=protected;public
type Protection string

// The kinds of protection.
const (
	// ProtectionProtected answers only Consumers with an Access.
	ProtectionProtected Protection = "protected"
	// ProtectionPublic answers without a Key.
	ProtectionPublic Protection = "public"
)

// BackendType selects the destination of an API.
//
// +kubebuilder:validation:Enum=service;external
type BackendType string

// The types of backend.
const (
	// BackendTypeService is a Service of the cluster.
	BackendTypeService BackendType = "service"
	// BackendTypeExternal is a host outside the cluster.
	BackendTypeExternal BackendType = "external"
)

// RateLimitUnit is the period of a rate limit.
//
// +kubebuilder:validation:Enum=second;minute
type RateLimitUnit string

// The units of a rate limit.
const (
	RateLimitPerSecond RateLimitUnit = "second"
	RateLimitPerMinute RateLimitUnit = "minute"
)

// Hostname is an exact lowercase host name, without wildcard, scheme or port.
//
// +kubebuilder:validation:MaxLength=253
// +kubebuilder:validation:Pattern=`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`
type Hostname string

// Path is an absolute URL path that an HTTPRoute accepts.
//
// +kubebuilder:validation:MaxLength=1024
// +kubebuilder:validation:Pattern=`^/([-A-Za-z0-9/._~!$&'()*+,;=:@]|%[0-9a-fA-F]{2})*$`
// +kubebuilder:validation:XValidation:rule="!self.contains('//') && !self.contains('/./') && !self.contains('/../') && !self.endsWith('/.') && !self.endsWith('/..')",message="must not contain empty, '.' or '..' segments"
// +kubebuilder:validation:XValidation:rule="!self.contains('%2f') && !self.contains('%2F')",message="must not contain an encoded slash"
// +kubebuilder:validation:XValidation:rule="!self.matches('/([.]|%2[eE]){1,2}(/|$)')",message="must not contain encoded '.' or '..' segments"
// +kubebuilder:validation:XValidation:rule="!self.matches('%([01][0-9a-fA-F]|7[fF]|5[cC])')",message="must not contain an encoded backslash or control character"
type Path string

// NamespaceName is the name of a namespace.
//
// +kubebuilder:validation:MaxLength=63
// +kubebuilder:validation:Pattern=`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`
type NamespaceName string

// Port is a TCP port.
//
// +kubebuilder:validation:Minimum=1
// +kubebuilder:validation:Maximum=65535
type Port int32

// GatewayRef names a Gateway.
type GatewayRef struct {
	Namespace NamespaceName `json:"namespace"`
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*$`
	Name string `json:"name"`
}

// Address is where an API is exposed.
type Address struct {
	// +optional
	Gateway *GatewayRef `json:"gateway,omitempty"`
	// +optional
	Host Hostname `json:"host,omitempty"`
	// +optional
	PathPrefix Path `json:"pathPrefix,omitempty"`
}

// ServiceBackend is a Service of the cluster.
type ServiceBackend struct {
	// +optional
	Namespace NamespaceName `json:"namespace,omitempty"`
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`
	// +optional
	Name string `json:"name,omitempty"`
	// +optional
	Port Port `json:"port,omitempty"`
}

// ExternalBackend is a host outside the cluster.
type ExternalBackend struct {
	// +optional
	Host Hostname `json:"host,omitempty"`
	// +optional
	Port Port `json:"port,omitempty"`
	// TLS is on unless turned off. It is a pointer so that false is sent to the
	// server instead of being taken for an absent value.
	//
	// +kubebuilder:default=true
	// +optional
	TLS *bool `json:"tls,omitempty"`
}

// Backend is the single destination of an API. Only the object matching the type
// is used.
type Backend struct {
	Type BackendType `json:"type"`
	// +optional
	Service *ServiceBackend `json:"service,omitempty"`
	// +optional
	External *ExternalBackend `json:"external,omitempty"`
}

// RateLimit caps the requests of a whole API.
type RateLimit struct {
	// +kubebuilder:validation:Minimum=1
	Requests int32         `json:"requests"`
	Unit     RateLimitUnit `json:"unit"`
}

// CORSOrigin is an origin as browsers send it, or `*` for all of them.
//
// +kubebuilder:validation:MaxLength=253
// +kubebuilder:validation:Pattern=`^(\*|https?://[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*(:[0-9]{1,5})?)$`
type CORSOrigin string

// CORSMethod is a method that a browser may be allowed to use.
//
// +kubebuilder:validation:Enum=GET;HEAD;POST;PUT;PATCH;DELETE;OPTIONS
type CORSMethod string

// CORSHeader is the name of a header, or `*` for all of them.
//
// +kubebuilder:validation:MinLength=1
// +kubebuilder:validation:MaxLength=256
// +kubebuilder:validation:Pattern=`^[A-Za-z0-9!#$%&'*+.^_|~-]+$`
type CORSHeader string

// CORS lets web pages of other origins call an API from the browser: the
// Gateway answers the preflight by itself, before it asks for a Key, and adds the
// headers that let the page read the answers. It opens nothing: the request that
// follows needs its Key.
type CORS struct {
	// +listType=set
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=64
	// +kubebuilder:validation:XValidation:rule="!self.exists(o, o == '*') || self.size() == 1",message="* allows every origin: it must be alone"
	AllowedOrigins []CORSOrigin `json:"allowedOrigins"`
	// AllowedMethods, when absent, are all those of the enumeration.
	//
	// +listType=set
	// +kubebuilder:validation:MaxItems=7
	// +optional
	AllowedMethods []CORSMethod `json:"allowedMethods,omitempty"`
	// AllowedHeaders are the headers of the request, when absent Authorization
	// and Content-Type. A Protected API always allows Authorization, which
	// carries the Key.
	//
	// +listType=set
	// +kubebuilder:validation:MaxItems=63
	// +kubebuilder:validation:XValidation:rule="!self.exists(h, h == '*') || self.size() == 1",message="* allows every header: it must be alone"
	// +optional
	AllowedHeaders []CORSHeader `json:"allowedHeaders,omitempty"`
}

// Exposure holds the settings that become active with a deploy. Only their
// format is validated here: completeness, conflicts and what the configuration
// allows are checked at deploy and by the controller.
type Exposure struct {
	// +optional
	Address *Address `json:"address,omitempty"`
	// +optional
	Backend *Backend `json:"backend,omitempty"`
	// +kubebuilder:default=protected
	// +optional
	Protection Protection `json:"protection,omitempty"`
	// RateLimit is absent when there is no limit.
	//
	// +optional
	RateLimit *RateLimit `json:"rateLimit,omitempty"`
	// CORS, when absent, leaves the preflight to the backend; a Protected API
	// refuses it, as browsers send it without the Key.
	//
	// +optional
	CORS *CORS `json:"cors,omitempty"`
	// RewritePrefix replaces the path prefix. Absent means no rewrite.
	//
	// +optional
	RewritePrefix Path `json:"rewritePrefix,omitempty"`
	// TimeoutSeconds, when absent, leaves the behaviour of the implementation.
	// The maximum is the longest duration in seconds of an HTTPRoute.
	//
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=99999
	// +optional
	TimeoutSeconds int32 `json:"timeoutSeconds,omitempty"`
}

// Access allows a Consumer to call an API.
type Access struct {
	ConsumerName ConsumerName `json:"consumerName"`
}

// ApiSpec is what the operator wants.
type ApiSpec struct {
	// Draft is what gets edited.
	Draft Exposure `json:"draft"`
	// Deployed is the active copy, absent on a draft. Resources are generated
	// from it alone. A deploy copies the draft here; a withdraw removes it.
	//
	// +optional
	Deployed *Exposure `json:"deployed,omitempty"`
	// Access lists the allowed Consumers. It takes effect without a deploy.
	//
	// +listType=map
	// +listMapKey=consumerName
	// +optional
	Access []Access `json:"access,omitempty"`
	// PromotedFrom is the API of the environment before that this one follows: a
	// promotion of that API writes the draft of this one. Nothing is generated
	// from it.
	//
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`
	// +optional
	PromotedFrom string `json:"promotedFrom,omitempty"`
}

// ApiState is the state of an API in the cluster.
//
// +kubebuilder:validation:Enum=draft;waiting;ready;error;withdrawing;withdrawn;deleting
type ApiState string

// The states of an API.
const (
	// ApiStateDraft was never deployed.
	ApiStateDraft       ApiState = "draft"
	ApiStateWaiting     ApiState = "waiting"
	ApiStateReady       ApiState = "ready"
	ApiStateError       ApiState = "error"
	ApiStateWithdrawing ApiState = "withdrawing"
	// ApiStateWithdrawn was deployed, and exposes nothing any more.
	ApiStateWithdrawn ApiState = "withdrawn"
	ApiStateDeleting  ApiState = "deleting"
)

// Exposes tells whether something of the API may be in the cluster: neither a
// draft nor a withdrawn one, nor one that the controller has not seen yet.
func (s ApiState) Exposes() bool {
	return s != "" && s != ApiStateDraft && s != ApiStateWithdrawn
}

// AccessState is the state of an Access in the cluster.
//
// +kubebuilder:validation:Enum=waiting;active;error;removing
type AccessState string

// The states of an Access.
const (
	AccessStateWaiting  AccessState = "waiting"
	AccessStateActive   AccessState = "active"
	AccessStateError    AccessState = "error"
	AccessStateRemoving AccessState = "removing"
)

// AccessStatus is the state of one Access. A removed Access stays listed here
// until the cluster has caught up.
type AccessStatus struct {
	ConsumerName ConsumerName `json:"consumerName"`
	State        AccessState  `json:"state"`
	// +optional
	Reason *Reason `json:"reason,omitempty"`
}

// The conditions of an Api. They say what the operator should look at and never
// change the state: a ready API stays ready.
const (
	// ConditionBackendReady tells whether the Service of the deployed backend has
	// a ready endpoint on its port.
	ConditionBackendReady = "BackendReady"
	// ConditionCertificateValid tells whether the certificate of the HTTPS host
	// is good. It stays true, with the reason ExpiringSoon, for one that is about
	// to expire.
	ConditionCertificateValid = "CertificateValid"
	// ConditionKeysEncrypted tells whether the Gateway sends the Keys of a
	// Protected API encrypted to the service of Varco that checks them. It is
	// absent where the Gateway checks them itself. It stays true, with the reason
	// PolicyWasMissing, for some days after they travelled in clear, and with
	// ExpiringSoon for a certificate of the Operator that is about to expire.
	ConditionKeysEncrypted = "KeysEncrypted"
)

// The reasons of the conditions of an Api.
const (
	ConditionReasonEndpointsReady    = "EndpointsReady"
	ConditionReasonNoReadyEndpoints  = "NoReadyEndpoints"
	ConditionReasonServiceNotFound   = "ServiceNotFound"
	ConditionReasonNotChecked        = "NotChecked"
	ConditionReasonPermissionMissing = "PermissionMissing"
	ConditionReasonValid             = "Valid"
	ConditionReasonExpiringSoon      = "ExpiringSoon"
	ConditionReasonInvalid           = "Invalid"
	ConditionReasonUnreachable       = "GatewayUnreachable"
	ConditionReasonEncrypted         = "Encrypted"
	ConditionReasonPolicyNotInPlace  = "PolicyNotInPlace"
	ConditionReasonPolicyWasMissing  = "PolicyWasMissing"
)

// CertificateDates are those of the certificate that ends first in the chain the
// host serves, without the root.
type CertificateDates struct {
	// Host is the host they are about.
	Host      Hostname    `json:"host"`
	NotBefore metav1.Time `json:"notBefore"`
	NotAfter  metav1.Time `json:"notAfter"`
	// Intermediate is true when that is not the certificate of the host but one
	// of the chain above it.
	//
	// +optional
	Intermediate bool `json:"intermediate,omitempty"`
}

// ApiStatus is what the controller observed.
type ApiStatus struct {
	// ObservedGeneration is the generation the status describes. An older one
	// must not be reported as a success.
	//
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
	// State is absent until the controller has seen the API.
	//
	// +optional
	State ApiState `json:"state,omitempty"`
	// +optional
	Reason *Reason `json:"reason,omitempty"`
	// PreviousAddress is the address of the previous version, present while it
	// still answers after a deploy that changed gateway, host or path prefix:
	// while the new version is prepared and verified, and, without a time
	// limit, if its preparation fails.
	//
	// +optional
	PreviousAddress *Address `json:"previousAddress,omitempty"`
	// ObservedDeployRequest is the last deploy request (the annotation
	// varcogateway.dev/deploy-request) the controller took into account. A route
	// taken away because it answered without a key is written again only for a
	// request that differs from this one.
	//
	// +optional
	ObservedDeployRequest string `json:"observedDeployRequest,omitempty"`
	// +listType=map
	// +listMapKey=consumerName
	// +optional
	Access []AccessStatus `json:"access,omitempty"`
	// Conditions describe what is deployed, never the pending changes. A draft
	// has none.
	//
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
	// Certificate holds the dates last seen of the certificate of the HTTPS host,
	// also while the Gateway cannot be reached.
	//
	// +optional
	Certificate *CertificateDates `json:"certificate,omitempty"`
}

// Api is a host and a path prefix exposed on a Gateway, forwarding to a single
// backend.
//
// +kubebuilder:object:root=true
// +kubebuilder:resource:scope=Namespaced
// +kubebuilder:subresource:status
// +kubebuilder:metadata:annotations="helm.sh/resource-policy=keep"
// +kubebuilder:printcolumn:name="State",type=string,JSONPath=`.status.state`
// +kubebuilder:printcolumn:name="Protection",type=string,JSONPath=`.spec.deployed.protection`
// +kubebuilder:printcolumn:name="Host",type=string,JSONPath=`.spec.deployed.address.host`
// +kubebuilder:printcolumn:name="Path",type=string,JSONPath=`.spec.deployed.address.pathPrefix`
// +kubebuilder:printcolumn:name="Draft Host",type=string,priority=1,JSONPath=`.spec.draft.address.host`
// +kubebuilder:printcolumn:name="Draft Path",type=string,priority=1,JSONPath=`.spec.draft.address.pathPrefix`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
// +kubebuilder:validation:XValidation:rule="size(self.metadata.name) <= 63 && self.metadata.name.matches('^[a-z0-9]([a-z0-9-]*[a-z0-9])?$')",message="the name must be lowercase letters, digits and dashes, at most 63 characters"
type Api struct {
	metav1.TypeMeta `json:",inline"`
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	Spec ApiSpec `json:"spec"`
	// +optional
	Status ApiStatus `json:"status,omitzero"`
}

// ApiList is a list of APIs.
//
// +kubebuilder:object:root=true
type ApiList struct {
	metav1.TypeMeta `json:",inline"`
	// +optional
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []Api `json:"items"`
}
