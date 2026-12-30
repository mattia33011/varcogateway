// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/history"
	"github.com/mattia33011/varcogateway/internal/permissions"
	"github.com/mattia33011/varcogateway/internal/session"
)

// Consumers and their keys. The panel writes a Consumer, a Key or an Access and
// nothing more: deleting a Consumer or a Key only asks for it, and the resource
// stays, `deleting` or `revoking`, for as long as the controller needs to take
// it out of what answers. The answers repeat what the controller has applied,
// never what is expected of it.

func noSuchConsumer() error {
	return refuse(http.StatusNotFound, ProblemCodeNotFound, "There is no consumer with this name.")
}

func noSuchKey() error {
	return refuse(http.StatusNotFound, ProblemCodeNotFound, "There is no such key.")
}

func (o operations) readConsumer(ctx context.Context, cluster *history.Client, name string) (*v1alpha1.Consumer, error) {
	var c v1alpha1.Consumer
	err := cluster.Get(ctx, client.ObjectKey{Namespace: o.namespace, Name: name}, &c)
	switch {
	case apierrors.IsNotFound(err):
		return nil, noSuchConsumer()
	case err != nil:
		return nil, clusterFailure("read the consumer "+name, err)
	}
	return &c, nil
}

func (o operations) readConsumers(ctx context.Context, cluster *history.Client) ([]v1alpha1.Consumer, error) {
	var list v1alpha1.ConsumerList
	if err := cluster.List(ctx, &list, client.InNamespace(o.namespace)); err != nil {
		return nil, clusterFailure("list the consumers", err)
	}
	slices.SortFunc(list.Items, func(a, b v1alpha1.Consumer) int { return strings.Compare(a.Name, b.Name) })
	return list.Items, nil
}

// consumerAPI is one of the APIs of a Consumer, as the contract lists it.
type consumerAPI = struct {
	ApiName     Name         `json:"apiName"` //nolint:revive // the name of the generated field
	Environment *Environment `json:"environment,omitempty"`
	Reason      *Reason      `json:"reason,omitempty"`
	Status      AccessStatus `json:"status"`
}

// consumerView is everything about one Consumer.
func (o operations) consumerView(c *v1alpha1.Consumer, apis []v1alpha1.Api, keys []v1alpha1.Key) Consumer {
	name := v1alpha1.ConsumerName(c.Name)
	out := Consumer{
		Name: c.Name, Deleting: !c.DeletionTimestamp.IsZero(), Apis: []consumerAPI{},
		Owner: optional(c.Spec.Owner),
	}
	if limit := c.Spec.MaxKeys; limit != nil {
		out.MaxKeys = new(int(*limit))
	}
	// What a key is accepted by: the deployed protected APIs that grant access.
	var accepting []acceptingAccess
	for i := range apis {
		api := &apis[i]
		environment := o.environmentOf(shownExposure(api))
		for _, a := range o.accesses(api, nil) {
			if a.ConsumerName != c.Name {
				continue
			}
			out.Apis = append(out.Apis, consumerAPI{ApiName: api.Name, Environment: optional(environment), Reason: a.Reason, Status: a.Status})
			if api.Spec.Deployed != nil && protectionOf(*api.Spec.Deployed) == Protected && a.Status != AccessStatus(v1alpha1.AccessStateRemoving) {
				accepting = append(accepting, acceptingAccess{a, environment})
			}
		}
	}
	out.Keys = []Key{}
	own := ownKeys(name, keys)
	for _, k := range own {
		out.Keys = append(out.Keys, o.keyAcross(k, own, accepting))
	}
	return out
}

// acceptingAccess is an Access to an API that should accept the Keys of its
// environment.
type acceptingAccess struct {
	Access
	environment string
}

// keyAcross summarises a Key over the APIs that should accept it: `error` if it
// or any of them fails, else `waiting` if any lags or there is none, else
// `active`.
func (o operations) keyAcross(k v1alpha1.Key, own []v1alpha1.Key, accepting []acceptingAccess) Key {
	accepting = slices.DeleteFunc(slices.Clone(accepting), func(a acceptingAccess) bool { return !k.Opens(a.environment) })
	item := o.keyItem(k, own)
	switch {
	case o.over(k):
		item.Status = ending(k)
		return item
	case k.Status.State == v1alpha1.KeyStateError:
		item.Status, item.Reason = KeyStatusError, toReasonPointer(k.Status.Reason)
		return item
	}
	active := k.Status.State == v1alpha1.KeyStateActive && len(accepting) > 0
	for _, a := range accepting {
		switch a.Status {
		case AccessStatus(v1alpha1.AccessStateError):
			item.Status, item.Reason = KeyStatusError, a.Reason
			return item
		case AccessStatus(v1alpha1.AccessStateActive):
		default:
			active = false
		}
	}
	if active {
		item.Status = KeyStatusActive
	}
	return item
}

