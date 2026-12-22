// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/history"
	"github.com/mattia33011/varcogateway/internal/permissions/permissionstest"
)

// backend creates the Service "orders" of the allowed namespace with the ports.
func (p *panel) backend(ports ...corev1.ServicePort) {
	p.t.Helper()
	p.create(&corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Namespace: p.allowed, Name: "orders"},
		Spec:       corev1.ServiceSpec{Ports: ports},
	})
}

func tcp(port int32) corev1.ServicePort {
	return corev1.ServicePort{Name: fmt.Sprintf("p%d", port), Port: port, Protocol: corev1.ProtocolTCP}
}

func deployBody(revision string) string { return `{"draftRevision":"` + revision + `"}` }

func (p *panel) deploy(name, revision string) Api {
	p.t.Helper()
	var out Api
	p.call("POST", "/apis/"+name+"/deploy", deployBody(revision), http.StatusAccepted, &out)
	return out
}

// blocked deploys and expects the checks to refuse it, nothing written.
func (p *panel) blocked(name, revision string) []string {
	p.t.Helper()
	before := p.resource(name)
	var problem Problem
	p.call("POST", "/apis/"+name+"/deploy", deployBody(revision), http.StatusUnprocessableEntity, &problem)
	if problem.Code != ProblemCodeDeployBlocked || problem.Blockers == nil {
		p.t.Fatalf("problem = %+v", problem)
	}
	after := p.resource(name)
	if after.ResourceVersion != before.ResourceVersion {
		p.t.Errorf("something was written: %+v", after.Spec)
	}
	return blockers(*problem.Blockers)
}

func TestDeploy(t *testing.T) {
	p := newPanel(t)
	p.backend(tcp(8080))
	p.api("orders", v1alpha1.ApiSpec{Draft: *p.exposure("/orders", v1alpha1.ProtectionPublic)})
	revision := p.get("orders").DraftRevision

	got := p.deploy("orders", revision)
	// Between the write and the confirmation of the controller.
	if !got.Deployed || got.Status == nil || *got.Status != ApiStatusWaiting ||
		got.Reason == nil || got.Reason.Code != ReasonCodeWaitingForController ||
		got.PendingChanges || got.DeployedSpec == nil || got.DraftRevision != revision ||
		got.Url == nil || *got.Url != "http://api.example.test/orders" {
		t.Errorf("deployed = %+v, %+v", got, got.Reason)
	}
	resource := p.resource("orders")
	if resource.Spec.Deployed == nil || fingerprint(*resource.Spec.Deployed) != revision ||
		resource.Annotations[history.AnnotationLastAuthor] != "oidc:editor@example.com" {
		t.Errorf("resource = %+v", resource)
	}

	// Once the controller has caught up, the status is what it says.
	p.observe("orders", v1alpha1.ApiStatus{State: v1alpha1.ApiStateReady})
	if got := p.get("orders"); *got.Status != ApiStatusReady || got.Reason != nil {
		t.Errorf("status = %v, %+v", *got.Status, got.Reason)
	}
	want := []string{"api.deploy api name=orders related= success"}
	if got := entries(t, p.db); !slices.Equal(got, want) {
		t.Errorf("history = %q", got)
	}
}

