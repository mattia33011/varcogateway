// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package verifier

import (
	"bytes"
	"context"
	"crypto/tls"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/mattia33011/varcogateway/internal/certtest"
	"github.com/mattia33011/varcogateway/internal/driver"
	"github.com/mattia33011/varcogateway/internal/driver/envoygateway"
	"github.com/mattia33011/varcogateway/internal/driver/keysmap"
)

const (
	namespace = "apim"
	key       = "vk_0123456789abcdef"
)

var pass = strings.Repeat("ab", 20)

func keys(route string, values ...string) *corev1.ConfigMap { return placed(route, nil, values...) }

func placed(route string, place *keysmap.Place, values ...string) *corev1.ConfigMap {
	var list []driver.Key
	for i, v := range values {
		list = append(list, driver.Key{Name: string(rune('a' + i)), Consumer: "shop", Hash: keysmap.Hash(v)})
	}
	o := keysmap.Build(namespace, route, list, place)
	data := map[string]string{}
	for name, value := range o.Object["data"].(map[string]any) {
		data[name] = value.(string)
	}
	return &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: o.GetName(), Namespace: namespace, Labels: o.GetLabels()}, Data: data}
}

// started returns a verifier that has read the ConfigMaps, and their client.
func started(t *testing.T, maps ...*corev1.ConfigMap) (*Verifier, *fake.Clientset) {
	t.Helper()
	client := fake.NewClientset()
	for _, m := range maps {
		if _, err := client.CoreV1().ConfigMaps(m.Namespace).Create(t.Context(), m, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	v := New()
	if err := v.Watch(t.Context(), client, namespace); err != nil {
		t.Fatal(err)
	}
	return v, client
}

func ask(v *Verifier, method, path string, authorization ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequestWithContext(context.Background(), method, path, nil)
	for _, a := range authorization {
		r.Header.Add("Authorization", a)
	}
	w := httptest.NewRecorder()
	v.ServeHTTP(w, r)
	return w
}

func TestAnswers(t *testing.T) {
	impostor := keys("varco-impostor", key)
	impostor.Labels[keysmap.Label] = "something-else"
	v, _ := started(t, keys("varco-orders", key, "vk_second"), keys("varco-empty"), keys("varco-lab", "vk_lab"), impostor)
	orders := envoygateway.CheckPath("varco-orders", pass)
	for name, test := range map[string]struct {
		method, path  string
		authorization []string
		want          int
	}{
		"a valid Key":                    {"GET", orders, []string{"Bearer " + key}, 200},
		"another one, of a POST":         {"POST", orders, []string{"Bearer vk_second"}, 200},
		"the scheme in lower case":       {"GET", orders, []string{"bearer " + key}, 200},
		"no Key":                         {"GET", orders, nil, 401},
		"an empty one":                   {"GET", orders, []string{"Bearer "}, 401},
		"a wrong one":                    {"GET", orders, []string{"Bearer vk_wrong"}, 401},
		"the hash in place of the Key":   {"GET", orders, []string{"Bearer " + keysmap.Hash(key)}, 401},
		"another scheme":                 {"GET", orders, []string{"Basic " + key}, 401},
		"no scheme":                      {"GET", orders, []string{key}, 401},
		"two headers":                    {"GET", orders, []string{"Bearer " + key, "Bearer " + key}, 401},
		"two values, as a proxy joins":   {"GET", orders, []string{"Bearer vk_wrong,Bearer " + key}, 401},
		"two values with a space":        {"GET", orders, []string{"Bearer " + key + ", Bearer " + key}, 401},
		"a Key of another API":           {"GET", orders, []string{"Bearer vk_lab"}, 401},
		"an API without Keys":            {"GET", envoygateway.CheckPath("varco-empty", pass), []string{"Bearer " + key}, 401},
		"a route that is not known":      {"GET", envoygateway.CheckPath("varco-new", pass), []string{"Bearer " + key}, 503},
		"a ConfigMap with another label": {"GET", envoygateway.CheckPath("varco-impostor", pass), []string{"Bearer " + key}, 503},
		"what nobody checked":            {"GET", envoygateway.UndecidedPath, []string{"Bearer " + key}, 503},
		"any other path":                 {"GET", "/", []string{"Bearer " + key}, 503},
		"a check without the pass":       {"GET", "/check/varco-orders/", []string{"Bearer " + key}, 503},
		"alive":                          {"GET", "/healthz", nil, 200},
		"ready":                          {"GET", "/readyz", nil, 200},
	} {
		t.Run(name, func(t *testing.T) {
			w := ask(v, test.method, test.path, test.authorization...)
			if w.Code != test.want {
				t.Fatalf("status %d, want %d", w.Code, test.want)
			}
			opened := strings.HasPrefix(test.path, "/check/") && test.want == 200
			if got := w.Header().Get(envoygateway.PassHeader); (got == pass) != opened || !opened && got != "" {
				t.Errorf("%s = %q", envoygateway.PassHeader, got)
			}
			// The Key goes no further, not even in a copy of the call.
			if got := w.Header().Get("X-Envoy-Auth-Headers-To-Remove"); (got == "authorization") != opened {
				t.Errorf("headers to remove = %q", got)
			}
			if test.want == 401 && strings.TrimSpace(w.Body.String()) != envoygateway.RefusalBody {
				t.Errorf("body = %q", w.Body)
			}
		})
	}
}

// A Key stops being valid at its expiry by the clock of the verifier: nothing
// else has to happen, so it also does with Varco stopped.
func TestAKeyExpiresByItself(t *testing.T) {
	end := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	place := &keysmap.Place{Gateway: "gw", Host: "api.example.test", PathPrefix: "/orders", Pass: pass}
	m := placed("varco-orders", place, "vk_never", "vk_ends", "vk_broken", "vk_empty", "vk_number")
	entry := func(value, metadata string) string {
		return `{"keyHash":"` + keysmap.Hash(value) + `","metadata":{"consumer":"shop"` + metadata + `}}`
	}
	m.Data["b"] = entry("vk_ends", `,"expiresAt":"2030-01-02T04:04:05+01:00"`)
	m.Data["c"] = entry("vk_broken", `,"expiresAt":"tomorrow"`)
	m.Data["d"] = entry("vk_empty", `,"expiresAt":""`)
	m.Data["e"] = entry("vk_number", `,"expiresAt":1893553445`)
	v, _ := started(t, m)
	now := end
	v.now = func() time.Time { return now }
	for _, test := range []struct {
		at    time.Time
		key   string
		valid bool
	}{
		{end.Add(-time.Nanosecond), "vk_ends", true}, {end, "vk_ends", false}, {end.Add(time.Hour), "vk_ends", false},
		{end.Add(time.Hour), "vk_never", true},
		{end.Add(-time.Hour), "vk_broken", false}, {end.Add(-time.Hour), "vk_empty", false}, {end.Add(-time.Hour), "vk_number", false},
	} {
		now = test.at
		want := refused
		if test.valid {
			want = valid
		}
		header := []string{"Bearer " + test.key}
		// By the name of the route, as the policies of 0.6.0-rc.1 ask, and by address.
		if got, _ := v.check("varco-orders", header); got != want {
			t.Errorf("%s at %s, by name: %v, want %v", test.key, test.at, got, want)
		}
		if got, _, _ := v.ask("gw", "api.example.test", "/orders/1", header); got != want {
			t.Errorf("%s at %s, by address: %v, want %v", test.key, test.at, got, want)
		}
	}
}

// Varco never writes a hash twice; if somebody does, the first to expire counts.
func TestTheFirstExpiryOfAHashCounts(t *testing.T) {
	end := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	entry := `{"keyHash":"` + keysmap.Hash(key) + `","metadata":{"consumer":"shop"`
	data := map[string]string{
		"a": entry + `}}`, "b": entry + `,"expiresAt":"2030-01-02T03:04:05Z"}}`, "c": entry + `,"expiresAt":"2031-01-02T03:04:05Z"}}`,
	}
	for range 50 { // the order of a map is not the same twice
		if !keysmap.Hashes(data)[keysmap.Hash(key)].Passed(end) {
			t.Fatal("a later expiry, or none, won")
		}
	}
}

// at is a route of the host api.example.test of the Gateway gw.
func at(route, prefix, value string, values ...string) *corev1.ConfigMap {
	return placed(route, &keysmap.Place{Gateway: "gw", Host: "api.example.test", PathPrefix: prefix, Pass: value}, values...)
}

// The API is chosen as the Gateway chooses the route, and only its value is told.
func TestKnowsTheAPIFromTheAddress(t *testing.T) {
	lab := placed("varco-lab", &keysmap.Place{Gateway: "gw", Host: "lab.example.test", PathPrefix: "/", Pass: "lab"}, "vk_lab")
	other := placed("varco-other", &keysmap.Place{Gateway: "gw2", Host: "api.example.test", PathPrefix: "/orders", Pass: "other"}, "vk_other")
	v, _ := started(t, at("varco-a", "/a", "a", "vk_a"), at("varco-ab", "/a/b", "ab", "vk_ab"), at("varco-slash", "/s/", "s", "vk_s"),
		at("varco-orders", "/orders", "orders", key), at("varco-orders.2", "/orders", "second", "vk_next"), lab, other)
	for _, test := range []struct {
		gateway, host, path, key string
		want                     int
		pass                     string
	}{
		{"gw", "api.example.test", "/a", "vk_a", 200, "a"},
		{"gw", "api.example.test", "/a/", "vk_a", 200, "a"},
		{"gw", "api.example.test", "/a/x?y=/a/b", "vk_a", 200, "a"},
		{"gw", "API.example.test:8080", "/a", "vk_a", 200, "a"},
		{"gw", "api.example.test", "/a/bc", "vk_a", 200, "a"},
		{"gw", "api.example.test", "/a/b", "vk_a", 401, ""},
		{"gw", "api.example.test", "/a/b/c", "vk_ab", 200, "ab"},
		{"gw", "api.example.test", "/a", "vk_ab", 401, ""},
		{"gw", "api.example.test", "/a", "", 401, ""},
		{"gw", "api.example.test", "/ab", "vk_a", 503, ""},
		{"gw", "api.example.test", "/A", "vk_a", 503, ""},
		{"gw", "api.example.test", "/%61", "vk_a", 503, ""},
		{"gw", "api.example.test", "//a", "vk_a", 503, ""},
		{"gw", "api.example.test", "/a/%2e%2e/b", "vk_a", 200, "a"},
		{"gw", "api.example.test", "/s", "vk_s", 200, "s"},
		{"gw", "api.example.test", "/s/x", "vk_s", 200, "s"},
		{"gw", "api.example.test", "/orders", key, 200, "orders"},
		{"gw", "api.example.test", "/orders", "vk_next", 200, "second"},
		{"gw", "api.example.test", "/orders", "vk_other", 401, ""},
		{"gw2", "api.example.test", "/orders", "vk_other", 200, "other"},
		{"gw3", "api.example.test", "/orders", key, 503, ""},
		{"gw", "lab.example.test", "/anything", "vk_lab", 200, "lab"},
		{"gw", "lab.example.test", "/", "vk_a", 401, ""},
		{"gw", "nobody.example.test", "/a", "vk_a", 503, ""},
	} {
		w := askAt(v, test.gateway, test.host, test.path, test.key)
		if got := w.Header().Get(envoygateway.PassHeader); w.Code != test.want || got != test.pass {
			t.Errorf("%s %s%s with %q = %d %q, want %d %q", test.gateway, test.host, test.path, test.key, w.Code, got, test.want, test.pass)
		}
	}
}

func askAt(v *Verifier, gateway, host, path, value string) *httptest.ResponseRecorder {
	r := httptest.NewRequestWithContext(context.Background(), "GET", envoygateway.AskPath(gateway)+path, nil)
	r.Host = host
	if value != "" {
		r.Header.Set("Authorization", "Bearer "+value)
	}
	w := httptest.NewRecorder()
	v.ServeHTTP(w, r)
	return w
}

// A route that moves is no longer known where it was, and one that goes leaves
// nothing behind.
func TestFollowsTheAddress(t *testing.T) {
	v := New()
	v.synced.Store(true)
	code := func(path string) int { return askAt(v, "gw", "api.example.test", path, key).Code }
	v.set(at("varco-orders", "/v1", pass, key))
	v.set(at("varco-orders", "/v2", pass, key))
	if code("/v1") != 503 || code("/v2") != 200 {
		t.Errorf("/v1 = %d, /v2 = %d", code("/v1"), code("/v2"))
	}
	// Without a place, as 0.6.0-rc.1 wrote it, only its own policy asks.
	v.set(keys("varco-orders", key))
	if code("/v2") != 503 || ask(v, "GET", envoygateway.CheckPath("varco-orders", pass), "Bearer "+key).Code != 200 {
		t.Error("a ConfigMap of the version before")
	}
	v.set(at("varco-orders", "/v2", pass, key))
	v.forget(at("varco-orders", "/v2", pass))
	if len(v.routes) != 0 || len(v.hosts) != 0 {
		t.Errorf("left: %v %v", v.routes, v.hosts)
	}
}

func TestBeforeTheKeysAreReadNothingIsDecided(t *testing.T) {
	v := New()
	for path, want := range map[string]int{envoygateway.CheckPath("varco-orders", pass): 503, "/readyz": 503, "/healthz": 200} {
		if w := ask(v, "GET", path, "Bearer "+key); w.Code != want {
			t.Errorf("%s = %d, want %d", path, w.Code, want)
		}
	}
}

func TestFollowsTheKeys(t *testing.T) {
	v, client := started(t, keys("varco-orders", key))
	await := func(value string, want int) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for ask(v, "GET", envoygateway.CheckPath("varco-orders", pass), "Bearer "+value).Code != want {
			if time.Now().After(deadline) {
				t.Fatalf("%s is not %d", value, want)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	await(key, 200)
	maps := client.CoreV1().ConfigMaps(namespace)
	if _, err := maps.Update(t.Context(), keys("varco-orders", "vk_next"), metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	await(key, 401)
	await("vk_next", 200)
	if err := maps.Delete(t.Context(), "varco-orders-keys", metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	await("vk_next", 503)
}

// served is the name of the certificate.
const served = "varco-verifier.apim.svc"

func listen(t *testing.T) net.Listener {
	t.Helper()
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// Told to stop, it says it is not ready and goes on answering for the drain.
func TestDrains(t *testing.T) {
	v, _ := started(t, keys("varco-orders", key))
	on := Listeners{Encrypted: listen(t), Plain: listen(t)}
	root := certtest.NewAuthority(t, "varco")
	certificate := NewCertificate(slog.New(slog.DiscardHandler))
	callers := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: root.Pool(), ServerName: served, MinVersion: tls.VersionTLS12}}}
	var logs bytes.Buffer
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	done := make(chan error, 1)
	go func() {
		done <- v.Serve(ctx, slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})), on, certificate, 700*time.Millisecond)
	}()
	get := func(address string) int {
		r, err := http.NewRequestWithContext(t.Context(), http.MethodGet, address, nil)
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Authorization", "Bearer "+key)
		res, err := callers.Do(r)
		if err != nil {
			return 0
		}
		_, _ = io.Copy(io.Discard, res.Body)
		_ = res.Body.Close()
		return res.StatusCode
	}
	plain, encrypted := "http://"+on.Plain.Addr().String(), "https://"+on.Encrypted.Addr().String()
	check := encrypted + envoygateway.CheckPath("varco-orders", pass)
	// Without a certificate it lives, is not ready and answers nobody.
	if live, ready, asked := get(plain+"/healthz"), get(plain+"/readyz"), get(check); live != 200 || ready != 503 || asked != 0 {
		t.Fatalf("without a certificate: %d, %d, %d", live, ready, asked)
	}
	leaf := root.Issue(t, certtest.Options{Names: []string{served}})
	if err := certificate.set(leaf.Chain, leaf.Key); err != nil {
		t.Fatal(err)
	}
	if ready, asked := get(plain+"/readyz"), get(check); ready != 200 || asked != 200 {
		t.Fatalf("before: %d, %d", ready, asked)
	}
	// What is not encrypted answers the policies of 0.6.0-rc.1 and no others.
	if old, now := get(plain+envoygateway.CheckPath("varco-orders", pass)), get(plain+envoygateway.AskPath("gw")+"orders"); old != 200 || now != envoygateway.UndecidedStatus {
		t.Errorf("not encrypted: %d, %d", old, now)
	}
	stop()
	for deadline := time.Now().Add(500 * time.Millisecond); get(plain+"/readyz") != 503; {
		if time.Now().After(deadline) {
			t.Fatal("still ready")
		}
	}
	if got := get(check); got != 200 {
		t.Errorf("while it drains: %d", got)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("it does not stop")
	}
	if strings.Contains(logs.String(), key) {
		t.Error("the log holds a Key")
	}
}
