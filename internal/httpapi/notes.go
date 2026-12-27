// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"context"
	"errors"
	"slices"
	"time"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/config"
	"github.com/mattia33011/varcogateway/internal/endpoints"
	"github.com/mattia33011/varcogateway/internal/expiry"
)

// What an operator should look at although the API is as it should be: a backend
// without endpoints, a certificate about to expire. Neither changes the state of
// an API, and neither prevents a deploy.

// downFor is how long a backend must have been without endpoints before it is
// told: it covers a quick restart, or a rollout that stops the old pods first.
const downFor = time.Minute

// serviceOf is the Service of an exposure, with its namespace; none for an
// external backend or an incomplete one.
func (o operations) serviceOf(e *v1alpha1.Exposure) (v1alpha1.ServiceBackend, bool) {
	if e == nil || e.Backend == nil || e.Backend.Type == v1alpha1.BackendTypeExternal ||
		e.Backend.Service == nil || e.Backend.Service.Name == "" || e.Backend.Service.Port == 0 {
		return v1alpha1.ServiceBackend{}, false
	}
	s := *e.Backend.Service
	if s.Namespace == "" {
		s.Namespace = v1alpha1.NamespaceName(o.namespace)
	}
	return s, true
}

// backendDown tells what the controller found, once it has lasted. A condition
// that the controller no longer confirms may be old: it is not repeated.
func (o operations) backendDown(api *v1alpha1.Api) *BackendDown {
	service, ok := o.serviceOf(api.Spec.Deployed)
	c := meta.FindStatusCondition(api.Status.Conditions, v1alpha1.ConditionBackendReady)
	if !ok || c == nil || c.Status != metav1.ConditionFalse ||
		o.now().Sub(c.LastTransitionTime.Time) < downFor || !o.controller.Confirmed(api.Namespace, api.Name) {
		return nil
	}
	return &BackendDown{
		Namespace: string(service.Namespace), Service: service.Name, Port: int(service.Port),
		Since: c.LastTransitionTime.UTC(), Missing: c.Reason == v1alpha1.ConditionReasonServiceNotFound,
	}
}

// keyEncryption tells what the controller found, unless nothing is wrong.
func (o operations) keyEncryption(api *v1alpha1.Api) *KeyEncryption {
	c := meta.FindStatusCondition(api.Status.Conditions, v1alpha1.ConditionKeysEncrypted)
	if c == nil || api.Spec.Deployed == nil || !o.controller.Confirmed(api.Namespace, api.Name) {
		return nil
	}
	problem, ok := map[string]KeyEncryptionProblem{
		v1alpha1.ConditionReasonPolicyNotInPlace: KeyEncryptionProblemPolicyNotInPlace,
		v1alpha1.ConditionReasonPolicyWasMissing: KeyEncryptionProblemPolicyWasMissing,
		v1alpha1.ConditionReasonInvalid:          KeyEncryptionProblemCertificateInvalid,
		v1alpha1.ConditionReasonExpiringSoon:     KeyEncryptionProblemCertificateExpiring,
	}[c.Reason]
	if !ok {
		return nil
	}
	return &KeyEncryption{Problem: problem, Message: c.Message}
}

// certificateExpiring works the warning out from the dates last seen, so that it
// stays while the Gateway cannot be reached. An expired certificate is not told
// here: its APIs are in error.
func (o operations) certificateExpiring(api *v1alpha1.Api) *CertificateExpiring {
	if api.Spec.Deployed == nil {
		return nil
	}
	return o.certificateOf(api, api.Spec.Deployed.Address)
}

// certificateOf is the warning about the host of an address, with the dates that
// an API of that host has seen.
func (o operations) certificateOf(api *v1alpha1.Api, a *v1alpha1.Address) *CertificateExpiring {
	dates := api.Status.Certificate
	if a == nil || a.Gateway == nil || dates == nil || dates.Host != a.Host ||
		!expiry.Soon(dates.NotBefore.Time, dates.NotAfter.Time, o.now()) {
		return nil
	}
	g, ok := o.gateways.Get(string(a.Gateway.Namespace), a.Gateway.Name)
	if !ok {
		return nil
	}
	i := slices.IndexFunc(g.Hosts, func(h config.Host) bool {
		return h.Name == string(a.Host) && h.Protocol == config.ProtocolHTTPS
	})
	if i < 0 {
		return nil
	}
	out := &CertificateExpiring{
		Host: string(a.Host), Gateway: GatewayRef{Namespace: g.Namespace, Name: g.Name},
		ExpiresAt: dates.NotAfter.UTC(), Intermediate: dates.Intermediate,
		Secret: g.Hosts[i].CertificateSecret, SecretNamespace: o.namespace,
	}
	// The first look that failed: until then the certificate was seen.
	c := meta.FindStatusCondition(api.Status.Conditions, v1alpha1.ConditionCertificateValid)
	if c != nil && c.Status == metav1.ConditionUnknown {
		out.LastCheckedAt = new(c.LastTransitionTime.UTC())
	}
	return out
}

// GetDeployNotes looks at the backend of the draft now, and repeats what another
// API of the host knows of its certificate. What cannot be read is not said:
// nothing here prevents a deploy.
func (o operations) GetDeployNotes(ctx context.Context, request GetDeployNotesRequestObject) (GetDeployNotesResponseObject, error) {
	cluster, err := o.reader()
	if err != nil {
		return nil, err
	}
	api, err := o.readAPI(ctx, cluster, request.ApiName)
	if err != nil {
		return nil, err
	}
	all, err := o.readAPIs(ctx, cluster)
	if err != nil {
		return nil, err
	}
	var out DeployNotes
	// The Services of a namespace that is not allowed are not looked at.
	if s, ok := o.serviceOf(&api.Spec.Draft); ok && slices.Contains(o.backendNamespaces, string(s.Namespace)) {
		found, err := endpoints.Look(ctx, cluster, string(s.Namespace), s.Name, int32(s.Port))
		if err != nil && !errors.Is(err, context.Canceled) {
			o.logger.WarnContext(ctx, "endpoints of a backend not read", "api", api.Name, "error", err)
		}
		if found == endpoints.None {
			out.BackendDown = &BackendDown{
				Namespace: string(s.Namespace), Service: s.Name, Port: int(s.Port), Since: o.now().UTC(),
			}
		}
	}
	draft := api.Spec.Draft.Address
	for i := range all {
		deployed := all[i].Spec.Deployed
		if draft == nil || draft.Gateway == nil || deployed == nil || deployed.Address == nil ||
			deployed.Address.Gateway == nil || *deployed.Address.Gateway != *draft.Gateway {
			continue
		}
		if out.CertificateExpiring = o.certificateOf(&all[i], draft); out.CertificateExpiring != nil {
			break
		}
	}
	return GetDeployNotes200JSONResponse(out), nil
}