// ListConsumers lists every Consumer with its Keys.
func (o operations) ListConsumers(ctx context.Context, _ ListConsumersRequestObject) (ListConsumersResponseObject, error) {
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
	items := make([]Consumer, len(consumers))
	for i := range consumers {
		items[i] = o.consumerView(&consumers[i], rest.apis, rest.keys)
	}
	return ListConsumers200JSONResponse{Items: items}, nil
}

// GetConsumer reads one Consumer.
func (o operations) GetConsumer(ctx context.Context, request GetConsumerRequestObject) (GetConsumerResponseObject, error) {
	cluster, err := o.reader()
	if err != nil {
		return nil, err
	}
	c, err := o.readConsumer(ctx, cluster, request.ConsumerName)
	if err != nil {
		return nil, err
	}
	rest, err := o.surroundings(ctx, cluster)
	if err != nil {
		return nil, err
	}
	return GetConsumer200JSONResponse(o.consumerView(c, rest.apis, rest.keys)), nil
}

// CreateConsumer creates a Consumer, which has only its name.
func (o operations) CreateConsumer(ctx context.Context, request CreateConsumerRequestObject) (CreateConsumerResponseObject, error) {
	cluster, err := o.reader()
	if err != nil {
		return nil, err
	}
	rest, err := o.surroundings(ctx, cluster)
	if err != nil {
		return nil, err
	}
	c, err := o.claimConsumer(ctx, cluster, request.Body.Name, rest)
	if err != nil {
		return nil, err
	}
	return CreateConsumer201JSONResponse(o.consumerView(c, rest.apis, rest.keys)), nil
}

// claimConsumer creates a Consumer whose name is free. Keys and accesses refer to
// a Consumer by its name, so a name that something still refers to is not free:
// a new Consumer would inherit what the old one was allowed, which happens when
// a Consumer is gone but not what pointed to it.
func (o operations) claimConsumer(ctx context.Context, cluster *history.Client, name string, rest around) (*v1alpha1.Consumer, error) {
	var holder v1alpha1.Consumer
	switch err := cluster.Get(ctx, client.ObjectKey{Namespace: o.namespace, Name: name}, &holder); {
	case err == nil:
		return nil, consumerTaken(&holder)
	case !apierrors.IsNotFound(err):
		return nil, clusterFailure("read the consumer "+name, err)
	}
	if referred(v1alpha1.ConsumerName(name), rest) {
		return nil, refuse(http.StatusConflict, ProblemCodeNameTaken,
			"An API or a key still refers to a consumer with this name: it would inherit them.")
	}
	c := &v1alpha1.Consumer{ObjectMeta: metav1.ObjectMeta{Namespace: o.namespace, Name: name}}
	switch err := cluster.Create(ctx, c); {
	case apierrors.IsAlreadyExists(err):
		if err := cluster.Get(ctx, client.ObjectKey{Namespace: o.namespace, Name: name}, &holder); err != nil {
			return nil, refuse(http.StatusConflict, ProblemCodeNameTaken, "A consumer with this name already exists.")
		}
		return nil, consumerTaken(&holder)
	case apierrors.IsInvalid(err):
		return nil, refusedByCluster(err)
	case err != nil:
		return nil, clusterFailure("create the consumer "+name, err)
	}
	return c, nil
}

func consumerTaken(holder *v1alpha1.Consumer) error {
	if !holder.DeletionTimestamp.IsZero() {
		return refuse(http.StatusConflict, ProblemCodeResourceDeleting, "A consumer with this name is being deleted.")
	}
	return refuse(http.StatusConflict, ProblemCodeNameTaken, "A consumer with this name already exists.")
}

// referred tells whether an access or a key refers to a Consumer.
func referred(name v1alpha1.ConsumerName, rest around) bool {
	for i := range rest.apis {
		if slices.ContainsFunc(rest.apis[i].Spec.Access, func(a v1alpha1.Access) bool { return a.ConsumerName == name }) {
			return true
		}
	}
	return slices.ContainsFunc(rest.keys, func(k v1alpha1.Key) bool { return k.Spec.ConsumerName == name })
}

