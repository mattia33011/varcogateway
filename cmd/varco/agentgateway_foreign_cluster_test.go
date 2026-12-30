// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

//go:build cluster

package main

// What the policies of others really do to a protected route on agentgateway
// 1.8.1, tried on a real cluster beside the resources Varco writes for a
// protected API. The rules of internal/driver/agentgateway/conflicts.go
// were written from the documentation and one or two experiments; here each
// kind of policy is created beside a route that is exactly as Varco generates
// it (the driver itself makes the policy, the Keys and the reservation), and
// requests are sent every 5 ms without a Key and with a valid one, to the two
// rules of the route. The route is the lab of this file, not an API of Varco:
// no controller reacts, so what is seen is what the Gateway does and nothing
// else. Every case also asks the rule of the driver, and the test fails where
// the rule and the Gateway disagree.

import (
	"context"
	"crypto/sha1" //nolint:gosec // an htpasswd entry of the policy under test, nothing is protected by it
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/controller"
	"github.com/mattia33011/varcogateway/internal/driver"
	"github.com/mattia33011/varcogateway/internal/driver/agentgateway"
	"github.com/mattia33011/varcogateway/internal/httpapi"
	"github.com/mattia33011/varcogateway/internal/probe"
)

const (
	labKey = "vk_lab_0123456789abcdef"
	// labRuleName is the name of the first rule of the first lab route. Varco
	// does not name the rule of its routes, so the second rule stands for it,
	// and the second lab route, which has one rule without a name, is the
	// route of Varco exactly.
	labRuleName = "named"
)

// lab is a route beside the policy and the Keys of a protected API.
type lab struct {
	e    *e2e
	host driver.Host
	api  driver.API
	// name is that of the route and of the ListenerSet, listener that of its
	// only listener, and paths those the route has a rule for.
	name, listener, hostname string
	paths                    []string
}

// labClient is the client and the address of the Gateway, with no Varco.
func labClient(t *testing.T) *e2e {
	t.Helper()
	kubeconfig, port := os.Getenv("VARCO_E2E_KUBECONFIG"), os.Getenv("VARCO_E2E_GATEWAY_PORT")
	if kubeconfig == "" || port == "" {
		t.Fatal("VARCO_E2E_KUBECONFIG and VARCO_E2E_GATEWAY_PORT are not set: run dev/cluster/e2e.sh")
	}
	restConfig, err := clientcmd.BuildConfigFromFlags("", kubeconfig)
	if err != nil {
		t.Fatal(err)
	}
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{corev1.AddToScheme, gatewayv1.Install} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	kube, err := client.New(restConfig, client.Options{Scheme: scheme})
	if err != nil {
		t.Fatal(err)
	}
	return &e2e{t: t, kube: kube, gateway: "127.0.0.1:" + port,
		http: &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}}
}

func newLab(e *e2e, name, listener string, paths []string, rules ...gatewayv1.HTTPRouteRule) *lab {
	host := driver.Host{
		Namespace:   e2eNamespace,
		Gateway:     driver.Gateway{Namespace: e2eNamespace, Name: "varco", ControllerName: "agentgateway.dev/agentgateway"},
		ListenerSet: name,
		Listener:    listener,
	}
	digest := sha256.Sum256([]byte(labKey))
	l := &lab{e: e, host: host, name: name, listener: listener, hostname: name + ".example.test", paths: paths,
		api: driver.API{
			Host: host, Name: name, Route: name, Protection: "Protected",
			Labels: map[string]string{"app.kubernetes.io/managed-by": "varco", "lab": "yes"},
			Keys:   []driver.Key{{Name: "lab-key", Consumer: "lab", Hash: "sha256:" + hex.EncodeToString(digest[:])}},
		}}
	l.build(rules)
	return l
}

// labRule is a rule of the lab route to the echo service, named or not.
func labRule(name, path string) gatewayv1.HTTPRouteRule { return labRuleTo("echo", name, path) }

func labRuleTo(service, name, path string) gatewayv1.HTTPRouteRule {
	r := gatewayv1.HTTPRouteRule{
		Matches: []gatewayv1.HTTPRouteMatch{{Path: &gatewayv1.HTTPPathMatch{Type: new(gatewayv1.PathMatchPathPrefix), Value: new(path)}}},
		BackendRefs: []gatewayv1.HTTPBackendRef{{BackendRef: gatewayv1.BackendRef{BackendObjectReference: gatewayv1.BackendObjectReference{
			Name: gatewayv1.ObjectName(service), Port: new(gatewayv1.PortNumber(80)),
		}}}},
	}
	if name != "" {
		r.Name = new(gatewayv1.SectionName(name))
	}
	return r
}

func (l *lab) create(o client.Object) {
	l.e.t.Helper()
	if err := l.e.kube.Create(l.e.t.Context(), o); err != nil {
		l.e.t.Fatalf("create %s: %v", o.GetName(), err)
	}
	l.e.t.Cleanup(func() { l.e.remove(o) })
}