// The checks keep a deploy from writing anything.
func TestDeployIsBlockedBeforeAnythingIsWritten(t *testing.T) {
	p := newPanel(t)
	p.create(&corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Namespace: p.allowed, Name: "orders"},
		Spec: corev1.ServiceSpec{Ports: []corev1.ServicePort{
			tcp(8080), {Name: "dns", Port: 53, Protocol: corev1.ProtocolUDP}, tcp(80),
		}},
	})
	complete := func(change func(*v1alpha1.Exposure)) string {
		e := p.exposure("/orders", v1alpha1.ProtectionPublic)
		change(e)
		name := fmt.Sprintf("api%d", len(p.list()))
		p.api(name, v1alpha1.ApiSpec{Draft: *e})
		return name
	}
	for name, tt := range map[string]struct {
		change func(*v1alpha1.Exposure)
		want   []string
	}{
		"nothing filled in":    {func(e *v1alpha1.Exposure) { e.Address, e.Backend = nil, nil }, []string{"incomplete address", "incomplete backend"}},
		"no service":           {func(e *v1alpha1.Exposure) { e.Backend.Service.Name = "missing" }, []string{"backendNotFound backend.service.name"}},
		"wrong port":           {func(e *v1alpha1.Exposure) { e.Backend.Service.Port = 9090 }, []string{"backendNotFound backend.service.port"}},
		"port of another kind": {func(e *v1alpha1.Exposure) { e.Backend.Service.Port = 53 }, []string{"backendNotFound backend.service.port"}},
		"no namespace":         {func(e *v1alpha1.Exposure) { e.Backend.Service.Namespace = "" }, []string{"backendNotFound backend.service.name"}},
		"external host on a Gateway without them": {
			func(e *v1alpha1.Exposure) {
				e.Backend = &v1alpha1.Backend{Type: v1alpha1.BackendTypeExternal,
					External: &v1alpha1.ExternalBackend{Host: "partner.example.com", Port: 443}}
			},
			[]string{"capabilityUnsupported backend.type"},
		},
		"external loopback": {
			func(e *v1alpha1.Exposure) {
				e.Address.Gateway.Name, e.Address.Host = "full", "full.example.test"
				e.Backend = &v1alpha1.Backend{Type: v1alpha1.BackendTypeExternal,
					External: &v1alpha1.ExternalBackend{Host: "127.0.0.1", Port: 443}}
			},
			[]string{"invalidResource backend.external.host"},
		},
		"external without a port": {
			func(e *v1alpha1.Exposure) {
				e.Address.Gateway.Name, e.Address.Host = "full", "full.example.test"
				e.Backend = &v1alpha1.Backend{Type: v1alpha1.BackendTypeExternal,
					External: &v1alpha1.ExternalBackend{Host: "partner.example.com"}}
			},
			[]string{"incomplete backend.external.port"},
		},
		"host not allowed": {func(e *v1alpha1.Exposure) { e.Address.Host = "gone.example.test" }, []string{"hostNotAllowed address.host"}},
		"namespace not allowed": {
			func(e *v1alpha1.Exposure) { e.Backend.Service.Namespace = "forbidden" },
			[]string{"backendNamespaceNotAllowed backend.service.namespace"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			api := complete(tt.change)
			if got := p.blocked(api, p.get(api).DraftRevision); !slices.Equal(got, tt.want) {
				t.Errorf("blockers = %q, want %q", got, tt.want)
			}
			if p.resource(api).Spec.Deployed != nil {
				t.Error("deployed")
			}
		})
	}

	// What the person is told names the ports on offer, and only those of TCP.
	e := p.exposure("/orders", v1alpha1.ProtectionPublic)
	e.Backend.Service.Port = 9090
	p.api("ports", v1alpha1.ApiSpec{Draft: *e})
	var problem Problem
	p.call("POST", "/apis/ports/deploy", deployBody(p.get("ports").DraftRevision), http.StatusUnprocessableEntity, &problem)
	if m := (*problem.Blockers)[0].Message; m != "The Service "+p.allowed+"/orders has no TCP port 9090: its TCP ports are 80, 8080." {
		t.Errorf("message = %q", m)
	}

	// The controller has the last word.
	p.api("refused", v1alpha1.ApiSpec{Draft: *p.exposure("/refused", v1alpha1.ProtectionPublic)})
	p.controller.refusal = &v1alpha1.Reason{Code: v1alpha1.ReasonCapabilityUnsupported, Field: "protection", Message: "no"}
	if got := p.blocked("refused", p.get("refused").DraftRevision); !slices.Equal(got, []string{"capabilityUnsupported protection"}) {
		t.Errorf("blockers = %q", got)
	}
	// A refused deploy is still a recorded change, and a failed one.
	for _, e := range entries(t, p.db) {
		if !strings.HasSuffix(e, " failure") {
			t.Errorf("entry %q", e)
		}
	}
}

