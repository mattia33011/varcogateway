// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"
	"fmt"
	"slices"
	"time"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/config"
	"github.com/mattia33011/varcogateway/internal/endpoints"
	"github.com/mattia33011/varcogateway/internal/expiry"
)

// What the operator should look at on a deployed API is told by conditions. They
// never change the state: the route and the protection of an API whose backend
// is down are what they should be, and a Service can be scaled to zero on
// purpose. They describe what is deployed, never the pending changes.

// health is what the conditions of an API say.
type health struct {
	conditions  []metav1.Condition
	certificate *v1alpha1.CertificateDates
}

// healthOf looks at the backend and the certificate of a deployed API. Nothing
// that cannot be read is an error of the round.
func (r *reconciler) healthOf(ctx context.Context, api *v1alpha1.Api) health {
	out := health{conditions: slices.Clone(api.Status.Conditions)}
	if c := r.backendCondition(ctx, api); c != nil {
		out.set(api, *c)
	} else {
		meta.RemoveStatusCondition(&out.conditions, v1alpha1.ConditionBackendReady)
	}
	var c *metav1.Condition
	if c, out.certificate = r.certificateCondition(api); c != nil {
		out.set(api, *c)
	} else {
		meta.RemoveStatusCondition(&out.conditions, v1alpha1.ConditionCertificateValid)
	}
	if c := r.encryptionCondition(api); c != nil {
		out.set(api, *c)
	} else {
		meta.RemoveStatusCondition(&out.conditions, v1alpha1.ConditionKeysEncrypted)
	}
	return out
}

func (h *health) set(api *v1alpha1.Api, c metav1.Condition) {
	c.ObservedGeneration = api.Generation
	meta.SetStatusCondition(&h.conditions, c)
}

func (r *reconciler) backendCondition(ctx context.Context, api *v1alpha1.Api) *metav1.Condition {
	backend := api.Spec.Deployed.Backend
	if backend == nil {
		return nil
	}
	condition := func(status metav1.ConditionStatus, reason, message string) *metav1.Condition {
		return &metav1.Condition{Type: v1alpha1.ConditionBackendReady, Status: status, Reason: reason, Message: message}
	}
	if backend.Type == v1alpha1.BackendTypeExternal {
		return condition(metav1.ConditionUnknown, v1alpha1.ConditionReasonNotChecked, "Varco does not check external hosts.")
	}
	service := backend.Service
	if service == nil || service.Name == "" {
		return nil
	}
	namespace := string(service.Namespace)
	if namespace == "" {
		namespace = r.options.Namespace
	}
	if namespace != r.options.Namespace && !slices.Contains(r.options.BackendNamespaces, namespace) {
		return condition(metav1.ConditionUnknown, v1alpha1.ConditionReasonNotChecked,
			"The namespace of the Service is not allowed by the configuration.")
	}
	found, err := endpoints.Look(ctx, r.cluster, namespace, service.Name, int32(service.Port))
	if err != nil {
		r.options.Logger.WarnContext(ctx, "endpoints of a backend not read", "api", api.Name, "error", err)
	}
	where := fmt.Sprintf("Service %s/%s", namespace, service.Name)
	switch found {
	case endpoints.Ready:
		return condition(metav1.ConditionTrue, v1alpha1.ConditionReasonEndpointsReady, "The "+where+" has at least one ready endpoint.")
	case endpoints.None:
		return condition(metav1.ConditionFalse, v1alpha1.ConditionReasonNoReadyEndpoints, "The "+where+" has no ready endpoints.")
	case endpoints.NoService:
		return condition(metav1.ConditionFalse, v1alpha1.ConditionReasonServiceNotFound,
			fmt.Sprintf("The %s does not exist, or has no port %d.", where, service.Port))
	case endpoints.NotChecked:
		return condition(metav1.ConditionUnknown, v1alpha1.ConditionReasonNotChecked, "Varco does not check a Service of type ExternalName.")
	case endpoints.Forbidden:
		return condition(metav1.ConditionUnknown, v1alpha1.ConditionReasonPermissionMissing,
			"Varco may not read the Service or the EndpointSlices of the namespace "+namespace+".")
	}
	// A read that failed says nothing: what was known stays.
	if known := meta.FindStatusCondition(api.Status.Conditions, v1alpha1.ConditionBackendReady); known != nil {
		return known.DeepCopy()
	}
	return condition(metav1.ConditionUnknown, v1alpha1.ConditionReasonNotChecked, "The endpoints could not be read.")
}

