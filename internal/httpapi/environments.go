// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"context"
	"net/http"
	"reflect"
	"slices"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/permissions"
)

// An environment is a name that the configuration gives to some Gateways. An API
// belongs to that of its Gateway, and a promotion writes what is deployed in one
// environment to the draft of an API of the next. Nothing reaches a Gateway
// without the deploy of that draft.

// environmentOf is the environment of an exposure, empty when it has none.
func (o operations) environmentOf(e v1alpha1.Exposure) string {
	g, _ := o.chosenGateway(e)
	return g.Environment
}

// nextEnvironment is the one that follows, empty after the last.
func (o operations) nextEnvironment(name string) string {
	if i := slices.Index(o.environments, name); name != "" && i >= 0 && i+1 < len(o.environments) {
		return o.environments[i+1]
	}
	return ""
}

// newKeyEnvironment checks the environment chosen for a Key that is made.
func (o operations) newKeyEnvironment(chosen *string) (v1alpha1.EnvironmentName, error) {
	bad := func(message string) error {
		return refuse(http.StatusUnprocessableEntity, ProblemCodeValidationFailed, "The environment is not valid.",
			FieldError{Field: "environment", Message: message})
	}
	name := value(chosen)
	switch {
	case len(o.environments) == 0 && name == "":
		return "", nil
	case len(o.environments) == 0:
		return "", bad("The configuration has no environments.")
	case name == "":
		return "", bad("Required: a key opens the APIs of one environment.")
	case !slices.Contains(o.environments, name):
		return "", bad("There is no such environment.")
	}
	return v1alpha1.EnvironmentName(name), nil
}

// promote copies onto an exposure the settings that are the same in every
// environment. The rest belongs to each: host, Backend and browser origins.
func promote(from v1alpha1.Exposure, to *v1alpha1.Exposure) {
	from = *from.DeepCopy()
	if to.Address == nil {
		to.Address = &v1alpha1.Address{}
	}
	to.Address.PathPrefix = pathPrefixOf(from)
	to.RewritePrefix, to.Protection = from.RewritePrefix, v1alpha1.Protection(protectionOf(from))
	to.RateLimit, to.TimeoutSeconds = from.RateLimit, from.TimeoutSeconds
}

func pathPrefixOf(e v1alpha1.Exposure) v1alpha1.Path {
	if e.Address == nil {
		return ""
	}
	return e.Address.PathPrefix
}

// promotedDifferences lists the settings that a promotion would change.
func promotedDifferences(a, b v1alpha1.Exposure) []PromotedField {
	out := []PromotedField{}
	add := func(field PromotedField, same bool) {
		if !same {
			out = append(out, field)
		}
	}
	add(PromotedFieldPathPrefix, pathPrefixOf(a) == pathPrefixOf(b))
	add(PromotedFieldRewritePrefix, a.RewritePrefix == b.RewritePrefix)
	add(PromotedFieldProtection, protectionOf(a) == protectionOf(b))
	add(PromotedFieldRateLimit, reflect.DeepEqual(a.RateLimit, b.RateLimit))
	add(PromotedFieldTimeoutSeconds, a.TimeoutSeconds == b.TimeoutSeconds)
	return out
}

func findAPI(all []v1alpha1.Api, name string) *v1alpha1.Api {
	if i := slices.IndexFunc(all, func(a v1alpha1.Api) bool { return a.Name == name }); i >= 0 {
		return &all[i]
	}
	return nil
}

// promotedFrom compares an API with the one it follows, nil when it follows none.
func (o operations) promotedFrom(api *v1alpha1.Api, all []v1alpha1.Api) *PromotedFrom {
	if api.Spec.PromotedFrom == "" {
		return nil
	}
	out := &PromotedFrom{ApiName: api.Spec.PromotedFrom, Differences: []PromotedField{}}
	source := findAPI(all, api.Spec.PromotedFrom)
	if source == nil {
		return out
	}
	out.Exists, out.Environment = true, optional(o.environmentOf(shownExposure(source)))
	if source.Spec.Deployed != nil {
		out.Deployed = true
		out.Differences = promotedDifferences(*source.Spec.Deployed, shownExposure(api))
	}
	return out
}

