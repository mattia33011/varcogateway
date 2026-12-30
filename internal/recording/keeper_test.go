// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package recording_test

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	kubefake "k8s.io/client-go/kubernetes/fake"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/mattia33011/varcogateway/internal/authority"
	"github.com/mattia33011/varcogateway/internal/driver"
	"github.com/mattia33011/varcogateway/internal/driver/agentgateway"
	"github.com/mattia33011/varcogateway/internal/driver/core"
	"github.com/mattia33011/varcogateway/internal/driver/envoygateway"
	"github.com/mattia33011/varcogateway/internal/gateways"
	"github.com/mattia33011/varcogateway/internal/recorder"
	"github.com/mattia33011/varcogateway/internal/recording"
	"github.com/mattia33011/varcogateway/internal/verifier"
)

const recorderName = "varco-recorder.varco.svc"

var (
	agent = gateways.Gateway{
		Namespace: "infra", Name: "agent", Driver: "agentgateway", Capabilities: agentgateway.New(agentgateway.Options{}).Capabilities(),
	}
	envoy = gateways.Gateway{
		Namespace: "infra", Name: "envoy", Driver: "envoy-gateway", Capabilities: envoygateway.New(envoygateway.Options{}).Capabilities(),
	}
)

type fixture struct {
	t         *testing.T
	kube      client.WithWatch
	address   string
	authority authority.Pair
	stop      func()
	// failing is what the API server answers to every write.
	failing   atomic.Pointer[error]
	encrypted atomic.Bool
	// creating is called before a resource is made.
	creating atomic.Pointer[func(client.Object)]
}

func newFixture(t *testing.T, objects ...client.Object) *fixture {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []schema.GroupVersionKind{agentgateway.PolicyGVK, agentgateway.BackendGVK, envoygateway.ExtensionPolicyGVK} {
		scheme.AddKnownTypeWithName(kind, &unstructured.Unstructured{})
		scheme.AddKnownTypeWithName(kind.GroupVersion().WithKind(kind.Kind+"List"), &unstructured.UnstructuredList{})
	}
	f := &fixture{t: t}
	f.encrypted.Store(true)
	refuse := func() error {
		if err := f.failing.Load(); err != nil {
			return *err
		}
		return nil
	}
	objects = append(objects, &corev1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: "varco", Name: "varco-recorder", UID: "service"}})
	f.kube = interceptor.NewClient(fake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).Build(), interceptor.Funcs{
		Create: func(ctx context.Context, c client.WithWatch, o client.Object, opts ...client.CreateOption) error {
			return errors.Join(refuse(), func() error {
				if refuse() != nil {
					return nil
				}
				if do := f.creating.Load(); do != nil {
					(*do)(o)
				}
				return c.Create(ctx, o, opts...)
			}())
		},
		Update: func(ctx context.Context, c client.WithWatch, o client.Object, opts ...client.UpdateOption) error {
			if err := refuse(); err != nil {
				return err
			}
			return c.Update(ctx, o, opts...)
		},
		Delete: func(ctx context.Context, c client.WithWatch, o client.Object, opts ...client.DeleteOption) error {
			if err := refuse(); err != nil {
				return err
			}
			return c.Delete(ctx, o, opts...)
		},
	})
	made, err := authority.New(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	f.authority = made.Pair
	f.run()
	return f
}

