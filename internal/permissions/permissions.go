// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

// Package permissions decides what a person may do in the panel. Varco has no
// roles of its own: every answer comes from the cluster, through a
// SubjectAccessReview on the Varco resources, asked again on every request. The
// one exception is the list of the APIs that a Developer sees (see visibility.go),
// which is kept for a few seconds.
package permissions

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	authorizationv1 "k8s.io/api/authorization/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	authorizationclient "k8s.io/client-go/kubernetes/typed/authorization/v1"
	"k8s.io/client-go/rest"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/session"
)

// reviewTimeout bounds all the reviews of one request.
const reviewTimeout = 10 * time.Second

// ErrDenied reports a person who is not allowed. Any other error means that
// nobody could tell, which never allows anything either.
var ErrDenied = errors.New("not allowed")

// Permission is a verb on a Varco resource, in the namespace of Varco.
type Permission struct{ Verb, Resource string }

func (p Permission) String() string { return p.Verb + " " + p.Resource }

const (
	apis      = "apis"
	consumers = "consumers"
	keys      = "keys"
)

// minimum is what it takes to enter the panel.
var minimum = []Permission{
	{"get", apis}, {"list", apis},
	{"get", consumers}, {"list", consumers},
	{"get", keys}, {"list", keys},
}

// Action is something the panel can offer to do, as named by the contract.
type Action string

// The actions of the contract.
const (
	ApisCreate       Action = "apis.create"
	ApisUpdate       Action = "apis.update"
	ApisDeploy       Action = "apis.deploy"
	ApisDelete       Action = "apis.delete"
	ApisManageAccess Action = "apis.manageAccess"
	ApisAddKey       Action = "apis.addKey"
	ApisTest         Action = "apis.test"
	ConsumersCreate  Action = "consumers.create"
	ConsumersUpdate  Action = "consumers.update"
	ConsumersDelete  Action = "consumers.delete"
	RequestsDecide   Action = "requests.decide"
	KeysCreate       Action = "keys.create"
	KeysRevoke       Action = "keys.revoke"
)

// actions lists, in the order of the contract, what each action writes. It names
// every resource the panel writes directly; what the controller does afterwards
// does not count.
var actions = []struct {
	action Action
	needs  []Permission
}{
	{ApisCreate, []Permission{{"create", apis}}},
	{ApisUpdate, []Permission{{"update", apis}}},
	// Deploy, withdraw and accesses are changes of an Api.
	{ApisDeploy, []Permission{{"update", apis}}},
	{ApisDelete, []Permission{{"delete", apis}}},
	{ApisManageAccess, []Permission{{"update", apis}}},
	{ApisAddKey, []Permission{{"create", consumers}, {"create", keys}, {"update", apis}}},
	// A test request reaches the real backend, with any method: reading is not
	// enough.
	{ApisTest, []Permission{{"update", apis}}},
	// Deleting a Consumer: the controller removes its keys and accesses.
	{ConsumersCreate, []Permission{{"create", consumers}}},
	// The owner and the Key limit of a Consumer.
	{ConsumersUpdate, []Permission{{"update", consumers}}},
	{ConsumersDelete, []Permission{{"delete", consumers}}},
	// An approver may create Keys, and enters at either level. That they may
	// update the Api of a request, which a Role may give for some names only, is
	// one more check per name made by the operation, not by this table.
	{RequestsDecide, []Permission{{"create", keys}}},
	{KeysCreate, []Permission{{"create", keys}}},
	{KeysRevoke, []Permission{{"delete", keys}}},
}

func needs(a Action) []Permission {
	for _, entry := range actions {
		if entry.action == a {
			return entry.needs
		}
	}
	return nil
}

// operation is what it takes to call an operation of the contract.
type operation struct {
	// anySession is set for what works without the minimum permissions.
	anySession bool
	// action is what the operation does; empty for those that only read, which
	// need the minimum alone.
	action Action
	// writes is set for what changes something with no permission of the
	// cluster to ask beyond the minimum: a Developer asks and withdraws, and
	// Varco decides from who owns the request.
	writes bool
	// developers is set for what a Developer may call too: the person enters
	// with the minimum or by seeing at least one API by name. Which API, and
	// whose request, is decided by the operation.
	developers bool
}

