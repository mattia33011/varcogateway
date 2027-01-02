// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package permissions

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	authorizationv1 "k8s.io/api/authorization/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/permissions/permissionstest"
	"github.com/mattia33011/varcogateway/internal/session"
)

// clock is a time that only moves when told to.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func newClock() *clock { return &clock{now: time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)} }

// listing lists the same APIs every time and counts the calls.
func listing(names ...string) (APILister, *atomic.Int32) {
	var calls atomic.Int32
	return func(context.Context) ([]string, error) {
		calls.Add(1)
		return slices.Clone(names), nil
	}, &calls
}

func apiNames(n int) []string {
	names := make([]string, n)
	for i := range names {
		names[i] = fmt.Sprintf("api-%03d", i)
	}
	return names
}

func named(names ...string) []string {
	grants := make([]string, len(names))
	for i, name := range names {
		grants[i] = "get apis/" + name
	}
	return grants
}

func developers(r *permissionstest.Reviews, list APILister, ttl time.Duration, c *clock) *Checker {
	return New(r, testNamespace, WithApis(list), WithListCache(ttl), withClock(c.Now))
}

func TestLevels(t *testing.T) {
	list, _ := listing("orders", "billing", "secret")
	tests := map[string]struct {
		grants  []string
		level   Level
		visible []string
	}{
		"names only":                {named("orders", "billing"), LevelDeveloper, []string{"billing", "orders"}},
		"one name":                  {named("orders"), LevelDeveloper, []string{"orders"}},
		"a name that is not an API": {named("ghost"), LevelNone, []string{}},
		"no permission":             {nil, LevelNone, []string{}},
		"other verb by name":        {[]string{"update apis/orders"}, LevelNone, []string{}},
		"names of other resources":  {[]string{"get keys/orders"}, LevelNone, []string{}},
		"an Operator":               {permissionstest.Read, LevelOperator, []string{"billing", "orders", "secret"}},
		// Whoever has the minimum and also the names is an Operator.
		"an Operator with names": {append(slices.Clone(permissionstest.Read), named("orders")...), LevelOperator, []string{"billing", "orders", "secret"}},
		// A permission without names makes one review, and shows everything.
		"get apis without names": {[]string{"get apis"}, LevelDeveloper, []string{"billing", "orders", "secret"}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			checker := developers(permissionstest.Granting(tt.grants...), list, 0, newClock())
			access, err := checker.Access(t.Context(), someone)
			if err != nil {
				t.Fatal(err)
			}
			if access.Level != tt.level || access.CanEnter != (tt.level != LevelNone) || access.Actions == nil {
				t.Errorf("access = %+v, want level %q", access, tt.level)
			}
			if tt.level == LevelDeveloper && len(access.Actions) != 0 {
				t.Errorf("a Developer has no action in RBAC: %v", access.Actions)
			}
			if level, err := checker.Level(t.Context(), someone); err != nil || level != tt.level {
				t.Errorf("level = %q, %v", level, err)
			}
			if tt.level != LevelOperator {
				got, err := checker.VisibleApis(t.Context(), someone)
				if err != nil || !slices.Equal(got, tt.visible) {
					t.Errorf("visible = %v, %v, want %v", got, err, tt.visible)
				}
			}
		})
	}
}

func TestAWildcardPermissionCostsOneReview(t *testing.T) {
	list, _ := listing(apiNames(500)...)
	r := permissionstest.Granting("get apis")
	got, err := developers(r, list, 0, newClock()).VisibleApis(t.Context(), someone)
	if err != nil || len(got) != 500 {
		t.Fatalf("visible = %d, %v", len(got), err)
	}
	if asked := r.Asked(); len(asked) != 1 || asked[0].ResourceAttributes.Name != "" {
		t.Errorf("%d reviews, want one without a name", len(asked))
	}
}

func TestNoApisToShowCostsNothing(t *testing.T) {
	list, _ := listing()
	r := permissionstest.Granting(named("orders")...)
	checker := developers(r, list, 0, newClock())
	if level, err := checker.Level(t.Context(), someone); err != nil || level != LevelNone {
		t.Errorf("level = %q, %v", level, err)
	}
}

// Nobody is a Developer unless the checker knows how to list the APIs.
func TestNoListerNoDevelopers(t *testing.T) {
	checker := New(permissionstest.Granting("get apis/orders"), testNamespace)
	if level, err := checker.Level(t.Context(), someone); err != nil || level != LevelNone {
		t.Errorf("level = %q, %v", level, err)
	}
	if err := checker.Authorize(t.Context(), someone, "listCatalog"); !errors.Is(err, ErrDenied) {
		t.Errorf("authorize: %v", err)
	}
}