// promotionTargets returns the APIs of the next environment that a promotion of
// source may write: the ones that follow it or, without any, those that follow
// no other API.
func (o operations) promotionTargets(source *v1alpha1.Api, next string, all []v1alpha1.Api) (targets []*v1alpha1.Api, linked bool) {
	var free []*v1alpha1.Api
	for i := range all {
		api := &all[i]
		if api.Name == source.Name || !api.DeletionTimestamp.IsZero() {
			continue
		}
		environment, follows := o.environmentOf(shownExposure(api)), api.Spec.PromotedFrom
		switch {
		// One that lost its Gateway still follows.
		case follows == source.Name && (environment == next || environment == ""):
			targets = append(targets, api)
		case environment == next && (follows == "" || findAPI(all, follows) == nil):
			free = append(free, api)
		}
	}
	if len(targets) > 0 {
		return targets, true
	}
	return free, false
}

// notPromotable tells why an API cannot be promoted now, empty when it can.
func (o operations) notPromotable(api *v1alpha1.Api) string {
	switch {
	case !api.DeletionTimestamp.IsZero():
		return "The API is being deleted."
	case api.Spec.Deployed == nil:
		return "The API is not deployed: only what is deployed is promoted."
	case o.stateOf(api).state != v1alpha1.ApiStateReady:
		return "The API is not ready: only an API that works is promoted."
	}
	return ""
}

func (o operations) promotion(api *v1alpha1.Api, all []v1alpha1.Api) *Promotion {
	next := o.nextEnvironment(o.environmentOf(shownExposure(api)))
	if next == "" {
		return nil
	}
	out := &Promotion{Environment: next, Targets: []PromotionTarget{}, Blocked: optional(o.notPromotable(api))}
	deployed := api.Spec.Deployed
	if deployed == nil {
		deployed = &v1alpha1.Exposure{}
	} else if out.Blocked == nil {
		out.SourceRevision = new(fingerprint(*deployed))
	}
	targets, linked := o.promotionTargets(api, next, all)
	for _, target := range targets {
		out.Targets = append(out.Targets, PromotionTarget{
			ApiName: target.Name, Linked: linked, Deployed: target.Spec.Deployed != nil,
			DraftRevision:    fingerprint(target.Spec.Draft),
			Differences:      promotedDifferences(*deployed, shownExposure(target)),
			DraftDifferences: promotedDifferences(*deployed, target.Spec.Draft),
		})
	}
	return out
}

// promotable refuses a promotion that may not happen, and returns the environment
// it goes to.
func (o operations) promotable(source *v1alpha1.Api, revision string) (string, error) {
	no := func(message string) (string, error) {
		return "", refuse(http.StatusConflict, ProblemCodeNotPromotable, message)
	}
	next := o.nextEnvironment(o.environmentOf(shownExposure(source)))
	if next == "" {
		return no("There is no environment after the one of this API.")
	}
	if why := o.notPromotable(source); why != "" {
		return no(why)
	}
	if fingerprint(*source.Spec.Deployed) != revision {
		return "", refuse(http.StatusConflict, ProblemCodeRevisionMismatch,
			"What is deployed has changed since it was read.")
	}
	return next, nil
}