// run starts a recorder, at the address of the one before if there was one.
func (f *fixture) run() {
	f.t.Helper()
	issuer, err := authority.Load(f.authority, time.Now())
	if err != nil {
		f.t.Fatal(err)
	}
	pair, err := issuer.Issue(time.Now(), recorderName)
	if err != nil {
		f.t.Fatal(err)
	}
	listen := func(address string) net.Listener {
		l, err := new(net.ListenConfig).Listen(f.t.Context(), "tcp", address)
		if err != nil {
			f.t.Fatal(err)
		}
		return l
	}
	if f.address == "" {
		f.address = "127.0.0.1:0"
	}
	on := recorder.Listeners{Copies: listen("127.0.0.1:0"), Panel: listen(f.address), Health: listen("127.0.0.1:0")}
	f.address = on.Panel.Addr().String()
	ctx, stop := context.WithCancel(context.Background())
	certificate := verifier.NewCertificate(slog.New(slog.DiscardHandler))
	if err := certificate.Watch(ctx, kubefake.NewClientset(&corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Namespace: "varco", Name: "tls"},
		Data:       map[string][]byte{"tls.crt": pair.Certificate, "tls.key": pair.Key, "ca.crt": f.authority.Certificate},
	}), "varco", "tls"); err != nil {
		f.t.Fatal(err)
	}
	r := recorder.New(recorder.Options{Logger: slog.New(slog.DiscardHandler)})
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = r.Serve(ctx, on, certificate, 0)
	}()
	f.stop = func() { stop(); <-done }
	f.t.Cleanup(f.stop)
	f.eventually("the recorder is ready", certificate.Ready)
}

// replica is the side of the panel of one replica.
func (f *fixture) replica() *recording.Keeper {
	return recording.New(recording.Options{
		Logger: slog.New(slog.NewTextHandler(f.t.Output(), nil)), Namespace: "varco",
		To: driver.RecorderAddress{
			Service: "varco-recorder", Port: 4318, Host: recorderName + ".cluster.local", Certified: recorderName, Trust: "varco-recorder-ca",
		},
		Recorder: recording.NewClient(f.address, recorderName, func(context.Context) (authority.Pair, error) { return f.authority, nil }),
		Drivers: map[string]driver.Driver{
			"agentgateway": agentgateway.New(agentgateway.Options{}), "envoy-gateway": envoygateway.New(envoygateway.Options{}), "core": core.New(),
		},
		Gateways: func() []gateways.Gateway { return []gateways.Gateway{agent, envoy} }, Cluster: f.kube,
		Encrypted: func(context.Context) (bool, error) { return f.encrypted.Load(), nil },
	})
}

// running is a replica that looks after the recordings until the end of the test.
func (f *fixture) running() (*recording.Keeper, func()) {
	k := f.replica()
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { k.Run(ctx); close(done) }()
	over := func() { stop(); <-done }
	f.t.Cleanup(over)
	return k, over
}

func (f *fixture) eventually(what string, ok func() bool) {
	f.t.Helper()
	for deadline := time.Now().Add(15 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			f.t.Fatalf("not in time: %s", what)
		}
	}
}

func api(name string) recording.API {
	return recording.API{UID: types.UID("uid-" + name), Routes: []string{"varco-" + name, "varco-" + name + ".2"}, ListenerSet: "ls"}
}

func (f *fixture) start(k *recording.Keeper, name string, g gateways.Gateway) {
	f.t.Helper()
	if err := k.Start(f.t.Context(), api(name), g, "ada"); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) get(gvk schema.GroupVersionKind, namespace, name string) *unstructured.Unstructured {
	f.t.Helper()
	o := &unstructured.Unstructured{}
	o.SetGroupVersionKind(gvk)
	err := f.kube.Get(context.Background(), client.ObjectKey{Namespace: namespace, Name: name}, o)
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		f.t.Fatal(err)
	}
	return o
}

// The policy and the backend of agentgateway, and the policy of Envoy Gateway.
func (f *fixture) log() *unstructured.Unstructured {
	return f.get(agentgateway.PolicyGVK, "infra", "varco-recording-varco-agent")
}

func (f *fixture) backend() *unstructured.Unstructured {
	return f.get(agentgateway.BackendGVK, "varco", "varco-recording-infra.agent")
}

func (f *fixture) extension() *unstructured.Unstructured {
	return f.get(envoygateway.ExtensionPolicyGVK, "varco", "varco-recording-infra.envoy")
}

// sent are the routes that a policy of Envoy Gateway sends, -1 without one.
func (f *fixture) sent() int {
	p := f.extension()
	if p == nil {
		return -1
	}
	refs, _, _ := unstructured.NestedSlice(p.Object, "spec", "targetRefs")
	return len(refs)
}