// operations declares every operation of the contract by its identifier. One
// that is not listed here is refused to everybody.
var operations = map[string]operation{
	"getMe": {anySession: true},

	"listGateways":        {},
	"listBackendServices": {},
	"listApis":            {},
	"getApi":              {},
	"getApiYaml":          {},
	"getDeployNotes":      {},
	"getApiTraffic":       {},
	"listConsumers":       {},
	"getConsumer":         {},
	"listHistory":         {},
	"listReleases":        {},

	// For Developers: the visibility per API and the owner are decided by the
	// operations themselves. Approving needs the permissions of an
	// approver, which a Developer does not have.
	"streamChanges":      {developers: true},
	"listCatalog":        {developers: true},
	"getCatalogApi":      {developers: true},
	"listRequests":       {developers: true},
	"listMyApplications": {developers: true},
	"createRequest":      {writes: true, developers: true},
	"withdrawRequest":    {writes: true, developers: true},
	"approveRequest":     {action: RequestsDecide},
	"rejectRequest":      {action: RequestsDecide},

	"createApi":    {action: ApisCreate},
	"duplicateApi": {action: ApisCreate},
	// Writing an API that exists also takes ApisUpdate, which the operation checks.
	"promoteApi":      {action: ApisCreate},
	"sendTestRequest": {action: ApisTest},
	// The recorded calls hold what the callers sent: reading is not enough.
	"getRecording":    {action: ApisTest},
	"getRecordedCall": {action: ApisTest},
	"startRecording":  {action: ApisTest},
	"stopRecording":   {action: ApisTest},
	"saveDraft":       {action: ApisUpdate},
	"discardChanges":  {action: ApisUpdate},
	"deployApi":       {action: ApisDeploy},
	"withdrawApi":     {action: ApisDeploy},
	"deleteApi":       {action: ApisDelete},
	"grantAccess":     {action: ApisManageAccess},
	"removeAccess":    {action: ApisManageAccess},
	"addKeyToApi":     {action: ApisAddKey},
	"createConsumer":  {action: ConsumersCreate},
	"updateConsumer":  {action: ConsumersUpdate},
	"deleteConsumer":  {action: ConsumersDelete},
	// An Operator needs the permission; a Developer who owns the Consumer is
	// let in by what they see, and the operation decides who owns what.
	"createKey": {action: KeysCreate, developers: true},
	"revokeKey": {action: KeysRevoke, developers: true},
	// The end of the old Key also takes KeysRevoke, which the operation checks.
	"replaceKey": {action: KeysCreate, developers: true},
	"updateKey":  {action: KeysRevoke, developers: true},
}

// Reviews creates SubjectAccessReviews, as the client of the API server does.
type Reviews interface {
	Create(ctx context.Context, review *authorizationv1.SubjectAccessReview, options metav1.CreateOptions) (*authorizationv1.SubjectAccessReview, error)
}

// Checker asks the cluster about the Varco resources of one namespace. A nil
// Checker refuses everything.
type Checker struct {
	reviews   Reviews
	namespace string
	visible   visibility
}

// New builds a checker for the Varco resources of namespace. Without the option
// WithApis nobody is a Developer.
func New(reviews Reviews, namespace string, options ...Option) *Checker {
	c := &Checker{reviews: reviews, namespace: namespace}
	c.visible.now = time.Now
	for _, option := range options {
		option(c)
	}
	return c
}

// NewForConfig builds a checker on the API server of config, which is not
// contacted yet.
func NewForConfig(config *rest.Config, namespace string, options ...Option) (*Checker, error) {
	config = rest.CopyConfig(config)
	config.ContentType = runtime.ContentTypeJSON
	client, err := authorizationclient.NewForConfig(config)
	if err != nil {
		return nil, fmt.Errorf("build authorization client: %w", err)
	}
	return New(client.SubjectAccessReviews(), namespace, options...), nil
}

// Authorize tells whether a person may call an operation of the contract. It
// returns nil, an error wrapping ErrDenied, or the reason why the cluster could
// not be asked.
func (c *Checker) Authorize(ctx context.Context, who session.Identity, operationID string) error {
	rule, declared := operations[operationID]
	switch {
	case c == nil:
		return fmt.Errorf("%w: permissions are not checked", ErrDenied)
	case !declared:
		return fmt.Errorf("%w: operation %q declares no permission", ErrDenied, operationID)
	case rule.anySession:
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, reviewTimeout)
	defer cancel()
	if rule.action == RequestsDecide {
		return c.authorizeDeciding(ctx, who)
	}
	asked := map[Permission]bool{}
	missing, err := c.firstMissing(ctx, who, slices.Concat(minimum, needs(rule.action)), asked)
	if err == nil && missing != nil && rule.developers && rule.action != "" {
		// An Operator who lacks the permission is refused: only a Developer,
		// who has no minimum, goes on as an owner.
		if entry, entryErr := c.firstMissing(ctx, who, minimum, asked); entryErr != nil || entry == nil {
			if entryErr != nil {
				return entryErr
			}
			return fmt.Errorf("%w: %s is missing", ErrDenied, missing)
		}
	}
	switch {
	case err != nil:
		return err
	case missing == nil:
		return nil
	case rule.developers:
		// Not an Operator: a Developer is let in by the list of the APIs that
		// the person sees, which is the one thing that may be a little old.
		seen, err := c.visibleApis(ctx, who)
		if err != nil {
			return err
		}
		if len(seen) > 0 {
			return nil
		}
		return fmt.Errorf("%w: no API is visible", ErrDenied)
	}
	return fmt.Errorf("%w: %s is missing", ErrDenied, missing)
}

