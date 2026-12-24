// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/yaml"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/history"
	"github.com/mattia33011/varcogateway/internal/permissions/permissionstest"
)

func blockers(reasons []Reason) []string {
	var out []string
	for _, r := range reasons {
		field := ""
		if r.Field != nil {
			field = *r.Field
		}
		out = append(out, string(r.Code)+" "+field)
	}
	return out
}

func TestCreateReadAndList(t *testing.T) {
	p := newPanel(t)
	if items := p.list(); items == nil || len(items) != 0 {
		t.Fatalf("items = %v", items)
	}

	var created Api
	p.call("POST", "/apis", `{"name":"orders"}`, http.StatusCreated, &created)
	if created.Name != "orders" || created.Deployed || created.PendingChanges || created.Status != nil ||
		created.Protection != Protected || created.Draft.Protection != Protected || created.DraftRevision == "" ||
		created.DeployedSpec != nil || created.Url != nil || created.Address != nil ||
		created.Access == nil || created.Warnings == nil {
		t.Errorf("created = %+v", created)
	}
	if got, want := blockers(created.DeployBlockers), []string{"incomplete address", "incomplete backend"}; !slices.Equal(got, want) {
		t.Errorf("blockers = %q", got)
	}
	resource := p.resource("orders")
	if resource.Spec.Deployed != nil || resource.Spec.Draft.Protection != v1alpha1.ProtectionProtected ||
		resource.Annotations[history.AnnotationLastAuthor] != "oidc:editor@example.com" {
		t.Errorf("resource = %+v", resource)
	}

	p.refused("POST", "/apis", `{"name":"orders"}`, http.StatusConflict, ProblemCodeNameTaken)
	p.call("POST", "/apis", `{"name":"catalog"}`, http.StatusCreated, nil)
	var names []string
	for _, item := range p.list() {
		names = append(names, item.Name)
	}
	if !slices.Equal(names, []string{"catalog", "orders"}) {
		t.Errorf("names = %q", names)
	}
	if got := p.get("orders"); got.DraftRevision != created.DraftRevision {
		t.Errorf("revision %q, then %q", created.DraftRevision, got.DraftRevision)
	}
	p.refused("GET", "/apis/nothing", "", http.StatusNotFound, ProblemCodeNotFound)

	want := []string{
		"api.create api name=orders related= success",
		"api.create api name=orders related= failure",
		"api.create api name=catalog related= success",
	}
	if got := entries(t, p.db); !slices.Equal(got, want) {
		t.Errorf("history = %q", got)
	}
}

// The list shows the backend and the rate limit of what is shown for the rest
// of the row: the deployed version, or the draft if there is none.
func TestListShowsBackendAndRateLimit(t *testing.T) {
	p := newPanel(t)
	deployed := p.exposure("/orders", v1alpha1.ProtectionProtected)
	deployed.RateLimit = &v1alpha1.RateLimit{Requests: 100, Unit: v1alpha1.RateLimitPerSecond}
	draft := p.exposure("/orders", v1alpha1.ProtectionProtected)
	draft.RateLimit = &v1alpha1.RateLimit{Requests: 5, Unit: v1alpha1.RateLimitPerMinute}
	draft.Backend.Service.Name = "other"
	p.api("orders", v1alpha1.ApiSpec{Draft: *draft, Deployed: deployed})
	p.api("reports", v1alpha1.ApiSpec{Draft: *draft})
	p.api("bare", v1alpha1.ApiSpec{Draft: v1alpha1.Exposure{}})

	items := map[string]ApiSummary{}
	for _, item := range p.list() {
		items[item.Name] = item
	}
	orders := items["orders"]
	if orders.Backend == nil || orders.Backend.Service == nil || *orders.Backend.Service.Name != "orders" ||
		orders.RateLimit == nil || orders.RateLimit.Requests != 100 || orders.RateLimit.Unit != Second {
		t.Errorf("orders = %+v", orders)
	}
	reports := items["reports"]
	if reports.Backend == nil || *reports.Backend.Service.Name != "other" ||
		reports.RateLimit == nil || reports.RateLimit.Requests != 5 || reports.RateLimit.Unit != Minute {
		t.Errorf("reports = %+v", reports)
	}
	if bare := items["bare"]; bare.Backend != nil || bare.RateLimit != nil {
		t.Errorf("bare = %+v", bare)
	}
	// The page of one API says the same as its row.
	if got := p.get("orders"); got.Backend == nil || got.RateLimit == nil || got.RateLimit.Requests != 100 {
		t.Errorf("detail = %+v", got)
	}
}

// A name being deleted is not used again, and the API says that it is going.
func TestAPIBeingDeleted(t *testing.T) {
	p := newPanel(t)
	api := &v1alpha1.Api{
		ObjectMeta: metav1.ObjectMeta{Namespace: p.namespace, Name: "legacy", Finalizers: []string{"example.com/hold"}},
		Spec:       v1alpha1.ApiSpec{Draft: v1alpha1.Exposure{}},
	}
	p.create(api)
	revision := p.get("legacy").DraftRevision
	if err := p.kube.Delete(t.Context(), api); err != nil {
		t.Fatal(err)
	}
	if got := p.get("legacy"); got.Status == nil || *got.Status != ApiStatusDeleting {
		t.Errorf("status = %v", got.Status)
	}
	p.refused("POST", "/apis", `{"name":"legacy"}`, http.StatusConflict, ProblemCodeResourceDeleting)
	p.refused("PUT", "/apis/legacy/draft", draftBody(revision, `{"protection":"public"}`),
		http.StatusConflict, ProblemCodeResourceDeleting)
}