// An address held by another API, or a Service that cannot be read, never
// leads to a deploy.
func TestDeployWithConflictOrUnreadableService(t *testing.T) {
	p := newPanel(t)
	p.backend(tcp(8080))
	held := p.exposure("/orders", v1alpha1.ProtectionPublic)
	p.api("holder", v1alpha1.ApiSpec{Draft: *held, Deployed: held})
	p.api("late", v1alpha1.ApiSpec{Draft: *p.exposure("/orders/", v1alpha1.ProtectionPublic)})
	if got := p.blocked("late", p.get("late").DraftRevision); !slices.Equal(got, []string{"addressConflict address.pathPrefix"}) {
		t.Errorf("blockers = %q", got)
	}

	forbidden := newPanel(t, func(o *Options) {
		o.Cluster = history.NewClient(interceptor.NewClient(testKube(t), interceptor.Funcs{
			Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
				if _, ok := obj.(*corev1.Service); ok {
					return apierrors.NewForbidden(corev1.Resource("services"), key.Name, nil)
				}
				return c.Get(ctx, key, obj, opts...)
			},
		}))
	})
	forbidden.api("orders", v1alpha1.ApiSpec{Draft: *forbidden.exposure("/orders", v1alpha1.ProtectionPublic)})
	rec := forbidden.call("POST", "/apis/orders/deploy", deployBody(forbidden.get("orders").DraftRevision),
		http.StatusServiceUnavailable, nil)
	if !strings.Contains(rec.Body.String(), "clusterUnavailable") || forbidden.resource("orders").Spec.Deployed != nil {
		t.Errorf("answer %s, deployed %v", rec.Body, forbidden.resource("orders").Spec.Deployed)
	}
}

func TestDeployRefusals(t *testing.T) {
	p := newPanel(t)
	p.backend(tcp(8080))
	p.api("orders", v1alpha1.ApiSpec{Draft: *p.exposure("/orders", v1alpha1.ProtectionPublic)})
	revision := p.get("orders").DraftRevision

	p.refused("POST", "/apis/nothing/deploy", deployBody(revision), http.StatusNotFound, ProblemCodeNotFound)
	// Not the draft that was seen: neither deployed nor refused by the checks.
	p.refused("POST", "/apis/orders/deploy", deployBody("0123"), http.StatusConflict, ProblemCodeRevisionMismatch)
	if p.resource("orders").Spec.Deployed != nil {
		t.Fatal("deployed")
	}
	// The draft changed elsewhere after the page was read.
	changed := p.resource("orders")
	changed.Spec.Draft.TimeoutSeconds = 9
	if err := p.kube.Update(t.Context(), changed); err != nil {
		t.Fatal(err)
	}
	p.refused("POST", "/apis/orders/deploy", deployBody(revision), http.StatusConflict, ProblemCodeRevisionMismatch)
	if p.resource("orders").Spec.Deployed != nil {
		t.Fatal("an outdated draft was deployed")
	}

	deleting := p.api("going", v1alpha1.ApiSpec{Draft: *p.exposure("/going", v1alpha1.ProtectionPublic)})
	deleting.Finalizers = []string{"example.com/hold"}
	if err := p.kube.Update(t.Context(), deleting); err != nil {
		t.Fatal(err)
	}
	revision = p.get("going").DraftRevision
	if err := p.kube.Delete(t.Context(), deleting); err != nil {
		t.Fatal(err)
	}
	p.refused("POST", "/apis/going/deploy", deployBody(revision), http.StatusConflict, ProblemCodeResourceDeleting)
	p.refused("POST", "/apis/going/discard-changes", deployBody(revision), http.StatusConflict, ProblemCodeResourceDeleting)
	p.refused("POST", "/apis/going/withdraw", "", http.StatusConflict, ProblemCodeResourceDeleting)
	if p.resource("going").Spec.Deployed != nil {
		t.Error("deployed while being deleted")
	}
}

