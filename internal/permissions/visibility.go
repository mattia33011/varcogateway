// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package permissions

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/session"
)

// maxParallelReviews is how many reviews by name are in flight at once.
const maxParallelReviews = 10

// seeing is what lets a person see an API: the verb that a Role gives for the
// API by name (a Developer has nothing else, see ticket 22).
var seeing = Permission{"get", apis}

// APILister returns the names of the APIs a Developer may be shown: the Deployed
// Protected ones, never a Draft, a withdrawn or a deleted API. It lists with the
// credentials of Varco, not with those of the person: who may see which is
// decided afterwards, by name.
type APILister func(ctx context.Context) ([]string, error)

// DeployedProtectedApis lists the Deployed Protected APIs of namespace.
func DeployedProtectedApis(reader client.Reader, namespace string) APILister {
	return func(ctx context.Context) ([]string, error) {
		var list v1alpha1.ApiList
		if err := reader.List(ctx, &list, client.InNamespace(namespace)); err != nil {
			return nil, fmt.Errorf("list apis: %w", err)
		}
		var names []string
		for i := range list.Items {
			api := &list.Items[i]
			if api.DeletionTimestamp.IsZero() && api.Spec.Deployed != nil &&
				api.Spec.Deployed.Protection != v1alpha1.ProtectionPublic {
				names = append(names, api.Name)
			}
		}
		slices.Sort(names)
		return names, nil
	}
}

// Option customises a Checker.
type Option func(*Checker)

// WithApis sets how the APIs of a Developer are listed. Without it nobody is a
// Developer.
func WithApis(list APILister) Option { return func(c *Checker) { c.visible.list = list } }

// WithListCache keeps the list of the APIs that a person sees for ttl. Zero, or
// less, keeps nothing.
func WithListCache(ttl time.Duration) Option { return func(c *Checker) { c.visible.ttl = ttl } }

// withClock replaces the clock of the cache, for tests.
func withClock(now func() time.Time) Option { return func(c *Checker) { c.visible.now = now } }

// visibility lists the APIs that people see, and remembers the lists.
type visibility struct {
	list APILister
	ttl  time.Duration
	now  func() time.Time

	mu    sync.Mutex
	cache map[string]cached
}

type cached struct {
	names   []string
	expires time.Time
}

// cacheKey tells people apart by everything the cluster decides on: the user
// and the groups, which the groups of a login may change.
func cacheKey(who session.Identity) string {
	groups := slices.Clone(who.Groups)
	slices.Sort(groups)
	return who.User + "\x00" + strings.Join(groups, "\x00")
}

