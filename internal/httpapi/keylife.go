// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/history"
	"github.com/mattia33011/varcogateway/internal/permissions"
	"github.com/mattia33011/varcogateway/internal/session"
)

// The expiry of a Key and its replacement. An expiry can be added or brought
// forward, which the cluster enforces too, and the controller takes the Key from
// the Gateways when it comes.

// lifetimeSlack forgives a browser whose clock is a little ahead.
const lifetimeSlack = 5 * time.Minute

func badExpiry(field, message string) error {
	return refuse(http.StatusUnprocessableEntity, ProblemCodeValidationFailed, "The expiry is not valid.",
		FieldError{Field: field, Message: message})
}

func (o operations) checkFuture(field string, t time.Time) error {
	if !t.After(o.now()) {
		return badExpiry(field, "Must be in the future.")
	}
	return nil
}

// checkLifetime checks the expiry of a Key that is about to be made.
func (o operations) checkLifetime(end *time.Time) error {
	switch most := o.keyMaxLifetimeDays; {
	case end == nil && most > 0:
		return badExpiry("expiresAt", fmt.Sprintf("Required: a key lasts %d days at most.", most))
	case end == nil:
		return nil
	case most > 0 && end.After(o.now().AddDate(0, 0, most).Add(lifetimeSlack)):
		return badExpiry("expiresAt", fmt.Sprintf("A key lasts %d days at most.", most))
	}
	return o.checkFuture("expiresAt", *end)
}

// mayEndKeys lets in who may revoke the Keys of a Consumer: an Operator with the
// permission, or its owner.
func (o operations) mayEndKeys(ctx context.Context, cluster *history.Client, who session.Identity, consumer string) error {
	operator, err := o.permissions.Can(ctx, who, permissions.KeysRevoke)
	if err != nil {
		return unchecked(err)
	}
	if !operator {
		// The Keys of someone else are not looked at, whatever their names.
		if _, err := o.ownedConsumer(ctx, cluster, who, consumer); err != nil {
			return err
		}
	}
	return nil
}

func (o operations) readKey(ctx context.Context, cluster *history.Client, consumer, name string) (*v1alpha1.Key, error) {
	// What is no name is not asked to the cluster. Nor is it repeated: it may be
	// a key value pasted in place of an identifier.
	if len(name) > 253 || !resourceName.MatchString(name) {
		return nil, noSuchKey()
	}
	var key v1alpha1.Key
	switch err := cluster.Get(ctx, client.ObjectKey{Namespace: o.namespace, Name: name}, &key); {
	case apierrors.IsNotFound(err):
		return nil, noSuchKey()
	case err != nil:
		return nil, clusterFailure("read a key", err)
	}
	if string(key.Spec.ConsumerName) != consumer {
		return nil, noSuchKey()
	}
	return &key, nil
}

func keyGoing() error {
	return refuse(http.StatusConflict, ProblemCodeResourceDeleting, "The key is being revoked.")
}

// bringForward writes an earlier end on a Key, reading it again when it changed
// meanwhile. An end that the Key has already, or an earlier one, stays when keep
// is set, and is refused otherwise.
func (o operations) bringForward(ctx context.Context, cluster *history.Client, consumer, name string, end time.Time, keep bool) (*v1alpha1.Key, error) {
	for attempt := 1; ; attempt++ {
		key, err := o.readKey(ctx, cluster, consumer, name)
		if err != nil {
			return nil, err
		}
		if !key.DeletionTimestamp.IsZero() {
			return nil, keyGoing()
		}
		if now := key.Spec.ExpiresAt; now != nil && !end.Before(now.Time) {
			if keep {
				return key, nil
			}
			return nil, badExpiry("expiresAt", "Must be earlier than the expiry the key has: it can only be brought forward.")
		}
		key.Spec.ExpiresAt = new(metav1.NewTime(end))
		switch err := cluster.Update(ctx, key); {
		case err == nil:
			return key, nil
		case apierrors.IsNotFound(err):
			return nil, noSuchKey()
		case apierrors.IsInvalid(err):
			// Not refusedByCluster: what the cluster says may repeat the hash.
			return nil, badExpiry("expiresAt", "The cluster refuses this value.")
		case !apierrors.IsConflict(err) || attempt == writeAttempts:
			return nil, clusterFailure("change the expiry of the key "+name, err)
		}
		select {
		case <-ctx.Done():
			return nil, clusterFailure("change the expiry of the key "+name, ctx.Err())
		case <-time.After(time.Duration(attempt) * writePause):
		}
	}
}