func TestEachReviewNamesOneApi(t *testing.T) {
	list, _ := listing("orders", "billing")
	r := permissionstest.Granting(named("orders")...)
	if _, err := developers(r, list, 0, newClock()).VisibleApis(t.Context(), someone); err != nil {
		t.Fatal(err)
	}
	var asked []string
	for _, spec := range r.Asked() {
		a := spec.ResourceAttributes
		if spec.User != someone.User || !slices.Equal(spec.Groups, someone.Groups) ||
			a.Verb != "get" || a.Resource != "apis" || a.Namespace != testNamespace || a.Group != "varcogateway.dev" {
			t.Errorf("review = %+v %+v", spec, a)
		}
		asked = append(asked, a.Name)
	}
	slices.Sort(asked)
	if want := []string{"", "billing", "orders"}; !slices.Equal(asked, want) {
		t.Errorf("names asked = %q, want %q", asked, want)
	}
}

func TestGateForDevelopers(t *testing.T) {
	list, _ := listing("orders")
	r := permissionstest.Granting(named("orders")...)
	checker := developers(r, list, 0, newClock())
	for _, id := range []string{"getMe", "listCatalog", "getCatalogApi", "listRequests", "listMyApplications", "createRequest", "withdrawRequest", "createKey", "revokeKey"} {
		if err := checker.Authorize(t.Context(), someone, id); err != nil {
			t.Errorf("%s: %v", id, err)
		}
	}
	// What an Operator does, or an approver, is not for a Developer.
	for _, id := range []string{"listApis", "listConsumers", "listHistory", "listReleases", "approveRequest", "deployApi", "getApi"} {
		if err := checker.Authorize(t.Context(), someone, id); !errors.Is(err, ErrDenied) {
			t.Errorf("%s: %v, want a refusal", id, err)
		}
	}
	// And whoever sees nothing is refused everywhere.
	none := developers(permissionstest.Granting(), list, 0, newClock())
	if err := none.Authorize(t.Context(), someone, "listCatalog"); !errors.Is(err, ErrDenied) {
		t.Errorf("a person who sees nothing: %v", err)
	}
}

func TestOperatorsAreNotAskedAboutNames(t *testing.T) {
	list, calls := listing(apiNames(50)...)
	r := permissionstest.Granting(permissionstest.Read...)
	checker := developers(r, list, 30*time.Second, newClock())
	if err := checker.Authorize(t.Context(), someone, "listCatalog"); err != nil {
		t.Fatal(err)
	}
	if access, err := checker.Access(t.Context(), someone); err != nil || access.Level != LevelOperator {
		t.Fatalf("access = %+v, %v", access, err)
	}
	if calls.Load() != 0 {
		t.Errorf("%d listings for an Operator", calls.Load())
	}
	for _, spec := range r.Asked() {
		if spec.ResourceAttributes.Name != "" {
			t.Errorf("an Operator was asked about %q", spec.ResourceAttributes.Name)
		}
	}
}