func TestSaveDraft(t *testing.T) {
	p := newPanel(t)
	deployed := p.exposure("/orders", v1alpha1.ProtectionPublic)
	p.api("orders", v1alpha1.ApiSpec{
		Draft: *deployed, Deployed: deployed, Access: []v1alpha1.Access{{ConsumerName: "web-shop"}},
	})
	p.observe("orders", v1alpha1.ApiStatus{State: v1alpha1.ApiStateReady})
	before := p.get("orders")
	if before.PendingChanges || before.DeployedSpec == nil || *before.Url != "http://api.example.test/orders" ||
		before.Status == nil || *before.Status != ApiStatusReady {
		t.Fatalf("before = %+v", before)
	}

	// A partial draft: only what is filled in is judged.
	saved := p.save("orders", before.DraftRevision,
		`{"protection":"public","address":{"pathPrefix":"/shop"},"backend":{"type":"service","service":{"name":"orders"}}}`)
	if saved.DraftRevision == before.DraftRevision || !saved.PendingChanges ||
		*saved.Draft.Address.PathPrefix != "/shop" || saved.Draft.Address.Host != nil ||
		// What is shown outside the page is the deployed version.
		*saved.Address.PathPrefix != "/orders" || *saved.Url != "http://api.example.test/orders" {
		t.Errorf("saved = %+v", saved)
	}
	// The status that was read is about the resource before the save.
	if saved.Status == nil || *saved.Status != ApiStatusWaiting || saved.Reason.Code != ReasonCodeWaitingForController {
		t.Errorf("status = %v, %+v", saved.Status, saved.Reason)
	}
	resource := p.resource("orders")
	if resource.Spec.Deployed.Address.PathPrefix != "/orders" || len(resource.Spec.Access) != 1 ||
		resource.Status.State != v1alpha1.ApiStateReady || resource.Spec.Draft.Backend.Service.Namespace != "" {
		t.Errorf("resource = %+v", resource)
	}

	// The revision of a draft that does not change stays, and so does it when
	// something else of the resource changes.
	same := p.save("orders", saved.DraftRevision,
		`{"backend":{"service":{"name":"orders"},"type":"service"},"address":{"pathPrefix":"/shop"},"protection":"public"}`)
	p.observe("orders", v1alpha1.ApiStatus{State: v1alpha1.ApiStateReady})
	if same.DraftRevision != saved.DraftRevision || p.get("orders").DraftRevision != saved.DraftRevision {
		t.Errorf("revisions %q, %q", saved.DraftRevision, same.DraftRevision)
	}
	// Back to the deployed version, nothing is pending.
	back := p.save("orders", saved.DraftRevision, `{"protection":"public",
		"address":{"gateway":{"namespace":"infra","name":"public"},"host":"api.example.test","pathPrefix":"/orders"},
		"backend":{"type":"service","service":{"namespace":"`+p.allowed+`","name":"orders","port":8080}}}`)
	if back.PendingChanges || back.DraftRevision != before.DraftRevision {
		t.Errorf("back = %+v", back)
	}

	// Every setting makes the round trip.
	full := p.save("orders", back.DraftRevision, `{"protection":"protected",
		"address":{"gateway":{"namespace":"infra","name":"full"},"host":"full.example.test","pathPrefix":"/a%20b"},
		"backend":{"type":"external","external":{"host":"partner.example.com","port":443,"tls":false}},
		"rateLimit":{"requests":2147483647,"unit":"second"},"rewritePrefix":"/","timeoutSeconds":99999,
		"cors":{"allowedOrigins":["https://app.example.com","http://localhost:5173"],"allowedMethods":["GET"],"allowedHeaders":["X-Trace"]}}`)
	if full.Draft.Backend.External.Tls || *full.Draft.Backend.External.Host != "partner.example.com" ||
		full.Draft.RateLimit.Requests != 2147483647 || *full.Draft.TimeoutSeconds != 99999 ||
		*full.Draft.RewritePrefix != "/" || p.get("orders").DraftRevision != full.DraftRevision {
		t.Errorf("full = %+v", full.Draft)
	}
	if c := full.Draft.Cors; c == nil || len(c.AllowedOrigins) != 2 || c.AllowedOrigins[1] != "http://localhost:5173" ||
		(*c.AllowedMethods)[0] != CorsAllowedMethodsGET || (*c.AllowedHeaders)[0] != "X-Trace" {
		t.Errorf("CORS = %+v", c)
	}
	if tls := p.resource("orders").Spec.Draft.Backend.External.TLS; tls == nil || *tls {
		t.Errorf("tls = %v", tls)
	}
}

func TestStaleRevision(t *testing.T) {
	p := newPanel(t)
	var created Api
	p.call("POST", "/apis", `{"name":"orders"}`, http.StatusCreated, &created)
	// Changed outside the panel.
	resource := p.resource("orders")
	resource.Spec.Draft.Protection = v1alpha1.ProtectionPublic
	if err := p.kube.Update(t.Context(), resource); err != nil {
		t.Fatal(err)
	}
	p.refused("PUT", "/apis/orders/draft", draftBody(created.DraftRevision, `{"protection":"protected"}`),
		http.StatusConflict, ProblemCodeRevisionMismatch)
	if got := p.resource("orders"); got.Spec.Draft.Protection != v1alpha1.ProtectionPublic {
		t.Errorf("overwritten: %+v", got.Spec.Draft)
	}
	p.refused("PUT", "/apis/nothing/draft", draftBody("1", `{"protection":"protected"}`),
		http.StatusNotFound, ProblemCodeNotFound)
}