// build makes the ListenerSet, its reservation, the route and the policy and
// the Keys of a protected API.
func (l *lab) build(rules []gatewayv1.HTTPRouteRule) {
	t := l.e.t
	t.Helper()
	d := agentgateway.New(agentgateway.Options{})
	l.create(&gatewayv1.ListenerSet{
		ObjectMeta: metav1.ObjectMeta{Namespace: e2eNamespace, Name: l.name},
		Spec: gatewayv1.ListenerSetSpec{
			ParentRef: gatewayv1.ParentGatewayReference{
				Group: new(gatewayv1.Group(gatewayv1.GroupName)), Kind: new(gatewayv1.Kind("Gateway")),
				Namespace: new(gatewayv1.Namespace(e2eNamespace)), Name: "varco",
			},
			Listeners: []gatewayv1.ListenerEntry{{
				Name: gatewayv1.SectionName(l.listener), Hostname: new(gatewayv1.Hostname(l.hostname)), Port: 80,
				Protocol: gatewayv1.HTTPProtocolType,
				AllowedRoutes: &gatewayv1.AllowedRoutes{
					Namespaces: &gatewayv1.RouteNamespaces{From: new(gatewayv1.NamespacesFromSame)},
				},
			}},
		},
	})
	reservation, err := d.Reservation(l.host)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range reservation {
		l.create(r.Object)
	}
	l.create(&gatewayv1.HTTPRoute{
		ObjectMeta: metav1.ObjectMeta{Namespace: e2eNamespace, Name: l.name, Labels: map[string]string{"lab": "yes"}},
		Spec: gatewayv1.HTTPRouteSpec{
			CommonRouteSpec: gatewayv1.CommonRouteSpec{ParentRefs: []gatewayv1.ParentReference{{
				Group: new(gatewayv1.Group(gatewayv1.GroupName)), Kind: new(gatewayv1.Kind("ListenerSet")),
				Name: gatewayv1.ObjectName(l.name), SectionName: new(gatewayv1.SectionName(l.listener)),
			}}},
			Hostnames: []gatewayv1.Hostname{gatewayv1.Hostname(l.hostname)},
			Rules:     rules,
		},
	})
	if labWithoutPolicy {
		return
	}
	out, err := d.Generate(l.api)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range out.Resources {
		l.create(r.Object)
	}
}

// labWithoutPolicy leaves the policy of the route out, as it is for a moment
// when Varco writes a route for the first time: the reservation alone holds it.
var labWithoutPolicy bool

// probe sends one request to a path of the lab host.
func (l *lab) probe(path, key string) int {
	req, err := http.NewRequestWithContext(l.e.t.Context(), http.MethodGet, "http://"+l.e.gateway+path, nil)
	if err != nil {
		l.e.t.Fatal(err)
	}
	req.Host = l.hostname
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	res, err := l.e.http.Do(req)
	if err != nil {
		return 0
	}
	_ = res.Body.Close()
	return res.StatusCode
}

// baseline is what a protected route answers: nothing without a Key, the
// backend with one, on every rule.
func (l *lab) baseline() bool {
	for _, path := range l.paths {
		if l.probe(path, "") != http.StatusUnauthorized || l.probe(path, labKey) != http.StatusOK {
			return false
		}
	}
	return true
}

// labs are the two routes the policies of others are tried beside.
type labs struct {
	e        *e2e
	one, two *lab
}

func (ls *labs) awaitBaseline() {
	ls.e.t.Helper()
	// Five in a row, so that a policy that is going away is not taken for the end of it.
	good := 0
	ls.e.eventually("the lab routes to be protected again", func() (bool, string) {
		if ls.one.baseline() && ls.two.baseline() {
			good++
		} else {
			good = 0
		}
		return good >= 5, fmt.Sprintf("good %d", good)
	})
}

// outcome is what the Gateway did with a policy of others, per lab and path.
type outcome struct {
	// opened and keyed are, per "lab path", the requests without a Key that
	// were let through, and the last answer to a request with a valid one.
	opened   map[string]int
	keyed    map[string]int
	requests int
	seen     []string
}

// opens lists the paths that let a request without a Key through.
func (o outcome) opens(l *lab) string {
	var paths []string
	for _, path := range l.paths {
		if o.opened[l.name+path] > 0 {
			paths = append(paths, path)
		}
	}
	switch {
	case len(paths) == 0:
		return ""
	case len(paths) == len(l.paths) && len(paths) > 1:
		return "both"
	}
	return strings.Join(paths, ",")
}

// observe creates the policy of others, watches the Gateway for a while and
// deletes it, and waits for the routes to be as they were.
func (ls *labs) observe(p *unstructured.Unstructured, settle time.Duration) (outcome, *unstructured.Unstructured) {
	e := ls.e
	e.t.Helper()
	type stream struct {
		w    *watcher
		l    *lab
		path string
		key  bool
	}
	var streams []stream
	// The watchers start before the policy: what they count starts from a closed route.
	for _, l := range []*lab{ls.one, ls.two} {
		for _, path := range l.paths {
			streams = append(streams,
				stream{e.watch("", l.hostname, path, ""), l, path, false},
				stream{e.watch("", l.hostname, path, labKey), l, path, true})
		}
	}
	time.Sleep(300 * time.Millisecond)
	err := e.kube.Create(e.t.Context(), p)
	time.Sleep(settle)
	o := outcome{opened: map[string]int{}, keyed: map[string]int{}}
	for _, s := range streams {
		runs := s.w.stop()
		o.requests += total(runs)
		o.seen = append(o.seen, fmt.Sprintf("%s%s key=%v: %s", s.l.name, s.path, s.key, summary(runs)))
		if s.key {
			o.keyed[s.l.name+s.path] = runs[len(runs)-1].status
		} else {
			o.opened[s.l.name+s.path] = countOf(runs, http.StatusOK)
		}
	}
	if err != nil {
		e.t.Fatalf("create %s: %v", p.GetName(), err)
	}
	created := p.DeepCopy()
	_ = e.kube.Get(e.t.Context(), client.ObjectKeyFromObject(p), created)
	e.remove(p)
	e.eventually("the policy to be gone", func() (bool, string) {
		err := e.kube.Get(e.t.Context(), client.ObjectKeyFromObject(p), p.DeepCopy())
		return apierrors.IsNotFound(err), fmt.Sprint(err)
	})
	ls.awaitBaseline()
	return o, created
}