func TestListCache(t *testing.T) {
	const ttl = 30 * time.Second
	clk := newClock()
	list, calls := listing("orders", "billing")
	r := permissionstest.Granting(named("orders")...)
	checker := developers(r, list, ttl, clk)
	visible := func() []string {
		t.Helper()
		got, err := checker.VisibleApis(t.Context(), someone)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	if got := visible(); !slices.Equal(got, []string{"orders"}) {
		t.Fatalf("first = %v", got)
	}
	asked := len(r.Asked())

	// A hit asks nobody, and the entry is the same one for the gate and /me.
	clk.Advance(ttl - time.Second)
	if got := visible(); !slices.Equal(got, []string{"orders"}) {
		t.Errorf("hit = %v", got)
	}
	if _, err := checker.Access(t.Context(), someone); err != nil {
		t.Fatal(err)
	}
	// Only the first permission of the Operator minimum is asked again, and
	// `create keys`, which makes a Developer an approver.
	if len(r.Asked()) != asked+2 || calls.Load() != 1 {
		t.Errorf("%d reviews and %d listings on a hit", len(r.Asked())-asked, calls.Load())
	}

	// The permission is taken away: the list is stale, the action is not.
	r.Grant()
	if got := visible(); !slices.Equal(got, []string{"orders"}) {
		t.Errorf("stale list = %v", got)
	}
	if err := checker.CanSeeAPI(t.Context(), someone, "orders"); !errors.Is(err, ErrDenied) {
		t.Errorf("live check after the revocation: %v", err)
	}
	if err := checker.AuthorizeAPI(t.Context(), someone, "update", "orders"); !errors.Is(err, ErrDenied) {
		t.Errorf("update: %v", err)
	}

	// Expired: it is computed again, and now it is empty.
	clk.Advance(2 * time.Second)
	if got := visible(); len(got) != 0 {
		t.Errorf("after expiry = %v", got)
	}
	if calls.Load() != 2 {
		t.Errorf("%d listings, want 2", calls.Load())
	}
}

func TestNoCacheWhenZero(t *testing.T) {
	list, calls := listing("orders")
	r := permissionstest.Granting(named("orders")...)
	checker := developers(r, list, 0, newClock())
	for range 3 {
		if got, err := checker.VisibleApis(t.Context(), someone); err != nil || len(got) != 1 {
			t.Fatalf("visible = %v, %v", got, err)
		}
	}
	r.Grant()
	if got, err := checker.VisibleApis(t.Context(), someone); err != nil || len(got) != 0 {
		t.Errorf("after the revocation = %v, %v", got, err)
	}
	if calls.Load() != 4 {
		t.Errorf("%d listings, want 4", calls.Load())
	}
}

// What one person sees is never shown to another, not even one with the same
// name and other groups.
func TestCacheDoesNotLeakBetweenPeople(t *testing.T) {
	list, _ := listing("orders", "billing")
	r := permissionstest.Answering(func(_ context.Context, spec authorizationv1.SubjectAccessReviewSpec) (status, error) {
		a := spec.ResourceAttributes
		switch spec.User {
		case "oidc:ann@example.com":
			return status{Allowed: a.Name == "orders"}, nil
		case "oidc:bob@example.com":
			return status{Allowed: a.Name == "billing" || slices.Contains(spec.Groups, "oidc:all") && a.Name != ""}, nil
		}
		return status{}, nil
	})
	checker := developers(r, list, time.Minute, newClock())
	ann := session.Identity{User: "oidc:ann@example.com"}
	bob := session.Identity{User: "oidc:bob@example.com"}
	bobInAll := session.Identity{User: "oidc:bob@example.com", Groups: []string{"oidc:all"}}
	eve := session.Identity{User: "oidc:eve@example.com"}
	for who, want := range map[string][]string{"ann": {"orders"}, "bob": {"billing"}, "bobInAll": {"billing", "orders"}, "eve": {}} {
		id := map[string]session.Identity{"ann": ann, "bob": bob, "bobInAll": bobInAll, "eve": eve}[who]
		for range 2 { // the second answer comes from the cache
			got, err := checker.VisibleApis(t.Context(), id)
			if err != nil || !slices.Equal(got, want) {
				t.Errorf("%s sees %v, %v, want %v", who, got, err, want)
			}
		}
	}
	// The groups in another order are the same person.
	one := session.Identity{User: "oidc:ann@example.com", Groups: []string{"oidc:a", "oidc:b"}}
	two := session.Identity{User: "oidc:ann@example.com", Groups: []string{"oidc:b", "oidc:a"}}
	if cacheKey(one) != cacheKey(two) || cacheKey(one) == cacheKey(ann) {
		t.Error("the key must follow the user and the set of groups")
	}
}

// The caller can change what it gets without changing the cache.
func TestCacheReturnsCopies(t *testing.T) {
	list, _ := listing("orders", "billing")
	checker := developers(permissionstest.Granting("get apis"), list, time.Minute, newClock())
	first, _ := checker.VisibleApis(t.Context(), someone)
	first[0] = "tampered"
	if again, _ := checker.VisibleApis(t.Context(), someone); again[0] == "tampered" {
		t.Error("the cache shares its slice")
	}
}

func TestFailuresAreNotCachedAndNeverLetIn(t *testing.T) {
	broken := errors.New("connection refused")
	list, _ := listing("orders", "billing")
	var fail atomic.Bool
	r := permissionstest.Answering(func(_ context.Context, spec authorizationv1.SubjectAccessReviewSpec) (status, error) {
		if fail.Load() && spec.ResourceAttributes.Name == "billing" {
			return status{}, broken
		}
		return status{Allowed: spec.ResourceAttributes.Name == "orders"}, nil
	})
	checker := developers(r, list, time.Minute, newClock())

	fail.Store(true)
	// One review out of two failing: nothing is shown, even if the other said yes.
	if got, err := checker.VisibleApis(t.Context(), someone); !errors.Is(err, broken) || len(got) != 0 {
		t.Errorf("visible = %v, %v", got, err)
	}
	if access, err := checker.Access(t.Context(), someone); !errors.Is(err, broken) || access.CanEnter || access.Level != LevelNone || access.Actions == nil {
		t.Errorf("access = %+v, %v", access, err)
	}
	if err := checker.Authorize(t.Context(), someone, "listCatalog"); !errors.Is(err, broken) || errors.Is(err, ErrDenied) {
		t.Errorf("authorize: %v", err)
	}
	// The failure was not remembered.
	fail.Store(false)
	if got, err := checker.VisibleApis(t.Context(), someone); err != nil || !slices.Equal(got, []string{"orders"}) {
		t.Errorf("after the failure = %v, %v", got, err)
	}
}

func TestListingFailureFailsClosed(t *testing.T) {
	broken := errors.New("apis unreadable")
	checker := New(permissionstest.Granting("get apis"), testNamespace,
		WithApis(func(context.Context) ([]string, error) { return nil, broken }))
	if access, err := checker.Access(t.Context(), someone); !errors.Is(err, broken) || access.CanEnter {
		t.Errorf("access = %+v, %v", access, err)
	}
	if got, err := checker.VisibleApis(t.Context(), someone); !errors.Is(err, broken) || got == nil || len(got) != 0 {
		t.Errorf("visible = %#v, %v", got, err)
	}
}

func TestOperatorCheckFailureIsNotMistakenForADeveloper(t *testing.T) {
	broken := errors.New("timeout")
	list, calls := listing("orders")
	checker := New(permissionstest.Answering(func(context.Context, authorizationv1.SubjectAccessReviewSpec) (status, error) {
		return status{}, broken
	}), testNamespace, WithApis(list))
	if access, err := checker.Access(t.Context(), someone); !errors.Is(err, broken) || access.CanEnter {
		t.Errorf("access = %+v, %v", access, err)
	}
	if calls.Load() != 0 {
		t.Error("listed the APIs of a person whose permissions could not be read")
	}
}

// 500 APIs, the cap respected, and nothing lost.
func TestReviewsAreParallelAndCapped(t *testing.T) {
	const apiCount = 500
	list, _ := listing(apiNames(apiCount)...)
	var running, peak atomic.Int32
	r := permissionstest.Answering(func(_ context.Context, spec authorizationv1.SubjectAccessReviewSpec) (status, error) {
		name := spec.ResourceAttributes.Name
		if name == "" {
			return status{}, nil
		}
		now := running.Add(1)
		defer running.Add(-1)
		for old := peak.Load(); now > old; old = peak.Load() {
			if peak.CompareAndSwap(old, now) {
				break
			}
		}
		time.Sleep(time.Millisecond)
		// Every third API is visible.
		var n int
		_, _ = fmt.Sscanf(name, "api-%d", &n)
		return status{Allowed: n%3 == 0}, nil
	})
	start := time.Now()
	got, err := developers(r, list, 0, newClock()).VisibleApis(t.Context(), someone)
	if err != nil {
		t.Fatal(err)
	}
	if want := (apiCount + 2) / 3; len(got) != want || !slices.IsSorted(got) {
		t.Errorf("visible = %d, want %d, sorted", len(got), want)
	}
	if p := peak.Load(); p > maxParallelReviews || p < 2 {
		t.Errorf("%d reviews at once, want 2 to %d", p, maxParallelReviews)
	}
	if elapsed := time.Since(start); elapsed > reviewTimeout {
		t.Errorf("took %s", elapsed)
	}
	if n := len(r.Asked()); n != apiCount+1 {
		t.Errorf("%d reviews, want one per API plus the one without a name", n)
	}
}

// A failure stops the reviews that have not started.
func TestAFailureStopsTheOtherReviews(t *testing.T) {
	list, _ := listing(apiNames(500)...)
	r := permissionstest.Answering(func(_ context.Context, spec authorizationv1.SubjectAccessReviewSpec) (status, error) {
		if spec.ResourceAttributes.Name == "api-000" {
			return status{}, errors.New("down")
		}
		time.Sleep(time.Millisecond)
		return status{}, nil
	})
	if _, err := developers(r, list, 0, newClock()).VisibleApis(t.Context(), someone); err == nil {
		t.Fatal("no error")
	}
	if n := len(r.Asked()); n > 100 {
		t.Errorf("%d reviews after an early failure", n)
	}
}

func TestAskerGivingUpStopsTheList(t *testing.T) {
	list, _ := listing(apiNames(200)...)
	ctx, cancel := context.WithCancel(t.Context())
	r := permissionstest.Answering(func(_ context.Context, spec authorizationv1.SubjectAccessReviewSpec) (status, error) {
		if spec.ResourceAttributes.Name == "api-005" {
			cancel()
		}
		return status{}, nil
	})
	if got, err := developers(r, list, time.Minute, newClock()).VisibleApis(ctx, someone); err == nil || len(got) != 0 {
		t.Errorf("visible = %v, %v", got, err)
	}
}

func TestAuthorizeAPI(t *testing.T) {
	r := permissionstest.Granting("get apis/orders", "update apis/billing")
	checker := New(r, testNamespace)
	for _, tt := range []struct {
		verb, name string
		allowed    bool
	}{
		{"get", "orders", true},
		{"get", "billing", false},
		{"update", "billing", true},
		{"update", "orders", false},
		{"delete", "orders", false},
		{"get", "", false},
	} {
		err := checker.AuthorizeAPI(t.Context(), someone, tt.verb, tt.name)
		if (err == nil) != tt.allowed || (err != nil && !errors.Is(err, ErrDenied)) {
			t.Errorf("%s %q: %v", tt.verb, tt.name, err)
		}
	}
	if err := checker.CanSeeAPI(t.Context(), someone, "orders"); err != nil {
		t.Errorf("CanSeeAPI: %v", err)
	}
	// The review carries the name, in the namespace of Varco.
	last := r.Asked()[0].ResourceAttributes
	if last.Name != "orders" || last.Namespace != testNamespace || last.Resource != "apis" {
		t.Errorf("review = %+v", last)
	}
	// Every call asks the cluster: nothing is cached.
	before := len(r.Asked())
	_ = checker.CanSeeAPI(t.Context(), someone, "orders")
	_ = checker.CanSeeAPI(t.Context(), someone, "orders")
	if len(r.Asked()) != before+2 {
		t.Error("a by-name check was cached")
	}
}

func TestAuthorizeAPIFailsClosed(t *testing.T) {
	broken := errors.New("unreachable")
	r := permissionstest.Granting()
	r.Fail(broken)
	err := New(r, testNamespace).AuthorizeAPI(t.Context(), someone, "get", "orders")
	if !errors.Is(err, broken) || errors.Is(err, ErrDenied) {
		t.Errorf("error = %v", err)
	}
	var none *Checker
	if err := none.AuthorizeAPI(t.Context(), someone, "get", "orders"); !errors.Is(err, ErrDenied) {
		t.Errorf("no checker: %v", err)
	}
	if err := New(permissionstest.Granting("get apis"), testNamespace).AuthorizeAPI(t.Context(), session.Identity{}, "get", "orders"); !errors.Is(err, ErrDenied) {
		t.Errorf("nobody: %v", err)
	}
}

func TestNoCheckerSeesNothing(t *testing.T) {
	var none *Checker
	if got, err := none.VisibleApis(t.Context(), someone); err != nil || got == nil || len(got) != 0 {
		t.Errorf("visible = %#v, %v", got, err)
	}
}

func TestExpiredEntriesAreDropped(t *testing.T) {
	clk := newClock()
	list, _ := listing("orders")
	checker := developers(permissionstest.Granting("get apis"), list, time.Second, clk)
	for i := range 20 {
		if _, err := checker.VisibleApis(t.Context(), session.Identity{User: fmt.Sprintf("oidc:p%d@example.com", i)}); err != nil {
			t.Fatal(err)
		}
		clk.Advance(2 * time.Second)
	}
	if n := len(checker.visible.cache); n != 1 {
		t.Errorf("%d entries kept, want only the last", n)
	}
}

func TestDeployedProtectedApis(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	deployed := func(name string, protection v1alpha1.Protection) *v1alpha1.Api {
		return &v1alpha1.Api{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: testNamespace},
			Spec:       v1alpha1.ApiSpec{Deployed: &v1alpha1.Exposure{Protection: protection}},
		}
	}
	draft := &v1alpha1.Api{ObjectMeta: metav1.ObjectMeta{Name: "draft", Namespace: testNamespace}}
	deleting := deployed("deleting", v1alpha1.ProtectionProtected)
	deleting.Finalizers = []string{"varcogateway.dev/test"}
	deleting.DeletionTimestamp = &metav1.Time{Time: time.Now()}
	elsewhere := deployed("elsewhere", v1alpha1.ProtectionProtected)
	elsewhere.Namespace = "other"
	reader := fake.NewClientBuilder().WithScheme(scheme).WithObjects(
		deployed("zeta", v1alpha1.ProtectionProtected), deployed("alpha", ""), deployed("open", v1alpha1.ProtectionPublic),
		draft, deleting, elsewhere,
	).Build()
	got, err := DeployedProtectedApis(reader, testNamespace)(t.Context())
	if err != nil || !slices.Equal(got, []string{"alpha", "zeta"}) {
		t.Errorf("listed = %v, %v", got, err)
	}

	broken := errors.New("forbidden")
	failing := fakeFailing{Reader: reader, err: broken}
	if _, err := DeployedProtectedApis(failing, testNamespace)(t.Context()); !errors.Is(err, broken) {
		t.Errorf("error = %v", err)
	}
}