// dateLayout writes a date for people, always in UTC.
const dateLayout = "2006-01-02 15:04 MST"

// certificateCondition says what the last look at the certificate of the host
// found, which the round has just made or another API of the host has. While the
// Gateway cannot be reached the dates last seen stay, so that who reads them can
// still tell how near the end is.
func (r *reconciler) certificateCondition(api *v1alpha1.Api) (*metav1.Condition, *v1alpha1.CertificateDates) {
	address := api.Spec.Deployed.Address
	if address == nil || address.Gateway == nil {
		return nil, nil
	}
	gateway, ok := r.options.Gateways.Get(string(address.Gateway.Namespace), address.Gateway.Name)
	if !ok {
		return nil, nil
	}
	i := slices.IndexFunc(gateway.Hosts, func(h config.Host) bool { return h.Name == string(address.Host) })
	if i < 0 || gateway.Hosts[i].Protocol != config.ProtocolHTTPS {
		return nil, nil
	}
	secret := gateway.Hosts[i].CertificateSecret
	dates := api.Status.Certificate.DeepCopy()
	if dates != nil && dates.Host != address.Host {
		dates = nil
	}
	found, looked := r.options.Certificates.last(hostOnGateway{
		namespace: string(address.Gateway.Namespace), gateway: address.Gateway.Name, host: string(address.Host),
	})
	if !looked || !found.Reached {
		known := meta.FindStatusCondition(api.Status.Conditions, v1alpha1.ConditionCertificateValid)
		if !looked && known != nil && dates != nil {
			// Varco has just started: what was known holds until the first look.
			return known.DeepCopy(), dates
		}
		return &metav1.Condition{
			Type: v1alpha1.ConditionCertificateValid, Status: metav1.ConditionUnknown,
			Reason:  v1alpha1.ConditionReasonUnreachable,
			Message: "Varco could not make a TLS connection to the Gateway for this host.",
		}, dates
	}
	if !found.Validity.NotAfter.IsZero() {
		// The cluster keeps whole seconds.
		dates = &v1alpha1.CertificateDates{
			Host: address.Host, Intermediate: found.Validity.Intermediate,
			NotBefore: metav1.NewTime(found.Validity.NotBefore.Truncate(time.Second)),
			NotAfter:  metav1.NewTime(found.Validity.NotAfter.Truncate(time.Second)),
		}
	}
	condition := &metav1.Condition{Type: v1alpha1.ConditionCertificateValid, Status: metav1.ConditionTrue}
	switch {
	case found.Fault != nil:
		condition.Status, condition.Reason = metav1.ConditionFalse, v1alpha1.ConditionReasonInvalid
		condition.Message = fmt.Sprintf("The certificate of %s is not good (%s): see the reason of the API.",
			address.Host, found.Fault.Problem)
	case dates == nil:
		condition.Reason, condition.Message = v1alpha1.ConditionReasonValid, "The certificate is good."
	case expiry.Soon(dates.NotBefore.Time, dates.NotAfter.Time, r.now()):
		what := "The certificate"
		if dates.Intermediate {
			what = "An intermediate certificate"
		}
		condition.Reason = v1alpha1.ConditionReasonExpiringSoon
		condition.Message = fmt.Sprintf("%s of %s expires on %s. Renew the certificate in the Secret %s of the namespace of Varco.",
			what, address.Host, dates.NotAfter.UTC().Format(dateLayout), secret)
	default:
		condition.Reason = v1alpha1.ConditionReasonValid
		condition.Message = "The certificate is good until " + dates.NotAfter.UTC().Format(dateLayout) + "."
	}
	return condition, dates
}
