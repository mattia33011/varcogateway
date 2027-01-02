// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package permissions

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	authorizationv1 "k8s.io/api/authorization/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"sigs.k8s.io/yaml"

	"github.com/mattia33011/varcogateway/internal/permissions/permissionstest"
	"github.com/mattia33011/varcogateway/internal/session"
)

const (
	testNamespace = "apim"
	rolesDir      = "../../deploy/chart/templates/people"
)

var someone = session.Identity{User: "oidc:someone@example.com", Groups: []string{"oidc:ops", "oidc:dev"}}

type status = authorizationv1.SubjectAccessReviewStatus

// answering lets decide choose the answer of every review.
func answering(decide func(ctx context.Context, verb string) (status, error)) *permissionstest.Reviews {
	return permissionstest.Answering(func(ctx context.Context, spec authorizationv1.SubjectAccessReviewSpec) (status, error) {
		return decide(ctx, spec.ResourceAttributes.Verb)
	})
}

var (
	readGrants = permissionstest.Read
	editGrants = permissionstest.Edit
	allActions = []Action{
		ApisCreate, ApisUpdate, ApisDeploy, ApisDelete, ApisManageAccess, ApisAddKey, ApisTest,
		ConsumersCreate, ConsumersUpdate, ConsumersDelete, RequestsDecide, KeysCreate, KeysRevoke,
	}
)

// required is what every operation of the contract needs beyond the minimum.
// It is written out here so that a change of the table is a change of a test.
var required = map[string][]string{
	"getMe":               nil,
	"listGateways":        {},
	"listBackendServices": {},
	"listApis":            {},
	"createApi":           {"create apis"},
	"getApi":              {},
	"deleteApi":           {"delete apis"},
	"saveDraft":           {"update apis"},
	"deployApi":           {"update apis"},
	"withdrawApi":         {"update apis"},
	"discardChanges":      {"update apis"},
	"grantAccess":         {"update apis"},
	"removeAccess":        {"update apis"},
	"addKeyToApi":         {"create consumers", "create keys", "update apis"},
	"getApiYaml":          {},
	"listConsumers":       {},
	"createConsumer":      {"create consumers"},
	"getConsumer":         {},
	"deleteConsumer":      {"delete consumers"},
	"createKey":           {"create keys"},
	"revokeKey":           {"delete keys"},
	"listHistory":         {},
	"listReleases":        {},
	"updateConsumer":      {"update consumers"},
	"streamChanges":       {},
	"listCatalog":         {},
	"getCatalogApi":       {},
	"listRequests":        {},
	"listMyApplications":  {},
	"createRequest":       {},
	"withdrawRequest":     {},
	"approveRequest":      {"create keys"},
	"rejectRequest":       {"create keys"},
	"duplicateApi":        {"create apis"},
	"promoteApi":          {"create apis"},
	"sendTestRequest":     {"update apis"},
	"getRecording":        {"update apis"},
	"getRecordedCall":     {"update apis"},
	"startRecording":      {"update apis"},
	"stopRecording":       {"update apis"},
	"getDeployNotes":      {},
	"getApiTraffic":       {},
	"replaceKey":          {"create keys"},
	"updateKey":           {"delete keys"},
}

