// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

// Package permissionstest answers SubjectAccessReviews inside tests, in place of
// an API server.
package permissionstest

import (
	"context"
	"slices"
	"sync"

	authorizationv1 "k8s.io/api/authorization/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Grants as "verb resource": what the two Roles of the product give.
var (
	Read = []string{"get apis", "list apis", "get consumers", "list consumers", "get keys", "list keys"}
	Edit = append(slices.Clone(Read),
		"create apis", "update apis", "delete apis",
		"create consumers", "update consumers", "delete consumers",
		"create keys", "delete keys")
)

// Answer decides one review.
type Answer func(context.Context, authorizationv1.SubjectAccessReviewSpec) (authorizationv1.SubjectAccessReviewStatus, error)

// Reviews allows to everybody what it has been told to.
type Reviews struct {
	mu     sync.Mutex
	answer Answer
	asked  []authorizationv1.SubjectAccessReviewSpec
}

// Granting allows the given permissions, written as "verb resource".
func Granting(grants ...string) *Reviews {
	r := &Reviews{}
	r.Grant(grants...)
	return r
}

// Answering lets answer decide every review.
func Answering(answer Answer) *Reviews { return &Reviews{answer: answer} }

// Grant replaces what is allowed. A grant "verb resource" holds for every name,
// as a Role without resourceNames does; "verb resource/name" holds for that name
// alone, as a Role with resourceNames does.
func (r *Reviews) Grant(grants ...string) {
	grants = slices.Clone(grants)
	r.set(func(_ context.Context, spec authorizationv1.SubjectAccessReviewSpec) (authorizationv1.SubjectAccessReviewStatus, error) {
		a := spec.ResourceAttributes
		allowed := slices.Contains(grants, a.Verb+" "+a.Resource) ||
			a.Name != "" && slices.Contains(grants, a.Verb+" "+a.Resource+"/"+a.Name)
		return authorizationv1.SubjectAccessReviewStatus{Allowed: allowed}, nil
	})
}

// Fail makes every review fail, as when the API server cannot be reached.
func (r *Reviews) Fail(err error) {
	r.set(func(context.Context, authorizationv1.SubjectAccessReviewSpec) (authorizationv1.SubjectAccessReviewStatus, error) {
		return authorizationv1.SubjectAccessReviewStatus{}, err
	})
}

func (r *Reviews) set(answer Answer) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.answer = answer
}

// Asked returns the reviews received so far.
func (r *Reviews) Asked() []authorizationv1.SubjectAccessReviewSpec {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.asked)
}

// Create answers a review, as the client of the API server does.
func (r *Reviews) Create(ctx context.Context, review *authorizationv1.SubjectAccessReview, _ metav1.CreateOptions) (*authorizationv1.SubjectAccessReview, error) {
	out := review.DeepCopy()
	r.mu.Lock()
	r.asked = append(r.asked, *review.Spec.DeepCopy())
	answer := r.answer
	r.mu.Unlock()
	status, err := answer(ctx, out.Spec)
	if err != nil {
		return nil, err
	}
	out.Status = status
	return out, nil
}