// A new deploy of an API that already answers replaces the deployed version
// with the draft; a refused one leaves what answers as it is.
func TestDeployAgain(t *testing.T) {
	p := newPanel(t)
	p.backend(tcp(8080))
	old := p.exposure("/orders", v1alpha1.ProtectionPublic)
	p.api("orders", v1alpha1.ApiSpec{Draft: *old, Deployed: old, Access: []v1alpha1.Access{{ConsumerName: "web-shop"}}})
	p.observe("orders", v1alpha1.ApiStatus{State: v1alpha1.ApiStateReady})

	// Nothing pending: the same version again, and the status as confirmed.
	same := p.deploy("orders", p.get("orders").DraftRevision)
	if same.Status == nil || *same.Status != ApiStatusReady || same.PendingChanges {
		t.Errorf("retry = %v, %+v", same.Status, same.Reason)
	}

	// A draft that cannot be deployed leaves the deployed version alone.
	resource := p.resource("orders")
	resource.Spec.Draft.Backend.Service.Port = 9090
	if err := p.kube.Update(t.Context(), resource); err != nil {
		t.Fatal(err)
	}
	pending := p.get("orders")
	if !pending.PendingChanges {
		t.Fatal("no pending changes")
	}
	p.blocked("orders", pending.DraftRevision)
	if got := p.resource("orders"); got.Spec.Deployed.Backend.Service.Port != 8080 {
		t.Errorf("deployed = %+v", got.Spec.Deployed)
	}
	p.observe("orders", v1alpha1.ApiStatus{State: v1alpha1.ApiStateReady})
	if got := p.get("orders"); *got.Status != ApiStatusReady || got.DeployedSpec == nil {
		t.Errorf("status = %v", got.Status)
	}

	// A good one replaces it, and the status says that it is not confirmed.
	resource = p.resource("orders")
	resource.Spec.Draft.Backend.Service.Port = 8080
	resource.Spec.Draft.TimeoutSeconds = 30
	if err := p.kube.Update(t.Context(), resource); err != nil {
		t.Fatal(err)
	}
	got := p.deploy("orders", p.get("orders").DraftRevision)
	if got.PendingChanges || got.Status == nil || *got.Status != ApiStatusWaiting ||
		got.Reason.Code != ReasonCodeWaitingForController || *got.DeployedSpec.TimeoutSeconds != 30 {
		t.Errorf("deployed again = %+v, %+v", got, got.Reason)
	}
	if after := p.resource("orders"); after.Spec.Deployed.TimeoutSeconds != 30 || len(after.Spec.Access) != 1 {
		t.Errorf("resource = %+v", after.Spec)
	}
}

// Between the reading and the writing the resource can change: a deploy is
// repeated, and judged again, if the draft is the same, and refused if not.
func TestDeployDuringAConcurrentChange(t *testing.T) {
	for name, tt := range map[string]struct {
		meanwhile func(*v1alpha1.Api, client.Client) error
		status    int
	}{
		"status written": {func(api *v1alpha1.Api, c client.Client) error {
			api.Status.State = v1alpha1.ApiStateWaiting
			return c.Status().Update(context.Background(), api)
		}, http.StatusAccepted},
		"draft changed": {func(api *v1alpha1.Api, c client.Client) error {
			api.Spec.Draft.TimeoutSeconds = 7
			return c.Update(context.Background(), api)
		}, http.StatusConflict},
		"made incomplete": {func(api *v1alpha1.Api, c client.Client) error {
			api.Spec.Draft.Address = nil
			return c.Update(context.Background(), api)
		}, http.StatusConflict},
	} {
		t.Run(name, func(t *testing.T) {
			done := false
			p := newPanel(t, func(o *Options) {
				o.Cluster = history.NewClient(interceptor.NewClient(testKube(t), interceptor.Funcs{
					Update: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
						if !done {
							done = true
							var api v1alpha1.Api
							if err := c.Get(ctx, client.ObjectKeyFromObject(obj), &api); err != nil {
								return err
							}
							if err := tt.meanwhile(&api, c); err != nil {
								return err
							}
						}
						return c.Update(ctx, obj, opts...)
					},
				}))
			})
			p.backend(tcp(8080))
			p.api("orders", v1alpha1.ApiSpec{Draft: *p.exposure("/orders", v1alpha1.ProtectionPublic)})
			p.call("POST", "/apis/orders/deploy", deployBody(p.get("orders").DraftRevision), tt.status, nil)
			if deployed := p.resource("orders").Spec.Deployed != nil; deployed != (tt.status == http.StatusAccepted) {
				t.Errorf("deployed = %v", deployed)
			}
		})
	}
}