func (f *fixture) view(k *recording.Keeper, name string) recording.View {
	f.t.Helper()
	view, ok, err := k.View(f.t.Context(), api(name).UID)
	if err != nil || !ok {
		f.t.Fatalf("view of %s: %v, %v", name, ok, err)
	}
	return view
}

func TestARecordingIsTheSameForEveryReplica(t *testing.T) {
	f := newFixture(t)
	one, _ := f.running()
	two, _ := f.running()
	f.eventually("the policy that stays", func() bool { return f.sent() == 0 })
	if owners := f.extension().GetOwnerReferences(); len(owners) != 1 || owners[0].UID != "service" {
		t.Errorf("owners = %v", owners)
	}
	f.start(one, "orders", agent)
	f.start(two, "payments", envoy)
	if f.log() == nil || f.backend() == nil || f.sent() != 2 {
		t.Fatalf("not on the Gateways: %d routes", f.sent())
	}
	if path, _, _ := unstructured.NestedString(f.log().Object, "spec", "frontend", "accessLog", "otlp", "path"); !strings.HasSuffix(path, "/v1/logs") || len(path) < 20 {
		t.Errorf("path = %q", path)
	}
	if view := f.view(two, "orders"); !view.Active || view.By != "ada" {
		t.Errorf("view = %+v", view)
	}
	// Longer than the looks of both.
	time.Sleep(3 * time.Second)
	if !f.view(one, "orders").Active || !f.view(one, "payments").Active || f.sent() != 2 {
		t.Error("a recording that is in order was ended")
	}
	two.Stop(t.Context(), "uid-orders")
	one.Stop(t.Context(), "uid-payments")
	if f.log() != nil || f.backend() != nil || f.sent() != 0 {
		t.Errorf("after the stop: %v, %v, %d", f.log(), f.backend(), f.sent())
	}
	if view := f.view(one, "orders"); view.Active || view.Why != "" {
		t.Errorf("view = %+v", view)
	}
}

// A replica that looks while another writes what a start needs finds half of it.
func TestALookDuringAStart(t *testing.T) {
	f := newFixture(t)
	one, two := f.replica(), f.replica()
	f.start(two, "payments", envoy)
	looked := false
	look := func(o client.Object) {
		if o.GetObjectKind().GroupVersionKind() == agentgateway.PolicyGVK && !looked {
			looked = true
			two.Stop(t.Context(), "uid-payments")
		}
	}
	f.creating.Store(&look)
	f.start(one, "orders", agent)
	if !looked || f.log() == nil || f.backend() == nil {
		t.Errorf("looked %v, policy %v, backend %v", looked, f.log() != nil, f.backend() != nil)
	}
	one.Stop(t.Context(), "uid-orders")
	if f.log() != nil || f.backend() != nil {
		t.Error("something is left after the stop")
	}
}

func TestTheAPIsOfAGatewayShareAPolicy(t *testing.T) {
	f := newFixture(t)
	k := f.replica()
	f.start(k, "orders", agent)
	f.start(k, "payments", agent)
	filter := func() string {
		text, _, _ := unstructured.NestedString(f.log().Object, "spec", "frontend", "accessLog", "otlp", "filter")
		return text
	}
	if !strings.Contains(filter(), `"varco-orders"`) || !strings.Contains(filter(), `"varco-payments.2"`) {
		t.Errorf("filter = %s", filter())
	}
	k.Stop(t.Context(), "uid-orders")
	if strings.Contains(filter(), "varco-orders") || !strings.Contains(filter(), "varco-payments") {
		t.Errorf("filter = %s", filter())
	}
}

