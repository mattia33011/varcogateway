// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"context"
	"errors"
	"slices"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/permissions"
	"github.com/mattia33011/varcogateway/internal/session"
)

// The catalog is what a person sees of the APIs: the deployed ones that their
// permissions show, and nothing of the inside. An Operator sees every deployed
// API; a Developer those that the cluster lets them `get` by name.

// notRequestable tells why nobody can ask for a Key for a deployed API, or nil.
func (o operations) notRequestable(api *v1alpha1.Api) *NotRequestable {
	switch {
	case protectionOf(*api.Spec.Deployed) == Public:
		return &NotRequestable{Code: NotRequestableCodeApiPublic, Message: "Public: no Key needed."}
	case !api.DeletionTimestamp.IsZero():
		return &NotRequestable{Code: NotRequestableCodeApiRetiring, Message: "The API is being removed and takes no new request."}
	}
	return nil
}

// seenAPIs returns the deployed APIs that the person sees. The Protected ones of
// a Developer come from the list that is kept for a few seconds, the Public ones
// are asked now.
func (o operations) seenAPIs(ctx context.Context, who session.Identity, apis []v1alpha1.Api) ([]*v1alpha1.Api, error) {
	var deployed []*v1alpha1.Api
	for i := range apis {
		if apis[i].Spec.Deployed != nil {
			deployed = append(deployed, &apis[i])
		}
	}
	operator, err := o.isOperator(ctx, who)
	if err != nil || operator {
		return deployed, err
	}
	protected, err := o.permissions.VisibleApis(ctx, who)
	if err != nil {
		return nil, unchecked(err)
	}
	var public []string
	for _, api := range deployed {
		if protectionOf(*api.Spec.Deployed) == Public {
			public = append(public, api.Name)
		}
	}
	open, err := o.permissions.Visible(ctx, who, public)
	if err != nil {
		return nil, unchecked(err)
	}
	var seen []*v1alpha1.Api
	for _, api := range deployed {
		if slices.Contains(protected, api.Name) || slices.Contains(open, api.Name) {
			seen = append(seen, api)
		}
	}
	return seen, nil
}

// catalogApplications is the state of the applications of a person for one API,
// from the requests that they made: the last of each application that is not
// withdrawn. An approval counts while the Access it gave is there.
func catalogApplications(api *v1alpha1.Api, mine []v1alpha1.AccessRequest) []CatalogApplication {
	out := []CatalogApplication{}
	seen := map[v1alpha1.ConsumerName]bool{}
	// mine is newest first.
	for i := range mine {
		r := &mine[i]
		if r.Spec.APIName != v1alpha1.ConsumerName(api.Name) || seen[r.Spec.Application] {
			continue
		}
		item := CatalogApplication{Application: string(r.Spec.Application), RequestId: r.Name}
		switch shownState(r) {
		case v1alpha1.RequestStatePending:
			item.State = CatalogAccessStatePending
		case v1alpha1.RequestStateApproved:
			if !grantsAccess(api, string(r.Spec.Application)) {
				seen[r.Spec.Application] = true
				continue
			}
			item.State = CatalogAccessStateGranted
		case v1alpha1.RequestStateRejected:
			item.State = CatalogAccessStateRejected
			if d := r.Spec.Decision; d != nil {
				item.DecisionReason = optional(d.Reason)
			}
		default:
			continue
		}
		if at := r.Status.DecidedAt; at != nil {
			item.DecidedAt = new(at.UTC())
		}
		seen[r.Spec.Application] = true
		out = append(out, item)
	}
	slices.SortFunc(out, func(a, b CatalogApplication) int { return compareNames(a.Application, b.Application) })
	return out
}

func compareNames(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func (o operations) catalogView(api *v1alpha1.Api, mine []v1alpha1.AccessRequest) CatalogApi {
	shown := normalized(*api.Spec.Deployed)
	out := CatalogApi{
		Name: api.Name, Url: o.catalogURL(*api.Spec.Deployed), Protection: protectionOf(shown),
		RateLimit: toSpec(shown).RateLimit, Applications: catalogApplications(api, mine),
		Environment: optional(o.environmentOf(shown)),
	}
	out.NotRequestable = o.notRequestable(api)
	out.Requestable = out.NotRequestable == nil
	return out
}

// catalogURL is the address to call: the URL when the configuration tells the
// protocol of the host, else the host and the path.
func (o operations) catalogURL(e v1alpha1.Exposure) string {
	if u := o.urlOf(e); u != "" {
		return u
	}
	if e.Address == nil {
		return ""
	}
	return string(e.Address.Host) + string(e.Address.PathPrefix)
}

// requestsOf returns the requests of a person, newest first.
func requestsOf(who session.Identity, all []v1alpha1.AccessRequest) []v1alpha1.AccessRequest {
	var mine []v1alpha1.AccessRequest
	for i := range all {
		if all[i].Spec.Requester == who.User {
			mine = append(mine, all[i])
		}
	}
	return mine
}

// ListCatalog lists the deployed APIs that the person sees.
func (o operations) ListCatalog(ctx context.Context, _ ListCatalogRequestObject) (ListCatalogResponseObject, error) {
	who := admissionFrom(ctx).who
	cluster, err := o.reader()
	if err != nil {
		return nil, err
	}
	apis, err := o.readAPIs(ctx, cluster)
	if err != nil {
		return nil, err
	}
	seen, err := o.seenAPIs(ctx, who, apis)
	if err != nil {
		return nil, err
	}
	all, err := o.readRequests(ctx, cluster)
	if err != nil {
		return nil, err
	}
	mine := requestsOf(who, all)
	items := make([]CatalogApi, len(seen))
	for i, api := range seen {
		items[i] = o.catalogView(api, mine)
	}
	return ListCatalog200JSONResponse{Items: items}, nil
}

// GetCatalogApi reads one API of the catalog, as it is now.
func (o operations) GetCatalogApi(ctx context.Context, request GetCatalogApiRequestObject) (GetCatalogApiResponseObject, error) {
	who := admissionFrom(ctx).who
	cluster, err := o.reader()
	if err != nil {
		return nil, err
	}
	operator, err := o.isOperator(ctx, who)
	if err != nil {
		return nil, err
	}
	// An API that is not seen answers as one that does not exist.
	if !operator {
		if err := o.permissions.CanSeeAPI(ctx, who, request.ApiName); err != nil {
			if errors.Is(err, permissions.ErrDenied) {
				return nil, noSuchAPI()
			}
			return nil, unchecked(err)
		}
	}
	api, err := o.readAPI(ctx, cluster, request.ApiName)
	if err != nil {
		return nil, err
	}
	if api.Spec.Deployed == nil {
		return nil, noSuchAPI()
	}
	all, err := o.readRequests(ctx, cluster)
	if err != nil {
		return nil, err
	}
	return GetCatalogApi200JSONResponse(o.catalogView(api, requestsOf(who, all))), nil
}