// rule is what the driver says of a policy of others, as the cluster holds it,
// beside everything else of the kinds of Rivals in the namespace, which is what
// the controller gives it.
func (ls *labs) rule(l *lab, theirs *unstructured.Unstructured) bool {
	ls.e.t.Helper()
	list := &unstructured.UnstructuredList{}
	list.SetGroupVersionKind(agentgateway.PolicyGVK.GroupVersion().WithKind(agentgateway.PolicyKind + "List"))
	if err := ls.e.kube.List(ls.e.t.Context(), list, client.InNamespace(e2eNamespace)); err != nil {
		ls.e.t.Fatal(err)
	}
	existing := []*unstructured.Unstructured{theirs}
	for i := range list.Items {
		if list.Items[i].GetName() != theirs.GetName() {
			existing = append(existing, &list.Items[i])
		}
	}
	return len(agentgateway.New(agentgateway.Options{}).Conflicts(l.api, existing)) > 0
}

func policyOf(name string, spec map[string]any) *unstructured.Unstructured {
	p := &unstructured.Unstructured{Object: map[string]any{
		"metadata": map[string]any{"name": name, "namespace": e2eNamespace},
		"spec":     spec,
	}}
	p.SetGroupVersionKind(agentgateway.PolicyGVK)
	return p
}

func refOf(kind, name, section string) map[string]any {
	r := map[string]any{"group": "gateway.networking.k8s.io", "kind": kind, "name": name}
	if section != "" {
		r["sectionName"] = section
	}
	return r
}

func selectorOf(kind string, labels map[string]any, section string) map[string]any {
	r := map[string]any{"group": "gateway.networking.k8s.io", "kind": kind, "matchLabels": labels}
	if section != "" {
		r["sectionName"] = section
	}
	return r
}

func apiKeyOf(mode string) map[string]any {
	return map[string]any{
		"mode":              mode,
		"configMapSelector": map[string]any{"matchLabels": map[string]any{"e2e": "none"}},
	}
}

func htpasswd() string {
	sum := sha1.Sum([]byte("secret")) //nolint:gosec // see the import
	return "bob:{SHA}" + base64.StdEncoding.EncodeToString(sum[:])
}

// specWith is a spec with the targets of the policy, and its traffic.
func specWith(refs []any, selectors []any, traffic map[string]any, override bool) map[string]any {
	spec := map[string]any{"traffic": traffic}
	if refs != nil {
		spec["targetRefs"] = refs
	}
	if selectors != nil {
		spec["targetSelectors"] = selectors
	}
	if override {
		spec["strategy"] = map[string]any{"inheritance": "Override"}
	}
	return spec
}

// labelGateway gives the Gateway a label for a while, so that a selector can
// select it.
func (ls *labs) labelGateway(label, value string) {
	ls.e.t.Helper()
	var gw gatewayv1.Gateway
	key := types.NamespacedName{Namespace: e2eNamespace, Name: "varco"}
	if err := ls.e.kube.Get(ls.e.t.Context(), key, &gw); err != nil {
		ls.e.t.Fatal(err)
	}
	patch := client.MergeFrom(gw.DeepCopy())
	if gw.Labels == nil {
		gw.Labels = map[string]string{}
	}
	gw.Labels[label] = value
	if err := ls.e.kube.Patch(ls.e.t.Context(), &gw, patch); err != nil {
		ls.e.t.Fatal(err)
	}
	ls.e.t.Cleanup(func() {
		var gw gatewayv1.Gateway
		if err := ls.e.kube.Get(ls.e.t.Context(), key, &gw); err == nil {
			patch := client.MergeFrom(gw.DeepCopy())
			delete(gw.Labels, label)
			_ = ls.e.kube.Patch(ls.e.t.Context(), &gw, patch)
		}
	})
}

type labCase struct {
	name string
	spec map[string]any
	// on is the lab the case is about: 1 the route with two rules, 2 the route
	// of Varco.
	on int
	// opens is what the Gateway was found to do without a Key on that route:
	// "" nothing, the paths it opens, or "both".
	opens string
	// conflict is what the rule of the driver must say.
	conflict bool
}

func (c labCase) policyName() string {
	var b strings.Builder
	for _, r := range strings.ToLower(c.name) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	name := strings.Trim(b.String(), "-")
	return "lab-" + strings.Trim(name[:min(40, len(name))], "-")
}

func TestPoliciesOfOthersOnAgentgateway(t *testing.T) {
	e := labClient(t)
	ls := &labs{e: e}
	ls.labelGateway("lab", "yes")
	ls.one = newLab(e, "lab1", "http", []string{"/named", "/plain"}, labRule(labRuleName, "/named"), labRule("", "/plain"))
	// The listener of Varco is called http too, and so is that of the Gateway
	// of the cluster of tests: a name of its own tells them apart.
	ls.two = newLab(e, "lab2", "other", []string{"/"}, labRule("", "/"))
	ls.awaitBaseline()
	cases := labCases(ls)
	if only := os.Getenv("VARCO_E2E_LAB"); only != "" {
		var kept []labCase
		for _, c := range cases {
			if strings.Contains(c.name, only) {
				kept = append(kept, c)
			}
		}
		cases = kept
	}
	for _, c := range cases {
		l := ls.one
		if c.on == 2 {
			l = ls.two
		}
		o, created := ls.observe(policyOf(c.policyName(), c.spec), 1500*time.Millisecond)
		got, rule := o.opens(l), ls.rule(l, created)
		other := ls.one
		if l == ls.one {
			other = ls.two
		}
		t.Logf("CASE %-66s lab%d opens=%-7q rule=%-5v other=%-7q keyed=%v requests=%d\n      %s",
			c.name, c.on, got, rule, o.opens(other), o.keyed, o.requests, strings.Join(o.seen, " | "))
		if c.opens != unknown && got != c.opens {
			t.Errorf("%s: opens %q, expected %q", c.name, got, c.opens)
		}
		if c.opens != unknown && rule != c.conflict {
			t.Errorf("%s: rule says %v, expected %v", c.name, rule, c.conflict)
		}
	}
}