func TestWhatEndsARecording(t *testing.T) {
	remove := func(f *fixture, o *unstructured.Unstructured) {
		if err := f.kube.Delete(f.t.Context(), o); err != nil {
			f.t.Fatal(err)
		}
	}
	for name, tt := range map[string]struct {
		do  func(*fixture, *recording.Keeper)
		why recording.End
	}{
		"the log is removed":     {func(f *fixture, _ *recording.Keeper) { remove(f, f.log()) }, recording.EndNotInPlace},
		"the backend is removed": {func(f *fixture, _ *recording.Keeper) { remove(f, f.backend()) }, recording.EndNotInPlace},
		"the encryption is taken off": {func(f *fixture, _ *recording.Keeper) {
			o := f.backend()
			unstructured.RemoveNestedField(o.Object, "spec", "policies")
			if err := f.kube.Update(f.t.Context(), o); err != nil {
				f.t.Fatal(err)
			}
		}, recording.EndNotInPlace},
		"a policy of others": {func(f *fixture, _ *recording.Keeper) {
			if err := f.kube.Create(f.t.Context(), theirLog("agent")); err != nil {
				f.t.Fatal(err)
			}
		}, recording.EndNotInPlace},
		"the encryption was lost": {func(f *fixture, k *recording.Keeper) {
			k.Lost(f.t.Context())
			if f.log() != nil || f.sent() != 0 {
				f.t.Error("the Gateways still send")
			}
		}, recording.EndNotEncrypted},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			k, _ := f.running()
			f.start(k, "orders", agent)
			f.start(k, "payments", envoy)
			tt.do(f, k)
			f.eventually("the end", func() bool { return !f.view(k, "orders").Active })
			if got := f.view(k, "orders").Why; got != tt.why {
				t.Errorf("why = %q", got)
			}
			f.eventually("nothing on the Gateway", func() bool { return f.log() == nil && f.backend() == nil })
			// Only what is of this Gateway.
			if active := f.view(k, "payments").Active; active != (tt.why == recording.EndNotInPlace) {
				t.Errorf("that of the other Gateway: active %v", active)
			}
		})
	}
}

func theirLog(gateway string) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "agentgateway.dev/v1alpha1", "kind": "AgentgatewayPolicy",
		"metadata": map[string]any{"name": "logs", "namespace": "infra"},
		"spec": map[string]any{
			"targetRefs": []any{map[string]any{"group": "gateway.networking.k8s.io", "kind": "Gateway", "name": gateway}},
			"frontend":   map[string]any{"accessLog": map[string]any{"filter": "true"}},
		},
	}}
}

func theirExtension(namespace, kind, name string) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "gateway.envoyproxy.io/v1alpha1", "kind": "EnvoyExtensionPolicy",
		"metadata": map[string]any{"name": "theirs", "namespace": namespace},
		"spec": map[string]any{
			"targetRefs": []any{map[string]any{"group": "gateway.networking.k8s.io", "kind": kind, "name": name}},
		},
	}}
}

func TestARecorderThatDoesNotAnswer(t *testing.T) {
	f := newFixture(t)
	k, _ := f.running()
	f.start(k, "orders", agent)
	f.start(k, "payments", envoy)
	f.stop()
	f.eventually("the Gateways send nothing", func() bool { return f.log() == nil && f.backend() == nil && f.sent() == 0 })
	if err := k.Start(t.Context(), api("orders"), agent, "ada"); !errors.Is(err, recording.ErrAway) {
		t.Errorf("error = %v", err)
	}
	if _, _, err := k.View(t.Context(), "uid-orders"); !errors.Is(err, recording.ErrAway) {
		t.Errorf("error = %v", err)
	}
	f.run()
	if _, ok, err := k.View(t.Context(), "uid-orders"); ok || err != nil {
		t.Errorf("a new recorder shows the calls of the one before: %v, %v", ok, err)
	}
	f.start(k, "orders", envoy)
	if f.sent() != 2 {
		t.Errorf("%d routes", f.sent())
	}
}

// One that is stuck, with its connections open, holds back large answers until the
// Gateways are told.
func TestARecorderThatIsStuck(t *testing.T) {
	f := newFixture(t)
	behind := f.address
	l, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	var stuck atomic.Bool
	pass := func(to, from net.Conn) {
		buffer := make([]byte, 32<<10)
		for {
			n, err := from.Read(buffer)
			for stuck.Load() {
				time.Sleep(10 * time.Millisecond)
			}
			if _, wrong := to.Write(buffer[:n]); err != nil || wrong != nil {
				_ = to.Close()
				return
			}
		}
	}
	go func() {
		for {
			in, err := l.Accept()
			if err != nil {
				return
			}
			out, err := new(net.Dialer).Dial("tcp", behind)
			if err != nil {
				_ = in.Close()
				continue
			}
			go pass(out, in)
			go pass(in, out)
		}
	}()
	f.address = l.Addr().String()
	k, _ := f.running()
	t.Cleanup(func() { stuck.Store(false) })
	f.start(k, "orders", agent)
	f.start(k, "payments", envoy)
	stuck.Store(true)
	start := time.Now()
	f.eventually("the Gateways send nothing", func() bool { return f.log() == nil && f.sent() == 0 })
	if took := time.Since(start); took > 3500*time.Millisecond {
		t.Errorf("the Gateways were told %s after", took)
	}
}