// PromoteApi writes what is deployed of an API to the draft of one of the next
// environment, which it creates or which follows it already, or from now on.
func (o operations) PromoteApi(ctx context.Context, request PromoteApiRequestObject) (PromoteApiResponseObject, error) {
	cluster, err := o.reader()
	if err != nil {
		return nil, err
	}
	source, err := o.readAPI(ctx, cluster, request.ApiName)
	if err != nil {
		return nil, err
	}
	next, err := o.promotable(source, request.Body.SourceRevision)
	if err != nil {
		return nil, err
	}
	name := request.Body.Name
	if request.Body.TargetRevision != nil {
		allowed, err := o.permissions.Can(ctx, admissionFrom(ctx).who, permissions.ApisUpdate)
		switch {
		case err != nil:
			return nil, unchecked(err)
		case !allowed:
			return nil, refuse(http.StatusForbidden, ProblemCodeForbidden, "You may not change APIs.")
		}
		api, rest, err := o.change(ctx, cluster, name, "promote to", func(api *v1alpha1.Api, rest around) error {
			// Judged on what is there now, as every change is.
			source := findAPI(rest.apis, request.ApiName)
			if source == nil {
				return noSuchAPI()
			}
			next, err := o.promotable(source, request.Body.SourceRevision)
			if err != nil {
				return err
			}
			if err := o.seenDraft(api, *request.Body.TargetRevision); err != nil {
				return err
			}
			targets, _ := o.promotionTargets(source, next, rest.apis)
			if !slices.ContainsFunc(targets, func(t *v1alpha1.Api) bool { return t.Name == name }) {
				return refuse(http.StatusConflict, ProblemCodeNotPromotable,
					"This API cannot follow the one that is promoted: it is of another environment, "+
						"it follows another API, or another one follows this already.")
			}
			promote(*source.Spec.Deployed, &api.Spec.Draft)
			api.Spec.PromotedFrom = source.Name
			return nil
		})
		if err != nil {
			return nil, err
		}
		return PromoteApi200JSONResponse(o.detail(api, rest.apis, rest.keys)), nil
	}

	rest, err := o.surroundings(ctx, cluster)
	if err != nil {
		return nil, err
	}
	if targets, linked := o.promotionTargets(source, next, rest.apis); linked {
		return nil, refuse(http.StatusConflict, ProblemCodeRevisionMismatch,
			"The API "+targets[0].Name+" already follows this one: promote to it.")
	}
	address, err := o.promotedAddress(next, request.Body)
	if err != nil {
		return nil, err
	}
	api := &v1alpha1.Api{
		ObjectMeta: metav1.ObjectMeta{Namespace: o.namespace, Name: name},
		Spec:       v1alpha1.ApiSpec{Draft: v1alpha1.Exposure{Address: address}, PromotedFrom: source.Name},
	}
	promote(*source.Spec.Deployed, &api.Spec.Draft)
	switch err := cluster.Create(ctx, api); {
	case apierrors.IsAlreadyExists(err):
		return nil, o.taken(ctx, cluster, name)
	case apierrors.IsInvalid(err):
		return nil, refusedByCluster(err)
	case err != nil:
		return nil, clusterFailure("create the API "+name, err)
	}
	return PromoteApi200JSONResponse(o.detail(api, append(rest.apis, *api), rest.keys)), nil
}

// promotedAddress is where a new API of an environment is exposed, but for the
// path prefix.
func (o operations) promotedAddress(environment string, body *PromoteRequest) (*v1alpha1.Address, error) {
	bad := func(field, message string) error {
		return refuse(http.StatusUnprocessableEntity, ProblemCodeValidationFailed, "The address is not valid.",
			FieldError{Field: field, Message: message})
	}
	if body.Gateway == nil {
		return nil, bad("gateway", "Required for a new API.")
	}
	g, ok := o.gateways.Get(body.Gateway.Namespace, body.Gateway.Name)
	if !ok || g.Environment != environment {
		return nil, bad("gateway", "Must be a Gateway of the environment "+environment+".")
	}
	host := value(body.Host)
	if !allows(g, host) {
		return nil, bad("host", "Must be a host of the Gateway.")
	}
	return &v1alpha1.Address{
		Gateway: &v1alpha1.GatewayRef{Namespace: v1alpha1.NamespaceName(g.Namespace), Name: g.Name},
		Host:    v1alpha1.Hostname(host),
	}, nil
}