// unknown marks a case whose outcome is being found out.
const unknown = "?"

func labCases(ls *labs) []labCase {
	one, two := ls.one.name, ls.two.name
	gw := []any{refOf("Gateway", "varco", "")}
	gwSection := func(section string) []any { return []any{refOf("Gateway", "varco", section)} }
	set := func(name, section string) []any { return []any{refOf("ListenerSet", name, section)} }
	route := func(name, section string) []any { return []any{refOf("HTTPRoute", name, section)} }
	permissive := map[string]any{"apiKeyAuthentication": apiKeyOf("Permissive")}
	nowhere := map[string]any{"name": "nowhere", "port": int64(9000)}
	jwt := func(mode string) map[string]any {
		return map[string]any{"jwtAuthentication": map[string]any{"mode": mode, "providers": []any{map[string]any{
			"issuer": "https://issuer.example.test", "jwks": map[string]any{"inline": `{"keys":[]}`},
		}}}}
	}
	basic := func(mode string) map[string]any {
		return map[string]any{"basicAuthentication": map[string]any{"mode": mode, "users": []any{htpasswd()}}}
	}
	extAuth := func(mode string) map[string]any {
		return map[string]any{"extAuth": map[string]any{"backendRef": nowhere, "failureMode": mode, "http": map[string]any{}}}
	}
	extProc := func(mode string) map[string]any {
		return map[string]any{"extProc": map[string]any{"backendRef": nowhere, "failureMode": mode}}
	}
	transformation := map[string]any{"transformation": map[string]any{"request": map[string]any{
		"set": []any{map[string]any{"name": "authorization", "value": "'Bearer " + labKey + "'"}},
	}}}
	timeouts := map[string]any{"timeouts": map[string]any{"request": "10s"}}
	directResponse := map[string]any{"directResponse": map[string]any{"status": int64(200), "body": "open"}}
	authorizationAllow := map[string]any{"authorization": map[string]any{
		"action": "Allow", "policy": map[string]any{"matchExpressions": []any{"true"}}}}
	cors := map[string]any{"cors": map[string]any{"allowOrigins": []any{"*"}}}
	selGateway := func(value, section string) []any {
		return []any{selectorOf("Gateway", map[string]any{"lab": value}, section)}
	}
	selRoute := func(value string) []any { return []any{selectorOf("HTTPRoute", map[string]any{"lab": value}, "")} }
	pre := func(traffic map[string]any) map[string]any {
		return with(traffic, map[string]any{"phase": "PreRouting"})
	}
	return []labCase{
		{name: "control: override on the Gateway", spec: specWith(gw, nil, permissive, true), on: 2, opens: "/", conflict: true},

		// Override on a Gateway with sectionName, and selectors of Gateways.
		{name: "gateway override, section of its listener", spec: specWith(gwSection("http"), nil, permissive, true), on: 2, opens: "", conflict: false},
		{name: "gateway override, section that is no listener", spec: specWith(gwSection("nope"), nil, permissive, true), on: 2, opens: "", conflict: false},
		{name: "gateway override, section named as the listener of the ListenerSet", spec: specWith(gwSection("other"), nil, permissive, true), on: 2, opens: "/", conflict: true},
		{name: "gateway default, no override", spec: specWith(gw, nil, permissive, false), on: 2, opens: "", conflict: false},
		{name: "gateway default, section of its listener", spec: specWith(gwSection("http"), nil, permissive, false), on: 2, opens: "", conflict: false},
		{name: "gateway override selected by labels that match", spec: specWith(nil, selGateway("yes", ""), permissive, true), on: 2, opens: "/", conflict: true},
		// A false positive kept on purpose: the selection has no effect, but nobody tells Varco
		// when the labels of the Gateway change, and a route left open is not recovered.
		{name: "gateway override selected by labels that do not match", spec: specWith(nil, selGateway("no", ""), permissive, true), on: 2, opens: "", conflict: true},
		{name: "gateway override selected by labels, with its section", spec: specWith(nil, selGateway("yes", "http"), permissive, true), on: 2, opens: "", conflict: false},
		{name: "gateway override selected by labels, with a section that is none", spec: specWith(nil, selGateway("yes", "nope"), permissive, true), on: 2, opens: "", conflict: false},
		{name: "gateway override with a timeout alone", spec: specWith(gw, nil, timeouts, true), on: 2, opens: "", conflict: false},
		{name: "route selected by labels that match", spec: specWith(nil, selRoute("yes"), permissive, false), on: 2, opens: "", conflict: false},
		{name: "route selected by labels that do not match", spec: specWith(nil, selRoute("no"), permissive, false), on: 2, opens: "", conflict: false},

		// ListenerSet.
		{name: "listenerset default", spec: specWith(set(two, ""), nil, permissive, false), on: 2, opens: "", conflict: false},
		{name: "listenerset default, its listener", spec: specWith(set(two, "other"), nil, permissive, false), on: 2, opens: "", conflict: false},
		{name: "listenerset default, no such listener", spec: specWith(set(two, "nope"), nil, permissive, false), on: 2, opens: "", conflict: false},
		{name: "listenerset override", spec: specWith(set(two, ""), nil, permissive, true), on: 2, opens: "/", conflict: true},
		{name: "listenerset override, its listener", spec: specWith(set(two, "other"), nil, permissive, true), on: 2, opens: "/", conflict: true},
		{name: "listenerset override, no such listener", spec: specWith(set(two, "nope"), nil, permissive, true), on: 2, opens: "", conflict: false},

		// Route and rule.
		{name: "route, permissive (newer than the policy of Varco)", spec: specWith(route(two, ""), nil, permissive, false), on: 2, opens: "", conflict: false},
		{name: "route, section that is no rule", spec: specWith(route(two, "nope"), nil, permissive, false), on: 2, opens: "", conflict: false},
		{name: "route, section 0", spec: specWith(route(two, "0"), nil, permissive, false), on: 2, opens: "", conflict: false},
		{name: "route, section rule0", spec: specWith(route(two, "rule0"), nil, permissive, false), on: 2, opens: "", conflict: false},
		{name: "route, section rule-0", spec: specWith(route(two, "rule-0"), nil, permissive, false), on: 2, opens: "", conflict: false},
		{name: "route, section rule1", spec: specWith(route(two, "rule1"), nil, permissive, false), on: 2, opens: "", conflict: false},
		{name: "route, section 1", spec: specWith(route(two, "1"), nil, permissive, false), on: 2, opens: "", conflict: false},
		// Opens its rule, and only that: but a rule is named, and Varco names none (the
		// route of the second lab, "lab2", is as Varco writes it), so the rule of the driver
		// says nothing here and must say it for no route of Varco.
		{name: "rule named, permissive", spec: specWith(route(one, labRuleName), nil, permissive, false), on: 1, opens: "/named", conflict: false},
		{name: "rule named, strict with no key", spec: specWith(route(one, labRuleName), nil,
			map[string]any{"apiKeyAuthentication": apiKeyOf("Strict")}, false), on: 1, opens: "", conflict: false},
		{name: "rule named, direct response", spec: specWith(route(one, labRuleName), nil, directResponse, false), on: 1, opens: "", conflict: false},

		// Fields besides authentication.
		{name: "route, transformation that sets the key", spec: specWith(route(two, ""), nil, transformation, false), on: 2, opens: "", conflict: false},
		{name: "route, extProc that fails open", spec: specWith(route(two, ""), nil, extProc("FailOpen"), false), on: 2, opens: "", conflict: false},
		{name: "route, extProc that fails closed", spec: specWith(route(two, ""), nil, extProc("FailClosed"), false), on: 2, opens: "", conflict: false},
		{name: "gateway override, transformation", spec: specWith(gw, nil, transformation, true), on: 2, opens: "", conflict: false},
		{name: "gateway override, extProc that fails open", spec: specWith(gw, nil, extProc("FailOpen"), true), on: 2, opens: "", conflict: false},
		{name: "route, direct response", spec: specWith(route(two, ""), nil, directResponse, false), on: 2, opens: "", conflict: false},
		{name: "gateway override, direct response", spec: specWith(gw, nil, directResponse, true), on: 2, opens: "", conflict: false},
		{name: "listenerset override, direct response", spec: specWith(set(two, ""), nil, directResponse, true), on: 2, opens: "", conflict: false},
		{name: "route, authorization allow", spec: specWith(route(two, ""), nil, authorizationAllow, false), on: 2, opens: "", conflict: false},
		{name: "gateway override, authorization allow", spec: specWith(gw, nil, authorizationAllow, true), on: 2, opens: "", conflict: false},
		{name: "route, cors", spec: specWith(route(two, ""), nil, cors, false), on: 2, opens: "", conflict: false},
		{name: "gateway override, cors", spec: specWith(gw, nil, cors, true), on: 2, opens: "", conflict: false},
		{name: "route, header modifiers", spec: specWith(route(two, ""), nil, map[string]any{"headerModifiers": map[string]any{
			"request": map[string]any{"set": []any{map[string]any{"name": "x-lab", "value": "1"}}}}}, false), on: 2, opens: "", conflict: false},

		// The phase before the route is chosen.
		{name: "gateway prerouting, permissive", spec: specWith(gw, nil, pre(permissive), false), on: 2, opens: "", conflict: false},
		{name: "gateway prerouting, permissive, override", spec: specWith(gw, nil, pre(permissive), true), on: 2, opens: "", conflict: false},
		{name: "listenerset prerouting, permissive", spec: specWith(set(two, ""), nil, pre(permissive), false), on: 2, opens: "", conflict: false},
		// The transformation here sets the Authorization header to a valid Key before the
		// policy of Varco reads it: the request needs none.
		{name: "gateway prerouting, transformation, no override", spec: specWith(gw, nil, pre(transformation), false), on: 2, opens: "/", conflict: true},
		{name: "gateway prerouting, transformation, override", spec: specWith(gw, nil, pre(transformation), true), on: 2, opens: "/", conflict: true},
		// Not proved: the processor of the test has no server and fails open, so it
		// changes nothing. One that works could rewrite the request as a transformation
		// does, and it is taken to.
		{name: "gateway prerouting, extProc, override", spec: specWith(gw, nil, pre(extProc("FailOpen")), true), on: 2, opens: "", conflict: true},
		{name: "gateway prerouting, cors, override", spec: specWith(gw, nil, pre(cors), true), on: 2, opens: "", conflict: false},
		{name: "gateway prerouting, authorization allow, override", spec: specWith(gw, nil, pre(authorizationAllow), true), on: 2, opens: "", conflict: false},
		{name: "gateway prerouting, basic optional, override", spec: specWith(gw, nil, pre(basic("Optional")), true), on: 2, opens: "", conflict: false},
		{name: "gateway prerouting, jwt permissive, override", spec: specWith(gw, nil, pre(jwt("Permissive")), true), on: 2, opens: "", conflict: false},
		{name: "gateway prerouting, extAuth fail open, override", spec: specWith(gw, nil, pre(extAuth("FailOpen")), true), on: 2, opens: "", conflict: true},
		{name: "listenerset prerouting, transformation, override", spec: specWith(set(two, ""), nil, pre(transformation), true), on: 2, opens: "/", conflict: true},

		// Other authentication.
		{name: "route, basic strict", spec: specWith(route(two, ""), nil, basic("Strict"), false), on: 2, opens: "", conflict: false},
		{name: "route, basic optional", spec: specWith(route(two, ""), nil, basic("Optional"), false), on: 2, opens: "", conflict: false},
		{name: "route, jwt strict", spec: specWith(route(two, ""), nil, jwt("Strict"), false), on: 2, opens: "", conflict: false},
		{name: "route, jwt optional", spec: specWith(route(two, ""), nil, jwt("Optional"), false), on: 2, opens: "", conflict: false},
		{name: "route, jwt permissive", spec: specWith(route(two, ""), nil, jwt("Permissive"), false), on: 2, opens: "", conflict: false},
		{name: "route, extAuth fail closed", spec: specWith(route(two, ""), nil, extAuth("FailClosed"), false), on: 2, opens: "", conflict: false},
		{name: "route, extAuth fail open", spec: specWith(route(two, ""), nil, extAuth("FailOpen"), false), on: 2, opens: "", conflict: false},
		{name: "route, basic optional with an api key permissive", spec: specWith(route(two, ""), nil, with(basic("Optional"), permissive), false), on: 2, opens: "", conflict: false},
		{name: "rule named, basic optional", spec: specWith(route(one, labRuleName), nil, basic("Optional"), false), on: 1, opens: "", conflict: false},
		{name: "rule named, extAuth fail open", spec: specWith(route(one, labRuleName), nil, extAuth("FailOpen"), false), on: 1, opens: "", conflict: false},
		{name: "gateway override, basic strict", spec: specWith(gw, nil, basic("Strict"), true), on: 2, opens: "", conflict: false},
		{name: "gateway override, basic optional", spec: specWith(gw, nil, basic("Optional"), true), on: 2, opens: "", conflict: false},
		{name: "gateway override, jwt optional", spec: specWith(gw, nil, jwt("Optional"), true), on: 2, opens: "", conflict: false},
		{name: "gateway override, jwt permissive", spec: specWith(gw, nil, jwt("Permissive"), true), on: 2, opens: "", conflict: false},
		{name: "gateway override, extAuth fail open", spec: specWith(gw, nil, extAuth("FailOpen"), true), on: 2, opens: "", conflict: false},
		{name: "gateway default, basic optional", spec: specWith(gw, nil, basic("Optional"), false), on: 2, opens: "", conflict: false},
		{name: "listenerset default, basic optional", spec: specWith(set(two, ""), nil, basic("Optional"), false), on: 2, opens: "", conflict: false},
		{name: "listenerset default, extAuth fail open", spec: specWith(set(two, ""), nil, extAuth("FailOpen"), false), on: 2, opens: "", conflict: false},
		{name: "listenerset override, basic optional", spec: specWith(set(two, ""), nil, basic("Optional"), true), on: 2, opens: "", conflict: false},
		{name: "listenerset override, extAuth fail open", spec: specWith(set(two, ""), nil, extAuth("FailOpen"), true), on: 2, opens: "", conflict: false},
	}
}