// Between the reading and the writing of a draft the resource can change: the
// write is repeated if the draft is the same, as after the controller wrote a
// status, and refused if it is not.
func TestConcurrentChange(t *testing.T) {
	for name, tt := range map[string]struct {
		meanwhile func(*v1alpha1.Api, client.Client) error
		status    int
	}{
		"status written": {func(api *v1alpha1.Api, c client.Client) error {
			api.Status.State = v1alpha1.ApiStateWaiting
			return c.Status().Update(context.Background(), api)
		}, http.StatusOK},
		"access granted": {func(api *v1alpha1.Api, c client.Client) error {
			api.Spec.Access = []v1alpha1.Access{{ConsumerName: "web-shop"}}
			return c.Update(context.Background(), api)
		}, http.StatusOK},
		"draft changed": {func(api *v1alpha1.Api, c client.Client) error {
			api.Spec.Draft.TimeoutSeconds = 7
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
			p.api("orders", v1alpha1.ApiSpec{})
			revision := p.get("orders").DraftRevision
			p.call("PUT", "/apis/orders/draft", draftBody(revision, `{"protection":"public"}`), tt.status, nil)
			got := p.resource("orders")
			saved := got.Spec.Draft.Protection == v1alpha1.ProtectionPublic
			if saved != (tt.status == http.StatusOK) {
				t.Errorf("draft = %+v", got.Spec.Draft)
			}
			if name == "access granted" && len(got.Spec.Access) != 1 {
				t.Errorf("the access was lost")
			}
		})
	}
}

func TestDraftRefusals(t *testing.T) {
	p := newPanel(t)
	var created Api
	p.call("POST", "/apis", `{"name":"orders"}`, http.StatusCreated, &created)

	long := strings.Repeat("a", 64)
	tests := map[string]struct {
		draft, field string
	}{
		"empty host":              {`"address":{"host":""}`, "draft.address.host"},
		"empty path prefix":       {`"address":{"pathPrefix":""}`, "draft.address.pathPrefix"},
		"empty gateway namespace": {`"address":{"gateway":{"namespace":"","name":"public"}}`, "draft.address.gateway.namespace"},
		"empty gateway name":      {`"address":{"gateway":{"namespace":"infra","name":""}}`, "draft.address.gateway.name"},
		"empty rewrite":           {`"rewritePrefix":""`, "draft.rewritePrefix"},
		"empty namespace":         {`"backend":{"type":"service","service":{"namespace":""}}`, "draft.backend.service.namespace"},
		"empty service":           {`"backend":{"type":"service","service":{"name":""}}`, "draft.backend.service.name"},
		"empty external host":     {`"backend":{"type":"external","external":{"host":"","tls":true}}`, "draft.backend.external.host"},
		"port zero":               {`"backend":{"type":"service","service":{"port":0}}`, "draft.backend.service.port"},
		"port too high":           {`"backend":{"type":"service","service":{"port":65536}}`, "draft.backend.service.port"},
		"host with a wildcard":    {`"address":{"host":"*.example.test"}`, "draft.address.host"},
		"uppercase host":          {`"address":{"host":"API.example.test"}`, "draft.address.host"},
		"path with a space":       {`"address":{"pathPrefix":"/a b"}`, "draft.address.pathPrefix"},
		"path with dots":          {`"address":{"pathPrefix":"/a/../b"}`, "draft.address.pathPrefix"},
		"path without slash":      {`"address":{"pathPrefix":"a"}`, "draft.address.pathPrefix"},
		"long path":               {`"address":{"pathPrefix":"/` + strings.Repeat("a", 1024) + `"}`, "draft.address.pathPrefix"},
		"encoded slash":           {`"rewritePrefix":"/a%2Fb"`, "draft.rewritePrefix"},
		"rewrite without slash":   {`"rewritePrefix":"a"`, "draft.rewritePrefix"},
		"long timeout":            {`"timeoutSeconds":100000`, "draft.timeoutSeconds"},
		"timeout zero":            {`"timeoutSeconds":0`, "draft.timeoutSeconds"},
		"too many requests":       {`"rateLimit":{"requests":2147483648,"unit":"second"}`, "draft.rateLimit.requests"},
		"origin with a path":      {`"cors":{"allowedOrigins":["https://a.example/x"]}`, "draft.cors.allowedOrigins"},
		"origin and all":          {`"cors":{"allowedOrigins":["*","https://a.example"]}`, "draft.cors.allowedOrigins"},
		"origin twice":            {`"cors":{"allowedOrigins":["https://a.example","https://a.example"]}`, "draft.cors.allowedOrigins"},
		"header name":             {`"cors":{"allowedOrigins":["*"],"allowedHeaders":["a b"]}`, "draft.cors.allowedHeaders"},
		"method twice":            {`"cors":{"allowedOrigins":["*"],"allowedMethods":["GET","GET"]}`, "draft.cors.allowedMethods"},
		"service name":            {`"backend":{"type":"service","service":{"name":"My_Service"}}`, "draft.backend.service.name"},
		"long service name":       {`"backend":{"type":"service","service":{"name":"` + long + `"}}`, "draft.backend.service.name"},
		"unused backend":          {`"backend":{"type":"service","external":{"host":"A","tls":true}}`, "draft.backend.external.host"},
		"external host":           {`"backend":{"type":"external","external":{"host":"https://x","tls":true}}`, "draft.backend.external.host"},
		"external localhost":      {`"backend":{"type":"external","external":{"host":"localhost","tls":true}}`, "draft.backend.external.host"},
		"external loopback":       {`"backend":{"type":"external","external":{"host":"127.0.0.1","tls":true}}`, "draft.backend.external.host"},
		"external metadata":       {`"backend":{"type":"external","external":{"host":"169.254.169.254","tls":true}}`, "draft.backend.external.host"},
		"external number":         {`"backend":{"type":"external","external":{"host":"2130706433","tls":true}}`, "draft.backend.external.host"},
		"unknown Gateway":         {`"address":{"gateway":{"namespace":"infra","name":"other"}}`, "draft.address.gateway"},
		"host of another Gateway": {`"address":{"gateway":{"namespace":"infra","name":"public"},"host":"full.example.test"}`, "draft.address.host"},
		"host of no Gateway":      {`"address":{"host":"other.example.test"}`, "draft.address.host"},
		"namespace not allowed":   {`"backend":{"type":"service","service":{"namespace":"kube-system"}}`, "draft.backend.service.namespace"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			sub := *p
			sub.t = t
			problem := sub.refused("PUT", "/apis/orders/draft",
				draftBody(created.DraftRevision, `{"protection":"public",`+tt.draft+`}`),
				http.StatusUnprocessableEntity, ProblemCodeValidationFailed)
			if got := fields(problem); !slices.Contains(got, tt.field) {
				t.Errorf("fields = %q, want %q", got, tt.field)
			}
		})
	}
	// A value outside the list of the contract is reported on its field too.
	problem := p.refused("PUT", "/apis/orders/draft", draftBody(created.DraftRevision, `{"protection":"open"}`),
		http.StatusUnprocessableEntity, ProblemCodeValidationFailed)
	if got := fields(problem); !slices.Equal(got, []string{"draft.protection"}) {
		t.Errorf("fields = %q", got)
	}
	// Every field at once.
	problem = p.refused("PUT", "/apis/orders/draft",
		draftBody(created.DraftRevision, `{"protection":"public","rewritePrefix":"","timeoutSeconds":100000,"address":{"host":""}}`),
		http.StatusUnprocessableEntity, ProblemCodeValidationFailed)
	if got := fields(problem); len(got) != 3 {
		t.Errorf("fields = %q", got)
	}
	if got := p.get("orders"); got.DraftRevision != created.DraftRevision {
		t.Errorf("a refused draft was written")
	}
	for _, name := range []string{"", "Not_Valid", "-a", strings.Repeat("a", 64)} {
		problem := p.refused("POST", "/apis", `{"name":`+quoted(t, name)+`}`,
			http.StatusUnprocessableEntity, ProblemCodeValidationFailed)
		if got := fields(problem); !slices.Contains(got, "name") {
			t.Errorf("name %q: fields = %q", name, got)
		}
	}
	p.call("POST", "/apis", `{"name":"`+strings.Repeat("a", 63)+`"}`, http.StatusCreated, nil)
}