// DeleteConsumer asks for a Consumer to go. The controller removes its Keys and
// takes it out of every access, and only then does the Consumer go: until then
// it is `deleting`. Deleting one that is being deleted is not an error.
func (o operations) DeleteConsumer(ctx context.Context, request DeleteConsumerRequestObject) (DeleteConsumerResponseObject, error) {
	cluster, err := o.reader()
	if err != nil {
		return nil, err
	}
	c, err := o.readConsumer(ctx, cluster, request.ConsumerName)
	if err != nil {
		return nil, err
	}
	if !c.DeletionTimestamp.IsZero() {
		return DeleteConsumer202Response{}, nil
	}
	// Only the Consumer that was read: not one that took its name meanwhile.
	uid := c.UID
	switch err := cluster.Delete(ctx, c, client.Preconditions{UID: &uid}); {
	case apierrors.IsNotFound(err):
		return nil, noSuchConsumer()
	case err != nil:
		return nil, clusterFailure("delete the consumer "+c.Name, err)
	}
	return DeleteConsumer202Response{}, nil
}

// maxKeyAttempts bounds how often a name is drawn again for a key: a name that
// is taken is a chance in 2^80.
const maxKeyAttempts = 3

// notOwner is what a person who is not the owner of a Consumer is told, whether
// the Consumer is someone else's, has no owner or does not exist: it says
// nothing of the Consumers of other people.
func notOwner() error {
	return refuse(http.StatusForbidden, ProblemCodeNotOwner, "This application is not yours.")
}

// ownedConsumer reads a Consumer for the person who must own it.
func (o operations) ownedConsumer(ctx context.Context, cluster *history.Client, who session.Identity, name string) (*v1alpha1.Consumer, error) {
	c, err := o.readConsumer(ctx, cluster, name)
	var refused *refusal
	switch {
	case errors.As(err, &refused) && refused.problem.Status == http.StatusNotFound:
		return nil, notOwner()
	case err != nil:
		return nil, err
	case who.User == "" || c.Spec.Owner != who.User:
		return nil, notOwner()
	}
	return c, nil
}

// seesAnAccess tells whether the Consumer has an Access to a deployed, Protected
// API that the person sees now, by name: what an owner needs to make a Key.
func (o operations) seesAnAccess(ctx context.Context, who session.Identity, c *v1alpha1.Consumer, apis []v1alpha1.Api) (bool, error) {
	for i := range apis {
		api := &apis[i]
		if api.Spec.Deployed == nil || protectionOf(*api.Spec.Deployed) != Protected || !grantsAccess(api, c.Name) {
			continue
		}
		switch err := o.permissions.CanSeeAPI(ctx, who, api.Name); {
		case err == nil:
			return true, nil
		case !errors.Is(err, permissions.ErrDenied):
			return false, unchecked(err)
		}
	}
	return false, nil
}

// consumerForNewKey reads a Consumer for a person who wants a Key of it.
func (o operations) consumerForNewKey(ctx context.Context, cluster *history.Client, who session.Identity, name string) (*v1alpha1.Consumer, error) {
	operator, err := o.permissions.Can(ctx, who, permissions.KeysCreate)
	if err != nil {
		return nil, unchecked(err)
	}
	var c *v1alpha1.Consumer
	if operator {
		c, err = o.readConsumer(ctx, cluster, name)
	} else {
		c, err = o.ownedConsumer(ctx, cluster, who, name)
	}
	if err != nil {
		return nil, err
	}
	if !c.DeletionTimestamp.IsZero() {
		return nil, refuse(http.StatusConflict, ProblemCodeResourceDeleting, "The consumer is being deleted.")
	}
	if operator {
		return c, nil
	}
	apis, err := o.readAPIs(ctx, cluster)
	if err != nil {
		return nil, err
	}
	ok, err := o.seesAnAccess(ctx, who, c, apis)
	switch {
	case err != nil:
		return nil, err
	case !ok:
		return nil, refuse(http.StatusForbidden, ProblemCodeForbidden,
			"This application has no Access to an API that you see.")
	}
	return c, nil
}

// CreateKey creates a Key for a Consumer and answers with its value, which is
// shown only here. An Operator with the permission creates it for any Consumer;
// the owner creates it for theirs, if they see an API that it has Access to. A
// Consumer with an owner holds a limited number of Keys, whoever makes them.
func (o operations) CreateKey(ctx context.Context, request CreateKeyRequestObject) (CreateKeyResponseObject, error) {
	who := admissionFrom(ctx).who
	cluster, err := o.reader()
	if err != nil {
		return nil, err
	}
	c, err := o.consumerForNewKey(ctx, cluster, who, request.ConsumerName)
	if err != nil {
		return nil, err
	}
	var wanted newKey
	var environment *string
	if request.Body != nil {
		wanted = newKey{note: value(request.Body.Note), expiresAt: request.Body.ExpiresAt}
		environment = request.Body.Environment
	}
	if wanted.environment, err = o.newKeyEnvironment(environment); err != nil {
		return nil, err
	}
	if err := o.checkLifetime(wanted.expiresAt); err != nil {
		return nil, err
	}

	// The Keys are counted as they are now, with nobody else making one.
	unlock, err := o.lock(ctx, LockKeys)
	if err != nil {
		return nil, err
	}
	defer unlock()
	live, err := o.readKeys(ctx, cluster)
	if err != nil {
		return nil, err
	}
	if err := o.checkLimit(c, live); err != nil {
		return nil, err
	}
	key, value, err := o.issue(ctx, cluster, c.Name, wanted)
	if err != nil {
		return nil, err
	}
	return CreateKey201JSONResponse{o.keyCreated(c.Name, key, value)}, nil
}

