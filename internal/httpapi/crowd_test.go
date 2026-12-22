// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	authorizationv1 "k8s.io/api/authorization/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/permissions"
	"github.com/mattia33011/varcogateway/internal/permissions/permissionstest"
	"github.com/mattia33011/varcogateway/internal/session"
)

// rule says what one person may do, as RBAC would.
type rule func(verb, resource, name string) bool

// grants allows what is written "verb resource" (every name) or
// "verb resource/name" (that name alone).
func grants(list ...string) rule {
	return func(verb, resource, name string) bool {
		return slices.Contains(list, verb+" "+resource) ||
			name != "" && slices.Contains(list, verb+" "+resource+"/"+name)
	}
}

// except takes one permission away on one name.
func except(r rule, verb, resource, name string) rule {
	return func(v, res, n string) bool { return (v != verb || res != resource || n != name) && r(v, res, n) }
}

// roster is the people of the tests, by the part of their email before the @.
func roster() map[string]rule {
	return map[string]rule{
		// Developers: they see some APIs by name and have nothing else.
		"dana": grants("get apis/orders", "get apis/open"),
		"erin": grants("get apis/orders"),
		// An Operator who can do everything.
		"olga": grants(permissionstest.Edit...),
		// An approver of everything but billing.
		"pat": except(grants(permissionstest.Edit...), "update", "apis", "billing"),
		// An Operator who only reads, and one who sees nothing.
		"nora": grants(permissionstest.Read...),
		"zed":  grants(),
		// Reads everything, creates Keys and may update the orders alone: they
		// decide the requests of the orders and no others.
		"olaf": grants(append(slices.Clone(permissionstest.Read), "create keys", "update apis/orders")...),
	}
}

func email(user string) string { return "oidc:" + user + "@example.com" }

func decode(t *testing.T, rec *httptest.ResponseRecorder, into any) {
	t.Helper()
	if err := json.Unmarshal(rec.Body.Bytes(), into); err != nil {
		t.Fatalf("%s: %v", rec.Body, err)
	}
}

// crowd is a panel with several people, told apart by a header, and APIs of
// every kind.
type crowd struct {
	*panel
	people map[string]rule
}

func newCrowd(t *testing.T, change ...func(*Options)) *crowd {
	t.Helper()
	c := &crowd{people: roster()}
	answer := func(_ context.Context, spec authorizationv1.SubjectAccessReviewSpec) (authorizationv1.SubjectAccessReviewStatus, error) {
		user := strings.TrimSuffix(strings.TrimPrefix(spec.User, "oidc:"), "@example.com")
		a := spec.ResourceAttributes
		r, known := c.people[user]
		return authorizationv1.SubjectAccessReviewStatus{Allowed: known && r(a.Verb, a.Resource, a.Name)}, nil
	}
	c.panel = newPanel(t, append([]func(*Options){func(o *Options) {
		o.Authenticate = func(r *http.Request) (session.Identity, error) {
			user := r.Header.Get("X-User")
			if user == "" {
				return session.Identity{}, errors.New("no session")
			}
			return session.Identity{User: email(user)}, nil
		}
		o.Permissions = permissions.New(permissionstest.Answering(answer), o.Namespace,
			permissions.WithApis(permissions.DeployedProtectedApis(o.Cluster, o.Namespace)))
	}}, change...)...)
	deployed := func(name, prefix string, protection v1alpha1.Protection) {
		e := c.exposure(prefix, protection)
		c.api(name, v1alpha1.ApiSpec{Draft: *e, Deployed: e})
	}
	deployed("orders", "/orders", v1alpha1.ProtectionProtected)
	deployed("billing", "/billing", v1alpha1.ProtectionProtected)
	deployed("open", "/open", v1alpha1.ProtectionPublic)
	c.api("sketch", v1alpha1.ApiSpec{Draft: *c.exposure("/sketch", v1alpha1.ProtectionProtected)})
	return c
}