// The checks of the format must say the same as the API server, on both sides.
func TestFormatRulesMatchTheResource(t *testing.T) {
	p := newPanel(t)
	label := []string{"a", "a-b", "1", strings.Repeat("a", 63), strings.Repeat("a", 64), "-a", "a-", "a.b", "A", "a_b", "a b", "é"}
	hosts := []string{
		"a", "a.b", "api.example.test", "1.2.3.4", strings.Repeat("a", 63), strings.Repeat("a", 64),
		strings.Repeat("a.", 126) + "a", strings.Repeat("a.", 127) + "a", "a..b", ".a", "a.", "*.a", "A.b", "a:80", "http://a",
	}
	paths := []string{
		"/", "/a", "/a/", "/a/b.c", "/a%20b", "/a%2", "/a%zz", "/a%2f", "/a%2F", "/a/%2e%2E/b", "/a/.%2e", "/%2E.", "/a/%2e", "/%2e%2e%2e", "/a%2eb", "/a%00b", "/a%0A", "/a%1f", "/a%5cb", "/a%5C", "/a%7F", "/a%7e", "//", "/a//b", "/.", "/..", "/a/.", "/a/..",
		"/./a", "/../a", "/.a", "/..a", "/a b", "/a?b", "/a#b", "a", "/é", "/~!$&'()*+,;=:@-._", "/\\",
		"/" + strings.Repeat("a", 1023), "/" + strings.Repeat("a", 1024),
	}
	dotted := []string{"a", "a.b", "a-b.c", strings.Repeat("a", 253), strings.Repeat("a", 254), "a..b", "-a", "A"}

	number := 0
	accepted := func(change func(*v1alpha1.Exposure)) bool {
		t.Helper()
		number++
		api := &v1alpha1.Api{ObjectMeta: metav1.ObjectMeta{Namespace: p.namespace, Name: "probe"}}
		change(&api.Spec.Draft)
		err := p.kube.Create(t.Context(), api, client.DryRunAll)
		if err != nil && !apierrors.IsInvalid(err) {
			t.Fatal(err)
		}
		return err == nil
	}
	gateway := func(namespace, name string) *v1alpha1.Address {
		return &v1alpha1.Address{Gateway: &v1alpha1.GatewayRef{Namespace: v1alpha1.NamespaceName(namespace), Name: name}}
	}
	operations := newOperations(Options{})
	// refusedFor tells whether the format of the value on a field is refused.
	refusedFor := func(s ApiSpec, field string) bool {
		for _, e := range operations.checkDraft(s) {
			if e.Field == field && !strings.Contains(e.Message, "not allowed on any") &&
				!strings.Contains(e.Message, "namespace are not allowed") {
				return true
			}
		}
		return false
	}
	for _, tt := range []struct {
		field    string
		values   []string
		contract func(string) ApiSpec
		resource func(string) func(*v1alpha1.Exposure)
	}{
		{
			"draft.address.host", hosts,
			func(v string) ApiSpec { return ApiSpec{Address: &Address{Host: &v}} },
			func(v string) func(*v1alpha1.Exposure) {
				return func(e *v1alpha1.Exposure) { e.Address = &v1alpha1.Address{Host: v1alpha1.Hostname(v)} }
			},
		},
		{
			"draft.address.pathPrefix", paths,
			func(v string) ApiSpec { return ApiSpec{Address: &Address{PathPrefix: &v}} },
			func(v string) func(*v1alpha1.Exposure) {
				return func(e *v1alpha1.Exposure) { e.Address = &v1alpha1.Address{PathPrefix: v1alpha1.Path(v)} }
			},
		},
		{
			"draft.rewritePrefix", paths,
			func(v string) ApiSpec { return ApiSpec{RewritePrefix: &v} },
			func(v string) func(*v1alpha1.Exposure) {
				return func(e *v1alpha1.Exposure) { e.RewritePrefix = v1alpha1.Path(v) }
			},
		},
		{
			"draft.address.gateway.namespace", label,
			func(v string) ApiSpec {
				return ApiSpec{Address: &Address{Gateway: &GatewayRef{Namespace: v, Name: "g"}}}
			},
			func(v string) func(*v1alpha1.Exposure) {
				return func(e *v1alpha1.Exposure) { e.Address = gateway(v, "g") }
			},
		},
		{
			"draft.address.gateway.name", dotted,
			func(v string) ApiSpec {
				return ApiSpec{Address: &Address{Gateway: &GatewayRef{Namespace: "n", Name: v}}}
			},
			func(v string) func(*v1alpha1.Exposure) {
				return func(e *v1alpha1.Exposure) { e.Address = gateway("n", v) }
			},
		},
		{
			"draft.backend.service.name", label,
			func(v string) ApiSpec {
				var s ApiSpec
				s.Backend = backendOf(t, `{"type":"service","service":{"name":`+quoted(t, v)+`}}`)
				return s
			},
			func(v string) func(*v1alpha1.Exposure) {
				return func(e *v1alpha1.Exposure) {
					e.Backend = &v1alpha1.Backend{Type: v1alpha1.BackendTypeService, Service: &v1alpha1.ServiceBackend{Name: v}}
				}
			},
		},
		{
			"draft.backend.service.namespace", label,
			func(v string) ApiSpec {
				return ApiSpec{Backend: backendOf(t, `{"type":"service","service":{"namespace":`+quoted(t, v)+`}}`)}
			},
			func(v string) func(*v1alpha1.Exposure) {
				return func(e *v1alpha1.Exposure) {
					e.Backend = &v1alpha1.Backend{Type: v1alpha1.BackendTypeService, Service: &v1alpha1.ServiceBackend{
						Namespace: v1alpha1.NamespaceName(v),
					}}
				}
			},
		},
	} {
		for _, v := range tt.values {
			s := tt.contract(v)
			s.Protection = Public
			if refused, taken := refusedFor(s, tt.field), accepted(tt.resource(v)); refused == taken {
				t.Errorf("%s %q: refused by Varco = %t, accepted by the cluster = %t", tt.field, v, refused, taken)
			}
		}
	}
	if number == 0 {
		t.Error("nothing compared")
	}
}