func (v *visibility) lookup(key string) ([]string, bool) {
	if v.ttl <= 0 {
		return nil, false
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	entry, ok := v.cache[key]
	if !ok || !v.now().Before(entry.expires) {
		return nil, false
	}
	return slices.Clone(entry.names), true
}

func (v *visibility) store(key string, names []string) {
	if v.ttl <= 0 {
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	now := v.now()
	// Expired lists are dropped as new ones come in, so the cache does not grow
	// with the people who ever logged in.
	for k, entry := range v.cache {
		if !now.Before(entry.expires) {
			delete(v.cache, k)
		}
	}
	if v.cache == nil {
		v.cache = map[string]cached{}
	}
	v.cache[key] = cached{names: slices.Clone(names), expires: now.Add(v.ttl)}
}

// VisibleApis returns the names of the Deployed Protected APIs that the person
// may `get`, sorted. It may be up to the cache time old: whoever acts on one API
// must check it with AuthorizeAPI. On error the list is empty and nothing is
// shown.
func (c *Checker) VisibleApis(ctx context.Context, who session.Identity) ([]string, error) {
	if c == nil {
		return []string{}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, reviewTimeout)
	defer cancel()
	return c.visibleApis(ctx, who)
}

func (c *Checker) visibleApis(ctx context.Context, who session.Identity) ([]string, error) {
	none := []string{}
	if c == nil || c.visible.list == nil || who.User == "" {
		return none, nil
	}
	key := cacheKey(who)
	if names, ok := c.visible.lookup(key); ok {
		return names, nil
	}
	candidates, err := c.visible.list(ctx)
	if err != nil {
		return none, err
	}
	names, err := c.filterVisible(ctx, who, candidates)
	if err != nil {
		return none, err
	}
	slices.Sort(names)
	c.visible.store(key, names)
	return names, nil
}

// Visible returns, sorted, the candidates that the person may `get`, asked live
// and by name (once for a permission without names), never from the cache. It
// does not look at what the candidates are: it is for APIs that the list of
// VisibleApis leaves out, such as the Public ones that the catalog shows.
func (c *Checker) Visible(ctx context.Context, who session.Identity, candidates []string) ([]string, error) {
	none := []string{}
	if c == nil || who.User == "" || len(candidates) == 0 {
		return none, nil
	}
	ctx, cancel := context.WithTimeout(ctx, reviewTimeout)
	defer cancel()
	names, err := c.filterVisible(ctx, who, candidates)
	if err != nil {
		return none, err
	}
	slices.Sort(names)
	return names, nil
}

// filterVisible keeps the candidates that the person may get. A permission
// without names, which cannot be told apart from one for each name, costs one
// review; otherwise there is one per candidate, at most maxParallelReviews at a
// time. The first failure stops the rest: a list that cannot be completed is not
// shown.
func (c *Checker) filterVisible(ctx context.Context, who session.Identity, candidates []string) ([]string, error) {
	return c.filterAllowed(ctx, who, seeing, candidates)
}

// filterAllowed keeps the candidates on which the person has the permission, as
// filterVisible does for `get`.
func (c *Checker) filterAllowed(ctx context.Context, who session.Identity, p Permission, candidates []string) ([]string, error) {
	if len(candidates) == 0 {
		return []string{}, nil
	}
	all, err := c.reviewNamed(ctx, who, p, "")
	if err != nil {
		return nil, err
	}
	if all {
		return slices.Clone(candidates), nil
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		failure error
		allowed = make([]bool, len(candidates))
		slots   = make(chan struct{}, maxParallelReviews)
	)
	for i, name := range candidates {
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			ok, err := c.reviewNamed(ctx, who, p, name)
			mu.Lock()
			defer mu.Unlock()
			if err != nil && failure == nil {
				failure = err
				cancel()
			}
			allowed[i] = ok
		}()
	}
	wg.Wait()
	if failure != nil {
		return nil, failure
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("review the apis: %w", err)
	}
	names := []string{}
	for i, name := range candidates {
		if allowed[i] {
			names = append(names, name)
		}
	}
	return names, nil
}

// AuthorizeAPI tells, live and by name, whether the person may do verb ("get",
// "update", "delete") on the API called name. It returns nil, an error wrapping
// ErrDenied, or the reason why the cluster could not be asked. It never uses the
// cache, and does not look at the state of the API: whether a Developer may see
// a Draft is for the caller to refuse.
func (c *Checker) AuthorizeAPI(ctx context.Context, who session.Identity, verb, name string) error {
	if c == nil {
		return fmt.Errorf("%w: permissions are not checked", ErrDenied)
	}
	if name == "" {
		return fmt.Errorf("%w: no API is named", ErrDenied)
	}
	ctx, cancel := context.WithTimeout(ctx, reviewTimeout)
	defer cancel()
	p := Permission{verb, apis}
	allowed, err := c.reviewNamed(ctx, who, p, name)
	switch {
	case err != nil:
		return err
	case !allowed:
		return fmt.Errorf("%w: %s %s is missing", ErrDenied, p, name)
	}
	return nil
}

// CanSeeAPI is AuthorizeAPI for `get`, the permission that makes an API visible.
func (c *Checker) CanSeeAPI(ctx context.Context, who session.Identity, name string) error {
	return c.AuthorizeAPI(ctx, who, seeing.Verb, name)
}

// Level tells how the person enters the panel; LevelNone if they do not. An
// Operator is not asked about names.
func (c *Checker) Level(ctx context.Context, who session.Identity) (Level, error) {
	access, err := c.Access(ctx, who)
	return access.Level, err
}

// creatingKeys is what an approver needs besides `update` on the API: approving
// leads to Keys, and the Role that gives it is not limited by name.
var creatingKeys = Permission{"create", keys}

// AuthorizeDecision tells, live, whether the person may decide the requests of
// the API called name: `update` on that API and `create` on keys. It returns
// nil, an error wrapping ErrDenied, or the reason why the cluster could not be
// asked.
func (c *Checker) AuthorizeDecision(ctx context.Context, who session.Identity, name string) error {
	if c == nil || name == "" {
		return fmt.Errorf("%w: nothing is decided", ErrDenied)
	}
	ctx, cancel := context.WithTimeout(ctx, reviewTimeout)
	defer cancel()
	for _, step := range []struct {
		p    Permission
		name string
	}{{creatingKeys, ""}, {Permission{"update", apis}, name}} {
		allowed, err := c.reviewNamed(ctx, who, step.p, step.name)
		switch {
		case err != nil:
			return err
		case !allowed:
			return fmt.Errorf("%w: %s is missing", ErrDenied, step.p)
		}
	}
	return nil
}

// Decidable returns, sorted, those of the candidates whose requests the person
// may decide (see AuthorizeDecision), asked live.
func (c *Checker) Decidable(ctx context.Context, who session.Identity, candidates []string) ([]string, error) {
	_, names, err := c.Deciding(ctx, who, candidates)
	return names, err
}

// Deciding is Decidable that also tells whether the person may create Keys,
// which is what makes somebody an approver whatever their level: the one check
// of `create` on keys is shared, and the checks by name are only for the
// candidates.
func (c *Checker) Deciding(ctx context.Context, who session.Identity, candidates []string) (bool, []string, error) {
	none := []string{}
	if c == nil || who.User == "" {
		return false, none, nil
	}
	ctx, cancel := context.WithTimeout(ctx, reviewTimeout)
	defer cancel()
	allowed, err := c.reviewNamed(ctx, who, creatingKeys, "")
	if err != nil || !allowed || len(candidates) == 0 {
		return allowed && err == nil, none, err
	}
	names, err := c.filterAllowed(ctx, who, Permission{"update", apis}, candidates)
	if err != nil {
		return true, none, err
	}
	slices.Sort(names)
	return true, names, nil
}

// IsOperator tells whether the person has the entry minimum, without names:
// the level of an Operator, who owns nothing and asks for nothing.
func (c *Checker) IsOperator(ctx context.Context, who session.Identity) (bool, error) {
	if c == nil || who.User == "" {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, reviewTimeout)
	defer cancel()
	missing, err := c.firstMissing(ctx, who, minimum, map[Permission]bool{})
	return err == nil && missing == nil, err
}