func contract(t *testing.T) *openapi3.T {
	t.Helper()
	doc, err := openapi3.NewLoader().LoadFromFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// contractOperations maps the operations of the contract to their method.
func contractOperations(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, item := range contract(t).Paths.Map() {
		for method, op := range item.Operations() {
			out[op.OperationID] = method
		}
	}
	return out
}

// An operation added to the contract must declare its permission here, and one
// that changes something cannot be declared as a read. Reading takes no more than the
// minimum, except for the recorded calls, which hold what the callers sent.
func TestEveryOperationDeclaresItsPermission(t *testing.T) {
	contract := contractOperations(t)
	guardedReads := []string{"getRecording", "getRecordedCall"}
	for id, method := range contract {
		rule, ok := operations[id]
		if !ok {
			t.Errorf("%s: no permission declared: it is refused to everybody", id)
			continue
		}
		if _, ok := required[id]; !ok {
			t.Errorf("%s: not covered by this test", id)
		}
		if rule.anySession != (id == "getMe") {
			t.Errorf("%s: only getMe works without the minimum permissions", id)
		}
		if guarded := method != http.MethodGet || slices.Contains(guardedReads, id); guarded != (rule.action != "" || rule.writes) {
			t.Errorf("%s: method %s with action %q", id, method, rule.action)
		}
		if rule.action != "" && needs(rule.action) == nil {
			t.Errorf("%s: unknown action %q", id, rule.action)
		}
	}
	for id := range operations {
		if _, ok := contract[id]; !ok {
			t.Errorf("%s: declared but not in the contract", id)
		}
	}
}

// The actions of GET /me are those of the contract, in its order.
func TestActionsAreThoseOfTheContract(t *testing.T) {
	var want []Action
	for _, v := range contract(t).Components.Schemas["Action"].Value.Enum {
		want = append(want, Action(v.(string)))
	}
	access, err := New(permissionstest.Granting(editGrants...), testNamespace).Access(t.Context(), someone)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(access.Actions, want) || !slices.Equal(want, allActions) {
		t.Errorf("actions = %v, contract %v", access.Actions, want)
	}
}

func TestUndeclaredOperationsAreRefused(t *testing.T) {
	everything := answering(func(context.Context, string) (status, error) { return status{Allowed: true}, nil })
	checker := New(everything, testNamespace)
	for _, id := range []string{"", "somethingNew", "CreateApi", "getme"} {
		if err := checker.Authorize(t.Context(), someone, id); !errors.Is(err, ErrDenied) {
			t.Errorf("%q: %v, want a refusal", id, err)
		}
	}
}

// Each operation is allowed with exactly its permissions on top of the minimum,
// and refused without any one of them.
func TestAuthorize(t *testing.T) {
	for id, extra := range required {
		t.Run(id, func(t *testing.T) {
			var grants []string
			if id != "getMe" {
				grants = append(slices.Clone(readGrants), extra...)
			}
			if err := New(permissionstest.Granting(grants...), testNamespace).Authorize(t.Context(), someone, id); err != nil {
				t.Fatalf("with %v: %v", grants, err)
			}
			for i, missing := range grants {
				without := slices.Delete(slices.Clone(grants), i, i+1)
				// Everything else is granted, so only this one can refuse.
				for _, g := range editGrants {
					if g != missing && !slices.Contains(without, g) {
						without = append(without, g)
					}
				}
				if err := New(permissionstest.Granting(without...), testNamespace).Authorize(t.Context(), someone, id); !errors.Is(err, ErrDenied) {
					t.Errorf("without %q: %v, want a refusal", missing, err)
				}
			}
		})
	}
}

// The names reach the API server exactly as the session holds them: nothing is
// added, such as system:authenticated.
func TestSubjectAccessReview(t *testing.T) {
	r := permissionstest.Granting(editGrants...)
	who := session.Identity{User: "oidc:Some.One@Example.com", Groups: []string{"oidc:Ops Team", "oidc:system:masters"}}
	if err := New(r, testNamespace).Authorize(t.Context(), who, "createKey"); err != nil {
		t.Fatal(err)
	}
	var asked []string
	for _, spec := range r.Asked() {
		a := spec.ResourceAttributes
		asked = append(asked, a.Verb+" "+a.Resource)
		want := authorizationv1.SubjectAccessReviewSpec{
			User:   who.User,
			Groups: who.Groups,
			ResourceAttributes: &authorizationv1.ResourceAttributes{
				Namespace: testNamespace, Group: "varcogateway.dev", Verb: a.Verb, Resource: a.Resource,
			},
		}
		if !reflect.DeepEqual(spec, want) {
			t.Errorf("review = %+v %+v", spec, a)
		}
	}
	slices.Sort(asked)
	want := append(slices.Clone(readGrants), "create keys")
	slices.Sort(want)
	if !slices.Equal(asked, want) {
		t.Errorf("asked %v, want %v", asked, want)
	}
}

// Nothing is remembered: a permission taken away counts at the next request.
func TestNothingIsCached(t *testing.T) {
	r := permissionstest.Granting(editGrants...)
	checker := New(r, testNamespace)
	if err := checker.Authorize(t.Context(), someone, "createApi"); err != nil {
		t.Fatal(err)
	}
	r.Grant()
	if err := checker.Authorize(t.Context(), someone, "createApi"); !errors.Is(err, ErrDenied) {
		t.Errorf("after revocation: %v", err)
	}
}

func TestAccess(t *testing.T) {
	without := func(grant string) []string {
		return slices.DeleteFunc(slices.Clone(editGrants), func(g string) bool { return g == grant })
	}
	tests := map[string]struct {
		grants []string
		want   Access
	}{
		"nothing":    {nil, Access{Actions: []Action{}}},
		"reader":     {readGrants, Access{CanEnter: true, Level: LevelOperator, Actions: []Action{}}},
		"editor":     {editGrants, Access{CanEnter: true, Level: LevelOperator, Actions: allActions}},
		"no minimum": {without("list keys"), Access{Actions: []Action{}}},
		"writes only": {
			[]string{"create apis", "update apis", "delete apis"}, Access{Actions: []Action{}},
		},
		"no key creation": {without("create keys"), Access{CanEnter: true, Level: LevelOperator, Actions: []Action{
			ApisCreate, ApisUpdate, ApisDeploy, ApisDelete, ApisManageAccess, ApisTest,
			ConsumersCreate, ConsumersUpdate, ConsumersDelete, KeysRevoke,
		}}},
		"no update of APIs": {without("update apis"), Access{CanEnter: true, Level: LevelOperator, Actions: []Action{
			ApisCreate, ApisDelete, ConsumersCreate, ConsumersUpdate, ConsumersDelete, RequestsDecide, KeysCreate, KeysRevoke,
		}}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			r := permissionstest.Granting(tt.grants...)
			got, err := New(r, testNamespace).Access(t.Context(), someone)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("access = %#v, want %#v", got, tt.want)
			}
			if len(r.Asked()) > 14 {
				t.Errorf("%d reviews: the same permission is asked twice", len(r.Asked()))
			}
		})
	}
}