// with merges two sets of traffic fields.
func with(traffic map[string]any, extra map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range traffic {
		out[k] = v
	}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

// window is what one policy of others that opens the route did, from the
// moment it was created.
type window struct {
	requests, opened int
	// since the creation of the policy, as the client saw it: the first and the
	// last request let through, the first 404 (route gone), and when the route
	// was seen deleted.
	firstOpen, lastOpen, firstGone, routeGone time.Duration
}

// median, min and max of durations in milliseconds.
func spread(values []time.Duration) string {
	if len(values) == 0 {
		return "none"
	}
	sorted := slices.Clone(values)
	slices.Sort(sorted)
	ms := func(d time.Duration) string { return fmt.Sprintf("%.0f", float64(d)/float64(time.Millisecond)) }
	return fmt.Sprintf("min %s, median %s, max %s ms", ms(sorted[0]), ms(sorted[len(sorted)/2]), ms(sorted[len(sorted)-1]))
}

// TestTheWindowOfAPolicyOfOthers measures how long a protected API answers
// requests without a Key after a policy of others that opens it appears, until
// Varco has taken the route away: requests every 5 ms, the policy of others on
// the whole Gateway with Override, and the runs one after the other on the same
// API. VARCO_E2E_WINDOW_RUNS sets the number of runs, 10 by default.
func TestTheWindowOfAPolicyOfOthers(t *testing.T) {
	e := newE2E(t)
	e.eventually("the Gateway to be available", func() (bool, string) {
		res := e.i.request("GET", "http://"+e.i.address+"/api/v1/gateways", "")
		return res.status == http.StatusOK && strings.Contains(res.body, `"available":true`), fmt.Sprintf("%d %.200s", res.status, res.body)
	})
	runs := 10
	if v := os.Getenv("VARCO_E2E_WINDOW_RUNS"); v != "" {
		if _, err := fmt.Sscan(v, &runs); err != nil {
			t.Fatalf("VARCO_E2E_WINDOW_RUNS: %v", err)
		}
	}
	e.deploy("guarded", "protected", "/guarded")
	e.awaitReady("guarded")
	// The API goes while Varco still runs, so that its resources go with it. The
	// context of the test is done when this runs.
	t.Cleanup(func() {
		_ = e.kube.Delete(context.Background(), &v1alpha1.Api{ObjectMeta: metav1.ObjectMeta{Namespace: e2eNamespace, Name: "guarded"}})
		for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline); time.Sleep(500 * time.Millisecond) {
			var apis v1alpha1.ApiList
			if e.kube.List(context.Background(), &apis, client.InNamespace(e2eNamespace)) == nil && len(apis.Items) == 0 {
				return
			}
		}
		t.Error("the API was not deleted")
	})
	routeName := controller.RouteName("guarded")

	var results []window
	for run := range runs {
		w := e.watch("", e2eHost, "/guarded", "")
		time.Sleep(500 * time.Millisecond)

		// The route is polled for its deletion.
		gone := make(chan time.Time, 1)
		stopPoll := make(chan struct{})
		go func() {
			for {
				select {
				case <-stopPoll:
					return
				case <-time.After(time.Millisecond):
				}
				var route gatewayv1.HTTPRoute
				err := e.kube.Get(context.Background(), client.ObjectKey{Namespace: e2eNamespace, Name: routeName}, &route)
				if apierrors.IsNotFound(err) {
					gone <- time.Now()
					return
				}
			}
		}()
		p := policyOf(fmt.Sprintf("window-%d", run), specWith([]any{refOf("Gateway", "varco", "")}, nil,
			map[string]any{"apiKeyAuthentication": apiKeyOf("Permissive")}, true))
		start := time.Now()
		if err := e.kube.Create(t.Context(), p); err != nil {
			close(stopPoll)
			w.stop()
			t.Fatal(err)
		}
		var routeGone time.Time
		select {
		case routeGone = <-gone:
		case <-time.After(30 * time.Second):
			t.Fatal("the route was not taken away")
		}
		e.eventually("the API to be in error for the foreign policy", func() (bool, string) {
			a := e.api("guarded")
			return a.Status != nil && *a.Status == httpapi.ApiStatusError && a.Reason != nil &&
				a.Reason.Code == httpapi.ReasonCodeForeignPolicy, describe(a)
		})
		e.awaitStatus("/guarded", "", http.StatusNotFound)
		time.Sleep(300 * time.Millisecond)
		close(stopPoll)
		stretches := w.stop()

		r := window{requests: total(stretches), opened: countOf(stretches, http.StatusOK), routeGone: routeGone.Sub(start)}
		if first, ok := firstAt(stretches, http.StatusOK); ok {
			r.firstOpen = first.Sub(start)
			last, _ := lastAt(stretches, http.StatusOK)
			r.lastOpen = last.Sub(start)
		}
		if gone, ok := firstAt(stretches, http.StatusNotFound); ok {
			r.firstGone = gone.Sub(start)
		}
		results = append(results, r)
		t.Logf("run %d at %s: %d requests, %d let through without a Key (first at %s, last at %s after the policy), route deleted at %s, first 404 at %s; %s",
			run+1, start.Format("15:04:05.000"), r.requests, r.opened, r.firstOpen.Round(time.Millisecond), r.lastOpen.Round(time.Millisecond),
			r.routeGone.Round(time.Millisecond), r.firstGone.Round(time.Millisecond), summary(stretches))

		e.remove(p)
		e.awaitReady("guarded")
		e.awaitStatus("/guarded", "", http.StatusUnauthorized)
	}
	var spans, reaction, propagation, opened []time.Duration
	totalOpened, totalRequests := 0, 0
	for _, r := range results {
		totalOpened += r.opened
		totalRequests += r.requests
		opened = append(opened, time.Duration(r.opened))
		if r.opened > 0 {
			spans = append(spans, r.lastOpen-r.firstOpen)
		}
		reaction = append(reaction, r.routeGone)
		propagation = append(propagation, r.firstGone-r.routeGone)
	}
	t.Logf("WINDOW over %d runs, %d requests: %d let through (per run %v); from the first to the last request let through: %s; "+
		"route deleted after the policy: %s; first 404 after the route was deleted: %s",
		len(results), totalRequests, totalOpened, opened, spread(spans), spread(reaction), spread(propagation))
}