func TestWithdraw(t *testing.T) {
	p := newPanel(t)
	p.refused("POST", "/apis/nothing/withdraw", "", http.StatusNotFound, ProblemCodeNotFound)

	exposure := p.exposure("/orders", v1alpha1.ProtectionPublic)
	draft := exposure.DeepCopy()
	draft.TimeoutSeconds = 12
	p.api("orders", v1alpha1.ApiSpec{Draft: *draft, Deployed: exposure, Access: []v1alpha1.Access{{ConsumerName: "web-shop"}}})
	p.observe("orders", v1alpha1.ApiStatus{State: v1alpha1.ApiStateReady})

	var got Api
	p.call("POST", "/apis/orders/withdraw", "", http.StatusAccepted, &got)
	if got.Deployed || got.DeployedSpec != nil || got.Url != nil || got.Status == nil || *got.Status != ApiStatusWithdrawing ||
		got.Reason == nil || got.Reason.Code != ReasonCodeWaitingForController {
		t.Errorf("withdrawn = %+v, %+v", got, got.Reason)
	}
	// Nothing but `deployed` is touched: the draft, with its edits, and the accesses.
	resource := p.resource("orders")
	if resource.Spec.Deployed != nil || resource.Spec.Draft.TimeoutSeconds != 12 || len(resource.Spec.Access) != 1 ||
		resource.Annotations[history.AnnotationLastAuthor] != "oidc:editor@example.com" {
		t.Errorf("resource = %+v", resource.Spec)
	}
	if got.Access[0].Status != AccessStatusWaiting || got.Access[0].Reason.Code != ReasonCodeNotDeployed {
		t.Errorf("access = %+v", got.Access)
	}
	// While the controller takes the route down it says so; then nothing is left.
	p.observe("orders", v1alpha1.ApiStatus{State: v1alpha1.ApiStateWithdrawing})
	if again := p.get("orders"); *again.Status != ApiStatusWithdrawing || again.Reason != nil {
		t.Errorf("status = %v, %+v", *again.Status, again.Reason)
	}
	p.observe("orders", v1alpha1.ApiStatus{})
	if again := p.get("orders"); again.Status != nil || again.Deployed {
		t.Errorf("after = %+v", again)
	}

	p.refused("POST", "/apis/orders/withdraw", "", http.StatusConflict, ProblemCodeNotDeployed)
	p.api("draft", v1alpha1.ApiSpec{})
	p.refused("POST", "/apis/draft/withdraw", "", http.StatusConflict, ProblemCodeNotDeployed)

	want := []string{
		"api.withdraw api name=orders related= success",
		"api.withdraw api name=nothing related= failure",
	}
	got2 := entries(t, p.db)
	for _, w := range want {
		if !slices.Contains(got2, w) {
			t.Errorf("history = %q, missing %q", got2, w)
		}
	}
}

func TestDiscardChanges(t *testing.T) {
	p := newPanel(t)
	p.backend(tcp(8080))
	exposure := p.exposure("/orders", v1alpha1.ProtectionPublic)
	draft := exposure.DeepCopy()
	draft.Address.PathPrefix, draft.TimeoutSeconds = "/shop", 12
	p.api("orders", v1alpha1.ApiSpec{Draft: *draft, Deployed: exposure, Access: []v1alpha1.Access{{ConsumerName: "web-shop"}}})
	p.observe("orders", v1alpha1.ApiStatus{State: v1alpha1.ApiStateReady})
	before := p.get("orders")
	if !before.PendingChanges {
		t.Fatal("no pending changes")
	}

	p.refused("POST", "/apis/orders/discard-changes", deployBody("0123"), http.StatusConflict, ProblemCodeRevisionMismatch)
	if p.resource("orders").Spec.Draft.TimeoutSeconds != 12 {
		t.Fatal("discarded unseen")
	}
	var got Api
	p.call("POST", "/apis/orders/discard-changes", deployBody(before.DraftRevision), http.StatusOK, &got)
	// The draft is a new generation of the resource: the status waits for the controller.
	if got.PendingChanges || got.DraftRevision != fingerprint(*exposure) || *got.Draft.Address.PathPrefix != "/orders" ||
		*got.Status != ApiStatusWaiting {
		t.Errorf("discarded = %+v", got)
	}
	resource := p.resource("orders")
	// The deployed version, the accesses and the status are not touched.
	if resource.Spec.Deployed.Address.PathPrefix != "/orders" || resource.Spec.Deployed.TimeoutSeconds != 0 ||
		resource.Spec.Draft.TimeoutSeconds != 0 || len(resource.Spec.Access) != 1 ||
		resource.Status.State != v1alpha1.ApiStateReady || resource.Generation != 2 {
		t.Errorf("resource = %+v", resource.Spec)
	}

	// Nothing to discard on a draft.
	p.api("draft", v1alpha1.ApiSpec{})
	p.refused("POST", "/apis/draft/discard-changes", deployBody(p.get("draft").DraftRevision),
		http.StatusConflict, ProblemCodeNotDeployed)
	p.refused("POST", "/apis/nothing/discard-changes", deployBody("1"), http.StatusNotFound, ProblemCodeNotFound)
	if !slices.Contains(entries(t, p.db), "api.discardChanges api name=orders related= success") {
		t.Errorf("history = %q", entries(t, p.db))
	}
}

