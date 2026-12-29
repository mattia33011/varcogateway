// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"cmp"
	"slices"
	"strings"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/expiry"
)

// How the panel reads the resources of the cluster. A status is repeated as it
// is only while it is current: about this generation of the resource, and
// confirmed recently by the controller.

// verdict is the state of an API as the panel may tell it.
type verdict struct {
	state  v1alpha1.ApiState
	reason *v1alpha1.Reason
}

const (
	notLooked    = "The controller of Varco has not looked at the latest version of this API yet."
	notConfirmed = "The controller of Varco has not confirmed this state recently: " +
		"it may be starting, stopped, or unable to read or write the cluster."
)

func (o operations) observation(api *v1alpha1.Api) (current bool, unconfirmed *v1alpha1.Reason) {
	message := notConfirmed
	switch {
	case api.Status.ObservedGeneration != api.Generation:
		message = notLooked
	case o.controller.Confirmed(api.Namespace, api.Name):
		return true, nil
	}
	return false, &v1alpha1.Reason{Code: v1alpha1.ReasonWaitingForController, Message: message}
}

// stateOf tells the state of an API; none for a draft that exposes nothing.
func (o operations) stateOf(api *v1alpha1.Api) verdict {
	status := api.Status
	if !status.State.Exposes() {
		status.State = ""
	}
	current, unconfirmed := o.observation(api)
	reported := verdict{status.State, status.Reason}
	switch {
	case !api.DeletionTimestamp.IsZero():
		if current && status.State == v1alpha1.ApiStateDeleting {
			return reported
		}
		return verdict{v1alpha1.ApiStateDeleting, unconfirmed}
	case api.Spec.Deployed == nil:
		// Whatever the controller last saw exposed may still answer, until it
		// says otherwise.
		if status.State == "" || current {
			return reported
		}
		return verdict{v1alpha1.ApiStateWithdrawing, unconfirmed}
	case current && status.State != "":
		return reported
	// Waiting claims no success: the cause the controller gave for the very
	// resource that is read says more than that it is late.
	case status.State == v1alpha1.ApiStateWaiting && status.ObservedGeneration == api.Generation:
		return reported
	}
	if unconfirmed == nil {
		unconfirmed = &v1alpha1.Reason{Code: v1alpha1.ReasonWaitingForController, Message: notLooked}
	}
	return verdict{v1alpha1.ApiStateWaiting, unconfirmed}
}

// shownExposure is what a list shows of an API: the deployed version, or the
// draft if there is none.
func shownExposure(api *v1alpha1.Api) v1alpha1.Exposure {
	if api.Spec.Deployed != nil {
		return *api.Spec.Deployed
	}
	return api.Spec.Draft
}

func (o operations) summary(api *v1alpha1.Api, all []v1alpha1.Api) ApiSummary {
	shown := normalized(shownExposure(api))
	state := o.stateOf(api)
	out := ApiSummary{
		Name:       api.Name,
		Deployed:   api.Spec.Deployed != nil,
		Protection: protectionOf(shown),
		Address:    toAddress(shown.Address),
		PendingChanges: api.Spec.Deployed != nil &&
			fingerprint(api.Spec.Draft) != fingerprint(*api.Spec.Deployed),
		PreviousAddress: toAddress(api.Status.PreviousAddress),
		AccessCount:     len(api.Spec.Access),
		Warnings:        toReasons(warnings(api, all)),
		Environment:     optional(o.environmentOf(shownExposure(api))),
		PromotedFrom:    o.promotedFrom(api, all),
		Reason:          toReasonPointer(state.reason),
	}
	if state.state != "" {
		out.Status = new(ApiStatus(state.state))
	}
	out.BackendDown, out.CertificateExpiring, out.KeyEncryption = o.backendDown(api), o.certificateExpiring(api), o.keyEncryption(api)
	exposure := toSpec(shown)
	out.Backend, out.RateLimit = exposure.Backend, exposure.RateLimit
	return out
}