// What the cluster refuses although Varco did not is still invalid data, not a
// fault of the cluster.
func TestRefusalOfTheCluster(t *testing.T) {
	p := newPanel(t, func(o *Options) {
		o.Cluster = history.NewClient(interceptor.NewClient(testKube(t), interceptor.Funcs{
			Update: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
				// Stands for a stricter definition in the cluster.
				if api, ok := obj.(*v1alpha1.Api); ok {
					api.Spec.Draft.TimeoutSeconds = 100000
				}
				return c.Update(ctx, obj, opts...)
			},
		}))
	})
	p.api("orders", v1alpha1.ApiSpec{})
	problem := p.refused("PUT", "/apis/orders/draft", draftBody(p.get("orders").DraftRevision, `{"protection":"public"}`),
		http.StatusUnprocessableEntity, ProblemCodeValidationFailed)
	if got := fields(problem); !slices.Equal(got, []string{"draft.timeoutSeconds"}) {
		t.Errorf("fields = %q", got)
	}
}

func TestStatusThatIsNotCurrent(t *testing.T) {
	p := newPanel(t)
	exposure := p.exposure("/orders", v1alpha1.ProtectionPublic)
	p.api("orders", v1alpha1.ApiSpec{Draft: *exposure, Deployed: exposure})
	expect := func(status ApiStatus, code ReasonCode) {
		t.Helper()
		one, item := p.get("orders"), p.list()[0]
		for _, got := range []ApiSummary{
			{Status: one.Status, Reason: one.Reason}, item,
		} {
			shown := ApiStatus("")
			if got.Status != nil {
				shown = *got.Status
			}
			why := ReasonCode("")
			if got.Reason != nil {
				why = got.Reason.Code
			}
			if shown != status || why != code {
				t.Errorf("status %q, reason %q; want %q, %q", shown, why, status, code)
			}
		}
	}
	// Never looked at.
	expect(ApiStatusWaiting, ReasonCodeWaitingForController)
	p.observe("orders", v1alpha1.ApiStatus{State: v1alpha1.ApiStateReady})
	expect(ApiStatusReady, "")
	// The controller stopped, or cannot read or write the cluster.
	p.controller.stopped.Store(true)
	expect(ApiStatusWaiting, ReasonCodeWaitingForController)
	p.observe("orders", v1alpha1.ApiStatus{State: v1alpha1.ApiStateError, Reason: &v1alpha1.Reason{
		Code: v1alpha1.ReasonBackendNotFound, Message: "gone",
	}})
	expect(ApiStatusWaiting, ReasonCodeWaitingForController)
	// What claims no success keeps its cause.
	p.observe("orders", v1alpha1.ApiStatus{State: v1alpha1.ApiStateWaiting, Reason: &v1alpha1.Reason{
		Code: v1alpha1.ReasonGatewayUnavailable, Message: "gone",
	}})
	expect(ApiStatusWaiting, ReasonCodeGatewayUnavailable)
	p.controller.stopped.Store(false)
	p.observe("orders", v1alpha1.ApiStatus{State: v1alpha1.ApiStateReady})

	// A newer generation than the observed one.
	resource := p.resource("orders")
	resource.Spec.Deployed.TimeoutSeconds = 3
	if err := p.kube.Update(t.Context(), resource); err != nil {
		t.Fatal(err)
	}
	expect(ApiStatusWaiting, ReasonCodeWaitingForController)

	// Withdrawn outside the panel: it may still answer.
	resource = p.resource("orders")
	resource.Spec.Deployed = nil
	if err := p.kube.Update(t.Context(), resource); err != nil {
		t.Fatal(err)
	}
	expect(ApiStatusWithdrawing, ReasonCodeWaitingForController)
	for _, state := range []v1alpha1.ApiState{v1alpha1.ApiStateDraft, v1alpha1.ApiStateWithdrawn, ""} {
		p.observe("orders", v1alpha1.ApiStatus{State: state})
		expect("", "")
	}
	p.controller.stopped.Store(true)
	expect("", "")
	p.observe("orders", v1alpha1.ApiStatus{State: v1alpha1.ApiStateWithdrawing})
	expect(ApiStatusWithdrawing, ReasonCodeWaitingForController)
}