type fakeFailing struct {
	client.Reader
	err error
}

func (f fakeFailing) List(context.Context, client.ObjectList, ...client.ListOption) error {
	return f.err
}

func TestVisibleAsksLiveAndByName(t *testing.T) {
	list, calls := listing("orders")
	r := permissionstest.Granting(named("orders", "open")...)
	checker := developers(r, list, time.Minute, newClock())
	got, err := checker.Visible(t.Context(), someone, []string{"open", "hidden", "orders"})
	if err != nil || !slices.Equal(got, []string{"open", "orders"}) {
		t.Fatalf("visible = %v, %v", got, err)
	}
	// Nothing is kept: the same question is asked again, and no list is read.
	before := len(r.Asked())
	if _, err := checker.Visible(t.Context(), someone, []string{"open"}); err != nil || len(r.Asked()) == before {
		t.Errorf("answered from a cache: %v", err)
	}
	if calls.Load() != 0 {
		t.Errorf("the list was read %d times", calls.Load())
	}
	if got, err := checker.Visible(t.Context(), someone, nil); err != nil || len(got) != 0 {
		t.Errorf("no candidates: %v, %v", got, err)
	}
	r.Fail(errors.New("down"))
	if got, err := checker.Visible(t.Context(), someone, []string{"open"}); err == nil || len(got) != 0 {
		t.Errorf("a failed review shows %v, %v", got, err)
	}
}

