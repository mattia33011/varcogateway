// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package permissions_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	"github.com/mattia33011/varcogateway/internal/auth"
	"github.com/mattia33011/varcogateway/internal/config"
	"github.com/mattia33011/varcogateway/internal/database"
	"github.com/mattia33011/varcogateway/internal/history"
	"github.com/mattia33011/varcogateway/internal/oidctest"
	"github.com/mattia33011/varcogateway/internal/permissions"
	"github.com/mattia33011/varcogateway/internal/server"
	"github.com/mattia33011/varcogateway/internal/session"
)

const (
	varcoNamespace = "apim"
	rolesDirectory = "../../deploy/chart/templates/people"
	// devBindings are those of the local test cluster, checked here too.
	devBindings = "../../dev/cluster/permissions.yaml"
)

// TestWithCluster checks against a real API server and its RBAC, with the Roles
// the chart installs.
func TestWithCluster(t *testing.T) {
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Fatal("KUBEBUILDER_ASSETS is not set: run these tests with 'make test-go'")
	}
	env := &envtest.Environment{}
	admin, err := env.Start()
	if err != nil {
		t.Fatal("start the test environment:", err)
	}
	t.Cleanup(func() {
		if err := env.Stop(); err != nil {
			t.Error("stop the test environment:", err)
		}
	})
	kube, err := client.New(admin, client.Options{})
	if err != nil {
		t.Fatal(err)
	}
	install(t, kube)

	checker, err := permissions.NewForConfig(admin, varcoNamespace)
	if err != nil {
		t.Fatal(err)
	}
	// The authorizer learns about new bindings a moment later.
	eventually(t, func() bool {
		return checker.Authorize(t.Context(), identity("oidc:editor@example.com"), "createApi") == nil &&
			checker.Authorize(t.Context(), identity("oidc:viewer@example.com"), "listApis") == nil
	})

	t.Run("panel", func(t *testing.T) { testPanel(t, checker) })
	t.Run("names", func(t *testing.T) { testNames(t, kube, checker) })
	t.Run("revocation", func(t *testing.T) { testRevocation(t, kube, checker) })
	t.Run("identity of Varco", func(t *testing.T) { testOwnIdentity(t, env, kube) })
}

func identity(user string, groups ...string) session.Identity {
	return session.Identity{User: user, Groups: groups}
}

func eventually(t *testing.T, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !done(); time.Sleep(100 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the cluster did not get there in time")
		}
	}
}

func create(t *testing.T, kube client.Client, o client.Object) {
	t.Helper()
	if err := kube.Create(t.Context(), o); err != nil {
		t.Fatalf("create %s: %v", o.GetName(), err)
	}
}

// install creates the namespace, the Roles of the chart as Helm would, and the
// bindings of the local test cluster.
func install(t *testing.T, kube client.Client) {
	t.Helper()
	for _, name := range []string{varcoNamespace, "elsewhere"} {
		create(t, kube, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name}})
	}
	for _, namespace := range []string{varcoNamespace, "elsewhere"} {
		for _, file := range []string{"role-read.yaml", "role-edit.yaml"} {
			role := &rbacv1.Role{}
			decode(t, filepath.Join(rolesDirectory, file), func(d *yaml.YAMLOrJSONDecoder) error { return d.Decode(role) })
			role.Namespace = namespace
			create(t, kube, role)
		}
	}
	decode(t, devBindings, func(d *yaml.YAMLOrJSONDecoder) error {
		for {
			binding := &rbacv1.RoleBinding{}
			if err := d.Decode(binding); errors.Is(err, io.EOF) {
				return nil
			} else if err != nil {
				return err
			}
			if binding.Name != "" {
				create(t, kube, binding)
			}
		}
	})
}

func decode(t *testing.T, path string, read func(*yaml.YAMLOrJSONDecoder) error) {
	t.Helper()
	file, err := os.Open(path) //nolint:gosec // files of the repository
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	if err := read(yaml.NewYAMLOrJSONDecoder(file, 4096)); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}

func bind(namespace, name, role string, subject rbacv1.Subject) *rbacv1.RoleBinding {
	subject.APIGroup = rbacv1.GroupName
	return &rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: role},
		Subjects:   []rbacv1.Subject{subject},
	}
}