// detail is everything about one API. keys holds those of the namespace.
func (o operations) detail(api *v1alpha1.Api, all []v1alpha1.Api, keys []v1alpha1.Key) Api {
	s := o.summary(api, all)
	out := Api{
		Name: s.Name, Deployed: s.Deployed, Status: s.Status, Reason: s.Reason,
		PendingChanges: s.PendingChanges, Address: s.Address, Protection: s.Protection,
		PreviousAddress: s.PreviousAddress, Backend: s.Backend, RateLimit: s.RateLimit, AccessCount: s.AccessCount, Warnings: s.Warnings,
		Environment: s.Environment, PromotedFrom: s.PromotedFrom, Promotion: o.promotion(api, all),
		BackendDown: s.BackendDown, CertificateExpiring: s.CertificateExpiring, KeyEncryption: s.KeyEncryption,
		Draft:          toSpec(api.Spec.Draft),
		DraftRevision:  fingerprint(api.Spec.Draft),
		Access:         o.accesses(api, keys),
		DeployBlockers: toReasons(o.deployBlockers(api, all)),
	}
	if deployed := api.Spec.Deployed; deployed != nil {
		out.DeployedSpec = new(toSpec(*deployed))
		out.Url = optional(o.urlOf(*deployed))
	}
	return out
}

// urlOf is the address to call a deployed exposure at, empty when the
// configuration does not tell the protocol of its host.
func (o operations) urlOf(e v1alpha1.Exposure) string {
	g, ok := o.chosenGateway(e)
	if !ok || e.Address.PathPrefix == "" {
		return ""
	}
	for _, h := range g.Hosts {
		if h.Name == string(e.Address.Host) {
			return strings.ToLower(h.Protocol) + "://" + h.Name + string(e.Address.PathPrefix)
		}
	}
	return ""
}

// accesses lists those asked for, and those being removed for as long as the
// controller reports them.
func (o operations) accesses(api *v1alpha1.Api, keys []v1alpha1.Key) []Access {
	current, _ := o.observation(api)
	reported := map[v1alpha1.ConsumerName]v1alpha1.AccessStatus{}
	for _, s := range api.Status.Access {
		reported[s.ConsumerName] = s
	}
	out := []Access{}
	environment := o.environmentOf(shownExposure(api))
	add := func(consumer v1alpha1.ConsumerName, state v1alpha1.AccessState, why *v1alpha1.Reason) {
		out = append(out, Access{
			ConsumerName: string(consumer), Status: AccessStatus(state), Reason: toReasonPointer(why),
			Keys: o.keysOf(consumer, state, opening(keys, environment)),
		})
	}
	for _, a := range api.Spec.Access {
		s, known := reported[a.ConsumerName]
		delete(reported, a.ConsumerName)
		waiting := func(code v1alpha1.ReasonCode, message string) {
			add(a.ConsumerName, v1alpha1.AccessStateWaiting, &v1alpha1.Reason{Code: code, Message: message})
		}
		switch {
		case api.Spec.Deployed == nil:
			waiting(v1alpha1.ReasonNotDeployed, "It takes effect with the first deploy.")
		case known && current:
			add(a.ConsumerName, s.State, s.Reason)
		case protectionOf(*api.Spec.Deployed) == Public:
			waiting(v1alpha1.ReasonAPIPublic, "The deployed API is public: it answers without a key.")
		default:
			waiting(v1alpha1.ReasonWaitingForController, "The controller of Varco has not confirmed this Access yet.")
		}
	}
	for _, s := range api.Status.Access {
		if _, gone := reported[s.ConsumerName]; gone {
			add(s.ConsumerName, v1alpha1.AccessStateRemoving, nil)
		}
	}
	return out
}

// opening leaves out the Keys of other environments, which the API never has.
func opening(keys []v1alpha1.Key, environment string) []v1alpha1.Key {
	return slices.DeleteFunc(slices.Clone(keys), func(k v1alpha1.Key) bool { return !k.Opens(environment) })
}