func TestDecisionsAreCheckedLiveByName(t *testing.T) {
	list, _ := listing()
	checker := developers(permissionstest.Granting("create keys", "update apis/orders"), list, time.Minute, newClock())
	if err := checker.AuthorizeDecision(t.Context(), someone, "orders"); err != nil {
		t.Errorf("orders: %v", err)
	}
	for _, name := range []string{"billing", ""} {
		if err := checker.AuthorizeDecision(t.Context(), someone, name); !errors.Is(err, ErrDenied) {
			t.Errorf("%q: %v, want a refusal", name, err)
		}
	}
	got, err := checker.Decidable(t.Context(), someone, []string{"billing", "orders"})
	if err != nil || !slices.Equal(got, []string{"orders"}) {
		t.Errorf("decidable = %v, %v", got, err)
	}
	// Without `create keys` nothing is decided, whatever APIs are updated.
	without := developers(permissionstest.Granting("update apis"), list, 0, newClock())
	if err := without.AuthorizeDecision(t.Context(), someone, "orders"); !errors.Is(err, ErrDenied) {
		t.Errorf("without create keys: %v", err)
	}
	if got, err := without.Decidable(t.Context(), someone, []string{"orders"}); err != nil || len(got) != 0 {
		t.Errorf("without create keys decidable = %v, %v", got, err)
	}
}

func TestIsOperator(t *testing.T) {
	list, _ := listing("orders")
	for name, tt := range map[string]struct {
		grants []string
		want   bool
	}{
		"minimum":    {permissionstest.Read, true},
		"names only": {named("orders"), false},
		"nothing":    {nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := developers(permissionstest.Granting(tt.grants...), list, 0, newClock()).IsOperator(t.Context(), someone)
			if err != nil || got != tt.want {
				t.Errorf("IsOperator = %v, %v", got, err)
			}
		})
	}
}