// see lets a person see more APIs by name, besides those they already see.
func (c *crowd) see(user string, apis ...string) {
	previous := c.people[user]
	named := make([]string, len(apis))
	for i, name := range apis {
		named[i] = "get apis/" + name
	}
	more := grants(named...)
	c.people[user] = func(verb, resource, name string) bool {
		return previous(verb, resource, name) || more(verb, resource, name)
	}
}

// blind takes away what a person saw by name.
func (c *crowd) blind(user string) { c.people[user] = grants() }

// retire makes an API that is being deleted, as a finalizer holds it.
func (c *crowd) retire() {
	c.t.Helper()
	e := c.exposure("/retiring", v1alpha1.ProtectionProtected)
	api := c.api("retiring", v1alpha1.ApiSpec{Draft: *e, Deployed: e})
	api.SetFinalizers([]string{"example.com/hold"})
	if err := c.kube.Update(c.t.Context(), api); err != nil {
		c.t.Fatal(err)
	}
	if err := c.kube.Delete(c.t.Context(), api); err != nil {
		c.t.Fatal(err)
	}
}

// serve answers a request of one person, and checks that it fits the contract.
func (c *crowd) serve(user, method, path, body string, status int, into any) *httptest.ResponseRecorder {
	c.t.Helper()
	rec := httptest.NewRecorder()
	req := request(method, BasePath+path, body)
	req.Header.Set("X-User", user)
	c.handler.ServeHTTP(rec, req)
	if rec.Code != status {
		c.t.Fatalf("%s %s as %s: status %d, want %d, body %s", method, path, user, rec.Code, status, rec.Body)
	}
	fitsContract(c.t, method, path, body, rec)
	if into != nil {
		decode(c.t, rec, into)
	}
	return rec
}

func (c *crowd) refused(user, method, path, body string, status int, code ProblemCode) {
	c.t.Helper()
	var p Problem
	c.serve(user, method, path, body, status, &p)
	if p.Code != code {
		c.t.Fatalf("%s %s as %s: code %s, want %s", method, path, user, p.Code, code)
	}
}

// post sends a request for an application to call an API.
func (c *crowd) post(user, api, application string, status int, code ProblemCode) {
	c.t.Helper()
	c.refused(user, "POST", "/requests", fmt.Sprintf(`{"apiName":%q,"application":%q}`, api, application), status, code)
}

func (c *crowd) ask(user, api, application string) AccessRequest {
	c.t.Helper()
	var out AccessRequest
	c.serve(user, "POST", "/requests", fmt.Sprintf(`{"apiName":%q,"application":%q,"reason":"for tests"}`, api, application),
		http.StatusCreated, &out)
	return out
}

// seed writes a request as it would be if somebody had asked.
func (c *crowd) seed(requester, api, application string) string {
	c.t.Helper()
	r := &v1alpha1.AccessRequest{
		ObjectMeta: metav1.ObjectMeta{Namespace: c.namespace, GenerateName: "req-"},
		Spec: v1alpha1.AccessRequestSpec{
			APIName: v1alpha1.ConsumerName(api), Application: v1alpha1.ConsumerName(application), Requester: requester,
		},
	}
	c.create(r)
	return r.Name
}

func (c *crowd) stored(id string) *v1alpha1.AccessRequest {
	c.t.Helper()
	var r v1alpha1.AccessRequest
	if err := c.kube.Get(c.t.Context(), client.ObjectKey{Namespace: c.namespace, Name: id}, &r); err != nil {
		c.t.Fatal(err)
	}
	return &r
}

// settle tells the state of a request, as the controller does.
func (c *crowd) settle(id string, state v1alpha1.RequestState, consumer string) {
	c.t.Helper()
	r := c.stored(id)
	r.Status = v1alpha1.AccessRequestStatus{State: state, ConsumerName: v1alpha1.ConsumerName(consumer)}
	if state != v1alpha1.RequestStatePending {
		r.Status.DecidedAt = &metav1.Time{Time: time.Now().UTC().Truncate(time.Second)}
	}
	if err := c.kube.Status().Update(c.t.Context(), r); err != nil {
		c.t.Fatal(err)
	}
}