func TestFailuresNeverGrant(t *testing.T) {
	broken := errors.New("connection refused")
	tests := map[string]struct {
		status status
		err    error
		denied bool
	}{
		"unreachable":            {err: broken},
		"allowed and denied":     {status: status{Allowed: true, Denied: true}, denied: true},
		"evaluation error":       {status: status{EvaluationError: "role not found"}, denied: true},
		"neither allowed or not": {status: status{}, denied: true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			checker := New(answering(func(context.Context, string) (status, error) {
				return tt.status, tt.err
			}), testNamespace)
			for _, id := range []string{"listApis", "createApi"} {
				err := checker.Authorize(t.Context(), someone, id)
				if err == nil || errors.Is(err, ErrDenied) != tt.denied {
					t.Errorf("%s: %v", id, err)
				}
			}
			access, err := checker.Access(t.Context(), someone)
			if access.CanEnter || len(access.Actions) != 0 || (err == nil) != tt.denied {
				t.Errorf("access = %+v, %v", access, err)
			}
		})
	}
}

// A failure half way through is not a partial answer.
func TestFailureAfterTheMinimum(t *testing.T) {
	checker := New(answering(func(_ context.Context, verb string) (status, error) {
		if verb != "get" && verb != "list" {
			return status{}, errors.New("timeout")
		}
		return status{Allowed: true}, nil
	}), testNamespace)
	if err := checker.Authorize(t.Context(), someone, "createApi"); err == nil || errors.Is(err, ErrDenied) {
		t.Errorf("authorize: %v", err)
	}
	if access, err := checker.Access(t.Context(), someone); err == nil || access.CanEnter || len(access.Actions) != 0 {
		t.Errorf("access = %+v, %v", access, err)
	}
}

