// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/history"
)

const (
	// writeAttempts bounds how often a draft is written again after the Api
	// changed between its reading and its writing, which the controller does
	// every time it writes a status.
	writeAttempts = 5
	writePause    = 50 * time.Millisecond
)

func (o operations) readAPI(ctx context.Context, cluster *history.Client, name string) (*v1alpha1.Api, error) {
	var api v1alpha1.Api
	err := cluster.Get(ctx, client.ObjectKey{Namespace: o.namespace, Name: name}, &api)
	switch {
	case apierrors.IsNotFound(err):
		return nil, noSuchAPI()
	case err != nil:
		return nil, clusterFailure("read the API "+name, err)
	}
	return &api, nil
}

func (o operations) readAPIs(ctx context.Context, cluster *history.Client) ([]v1alpha1.Api, error) {
	var list v1alpha1.ApiList
	if err := cluster.List(ctx, &list, client.InNamespace(o.namespace)); err != nil {
		return nil, clusterFailure("list the APIs", err)
	}
	slices.SortFunc(list.Items, func(a, b v1alpha1.Api) int { return strings.Compare(a.Name, b.Name) })
	return list.Items, nil
}

func (o operations) readKeys(ctx context.Context, cluster *history.Client) ([]v1alpha1.Key, error) {
	var list v1alpha1.KeyList
	if err := cluster.List(ctx, &list, client.InNamespace(o.namespace)); err != nil {
		return nil, clusterFailure("list the keys", err)
	}
	return list.Items, nil
}

// around is what, beside the Api itself, an answer about it is made of.
type around struct {
	apis []v1alpha1.Api
	keys []v1alpha1.Key
}

// surroundings reads them. A write reads them first, so that nothing can fail
// any more once it is done.
func (o operations) surroundings(ctx context.Context, cluster *history.Client) (around, error) {
	apis, err := o.readAPIs(ctx, cluster)
	if err != nil {
		return around{}, err
	}
	keys, err := o.readKeys(ctx, cluster)
	if err != nil {
		return around{}, err
	}
	return around{apis, keys}, nil
}

// ListApis lists every API.
func (o operations) ListApis(ctx context.Context, _ ListApisRequestObject) (ListApisResponseObject, error) {
	cluster, err := o.reader()
	if err != nil {
		return nil, err
	}
	apis, err := o.readAPIs(ctx, cluster)
	if err != nil {
		return nil, err
	}
	items := make([]ApiSummary, len(apis))
	for i := range apis {
		items[i] = o.summary(&apis[i], apis)
	}
	return ListApis200JSONResponse{Items: items}, nil
}

// GetApi reads one API.
func (o operations) GetApi(ctx context.Context, request GetApiRequestObject) (GetApiResponseObject, error) {
	cluster, err := o.reader()
	if err != nil {
		return nil, err
	}
	api, err := o.readAPI(ctx, cluster, request.ApiName)
	if err != nil {
		return nil, err
	}
	rest, err := o.surroundings(ctx, cluster)
	if err != nil {
		return nil, err
	}
	return GetApi200JSONResponse(o.detail(api, rest.apis, rest.keys)), nil
}

// CreateApi creates a draft with only its name, which is protected.
func (o operations) CreateApi(ctx context.Context, request CreateApiRequestObject) (CreateApiResponseObject, error) {
	name := request.Body.Name
	cluster, err := o.reader()
	if err != nil {
		return nil, err
	}
	rest, err := o.surroundings(ctx, cluster)
	if err != nil {
		return nil, err
	}
	api := &v1alpha1.Api{
		ObjectMeta: metav1.ObjectMeta{Namespace: o.namespace, Name: name},
		Spec:       v1alpha1.ApiSpec{Draft: v1alpha1.Exposure{Protection: v1alpha1.ProtectionProtected}},
	}
	switch err := cluster.Create(ctx, api); {
	case apierrors.IsAlreadyExists(err):
		return nil, o.taken(ctx, cluster, name)
	case apierrors.IsInvalid(err):
		return nil, refusedByCluster(err)
	case err != nil:
		return nil, clusterFailure("create the API "+name, err)
	}
	return CreateApi201JSONResponse(o.detail(api, append(rest.apis, *api), rest.keys)), nil
}

// DuplicateApi creates a draft from the saved settings of an API, in one write.
// What decides who may call the new API, and where, is not copied: it has no path
// prefix, it is Protected and it has no Access.
func (o operations) DuplicateApi(ctx context.Context, request DuplicateApiRequestObject) (DuplicateApiResponseObject, error) {
	name := request.Body.Name
	cluster, err := o.reader()
	if err != nil {
		return nil, err
	}
	original, err := o.readAPI(ctx, cluster, request.ApiName)
	if err != nil {
		return nil, err
	}
	if !original.DeletionTimestamp.IsZero() {
		return nil, refuse(http.StatusConflict, ProblemCodeResourceDeleting, "The API to duplicate is being deleted.")
	}
	rest, err := o.surroundings(ctx, cluster)
	if err != nil {
		return nil, err
	}
	draft := *original.Spec.Draft.DeepCopy()
	draft.Protection = v1alpha1.ProtectionProtected
	if draft.Address != nil {
		draft.Address.PathPrefix = ""
	}
	api := &v1alpha1.Api{
		ObjectMeta: metav1.ObjectMeta{Namespace: o.namespace, Name: name},
		Spec:       v1alpha1.ApiSpec{Draft: draft},
	}
	switch err := cluster.Create(ctx, api); {
	case apierrors.IsAlreadyExists(err):
		return nil, o.taken(ctx, cluster, name)
	case apierrors.IsInvalid(err):
		return nil, refusedByCluster(err)
	case err != nil:
		return nil, clusterFailure("create the API "+name, err)
	}
	return DuplicateApi201JSONResponse(o.detail(api, append(rest.apis, *api), rest.keys)), nil
}