// close decides a request and applies the decision, as the controller does for
// whatever is not an approval.
func (c *crowd) close(id string, d v1alpha1.Decision) {
	c.t.Helper()
	r := c.stored(id)
	r.Spec.Decision = &d
	if err := c.kube.Update(c.t.Context(), r); err != nil {
		c.t.Fatal(err)
	}
	state := map[v1alpha1.DecisionValue]v1alpha1.RequestState{
		v1alpha1.DecisionRejected: v1alpha1.RequestStateRejected, v1alpha1.DecisionWithdrawn: v1alpha1.RequestStateWithdrawn,
		v1alpha1.DecisionApproved: v1alpha1.RequestStateApproved,
	}[d.Value]
	c.settle(id, state, "")
}

// grant applies an approval as the controller does: the Consumer of the
// requester, the Access, then the state.
func (c *crowd) grant(id string) {
	c.t.Helper()
	r := c.stored(id)
	r.Spec.Decision = &v1alpha1.Decision{Value: v1alpha1.DecisionApproved, DecidedBy: email("olga")}
	if err := c.kube.Update(c.t.Context(), r); err != nil {
		c.t.Fatal(err)
	}
	c.create(&v1alpha1.Consumer{
		ObjectMeta: metav1.ObjectMeta{Namespace: c.namespace, Name: string(r.Spec.Application)},
		Spec:       v1alpha1.ConsumerSpec{Owner: r.Spec.Requester},
	})
	api := c.resource(string(r.Spec.APIName))
	api.Spec.Access = append(api.Spec.Access, v1alpha1.Access{ConsumerName: r.Spec.Application})
	if err := c.kube.Update(c.t.Context(), api); err != nil {
		c.t.Fatal(err)
	}
	c.settle(id, v1alpha1.RequestStateApproved, string(r.Spec.Application))
}

func (c *crowd) list(user, query string) (items []AccessRequest, undecidable int) {
	c.t.Helper()
	var out struct {
		Items       []AccessRequest
		Undecidable int
	}
	rec := c.serve(user, "GET", "/requests"+query, "", http.StatusOK, &out)
	if !strings.Contains(rec.Body.String(), `"items":[`) {
		c.t.Fatalf("items is not a list: %s", rec.Body)
	}
	return out.Items, out.Undecidable
}

// listed is the identifiers of the requests that a person lists, sorted.
func (c *crowd) listed(user, query string) []string {
	c.t.Helper()
	items, _ := c.list(user, query)
	out := ids(items)
	slices.Sort(out)
	return out
}

func ids(items []AccessRequest) []string {
	out := []string{}
	for _, r := range items {
		out = append(out, r.Id)
	}
	return out
}

func sorted(names ...string) []string {
	out := slices.Clone(names)
	slices.Sort(out)
	return out
}

func (c *crowd) catalog(user string) []CatalogApi {
	c.t.Helper()
	var out struct{ Items []CatalogApi }
	rec := c.serve(user, "GET", "/catalog", "", http.StatusOK, &out)
	if !strings.Contains(rec.Body.String(), `"items":[`) {
		c.t.Fatalf("items is not a list: %s", rec.Body)
	}
	return out.Items
}

func catalogNames(items []CatalogApi) []string {
	out := []string{}
	for _, i := range items {
		out = append(out, i.Name)
	}
	return out
}

// consumer creates a Consumer as an Operator would, with an owner if given.
func (c *crowd) consumer(name, owner string) *v1alpha1.Consumer {
	c.t.Helper()
	consumer := &v1alpha1.Consumer{
		ObjectMeta: metav1.ObjectMeta{Namespace: c.namespace, Name: name},
		Spec:       v1alpha1.ConsumerSpec{Owner: owner},
	}
	c.create(consumer)
	return consumer
}