func TestDelete(t *testing.T) {
	p := newPanel(t)
	p.refused("DELETE", "/apis/nothing", "", http.StatusNotFound, ProblemCodeNotFound)

	// A finalizer, as the controller puts one, keeps the API while it is taken down.
	exposure := p.exposure("/orders", v1alpha1.ProtectionPublic)
	api := p.api("orders", v1alpha1.ApiSpec{Draft: *exposure, Deployed: exposure})
	api.Finalizers = []string{"example.com/hold"}
	if err := p.kube.Update(t.Context(), api); err != nil {
		t.Fatal(err)
	}
	p.call("DELETE", "/apis/orders", "", http.StatusAccepted, nil)
	resource := p.resource("orders")
	if resource.DeletionTimestamp.IsZero() || resource.Spec.Deployed == nil ||
		resource.Annotations[history.AnnotationLastAuthor] != "oidc:editor@example.com" {
		t.Errorf("resource = %+v", resource)
	}
	if got := p.get("orders"); got.Status == nil || *got.Status != ApiStatusDeleting {
		t.Errorf("status = %v", got.Status)
	}
	// Again: it is going already.
	p.call("DELETE", "/apis/orders", "", http.StatusAccepted, nil)
	if got := p.list(); len(got) != 1 {
		t.Errorf("list = %+v", got)
	}

	// Without a finalizer it is gone at once.
	p.api("draft", v1alpha1.ApiSpec{})
	p.call("DELETE", "/apis/draft", "", http.StatusAccepted, nil)
	p.refused("GET", "/apis/draft", "", http.StatusNotFound, ProblemCodeNotFound)
	if !slices.Contains(entries(t, p.db), "api.delete api name=draft related= success") {
		t.Errorf("history = %q", entries(t, p.db))
	}
}

// Deploy, withdraw and delete are not allowed to who cannot update or delete.
func TestDeployPermissions(t *testing.T) {
	for name, tt := range map[string]struct {
		without string
		ids     []string
	}{
		"update": {"update apis", []string{"deployApi", "withdrawApi", "discardChanges"}},
		"delete": {"delete apis", []string{"deleteApi"}},
	} {
		grants := slices.DeleteFunc(slices.Clone(permissionstest.Edit), func(g string) bool { return g == tt.without })
		store, _ := testHistory(t)
		h := newHandlerWithHistory(t, somebody, permissionstest.Granting(grants...), store)
		for _, id := range tt.ids {
			r := validRequests[id]
			if _, p := do(t, h, request(r.method, BasePath+r.path, r.body)); p.Status != http.StatusForbidden {
				t.Errorf("without %s, %s: status %d", name, id, p.Status)
			}
		}
	}
}

// Every deploy leaves a request that is new, also when the deployed version is
// the same: it is how the controller is told to try a failed API again, and the
// generation does not change with it.
func TestEveryDeployLeavesANewRequest(t *testing.T) {
	p := newPanel(t)
	p.backend(tcp(8080))
	old := p.exposure("/orders", v1alpha1.ProtectionPublic)
	p.api("orders", v1alpha1.ApiSpec{Draft: *old, Deployed: old})

	p.deploy("orders", p.get("orders").DraftRevision)
	first := p.resource("orders")
	p.deploy("orders", p.get("orders").DraftRevision)
	second := p.resource("orders")

	a, b := first.Annotations[v1alpha1.AnnotationDeployRequest], second.Annotations[v1alpha1.AnnotationDeployRequest]
	if a == "" || b == "" || a == b {
		t.Errorf("requests = %q then %q, want two different ones", a, b)
	}
	if first.Generation != second.Generation {
		t.Errorf("generation %d then %d: the same version changes nothing else", first.Generation, second.Generation)
	}

	// A deploy that is refused leaves the request as it was.
	r := p.resource("orders")
	r.Spec.Draft.Backend.Service.Port = 9090
	if err := p.kube.Update(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	p.blocked("orders", p.get("orders").DraftRevision)
	if got := p.resource("orders").Annotations[v1alpha1.AnnotationDeployRequest]; got != b {
		t.Errorf("a refused deploy left the request %q, want %q", got, b)
	}
}