func TestTheLastReplicaEndsTheRecordings(t *testing.T) {
	f := newFixture(t)
	one, stopOne := f.running()
	two, stopTwo := f.running()
	f.start(one, "orders", agent)
	f.start(two, "payments", envoy)
	time.Sleep(1500 * time.Millisecond) // both have asked
	stopOne()
	if f.log() == nil || f.sent() != 2 {
		t.Fatal("one of two replicas ended the recordings")
	}
	stopTwo()
	if f.log() != nil || f.backend() != nil || f.sent() != 0 {
		t.Error("Varco stopped and the Gateways still send")
	}
	if view := f.view(two, "orders"); view.Active || view.Why != recording.EndAlone {
		t.Errorf("view = %+v", view)
	}
}

// 0.5.0 made the Gateways send to the panel, with the same name and mark.
func TestWhatAVersionBeforeLeftIsRemoved(t *testing.T) {
	left := theirLog("agent")
	left.SetName("varco-recording-varco-agent")
	left.SetLabels(map[string]string{recording.MarkLabel: "true"})
	f := newFixture(t, left)
	f.running()
	f.eventually("the policy is gone", func() bool { return f.log() == nil })
}

func TestWhatKeepsARecordingFromStarting(t *testing.T) {
	refused := func(t *testing.T, f *fixture, g gateways.Gateway, name string) {
		t.Helper()
		k := f.replica()
		var rival *recording.RivalError
		if err := k.Start(t.Context(), api("orders"), g, "ada"); !errors.As(err, &rival) || rival.Name != name {
			t.Fatalf("error = %v", err)
		}
		if _, ok, err := k.View(t.Context(), "uid-orders"); ok || err != nil {
			t.Errorf("it is recorded all the same: %v", err)
		}
	}
	t.Run("the access log of somebody else", func(t *testing.T) { refused(t, newFixture(t, theirLog("agent")), agent, "infra/logs") })
	t.Run("not that of another Gateway", func(t *testing.T) {
		f := newFixture(t, theirLog("internal"))
		f.start(f.replica(), "orders", agent)
	})
	t.Run("a policy of others with our name", func(t *testing.T) {
		theirs := theirLog("agent")
		theirs.SetName("varco-recording-varco-agent")
		f := newFixture(t, theirs)
		refused(t, f, agent, "infra/varco-recording-varco-agent")
		if f.log() == nil || f.backend() != nil {
			t.Error("the policy of others was removed, or something was left")
		}
	})
	for _, o := range []*unstructured.Unstructured{
		theirExtension("infra", "Gateway", "envoy"), theirExtension("varco", "ListenerSet", "ls"), theirExtension("varco", "HTTPRoute", "varco-orders.2"),
	} {
		t.Run(fmt.Sprint("an extension on ", o.Object["spec"]), func(t *testing.T) {
			refused(t, newFixture(t, o), envoy, o.GetNamespace()+"/theirs")
		})
	}
	t.Run("no permission", func(t *testing.T) {
		f := newFixture(t)
		k := f.replica()
		f.start(k, "orders", agent)
		k.Stop(t.Context(), "uid-orders")
		var forbidden error = apierrors.NewForbidden(schema.GroupResource{Resource: "agentgatewaypolicies"}, "x", errors.New("no"))
		f.failing.Store(&forbidden)
		if err := k.Start(t.Context(), api("orders"), agent, "ada"); !errors.Is(err, recording.ErrForbidden) {
			t.Fatalf("error = %v", err)
		}
		if view := f.view(k, "orders"); view.Active {
			t.Error("the recording of before is lost")
		}
	})
	t.Run("not encrypted", func(t *testing.T) {
		f := newFixture(t)
		f.encrypted.Store(false)
		if err := f.replica().Start(t.Context(), api("orders"), agent, "ada"); !errors.Is(err, recording.ErrNotSecure) || f.log() != nil {
			t.Errorf("error = %v", err)
		}
	})
	t.Run("another implementation", func(t *testing.T) {
		g := gateways.Gateway{Namespace: "infra", Name: "plain", Driver: "core", Capabilities: core.New().Capabilities()}
		if err := newFixture(t).replica().Start(t.Context(), api("orders"), g, "ada"); !errors.Is(err, recording.ErrUnsupported) {
			t.Errorf("error = %v", err)
		}
	})
	t.Run("turned off", func(t *testing.T) {
		var off *recording.Keeper
		if err := off.Start(t.Context(), api("orders"), agent, "ada"); !errors.Is(err, recording.ErrDisabled) {
			t.Errorf("error = %v", err)
		}
		off.Stop(t.Context(), "uid-orders")
		off.Lost(t.Context())
		off.Run(t.Context())
	})
	t.Run("too many", func(t *testing.T) {
		f := newFixture(t)
		k := f.replica()
		for i := range 5 {
			f.start(k, fmt.Sprintf("api-%d", i), agent)
		}
		if err := k.Start(t.Context(), api("orders"), agent, "ada"); !errors.Is(err, recording.ErrTooMany) {
			t.Errorf("error = %v", err)
		}
		f.start(k, "api-0", agent) // again
	})
}

