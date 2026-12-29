// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"net/http"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/history"
)

// ListMyApplications lists the Consumers that the person owns. An Operator owns
// none. A Consumer that is being deleted is not listed.
func (o operations) ListMyApplications(ctx context.Context, _ ListMyApplicationsRequestObject) (ListMyApplicationsResponseObject, error) {
	who := admissionFrom(ctx).who
	items := []Application{}
	operator, err := o.isOperator(ctx, who)
	if err != nil || operator || who.User == "" {
		return ListMyApplications200JSONResponse{Items: items}, err
	}
	cluster, err := o.reader()
	if err != nil {
		return nil, err
	}
	consumers, err := o.readConsumers(ctx, cluster)
	if err != nil {
		return nil, err
	}
	rest, err := o.surroundings(ctx, cluster)
	if err != nil {
		return nil, err
	}
	// A Developer does not see what is not deployed.
	deployed := map[string]bool{}
	for i := range rest.apis {
		deployed[rest.apis[i].Name] = rest.apis[i].Spec.Deployed != nil
	}
	for i := range consumers {
		c := &consumers[i]
		if c.Spec.Owner != who.User || !c.DeletionTimestamp.IsZero() {
			continue
		}
		view := o.consumerView(c, rest.apis, rest.keys)
		item := Application{
			Name: c.Name, Accesses: []DeveloperAccess{}, Keys: []DeveloperKey{},
			KeyLimit: o.keyLimit(c),
		}
		for _, a := range view.Apis {
			if deployed[a.ApiName] {
				item.Accesses = append(item.Accesses, DeveloperAccess{ApiName: a.ApiName, Status: a.Status, Environment: a.Environment})
			}
		}
		for _, k := range view.Keys {
			item.Keys = append(item.Keys, DeveloperKey{
				Id: k.Id, Prefix: k.Prefix, Note: k.Note, CreatedAt: k.CreatedAt, Status: k.Status,
				ExpiresAt: k.ExpiresAt, ExpiringSoon: k.ExpiringSoon, ReplacedBy: k.ReplacedBy,
				Environment: k.Environment, LastUsedOn: k.LastUsedOn, UseKnownSince: k.UseKnownSince,
			})
		}
		item.KeyCount = keyCount(v1alpha1.ConsumerName(c.Name), rest.keys)
		items = append(items, item)
	}
	return ListMyApplications200JSONResponse{Items: items}, nil
}

// keyCount is the number of Keys of a Consumer that count against its limit:
// those that are not revoked, not being revoked and not expired. One whose date
// has passed counts until no Gateway accepts it.
func keyCount(consumer v1alpha1.ConsumerName, keys []v1alpha1.Key) int {
	n := 0
	for i := range keys {
		if keys[i].Spec.ConsumerName == consumer && keys[i].DeletionTimestamp.IsZero() &&
			keys[i].Status.State != v1alpha1.KeyStateExpired {
			n++
		}
	}
	return n
}

// keyLimit is the number of Keys that a Consumer may hold.
func (o operations) keyLimit(c *v1alpha1.Consumer) int {
	if c.Spec.MaxKeys != nil {
		return int(*c.Spec.MaxKeys)
	}
	return o.defaultKeyLimit
}

// UpdateConsumer changes the owner and the Key limit of a Consumer. Only what the
// body holds changes, and `null` takes a value away, which the decoded body
// cannot tell from a field that is not there: the body is read as it was sent.
func (o operations) UpdateConsumer(ctx context.Context, request UpdateConsumerRequestObject) (UpdateConsumerResponseObject, error) {
	var sent map[string]json.RawMessage
	if err := json.Unmarshal(rawBody(ctx), &sent); err != nil {
		return nil, refuse(http.StatusUnprocessableEntity, ProblemCodeValidationFailed,
			"The request body could not be read.", FieldError{Field: "body", Message: "Must be a JSON object."})
	}
	var (
		setOwner, setLimit bool
		owner              string
		limit              *int32
	)
	if raw, ok := sent["owner"]; ok {
		setOwner = true
		if !isNull(raw) {
			if err := json.Unmarshal(raw, &owner); err != nil || owner == "" {
				return nil, refuse(http.StatusUnprocessableEntity, ProblemCodeValidationFailed,
					"The owner is not valid.", FieldError{Field: "owner", Message: "Must be a text or null."})
			}
		}
	}
	if raw, ok := sent["maxKeys"]; ok {
		setLimit = true
		if !isNull(raw) {
			var n int
			if err := json.Unmarshal(raw, &n); err != nil || n < 1 || n > math.MaxInt32 {
				return nil, refuse(http.StatusUnprocessableEntity, ProblemCodeValidationFailed,
					"The Key limit is not valid.", FieldError{Field: "maxKeys", Message: "Must be a whole number from 1, or null."})
			}
			limit = new(int32(n)) //nolint:gosec // bounded above
		}
	}

	cluster, err := o.reader()
	if err != nil {
		return nil, err
	}
	for attempt := 1; ; attempt++ {
		c, err := o.readConsumer(ctx, cluster, request.ConsumerName)
		if err != nil {
			return nil, err
		}
		if !c.DeletionTimestamp.IsZero() {
			return nil, refuse(http.StatusConflict, ProblemCodeResourceDeleting, "The consumer is being deleted.")
		}
		if setOwner {
			c.Spec.Owner = owner
		}
		if setLimit {
			c.Spec.MaxKeys = limit
		}
		err = o.writeConsumer(ctx, cluster, c)
		switch {
		case err == nil:
			rest, err := o.surroundings(ctx, cluster)
			if err != nil {
				return nil, err
			}
			return UpdateConsumer200JSONResponse(o.consumerView(c, rest.apis, rest.keys)), nil
		case !apierrors.IsConflict(err) || attempt == writeAttempts:
			return nil, o.consumerWriteFailure(request.ConsumerName, err)
		}
		select {
		case <-ctx.Done():
			return nil, clusterFailure("change the consumer "+request.ConsumerName, ctx.Err())
		case <-time.After(time.Duration(attempt) * writePause):
		}
	}
}

func (o operations) writeConsumer(ctx context.Context, cluster *history.Client, c *v1alpha1.Consumer) error {
	return cluster.Update(ctx, c)
}

func (o operations) consumerWriteFailure(name string, err error) error {
	switch {
	case apierrors.IsNotFound(err):
		return noSuchConsumer()
	case apierrors.IsInvalid(err):
		return refusedByCluster(err)
	}
	return clusterFailure("change the consumer "+name, err)
}

func isNull(raw json.RawMessage) bool { return bytes.Equal(bytes.TrimSpace(raw), []byte("null")) }