// An API server that does not answer must not hold a request for ever.
func TestReviewsHaveADeadline(t *testing.T) {
	r := answering(func(ctx context.Context, _ string) (status, error) {
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > reviewTimeout {
			return status{}, errors.New("no deadline")
		}
		return status{Allowed: true}, nil
	})
	checker := New(r, testNamespace)
	if err := checker.Authorize(t.Context(), someone, "createApi"); err != nil {
		t.Error(err)
	}
	if _, err := checker.Access(t.Context(), someone); err != nil {
		t.Error(err)
	}
}

func TestNobodyIsRefused(t *testing.T) {
	r := permissionstest.Granting(editGrants...)
	checker := New(r, testNamespace)
	nobody := session.Identity{Groups: []string{"oidc:ops"}}
	if err := checker.Authorize(t.Context(), nobody, "listApis"); !errors.Is(err, ErrDenied) {
		t.Errorf("authorize: %v", err)
	}
	if access, err := checker.Access(t.Context(), nobody); err != nil || access.CanEnter || len(r.Asked()) != 0 {
		t.Errorf("access = %+v, %v, %d reviews", access, err, len(r.Asked()))
	}
}

func TestNoChecker(t *testing.T) {
	var checker *Checker
	for _, id := range []string{"getMe", "listApis"} {
		if err := checker.Authorize(t.Context(), someone, id); !errors.Is(err, ErrDenied) {
			t.Errorf("%s: %v", id, err)
		}
	}
	if access, err := checker.Access(t.Context(), someone); err != nil || access.CanEnter {
		t.Errorf("access = %+v, %v", access, err)
	}
}

// shippedRole reads one of the Roles the chart installs.
func shippedRole(t *testing.T, name string) *rbacv1.Role {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(rolesDir, name+".yaml")) //nolint:gosec // files of the repository
	if err != nil {
		t.Fatal(err)
	}
	// Helm renders everything under templates.
	if strings.Contains(string(data), "{{") {
		t.Errorf("%s: Helm would read '{{' as a template action", name)
	}
	role := &rbacv1.Role{}
	if err := yaml.UnmarshalStrict(data, role); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return role
}

func granted(t *testing.T, role *rbacv1.Role) []string {
	t.Helper()
	var out []string
	for _, rule := range role.Rules {
		if !slices.Equal(rule.APIGroups, []string{"varcogateway.dev"}) || len(rule.ResourceNames) != 0 {
			t.Errorf("%s: unexpected rule %v", role.Name, rule)
		}
		for _, resource := range rule.Resources {
			for _, verb := range rule.Verbs {
				out = append(out, verb+" "+resource)
			}
		}
	}
	slices.Sort(out)
	return out
}

// What the Roles of Operators grant on top of what the panel checks: reading the
// access requests. The panel does not check it yet, so the minimum to enter does
// not change.
var accessRequestReads = []string{"get accessrequests", "list accessrequests"}

// The two Roles grant what the panel checks, and nothing more.
func TestShippedRoles(t *testing.T) {
	for name, tt := range map[string]struct {
		role string
		want []string
	}{
		"role-read": {"varco-read", append(slices.Clone(readGrants), accessRequestReads...)},
		"role-edit": {"varco-edit", append(slices.Clone(editGrants), accessRequestReads...)},
	} {
		role := shippedRole(t, name)
		if role.Kind != "Role" || role.Name != tt.role || role.Namespace != "" {
			t.Errorf("%s: %s %s/%s", name, role.Kind, role.Namespace, role.Name)
		}
		want := slices.Clone(tt.want)
		slices.Sort(want)
		if got := granted(t, role); !slices.Equal(got, want) {
			t.Errorf("%s grants %v, want %v", name, got, want)
		}
	}
	// Every permission of the table is one of those of the edit role.
	for _, entry := range actions {
		for _, p := range entry.needs {
			if !slices.Contains(editGrants, p.String()) {
				t.Errorf("%s needs %s, which the roles do not grant", entry.action, p)
			}
		}
	}
	entries, err := os.ReadDir(rolesDir)
	if err != nil || len(entries) != 2 {
		t.Errorf("the chart holds %d files for people, want the two Roles: %v", len(entries), err)
	}
}