func TestWithoutAControllerNothingIsCurrent(t *testing.T) {
	p := newPanel(t, func(o *Options) { o.Controller = nil })
	exposure := p.exposure("/orders", v1alpha1.ProtectionPublic)
	p.api("orders", v1alpha1.ApiSpec{Draft: *exposure, Deployed: exposure})
	p.observe("orders", v1alpha1.ApiStatus{State: v1alpha1.ApiStateReady})
	if got := p.get("orders"); *got.Status != ApiStatusWaiting {
		t.Errorf("status = %v", *got.Status)
	}
}

func TestBlockersAndWarnings(t *testing.T) {
	p := newPanel(t)
	public := p.exposure("/orders/open", v1alpha1.ProtectionPublic)
	p.api("open", v1alpha1.ApiSpec{Draft: *public, Deployed: public})
	held := p.exposure("/orders", v1alpha1.ProtectionPublic)
	p.api("holder", v1alpha1.ApiSpec{Draft: *held, Deployed: held})

	check := func(name string, draft v1alpha1.Exposure, wantBlockers, wantWarnings []string) {
		t.Helper()
		p.api(name, v1alpha1.ApiSpec{Draft: draft})
		got := p.get(name)
		if b := blockers(got.DeployBlockers); !slices.Equal(b, wantBlockers) {
			t.Errorf("%s: blockers = %q, want %q", name, b, wantBlockers)
		}
		if w := blockers(got.Warnings); !slices.Equal(w, wantWarnings) {
			t.Errorf("%s: warnings = %q, want %q", name, w, wantWarnings)
		}
	}
	complete := func(prefix string, change func(*v1alpha1.Exposure)) v1alpha1.Exposure {
		e := p.exposure(prefix, v1alpha1.ProtectionPublic)
		change(e)
		return *e
	}
	same := func(*v1alpha1.Exposure) {}

	check("ready-to-go", complete("/ready", same), nil, nil)
	// A trailing slash changes nothing.
	check("conflicting", complete("/orders/", same),
		[]string{"addressConflict address.pathPrefix"}, []string{"addressConflict address.pathPrefix"})
	check("elsewhere", complete("/orders", func(e *v1alpha1.Exposure) {
		e.Address.Gateway.Name, e.Address.Host = "full", "full.example.test"
	}), nil, nil)
	check("default-namespace", complete("/ns", func(e *v1alpha1.Exposure) { e.Backend.Service.Namespace = "" }), nil, nil)
	check("partial", v1alpha1.Exposure{
		Address: &v1alpha1.Address{PathPrefix: "/p"},
		Backend: &v1alpha1.Backend{Type: v1alpha1.BackendTypeService},
	}, []string{"incomplete address.gateway", "incomplete address.host", "incomplete backend.service.name", "incomplete backend.service.port"}, nil)
	check("outside", complete("/outside", func(e *v1alpha1.Exposure) {
		e.Address.Host, e.Backend.Service.Namespace = "gone.example.test", "forbidden"
	}), []string{"hostNotAllowed address.host", "backendNamespaceNotAllowed backend.service.namespace"}, nil)
	check("removed-gateway", complete("/removed", func(e *v1alpha1.Exposure) { e.Address.Gateway.Name = "removed" }),
		[]string{"gatewayUnavailable address.gateway"}, nil)
	check("broken-gateway", complete("/broken", func(e *v1alpha1.Exposure) {
		e.Address.Gateway.Name, e.Address.Host = "broken", "broken.example.test"
	}), []string{"gatewayUnavailable address.gateway"}, nil)
	// An HTTPS host is deployed like any other: its certificate is judged by the controller.
	check("secure", complete("/secure", func(e *v1alpha1.Exposure) { e.Address.Host = "secure.example.test" }), nil, nil)
	// Protected, above a public API.
	check("above", complete("/", func(e *v1alpha1.Exposure) { e.Protection = v1alpha1.ProtectionProtected }),
		[]string{"capabilityUnsupported protection"},
		[]string{"publicSubpath address.pathPrefix", "publicSubpath address.pathPrefix"})

	// The holder of an address is not in conflict with a draft asking for it.
	if got := p.get("holder"); len(got.DeployBlockers) != 0 || len(got.Warnings) != 0 {
		t.Errorf("holder: %q, %q", blockers(got.DeployBlockers), blockers(got.Warnings))
	}

	// The controller has the last word.
	p.controller.refusal = &v1alpha1.Reason{Code: v1alpha1.ReasonCapabilityUnsupported, Field: "protection", Message: "no"}
	if got := blockers(p.get("ready-to-go").DeployBlockers); !slices.Equal(got, []string{"capabilityUnsupported protection"}) {
		t.Errorf("blockers = %q", got)
	}
}