// authorizeDeciding lets in who may create Keys and enters at either level. The
// Api of the request is checked by name by the operation.
func (c *Checker) authorizeDeciding(ctx context.Context, who session.Identity) error {
	asked := map[Permission]bool{}
	missing, err := c.firstMissing(ctx, who, needs(RequestsDecide), asked)
	switch {
	case err != nil:
		return err
	case missing != nil:
		return fmt.Errorf("%w: %s is missing", ErrDenied, missing)
	}
	if missing, err = c.firstMissing(ctx, who, minimum, asked); err != nil || missing == nil {
		return err
	}
	seen, err := c.visibleApis(ctx, who)
	if err != nil {
		return err
	}
	if len(seen) == 0 {
		return fmt.Errorf("%w: no API is visible", ErrDenied)
	}
	return nil
}

// Can tells whether the person has the permissions of an action, together with
// the entry minimum: the way of an Operator. Asked live.
func (c *Checker) Can(ctx context.Context, who session.Identity, action Action) (bool, error) {
	if c == nil || who.User == "" {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, reviewTimeout)
	defer cancel()
	missing, err := c.firstMissing(ctx, who, slices.Concat(minimum, needs(action)), map[Permission]bool{})
	return err == nil && missing == nil, err
}

// Level is how a person enters the panel.
type Level string

// The levels. A person who has both is an Operator.
const (
	// LevelNone enters nowhere: "No access".
	LevelNone Level = ""
	// LevelOperator has the entry minimum, without names.
	LevelOperator Level = "operator"
	// LevelDeveloper sees at least one Deployed Protected API by name.
	LevelDeveloper Level = "developer"
)

// Access is what a person may do.
type Access struct {
	// CanEnter reports whether the person has a level.
	CanEnter bool
	// Level is how the person enters: LevelNone when CanEnter is false.
	Level Level
	// Actions is empty without them. It is never nil.
	Actions []Action
}

// Access tells what a person may do. On error nothing is allowed.
func (c *Checker) Access(ctx context.Context, who session.Identity) (Access, error) {
	none := Access{Actions: []Action{}}
	if c == nil {
		return none, nil
	}
	ctx, cancel := context.WithTimeout(ctx, reviewTimeout)
	defer cancel()
	// Several actions need the same permission: ask once per request.
	asked := map[Permission]bool{}
	missing, err := c.firstMissing(ctx, who, minimum, asked)
	if err != nil {
		return none, err
	}
	if missing != nil {
		seen, err := c.visibleApis(ctx, who)
		if err != nil || len(seen) == 0 {
			return none, err
		}
		// A Developer has no action in RBAC: Varco decides each one by what the
		// person sees and owns. Only deciding requests needs a permission,
		// and an approver may enter by names alone.
		out := Access{CanEnter: true, Level: LevelDeveloper, Actions: []Action{}}
		decide, err := c.firstMissing(ctx, who, needs(RequestsDecide), asked)
		if err != nil {
			return none, err
		}
		if decide == nil {
			out.Actions = append(out.Actions, RequestsDecide)
		}
		return out, nil
	}
	out := Access{CanEnter: true, Level: LevelOperator, Actions: []Action{}}
	for _, entry := range actions {
		missing, err := c.firstMissing(ctx, who, entry.needs, asked)
		if err != nil {
			return none, err
		}
		if missing == nil {
			out.Actions = append(out.Actions, entry.action)
		}
	}
	return out, nil
}

// firstMissing returns the first of the permissions that the person lacks.
func (c *Checker) firstMissing(ctx context.Context, who session.Identity, wanted []Permission, asked map[Permission]bool) (*Permission, error) {
	for _, p := range wanted {
		allowed, known := asked[p]
		if !known {
			var err error
			if allowed, err = c.review(ctx, who, p); err != nil {
				return nil, err
			}
			asked[p] = allowed
		}
		if !allowed {
			return &p, nil
		}
	}
	return nil, nil
}

// review asks the cluster about one permission. The user and the groups are sent
// as the session holds them, prefix included, and nothing is added.
func (c *Checker) review(ctx context.Context, who session.Identity, p Permission) (bool, error) {
	return c.reviewNamed(ctx, who, p, "")
}

// reviewNamed asks about one permission on the resource called name; no name
// asks about the resource as a whole, which only a Role without resourceNames
// allows.
func (c *Checker) reviewNamed(ctx context.Context, who session.Identity, p Permission, name string) (bool, error) {
	if who.User == "" {
		return false, nil
	}
	answer, err := c.reviews.Create(ctx, &authorizationv1.SubjectAccessReview{
		Spec: authorizationv1.SubjectAccessReviewSpec{
			User:   who.User,
			Groups: slices.Clone(who.Groups),
			ResourceAttributes: &authorizationv1.ResourceAttributes{
				Namespace: c.namespace,
				Group:     v1alpha1.GroupVersion.Group,
				Resource:  p.Resource,
				Verb:      p.Verb,
				Name:      name,
			},
		},
	}, metav1.CreateOptions{})
	if err != nil {
		return false, fmt.Errorf("review %q: %w", p, err)
	}
	return answer.Status.Allowed && !answer.Status.Denied, nil
}