const examplesDir = "../../deploy/chart/examples"

// examples reads a file of copy-and-adapt manifests: Roles and RoleBindings.
func examples(t *testing.T, file string) (roles []rbacv1.Role, bindings []rbacv1.RoleBinding) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(examplesDir, file)) //nolint:gosec // files of the repository
	if err != nil {
		t.Fatal(err)
	}
	for _, document := range strings.Split(string(data), "\n---\n") {
		var kind struct{ Kind string }
		if err := yaml.Unmarshal([]byte(document), &kind); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		switch kind.Kind {
		case "Role":
			var role rbacv1.Role
			if err := yaml.UnmarshalStrict([]byte(document), &role); err != nil {
				t.Fatalf("%s: %v", file, err)
			}
			roles = append(roles, role)
		case "RoleBinding":
			var binding rbacv1.RoleBinding
			if err := yaml.UnmarshalStrict([]byte(document), &binding); err != nil {
				t.Fatalf("%s: %v", file, err)
			}
			bindings = append(bindings, binding)
		default:
			t.Errorf("%s: unexpected kind %q", file, kind.Kind)
		}
	}
	return roles, bindings
}

// Every rule of the Roles of the examples, as "verb resource" per name list.
func ruleSet(role rbacv1.Role) []string {
	var out []string
	for _, rule := range role.Rules {
		for _, resource := range rule.Resources {
			for _, verb := range rule.Verbs {
				out = append(out, verb+" "+resource+" "+strings.Join(rule.ResourceNames, ","))
			}
		}
	}
	slices.Sort(out)
	return out
}

// The examples are valid and give the three levels of ticket 22: a Developer has
// get on named APIs and nothing else, an approver adds update on the same names
// and create on keys, and each binding points to a Role that exists, by the
// identity with the prefix of the login.
func TestShippedExamples(t *testing.T) {
	developer, developerBindings := examples(t, "developer.yaml")
	approver, approverBindings := examples(t, "approver.yaml")
	_, operatorBindings := examples(t, "operator.yaml")

	if len(developer) != 1 || len(approver) != 1 {
		t.Fatalf("want one Role in each of developer.yaml and approver.yaml, got %d and %d", len(developer), len(approver))
	}
	if got, want := ruleSet(developer[0]), []string{"get apis orders,payments"}; !slices.Equal(got, want) {
		t.Errorf("the Developer Role grants %v, want %v", got, want)
	}
	want := []string{"create keys ", "get apis orders,payments", "update apis orders,payments"}
	if got := ruleSet(approver[0]); !slices.Equal(got, want) {
		t.Errorf("the approver Role grants %v, want %v", got, want)
	}

	roles := map[string]bool{developer[0].Name: true, approver[0].Name: true, "varco-read": true, "varco-edit": true}
	for file, bindings := range map[string][]rbacv1.RoleBinding{
		"developer.yaml": developerBindings, "approver.yaml": approverBindings, "operator.yaml": operatorBindings,
	} {
		if len(bindings) == 0 {
			t.Errorf("%s: no RoleBinding", file)
		}
		for _, binding := range bindings {
			if binding.RoleRef.Kind != "Role" || !roles[binding.RoleRef.Name] {
				t.Errorf("%s: %s binds %s %q, which does not exist", file, binding.Name, binding.RoleRef.Kind, binding.RoleRef.Name)
			}
			operatorRole := binding.RoleRef.Name == "varco-read" || binding.RoleRef.Name == "varco-edit"
			if operatorRole && file != "operator.yaml" {
				t.Errorf("%s: a Developer or approver is bound to a Role of Operators", file)
			}
			for _, subject := range binding.Subjects {
				if !strings.HasPrefix(subject.Name, "oidc:") {
					t.Errorf("%s: %s binds %q, without the prefix of the login", file, binding.Name, subject.Name)
				}
			}
		}
	}
	if developerBindings[0].RoleRef.Name != developer[0].Name || approverBindings[0].RoleRef.Name != approver[0].Name {
		t.Error("a binding of the examples names another Role than the one of its file")
	}
}