// taken tells why a name cannot be used: an API holds it, or one that is being
// deleted still does.
func (o operations) taken(ctx context.Context, cluster *history.Client, name string) error {
	var holder v1alpha1.Api
	err := cluster.Get(ctx, client.ObjectKey{Namespace: o.namespace, Name: name}, &holder)
	switch {
	case err == nil && !holder.DeletionTimestamp.IsZero():
		return refuse(http.StatusConflict, ProblemCodeResourceDeleting, "An API with this name is being deleted.")
	case err == nil || apierrors.IsNotFound(err):
		return refuse(http.StatusConflict, ProblemCodeNameTaken, "An API with this name already exists.")
	}
	return clusterFailure("read the API "+name, err)
}

// SaveDraft replaces the draft of an API. Nothing else of the resource is
// changed: what is deployed stays as it is.
func (o operations) SaveDraft(ctx context.Context, request SaveDraftRequestObject) (SaveDraftResponseObject, error) {
	cluster, err := o.reader()
	if err != nil {
		return nil, err
	}
	api, rest, err := o.change(ctx, cluster, request.ApiName, "save the draft of", func(api *v1alpha1.Api, _ around) error {
		switch {
		case !api.DeletionTimestamp.IsZero():
			return refuse(http.StatusConflict, ProblemCodeResourceDeleting, "The API is being deleted.")
		case fingerprint(api.Spec.Draft) != request.Body.DraftRevision:
			return refuse(http.StatusConflict, ProblemCodeRevisionMismatch,
				"The draft has changed since it was read.")
		}
		if errs := o.checkDraft(request.Body.Draft); len(errs) > 0 {
			return refuse(http.StatusUnprocessableEntity, ProblemCodeValidationFailed,
				"The draft is not valid.", errs...)
		}
		api.Spec.Draft = toExposure(request.Body.Draft)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return SaveDraft200JSONResponse(o.detail(api, rest.apis, rest.keys)), nil
}

// change reads an API, lets edit decide on it and change it, and writes it. The
// resource version read makes the write fail if anything changed meanwhile, as
// the controller does every time it writes a status: everything is then read and
// judged again, so that nothing is written on what is no longer true. An error
// of edit stops the change and nothing is written. It returns the API as
// written, and what is around it, with the API in its new form.
func (o operations) change(ctx context.Context, cluster *history.Client, name, what string,
	edit func(*v1alpha1.Api, around) error) (*v1alpha1.Api, around, error) {
	for attempt := 1; ; attempt++ {
		api, err := o.readAPI(ctx, cluster, name)
		if err != nil {
			return nil, around{}, err
		}
		rest, err := o.surroundings(ctx, cluster)
		if err != nil {
			return nil, around{}, err
		}
		if err := edit(api, rest); err != nil {
			return nil, around{}, err
		}
		switch err := cluster.Update(ctx, api); {
		case err == nil:
			if i := slices.IndexFunc(rest.apis, func(a v1alpha1.Api) bool { return a.Name == api.Name }); i >= 0 {
				rest.apis[i] = *api
			}
			return api, rest, nil
		case apierrors.IsNotFound(err):
			return nil, around{}, noSuchAPI()
		case apierrors.IsInvalid(err):
			return nil, around{}, refusedByCluster(err)
		case !apierrors.IsConflict(err) || attempt == writeAttempts:
			return nil, around{}, clusterFailure(what+" the API "+name, err)
		}
		select {
		case <-ctx.Done():
			return nil, around{}, clusterFailure(what+" the API "+name, ctx.Err())
		case <-time.After(time.Duration(attempt) * writePause):
		}
	}
}

// refusedByCluster answers a value that passed the checks of Varco but not
// those of the cluster. Only the paths are repeated: what the cluster says
// stays in the log.
func refusedByCluster(err error) error {
	var errs []FieldError
	var status apierrors.APIStatus
	if errors.As(err, &status) && status.Status().Details != nil {
		for _, cause := range status.Status().Details.Causes {
			field := strings.TrimPrefix(cause.Field, "spec.")
			if field == "metadata.name" || field == "<nil>" || field == "" {
				field = "name"
			}
			errs = append(errs, FieldError{Field: field, Message: "The cluster refuses this value."})
		}
	}
	return &refusal{
		problem: NewProblem(http.StatusUnprocessableEntity, ProblemCodeValidationFailed,
			"The cluster refuses these values.", errs...),
		cause: err,
	}
}

// GetApiYaml shows the Api resource as the cluster holds it, but for the
// bookkeeping of who wrote which field. It holds no secrets.
func (o operations) GetApiYaml(ctx context.Context, request GetApiYamlRequestObject) (GetApiYamlResponseObject, error) {
	cluster, err := o.reader()
	if err != nil {
		return nil, err
	}
	api, err := o.readAPI(ctx, cluster, request.ApiName)
	if err != nil {
		return nil, err
	}
	api.APIVersion, api.Kind = v1alpha1.GroupVersion.String(), "Api"
	api.ManagedFields = nil
	data, err := yaml.Marshal(api)
	if err != nil {
		return nil, fmt.Errorf("encode the API %s: %w", api.Name, err)
	}
	return GetApiYaml200ApplicationyamlResponse{Body: bytes.NewReader(data), ContentLength: int64(len(data))}, nil
}