// ownKeys returns the Keys of a Consumer, oldest first.
func ownKeys(consumer v1alpha1.ConsumerName, keys []v1alpha1.Key) []v1alpha1.Key {
	var own []v1alpha1.Key
	for _, k := range keys {
		if k.Spec.ConsumerName == consumer {
			own = append(own, k)
		}
	}
	slices.SortFunc(own, func(a, b v1alpha1.Key) int {
		if c := a.CreationTimestamp.Compare(b.CreationTimestamp.Time); c != 0 {
			return c
		}
		return cmp.Compare(a.Name, b.Name)
	})
	return own
}

// keysOf returns the Keys of a Consumer, oldest first, as listed under one of
// its accesses. Neither the value, which Varco does not keep, nor the hash
// leaves the cluster.
func (o operations) keysOf(consumer v1alpha1.ConsumerName, access v1alpha1.AccessState, keys []v1alpha1.Key) []Key {
	own := ownKeys(consumer, keys)
	out := []Key{}
	for _, k := range own {
		item := o.keyItem(k, own)
		switch {
		case o.over(k):
			item.Status = ending(k)
		case k.Status.State == v1alpha1.KeyStateError:
			item.Status, item.Reason = KeyStatusError, toReasonPointer(k.Status.Reason)
		// A Key says nothing of its age: it is not called active under an
		// Access that is not.
		case k.Status.State == v1alpha1.KeyStateActive && access == v1alpha1.AccessStateActive:
			item.Status = KeyStatusActive
		}
		out = append(out, item)
	}
	return out
}

// keyItem is what is shown of a Key whatever its state, which starts as
// waiting. Neither the value nor the hash is among it. own holds the Keys of the
// same Consumer.
func (o operations) keyItem(k v1alpha1.Key, own []v1alpha1.Key) Key {
	out := Key{
		Id: k.Name, Prefix: k.Spec.Prefix, CreatedAt: k.CreationTimestamp.UTC(),
		Note: optional(k.Spec.Note), CreatedBy: optional(k.Spec.CreatedBy),
		Status: KeyStatusWaiting, Environment: optional(string(k.Spec.Environment)),
		LastUsedOn: optional(k.Status.LastUsedOn), UseKnownSince: optional(k.Status.UseKnownSince),
	}
	if by := replacementOf(k, own); by != nil {
		out.ReplacedBy = &KeyReplacement{Id: by.Name, Prefix: by.Spec.Prefix, CreatedAt: by.CreationTimestamp.UTC()}
	}
	if end := k.Spec.ExpiresAt; end != nil {
		out.ExpiresAt = new(end.UTC())
		if out.ReplacedBy == nil && k.DeletionTimestamp.IsZero() &&
			expiry.Soon(k.CreationTimestamp.Time, end.Time, o.now()) {
			out.ExpiringSoon = new(true)
		}
	}
	return out
}

// replacementOf finds the Key made in the place of one. Once that is revoked the
// old one is no longer replaced.
func replacementOf(k v1alpha1.Key, own []v1alpha1.Key) *v1alpha1.Key {
	for i := range own {
		if own[i].Spec.Replaces == k.Name && own[i].DeletionTimestamp.IsZero() {
			return &own[i]
		}
	}
	return nil
}

// over tells whether a Key is on its way out, or already refused for good.
func (o operations) over(k v1alpha1.Key) bool {
	return !k.DeletionTimestamp.IsZero() || k.Expired(o.now())
}

// ending is the status of a Key that is over: expired only once the controller
// has seen that no Gateway accepts it.
func ending(k v1alpha1.Key) KeyStatus {
	if k.DeletionTimestamp.IsZero() && k.Status.State == v1alpha1.KeyStateExpired {
		return KeyStatusExpired
	}
	return KeyStatusRevoking
}