// panelFor runs the whole server, with a provider that logs in as the given
// person, and returns a function that calls it with the session of that person.
func panelFor(t *testing.T, checker *permissions.Checker, email string, groups []string) func(method, path string) (int, string) {
	t.Helper()
	provider := oidctest.New(t)
	provider.Set(oidctest.Behaviour{Claims: map[string]any{"email": email, "groups": groups}})
	logger := slog.New(slog.DiscardHandler)
	db := database.New(filepath.Join(t.TempDir(), "varco.db"), logger)
	t.Cleanup(func() { _ = db.Close() })
	records := history.NewStore(db.Conn, logger)

	web := httptest.NewUnstartedServer(nil)
	publicURL := "http://" + web.Listener.Addr().String()
	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secret, []byte(oidctest.ClientSecret), 0o600); err != nil {
		t.Fatal(err)
	}
	login, err := auth.New(auth.Options{
		Logger: logger, PublicURL: publicURL, Sessions: session.NewStore(db.Conn), History: records,
		OIDC: config.OIDC{
			IssuerURL: provider.Issuer(), ClientID: oidctest.ClientID, ClientSecretFile: secret,
			UsernameClaim: "email", GroupsClaim: "groups", ClaimPrefix: "oidc:",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	srv, err := server.New(server.Options{
		Logger: logger, Web: fstest.MapFS{}, PublicURL: publicURL,
		Authenticate: login.Authenticate, Permissions: checker, History: records, Login: login,
	})
	if err != nil {
		t.Fatal(err)
	}
	web.Config.Handler = srv.Handler()
	web.Start()
	t.Cleanup(web.Close)

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	browser := &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	send := func(method, address, body string) (status int, location, answer string) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), method, address, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if method != http.MethodGet {
			req.Header.Set("Origin", publicURL)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		res, err := browser.Do(req) //nolint:gosec // servers of this test
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(res.Body)
		if err := errors.Join(err, res.Body.Close()); err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, res.Header.Get("Location"), string(data)
	}
	_, authorization, _ := send("GET", publicURL+"/auth/login", "")
	back := provider.Authorize(t, authorization)
	if status, _, body := send("GET", back.String(), ""); status != http.StatusSeeOther {
		t.Fatalf("login: %d %s", status, body)
	}
	return func(method, path string) (int, string) {
		t.Helper()
		body := ""
		if method == "POST" && path == "/api/v1/consumers" {
			body = `{"name":"orders"}`
		}
		status, _, data := send(method, publicURL+path, body)
		return status, data
	}
}

type me struct {
	User     string   `json:"user"`
	Groups   []string `json:"groups"`
	CanEnter bool     `json:"canEnter"`
	Actions  []string `json:"actions"`
}

func readMe(t *testing.T, call func(string, string) (int, string)) me {
	t.Helper()
	status, body := call("GET", "/api/v1/me")
	var out me
	if status != http.StatusOK || json.Unmarshal([]byte(body), &out) != nil {
		t.Fatalf("GET /me: %d %s", status, body)
	}
	return out
}

// The three users of the local test cluster, through the whole server.
func testPanel(t *testing.T, checker *permissions.Checker) {
	// What is allowed goes on to the operation, which finds no cluster in this
	// test, or is not implemented: only what is refused answers 403.
	const allowed, refused = 0, http.StatusForbidden
	operations := []struct {
		method, path string
		write        bool
	}{
		{"GET", "/api/v1/consumers/shop", false},
		{"GET", "/api/v1/consumers", false},
		{"GET", "/api/v1/history", false},
		{"POST", "/api/v1/consumers", true},
		{"DELETE", "/api/v1/apis/orders/access/shop", true},
		{"PUT", "/api/v1/apis/orders/access/shop", true},
		{"DELETE", "/api/v1/consumers/shop", true},
		{"DELETE", "/api/v1/consumers/shop/keys/abc", true},
	}
	for name, tt := range map[string]struct {
		groups      []string
		canEnter    bool
		actions     int
		read, write int
	}{
		"editor": {[]string{"editors"}, true, 12, allowed, allowed},
		"viewer": {[]string{"viewers"}, true, 0, allowed, refused},
		"nobody": {nil, false, 0, refused, refused},
	} {
		t.Run(name, func(t *testing.T) {
			call := panelFor(t, checker, name+"@example.com", tt.groups)
			got := readMe(t, call)
			want := []string{}
			for _, g := range tt.groups {
				want = append(want, "oidc:"+g)
			}
			if got.User != "oidc:"+name+"@example.com" || got.Groups == nil || !slices.Equal(got.Groups, want) ||
				got.CanEnter != tt.canEnter || got.Actions == nil || len(got.Actions) != tt.actions {
				t.Errorf("me = %+v", got)
			}
			for _, op := range operations {
				expect := tt.read
				if op.write {
					expect = tt.write
				}
				if status, body := call(op.method, op.path); (expect == allowed && status == http.StatusForbidden) ||
					(expect != allowed && status != expect) {
					t.Errorf("%s %s: %d, want %d, %s", op.method, op.path, status, expect, body)
				}
			}
			if status, body := call("POST", "/auth/logout"); status != http.StatusNoContent {
				t.Errorf("logout: %d %s", status, body)
			}
			if status, _ := call("GET", "/api/v1/me"); status != http.StatusUnauthorized {
				t.Errorf("after the logout: %d", status)
			}
		})
	}
}

// Only the names exactly as presented count, in the namespace of Varco.
func testNames(t *testing.T, kube client.Client, checker *permissions.Checker) {
	user := func(name string) rbacv1.Subject { return rbacv1.Subject{Kind: rbacv1.UserKind, Name: name} }
	group := func(name string) rbacv1.Subject { return rbacv1.Subject{Kind: rbacv1.GroupKind, Name: name} }
	create(t, kube, bind(varcoNamespace, "by-group", "varco-read", group("oidc:auditors")))
	create(t, kube, bind(varcoNamespace, "without-prefix", "varco-edit", user("plain@example.com")))
	create(t, kube, bind(varcoNamespace, "group-without-prefix", "varco-edit", group("plain")))
	create(t, kube, bind("elsewhere", "other-namespace", "varco-edit", user("oidc:away@example.com")))
	// Varco does not claim that its people are known to the cluster.
	create(t, kube, bind(varcoNamespace, "every-cluster-user", "varco-edit", group("system:authenticated")))
	// Bound last: once it counts, the others have arrived too.
	create(t, kube, bind(varcoNamespace, "marker", "varco-read", user("oidc:marker@example.com")))
	eventually(t, func() bool {
		return checker.Authorize(t.Context(), identity("oidc:marker@example.com"), "listApis") == nil &&
			checker.Authorize(t.Context(), identity("oidc:x@example.com", "oidc:auditors"), "listApis") == nil
	})

	if err := checker.Authorize(t.Context(), identity("oidc:x@example.com", "oidc:auditors"), "createApi"); !errors.Is(err, permissions.ErrDenied) {
		t.Errorf("reader by group creates: %v", err)
	}
	for name, who := range map[string]session.Identity{
		"user bound without prefix":  identity("oidc:plain@example.com"),
		"group bound without prefix": identity("oidc:x@example.com", "oidc:plain"),
		"unknown group":              identity("oidc:x@example.com", "oidc:Auditors"),
		"bound in another namespace": identity("oidc:away@example.com"),
		"system:authenticated":       identity("oidc:nobody@example.com"),
	} {
		if err := checker.Authorize(t.Context(), who, "listApis"); !errors.Is(err, permissions.ErrDenied) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A binding that is removed counts for the sessions already open.
func testRevocation(t *testing.T, kube client.Client, checker *permissions.Checker) {
	binding := bind(varcoNamespace, "for-a-while", "varco-edit", rbacv1.Subject{Kind: rbacv1.UserKind, Name: "oidc:guest@example.com"})
	create(t, kube, binding)
	call := panelFor(t, checker, "guest@example.com", nil)
	eventually(t, func() bool { return len(readMe(t, call).Actions) == 12 })
	if err := kube.Delete(context.Background(), binding); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { return !readMe(t, call).CanEnter })
	if status, _ := call("GET", "/api/v1/apis"); status != http.StatusForbidden {
		t.Errorf("after the revocation: %d", status)
	}
}

// Varco needs to create SubjectAccessReviews. Without that permission nobody is
// allowed anything.
func testOwnIdentity(t *testing.T, env *envtest.Environment, kube client.Client) {
	user, err := env.AddUser(envtest.User{Name: "varco"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	checker, err := permissions.NewForConfig(user.Config(), varcoNamespace)
	if err != nil {
		t.Fatal(err)
	}
	editor := identity("oidc:editor@example.com")
	if err := checker.Authorize(t.Context(), editor, "listApis"); err == nil || errors.Is(err, permissions.ErrDenied) {
		t.Errorf("without the permission to review: %v", err)
	}
	if access, err := checker.Access(t.Context(), editor); err == nil || access.CanEnter {
		t.Errorf("access = %+v, %v", access, err)
	}
	// The built-in role for this is enough.
	create(t, kube, &rbacv1.ClusterRoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: "varco-reviews"},
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: "system:auth-delegator"},
		Subjects:   []rbacv1.Subject{{APIGroup: rbacv1.GroupName, Kind: rbacv1.UserKind, Name: "varco"}},
	})
	eventually(t, func() bool { return checker.Authorize(t.Context(), editor, "createApi") == nil })
}