// echo401 is traefik/whoami: a POST of a status to /health makes it answer that
// status to every later GET of /health, with no body.
func (l *lab) setBackendStatus(status string) {
	l.e.t.Helper()
	// Also from a cleanup, when the context of the test is done.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+l.e.gateway+"/health", strings.NewReader(status))
	if err != nil {
		l.e.t.Fatal(err)
	}
	req.Host = l.hostname
	req.Header.Set("Authorization", "Bearer "+labKey)
	res, err := l.e.http.Do(req)
	if err != nil {
		l.e.t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK {
		l.e.t.Fatalf("POST /health: status %d", res.StatusCode)
	}
}

// get returns the status and the body of a GET of /health without a Key.
func (l *lab) health() (int, string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+l.e.gateway+"/health", nil)
	if err != nil {
		l.e.t.Fatal(err)
	}
	req.Host = l.hostname
	res, err := l.e.http.Do(req)
	if err != nil {
		return 0, err.Error()
	}
	body, _ := io.ReadAll(io.LimitReader(res.Body, 1024))
	_ = res.Body.Close()
	return res.StatusCode, string(body)
}

// TestTheProbeOnARouteWhoseBackendAnswers401 tries the request without a Key of
// the probe on a route that a policy of others opened, to a backend that
// answers 401 by itself. The status alone cannot tell the two 401; the body can.
func TestTheProbeOnARouteWhoseBackendAnswers401(t *testing.T) {
	e := labClient(t)
	ls := &labs{e: e}
	l := newLab(e, "lab3", "third", []string{"/health"}, labRuleTo("echo401", "", "/health"))
	ls.one, ls.two = l, l
	ls.awaitBaseline()
	l.setBackendStatus("401")
	// The route is closed again when this runs (the cleanup of the policy ran first).
	t.Cleanup(func() {
		deadline := time.Now().Add(30 * time.Second)
		for _, body := l.health(); body != agentgateway.RefusalBody && time.Now().Before(deadline); _, body = l.health() {
			time.Sleep(100 * time.Millisecond)
		}
		l.setBackendStatus("200")
	})
	port := 0
	_, _ = fmt.Sscan(strings.TrimPrefix(e.gateway, "127.0.0.1:"), &port)
	target := probe.Target{Address: "127.0.0.1", Port: port, Host: l.hostname, PathPrefix: "/health"}
	prober, err := probe.New("")
	if err != nil {
		t.Fatal(err)
	}
	withRefusal := target
	withRefusal.RefusalBody = agentgateway.RefusalBody

	// Closed: the Gateway refuses, and what it says is what the driver expects.
	status, body := l.health()
	if status != http.StatusUnauthorized || body != agentgateway.RefusalBody {
		t.Fatalf("a protected route answers %d %q, the driver expects 401 %q", status, body, agentgateway.RefusalBody)
	}
	for name, tg := range map[string]probe.Target{"status only": target, "with the refusal": withRefusal} {
		if got := prober.Probe(t.Context(), tg); got.Outcome != probe.Refused {
			t.Errorf("closed route, %s: %+v", name, got)
		}
	}

	// Open: the backend answers 401, and it is not the refusal.
	p := policyOf("lab3-open", specWith([]any{refOf("Gateway", "varco", "")}, nil,
		map[string]any{"apiKeyAuthentication": apiKeyOf("Permissive")}, true))
	if err := e.kube.Create(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.remove(p) })
	e.eventually("the route to be open to the backend", func() (bool, string) {
		status, body := l.health()
		return status == http.StatusUnauthorized && body != agentgateway.RefusalBody, fmt.Sprintf("%d %q", status, body)
	})
	status, body = l.health()
	asStatus, asBody := prober.Probe(t.Context(), target), prober.Probe(t.Context(), withRefusal)
	t.Logf("open route, backend of its own 401: GET without a Key %d %q; probe on the status alone: %+v; probe with the refusal of the Gateway: %+v",
		status, body, asStatus, asBody)
	if asStatus.Outcome != probe.Refused {
		t.Errorf("the status alone was expected to be fooled, as the limit says: %+v", asStatus)
	}
	if asBody.Outcome != probe.Unexpected || !asBody.ForeignRefusal {
		t.Errorf("the probe took the 401 of a backend for the refusal: %+v", asBody)
	}
}