func TestAccessesAndKeys(t *testing.T) {
	p := newPanel(t)
	exposure := p.exposure("/orders", v1alpha1.ProtectionProtected)
	p.api("orders", v1alpha1.ApiSpec{Draft: *exposure, Deployed: exposure, Access: []v1alpha1.Access{{ConsumerName: "web-shop"}}})
	hash := "sha256:" + strings.Repeat("ab", 32)
	p.create(&v1alpha1.Key{
		ObjectMeta: metav1.ObjectMeta{Namespace: p.namespace, Name: "key-1"},
		Spec:       v1alpha1.KeySpec{ConsumerName: "web-shop", Hash: hash, Prefix: "vk_3fa9", Note: "ci"},
	})
	p.observe("orders", v1alpha1.ApiStatus{State: v1alpha1.ApiStateReady, Access: []v1alpha1.AccessStatus{
		{ConsumerName: "web-shop", State: v1alpha1.AccessStateActive},
		{ConsumerName: "gone", State: v1alpha1.AccessStateRemoving},
	}})
	rec := p.call("GET", "/apis/orders", "", http.StatusOK, nil)
	if strings.Contains(rec.Body.String(), hash) || strings.Contains(rec.Body.String(), "sha256") {
		t.Errorf("the hash is returned: %s", rec.Body)
	}
	got := p.get("orders")
	if got.AccessCount != 1 || len(got.Access) != 2 || got.Access[0].Status != AccessStatusActive ||
		len(got.Access[0].Keys) != 1 || got.Access[0].Keys[0].Prefix != "vk_3fa9" ||
		got.Access[0].Keys[0].Status != KeyStatusWaiting || got.Access[1].Status != AccessStatusRemoving {
		t.Errorf("access = %+v", got.Access)
	}
	p.controller.stopped.Store(true)
	if got := p.get("orders"); got.Access[0].Status != AccessStatusWaiting {
		t.Errorf("access = %+v", got.Access)
	}
}