// UpdateKey brings the expiry of a Key forward.
func (o operations) UpdateKey(ctx context.Context, request UpdateKeyRequestObject) (UpdateKeyResponseObject, error) {
	who := admissionFrom(ctx).who
	cluster, err := o.reader()
	if err != nil {
		return nil, err
	}
	if err := o.mayEndKeys(ctx, cluster, who, request.ConsumerName); err != nil {
		return nil, err
	}
	if err := o.checkFuture("expiresAt", request.Body.ExpiresAt); err != nil {
		return nil, err
	}
	key, err := o.bringForward(ctx, cluster, request.ConsumerName, request.KeyId, request.Body.ExpiresAt, false)
	if err != nil {
		return nil, err
	}
	rest, err := o.surroundings(ctx, cluster)
	if err != nil {
		// Written all the same: the answer does without what is around.
		return UpdateKey200JSONResponse(o.keyItem(*key, nil)), nil //nolint:nilerr // see above
	}
	view := o.consumerView(&v1alpha1.Consumer{ObjectMeta: metav1.ObjectMeta{Name: request.ConsumerName}}, rest.apis, rest.keys)
	for _, k := range view.Keys {
		if k.Id == key.Name {
			return UpdateKey200JSONResponse(k), nil
		}
	}
	return UpdateKey200JSONResponse(o.keyItem(*key, nil)), nil
}

// ReplaceKey makes a new Key in the place of one that goes on working, until it is
// revoked or until the end chosen here. The new Key is made first: if the end
// of the old one cannot be written, both work, and the answer says so.
func (o operations) ReplaceKey(ctx context.Context, request ReplaceKeyRequestObject) (ReplaceKeyResponseObject, error) {
	who := admissionFrom(ctx).who
	cluster, err := o.reader()
	if err != nil {
		return nil, err
	}
	c, err := o.consumerForNewKey(ctx, cluster, who, request.ConsumerName)
	if err != nil {
		return nil, err
	}
	if end := request.Body.OldExpiresAt; end != nil {
		if err := o.mayEndKeys(ctx, cluster, who, request.ConsumerName); err != nil {
			return nil, err
		}
		if err := o.checkFuture("oldExpiresAt", *end); err != nil {
			return nil, err
		}
	}
	if err := o.checkLifetime(request.Body.ExpiresAt); err != nil {
		return nil, err
	}

	// Counted, and looked for a replacement, with nobody else making a Key.
	unlock, err := o.lock(ctx, LockKeys)
	if err != nil {
		return nil, err
	}
	defer unlock()
	old, err := o.readKey(ctx, cluster, request.ConsumerName, request.KeyId)
	if err != nil {
		return nil, err
	}
	live, err := o.readKeys(ctx, cluster)
	if err != nil {
		return nil, err
	}
	switch {
	case !old.DeletionTimestamp.IsZero():
		return nil, keyGoing()
	case replacementOf(*old, live) != nil:
		return nil, refuse(http.StatusConflict, ProblemCodeKeyReplaced,
			"This key was replaced already: replace the newer one.")
	}
	if err := o.checkLimit(c, live); err != nil {
		return nil, err
	}
	environment := old.Spec.Environment
	if chosen := request.Body.Environment; chosen != nil && *chosen != string(environment) {
		if environment != "" {
			return nil, refuse(http.StatusUnprocessableEntity, ProblemCodeValidationFailed, "The environment is not valid.",
				FieldError{Field: "environment", Message: "The new key has the environment of the old one."})
		}
		if environment, err = o.newKeyEnvironment(chosen); err != nil {
			return nil, err
		}
	}
	key, issued, err := o.issue(ctx, cluster, c.Name, newKey{
		note: value(request.Body.Note), expiresAt: request.Body.ExpiresAt, replaces: old.Name, environment: environment,
	})
	if err != nil {
		return nil, err
	}
	out := o.keyCreated(c.Name, key, issued)
	if end := request.Body.OldExpiresAt; end != nil {
		out.Body.OldKeyEnd = new(Set)
		if _, err := o.bringForward(ctx, cluster, request.ConsumerName, old.Name, *end, true); err != nil {
			// The value is shown only now: the new Key must not be lost for this.
			o.logger.WarnContext(ctx, "the end of a replaced key was not written", "key", old.Name, "error", err)
			out.Body.OldKeyEnd = new(Failed)
			if change, ok := history.FromContext(ctx); ok {
				change.Failed(history.KeyChangeExpiry)
			}
		}
	}
	return ReplaceKey201JSONResponse{out}, nil
}