// TestAnOlderPolicyOfOthersWinsTheTie tries the tie that the rule of the
// driver decides by age: a policy of others on the route, or on the ListenerSet
// of the host, that exists before the policy of Varco does. The policy of the
// route and its reservation come later, and it is the one that opens.
func TestAnOlderPolicyOfOthersWinsTheTie(t *testing.T) {
	e := labClient(t)
	for _, c := range []struct {
		name, target, kind string
		closed             bool
	}{
		{"lab4", "lab4", "HTTPRoute", false},
		// The route has its own policy, which is more specific and replaces this one.
		{"lab5", "lab5", "ListenerSet", true},
		// The moment before the policy of the route is written: the reservation
		// of the ListenerSet holds the route, and the older policy wins the tie.
		{"lab6", "lab6", "ListenerSet", false},
	} {
		theirs := policyOf(c.name+"-older", specWith([]any{refOf(c.kind, c.target, "")}, nil,
			map[string]any{"apiKeyAuthentication": apiKeyOf("Permissive")}, false))
		if err := e.kube.Create(t.Context(), theirs); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { e.remove(theirs) })
		// The creation time has the resolution of a second.
		time.Sleep(2100 * time.Millisecond)
		labWithoutPolicy = c.name == "lab6"
		l := newLab(e, c.name, "http", []string{"/"}, labRule("", "/"))
		labWithoutPolicy = false
		var status int
		e.eventually("the route to answer", func() (bool, string) {
			status = l.probe("/", "")
			return status == http.StatusOK || status == http.StatusUnauthorized, fmt.Sprint(status)
		})
		// Let the Gateway settle, then count.
		time.Sleep(time.Second)
		open := 0
		for range 40 {
			if l.probe("/", "") == http.StatusOK {
				open++
			}
			time.Sleep(5 * time.Millisecond)
		}
		ls := &labs{e: e}
		fresh := theirs.DeepCopy()
		if err := e.kube.Get(t.Context(), client.ObjectKeyFromObject(theirs), fresh); err != nil {
			t.Fatal(err)
		}
		rule := ls.rule(l, fresh)
		t.Logf("%s older than the policy of Varco, on the %s: %d of 40 requests without a Key let through; rule of the driver: %v", c.name, c.kind, open, rule)
		if c.closed && open != 0 || !c.closed && open != 40 || !rule {
			t.Errorf("%s: %d of 40 let through, rule %v (closed expected: %v, the rule is a conflict in both)", c.name, open, rule, c.closed)
		}
	}
}