func TestAStopThatCannotBeWrittenIsTriedAgain(t *testing.T) {
	f := newFixture(t)
	k, _ := f.running()
	f.start(k, "orders", agent)
	away := errors.New("the API server is away")
	f.failing.Store(&away)
	k.Stop(t.Context(), "uid-orders")
	if f.log() == nil || f.view(k, "orders").Active {
		t.Fatal("removed, although it could not, or still recorded")
	}
	f.failing.Store(nil)
	f.eventually("the policy is gone", func() bool { return f.log() == nil })
}

// Being in the cluster is not enough to read the calls.
func TestWhoMayAskTheRecorder(t *testing.T) {
	f := newFixture(t)
	issuer, err := authority.Load(f.authority, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	other, err := authority.New(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	pairs := map[string]func() (authority.Pair, error){
		"nothing":                        func() (authority.Pair, error) { return authority.Pair{}, nil },
		"the certificate of a service":   func() (authority.Pair, error) { return issuer.Issue(time.Now(), "varco-verifier.varco.svc") },
		"another name":                   func() (authority.Pair, error) { return issuer.IssueClient(time.Now(), "somebody") },
		"another authority":              func() (authority.Pair, error) { return other.IssueClient(time.Now(), recording.PanelName) },
		"the panel, which it answers to": func() (authority.Pair, error) { return issuer.IssueClient(time.Now(), recording.PanelName) },
	}
	for name, make := range pairs {
		pair, err := make()
		if err != nil {
			t.Fatal(err)
		}
		config := &tls.Config{InsecureSkipVerify: true} //nolint:gosec // it is who asks that is looked at
		if pair.Certificate != nil {
			own, err := tls.X509KeyPair(pair.Certificate, pair.Key)
			if err != nil {
				t.Fatal(err)
			}
			// Sent also when the recorder says that it is of no use.
			config.GetClientCertificate = func(*tls.CertificateRequestInfo) (*tls.Certificate, error) { return &own, nil }
		}
		request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://"+f.address+recording.StatePath, nil)
		if err != nil {
			t.Fatal(err)
		}
		response, err := (&http.Client{Transport: &http.Transport{TLSClientConfig: config}}).Do(request)
		if err == nil {
			_ = response.Body.Close()
		}
		if answered := err == nil; answered != strings.HasPrefix(name, "the panel") {
			t.Errorf("%s: answered %v (%v)", name, answered, err)
		}
	}
}