func TestYAML(t *testing.T) {
	p := newPanel(t)
	p.call("POST", "/apis", `{"name":"orders"}`, http.StatusCreated, nil)
	// Not through call: the validator would read the YAML as an object, while the
	// contract describes a document.
	rec := httptest.NewRecorder()
	p.handler.ServeHTTP(rec, request("GET", BasePath+"/apis/orders/yaml", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, %s", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/yaml" {
		t.Errorf("Content-Type = %q", got)
	}
	var api v1alpha1.Api
	if err := yaml.UnmarshalStrict(rec.Body.Bytes(), &api); err != nil {
		t.Fatal(err)
	}
	if api.APIVersion != "varcogateway.dev/v1alpha1" || api.Kind != "Api" || api.Name != "orders" ||
		strings.Contains(rec.Body.String(), "managedFields") {
		t.Errorf("yaml = %s", rec.Body)
	}
	p.refused("GET", "/apis/nothing/yaml", "", http.StatusNotFound, ProblemCodeNotFound)
}

func TestGatewaysAndServices(t *testing.T) {
	p := newPanel(t)
	var found struct{ Items []Gateway }
	p.call("GET", "/gateways", "", http.StatusOK, &found)
	for _, g := range found.Items {
		if known := g.Replicas != nil && *g.Replicas == 3; known != (g.Name == "full") {
			t.Errorf("replicas of %s = %v", g.Name, g.Replicas)
		}
	}
	if len(found.Items) != 3 || found.Items[0].Hosts[1].Protocol != HTTPS || !found.Items[0].Available ||
		found.Items[0].Capabilities.RateLimitUnits == nil || !found.Items[1].Capabilities.ProtectedApis ||
		found.Items[2].Available || found.Items[2].UnavailableReason.Code != ReasonCodeGatewayUnavailable {
		t.Errorf("gateways = %+v", found.Items)
	}

	// The Secret of the certificate is told, never what is in it.
	if secret := found.Items[0].Hosts[1].CertificateSecret; secret == nil || *secret != "certificate" || found.Items[0].Hosts[0].CertificateSecret != nil {
		t.Errorf("certificateSecret = %v", found.Items[0].Hosts)
	}

	service := func(namespace, name string, ports ...corev1.ServicePort) {
		p.create(&corev1.Service{
			ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name},
			Spec:       corev1.ServiceSpec{Ports: ports},
		})
	}
	service(p.allowed, "orders", corev1.ServicePort{Name: "http", Port: 8080}, corev1.ServicePort{Name: "dns", Port: 53, Protocol: corev1.ProtocolUDP})
	service(p.allowed, "udp-only", corev1.ServicePort{Port: 53, Protocol: corev1.ProtocolUDP})
	service(p.namespace, "echo", corev1.ServicePort{Port: 80})
	// Not allowed: not listed.
	service("default", "elsewhere-"+p.namespace, corev1.ServicePort{Port: 80})
	rec := p.call("GET", "/backend-services", "", http.StatusOK, nil)
	want := `{"items":[{"name":"echo","namespace":"` + p.namespace + `","ports":[{"port":80}]},` +
		`{"name":"orders","namespace":"` + p.allowed + `","ports":[{"name":"http","port":8080}]}]}`
	if got := strings.TrimSpace(rec.Body.String()); got != want {
		t.Errorf("services = %s", got)
	}
}

// What cannot be read or written is the cluster being unavailable, without its
// details; a write that was not recorded never reaches it.
func TestClusterFailures(t *testing.T) {
	unreachable, err := client.New(&rest.Config{Host: "http://127.0.0.1:1"}, client.Options{Scheme: testKube(t).Scheme()})
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	for name, cluster := range map[string]*history.Client{"none": nil, "unreachable": history.NewClient(unreachable)} {
		p := newPanel(t, func(o *Options) {
			o.Cluster, o.Logger = cluster, slog.New(slog.NewJSONHandler(&logs, nil))
		})
		for _, id := range []string{"listApis", "getApi", "getApiYaml", "createApi", "saveDraft", "listBackendServices"} {
			tt := validRequests[id]
			rec := p.call(tt.method, tt.path, tt.body, http.StatusServiceUnavailable, nil)
			if strings.Contains(rec.Body.String(), "127.0.0.1") || !strings.Contains(rec.Body.String(), "clusterUnavailable") {
				t.Errorf("%s %s: %s", name, id, rec.Body)
			}
		}
	}
	if !strings.Contains(logs.String(), "cluster request failed") {
		t.Errorf("logs = %s", &logs)
	}
}

func TestNothingIsWrittenWithoutHistory(t *testing.T) {
	for name, store := range brokenHistories(t) {
		p := newPanel(t, func(o *Options) { o.History = store })
		p.api("orders", v1alpha1.ApiSpec{})
		revision := p.get("orders").DraftRevision
		p.refused("PUT", "/apis/orders/draft", draftBody(revision, `{"protection":"public"}`),
			http.StatusServiceUnavailable, ProblemCodeDatabaseUnavailable)
		p.refused("POST", "/apis", `{"name":"catalog"}`, http.StatusServiceUnavailable, ProblemCodeDatabaseUnavailable)
		if items := p.list(); len(items) != 1 || p.get("orders").DraftRevision != revision {
			t.Errorf("%s: written", name)
		}
	}
}

// Saving a draft and discarding the changes need the same permission.
func TestDraftPermissions(t *testing.T) {
	without := slices.DeleteFunc(slices.Clone(permissionstest.Edit), func(g string) bool { return g == "update apis" })
	for name, tt := range map[string]struct {
		grants []string
		want   []int
	}{
		"without update": {without, []int{http.StatusForbidden, http.StatusForbidden}},
		"update alone": {
			append(slices.Clone(permissionstest.Read), "update apis"),
			[]int{http.StatusServiceUnavailable, http.StatusServiceUnavailable},
		},
	} {
		store, _ := testHistory(t)
		h := newHandlerWithHistory(t, somebody, permissionstest.Granting(tt.grants...), store)
		for i, id := range []string{"saveDraft", "discardChanges"} {
			r := validRequests[id]
			if _, p := do(t, h, request(r.method, BasePath+r.path, r.body)); p.Status != tt.want[i] {
				t.Errorf("%s %s: status %d, want %d", name, id, p.Status, tt.want[i])
			}
		}
	}
}

func quoted(t *testing.T, v string) string {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// backendOf builds a backend of the contract, whose parts are anonymous types.
func backendOf(t *testing.T, document string) *Backend {
	t.Helper()
	var out Backend
	if err := json.Unmarshal([]byte(document), &out); err != nil {
		t.Fatal(err)
	}
	return &out
}