// checkLimit refuses one more Key to a Consumer with an owner that has as many as
// it may.
func (o operations) checkLimit(c *v1alpha1.Consumer, live []v1alpha1.Key) error {
	if c.Spec.Owner == "" {
		return nil
	}
	if limit := o.keyLimit(c); keyCount(v1alpha1.ConsumerName(c.Name), live) >= limit {
		return refuse(http.StatusConflict, ProblemCodeKeyLimitReached,
			fmt.Sprintf("This application has %d keys, which is the most allowed: revoke one first.", limit))
	}
	return nil
}

// newKey is what is chosen for a Key that is made.
type newKey struct {
	note      string
	expiresAt *time.Time
	// replaces is the name of the Key it takes the place of.
	replaces string
	// environment is the only one it opens, empty for all.
	environment v1alpha1.EnvironmentName
}

// issue generates a key and writes the resource that identifies it.
func (o operations) issue(ctx context.Context, cluster *history.Client, consumer string, wanted newKey) (*v1alpha1.Key, keyValue, error) {
	issued := issueKey()
	var author string
	if change, ok := history.FromContext(ctx); ok {
		author = change.Actor()
	}
	for attempt := 1; ; attempt++ {
		key := &v1alpha1.Key{
			ObjectMeta: metav1.ObjectMeta{Namespace: o.namespace, Name: newKeyName()},
			Spec: v1alpha1.KeySpec{
				ConsumerName: v1alpha1.ConsumerName(consumer), Hash: issued.hash, Prefix: issued.prefix,
				Note: wanted.note, CreatedBy: author, Replaces: wanted.replaces,
				Environment: wanted.environment,
			},
		}
		if wanted.expiresAt != nil {
			key.Spec.ExpiresAt = new(metav1.NewTime(*wanted.expiresAt))
		}
		switch err := cluster.Create(ctx, key); {
		case err == nil:
			return key, issued.value, nil
		case apierrors.IsAlreadyExists(err) && attempt < maxKeyAttempts:
		case apierrors.IsInvalid(err):
			// Not refusedByCluster: what the cluster says may repeat the hash.
			return nil, keyValue{}, refuse(http.StatusUnprocessableEntity, ProblemCodeValidationFailed,
				"The cluster refuses this key.", FieldError{Field: "note", Message: "The cluster refuses this value."})
		default:
			return nil, keyValue{}, clusterFailure("create a key of the consumer "+consumer, err)
		}
	}
}

// keyCreated is the answer that shows a value, with the header that keeps it
// out of every cache.
func (o operations) keyCreated(consumer string, key *v1alpha1.Key, value keyValue) KeyCreatedJSONResponse {
	return KeyCreatedJSONResponse{
		Body:    KeyCreated{ConsumerName: consumer, Key: o.keyItem(*key, nil), Value: value.reveal()},
		Headers: KeyCreatedResponseHeaders{CacheControl: new("no-store")},
	}
}

var resourceName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$`)

// RevokeKey asks for a Key to go, for good. The controller keeps it, `revoking`,
// until the gateway no longer accepts it. Revoking one that is being revoked is
// not an error.
func (o operations) RevokeKey(ctx context.Context, request RevokeKeyRequestObject) (RevokeKeyResponseObject, error) {
	who := admissionFrom(ctx).who
	cluster, err := o.reader()
	if err != nil {
		return nil, err
	}
	if err := o.mayEndKeys(ctx, cluster, who, request.ConsumerName); err != nil {
		return nil, err
	}
	key, err := o.readKey(ctx, cluster, request.ConsumerName, request.KeyId)
	if err != nil {
		return nil, err
	}
	if !key.DeletionTimestamp.IsZero() {
		return RevokeKey202Response{}, nil
	}
	uid := key.UID
	switch err := cluster.Delete(ctx, key, client.Preconditions{UID: &uid}); {
	case apierrors.IsNotFound(err):
		return nil, noSuchKey()
	case err != nil:
		return nil, clusterFailure("revoke the key "+key.Name, err)
	}
	return RevokeKey202Response{}, nil
}
