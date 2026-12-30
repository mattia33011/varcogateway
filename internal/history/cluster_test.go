// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package history

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/go-logr/logr"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	ctrllog "sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
	"github.com/mattia33011/varcogateway/internal/database/databasetest"
)

// kube talks to the API server of the test environment, with the Varco
// resources installed.
var kube client.Client

func TestMain(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		fmt.Fprintln(os.Stderr, "KUBEBUILDER_ASSETS is not set: run these tests with 'make test-go'")
		return 1
	}
	ctrllog.SetLogger(logr.Discard())
	scheme := runtime.NewScheme()
	if err := v1alpha1.AddToScheme(scheme); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	env := &envtest.Environment{
		Scheme:                scheme,
		CRDDirectoryPaths:     []string{"../../deploy/chart/templates/crds"},
		ErrorIfCRDPathMissing: true,
	}
	config, err := env.Start()
	if err != nil {
		fmt.Fprintln(os.Stderr, "start the test environment:", err)
		return 1
	}
	defer func() {
		if err := env.Stop(); err != nil {
			fmt.Fprintln(os.Stderr, "stop the test environment:", err)
		}
	}()
	if kube, err = client.New(config, client.Options{Scheme: scheme}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return m.Run()
}

func consumer(name string) *v1alpha1.Consumer {
	return &v1alpha1.Consumer{ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: name}}
}

func key(name string) *v1alpha1.Key {
	return &v1alpha1.Key{
		ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: name},
		Spec: v1alpha1.KeySpec{
			ConsumerName: "shop", Hash: "sha256:" + strings.Repeat("0", 64), Prefix: "vk_abcd",
		},
	}
}

// stored reads a consumer back from the cluster.
func stored(t *testing.T, name string) *v1alpha1.Consumer {
	t.Helper()
	out := &v1alpha1.Consumer{}
	if err := kube.Get(t.Context(), client.ObjectKeyFromObject(consumer(name)), out); err != nil {
		t.Fatal(err)
	}
	return out
}

// begin records a change and returns the context its writes are made with.
func (e *env) begin(t *testing.T, who string, events ...Event) (context.Context, *Change) {
	t.Helper()
	change, err := e.store.Begin(t.Context(), who, events...)
	if err != nil {
		t.Fatal(err)
	}
	return WithChange(t.Context(), change), change
}

func TestWritesCarryTheLastAuthor(t *testing.T) {
	e := newEnv(t)
	c := NewClient(kube)

	ctx, _ := e.begin(t, actor, Event{Action: ConsumerCreate, Name: "authored"})
	created := consumer("authored")
	created.Annotations = map[string]string{"team": "a", AnnotationLastAuthor: "forged"}
	if err := c.Create(ctx, created); err != nil {
		t.Fatal(err)
	}
	if got := stored(t, "authored").Annotations; got[AnnotationLastAuthor] != actor || got["team"] != "a" {
		t.Errorf("annotations = %v", got)
	}

	const other = "oidc:other@example.com"
	ctx, _ = e.begin(t, other, Event{Action: APISaveDraft, Name: "authored"})
	read := &v1alpha1.Consumer{}
	if err := c.Get(ctx, client.ObjectKeyFromObject(created), read); err != nil {
		t.Fatal(err)
	}
	if err := c.Update(ctx, read); err != nil {
		t.Fatal(err)
	}
	if got := stored(t, "authored").Annotations; got[AnnotationLastAuthor] != other || got["team"] != "a" {
		t.Errorf("annotations = %v", got)
	}

	// A resource held by a finalizer shows who deleted it.
	held := stored(t, "authored")
	held.Finalizers = []string{"example.com/held"}
	if err := kube.Update(t.Context(), held); err != nil {
		t.Fatal(err)
	}
	ctx, _ = e.begin(t, actor, Event{Action: ConsumerDelete, Name: "authored"})
	if err := c.Delete(ctx, consumer("authored")); err != nil {
		t.Fatal(err)
	}
	deleted := stored(t, "authored")
	if deleted.DeletionTimestamp == nil || deleted.Annotations[AnnotationLastAuthor] != actor {
		t.Errorf("deleted = %+v", deleted.ObjectMeta)
	}
	deleted.Finalizers = nil
	if err := kube.Update(t.Context(), deleted); err != nil {
		t.Fatal(err)
	}

	// The errors of the cluster stay recognisable.
	if err := c.Delete(ctx, consumer("authored")); !apierrors.IsNotFound(err) {
		t.Errorf("delete of a missing resource: %v", err)
	}
}

func TestWritesWithoutARecordedChangeAreRefused(t *testing.T) {
	e := newEnv(t)
	c := NewClient(kube)
	existing := consumer("untouched")
	if err := kube.Create(t.Context(), existing); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := kube.Delete(context.Background(), existing); err != nil {
			t.Error(err)
		}
	})
	over, change := e.begin(t, actor, Event{Action: ConsumerCreate, Name: "unrecorded"})
	change.Finish(t.Context(), Failure)

	for name, ctx := range map[string]context.Context{"no change": t.Context(), "change over": over} {
		for write, err := range map[string]error{
			"create": c.Create(ctx, consumer("unrecorded")),
			"update": c.Update(ctx, stored(t, "untouched")),
			"delete": c.Delete(ctx, consumer("untouched")),
		} {
			if !errors.Is(err, ErrNotRecorded) {
				t.Errorf("%s, %s: %v", name, write, err)
			}
		}
	}
	got := stored(t, "untouched")
	if got.DeletionTimestamp != nil || got.ResourceVersion != existing.ResourceVersion {
		t.Errorf("changed: %+v", got.ObjectMeta)
	}
	if err := kube.Get(t.Context(), client.ObjectKeyFromObject(consumer("unrecorded")), &v1alpha1.Consumer{}); !apierrors.IsNotFound(err) {
		t.Errorf("created: %v", err)
	}
}

// The identifier of a key is chosen while creating it: the entry gets it before
// the key reaches the cluster.
func TestCreatingAKeyNamesItsEntry(t *testing.T) {
	e := newEnv(t)
	c := NewClient(kube)
	ctx, change := e.begin(t, actor,
		Event{Action: ConsumerCreate, Name: "shop"},
		Event{Action: KeyCreate, Related: "shop"})
	if err := c.Create(ctx, key("")); !errors.Is(err, ErrNotRecorded) {
		t.Fatalf("a key without a name: %v", err)
	}
	if err := c.Create(ctx, key("shop-k1")); err != nil {
		t.Fatal(err)
	}
	// Before the outcome is known.
	if got := e.rows(t); got[1].Name != "shop-k1" || got[1].Completed || got[0].Name != "shop" {
		t.Errorf("rows = %+v", got)
	}
	change.Finish(ctx, Success)
	if lines := e.lines(t); lines[1]["resourceName"] != "shop-k1" || lines[1]["resourceType"] != "key" {
		t.Errorf("lines = %v", lines)
	}
	if strings.Contains(e.logs.String(), "vk_") || strings.Contains(e.logs.String(), "sha256") {
		t.Errorf("logs = %s", e.logs)
	}

	// A key cannot be changed, yet revoking it marks who did.
	held := &v1alpha1.Key{}
	if err := kube.Get(t.Context(), client.ObjectKeyFromObject(key("shop-k1")), held); err != nil {
		t.Fatal(err)
	}
	held.Finalizers = []string{"example.com/held"}
	if err := kube.Update(t.Context(), held); err != nil {
		t.Fatal(err)
	}
	const other = "oidc:other@example.com"
	ctx, _ = e.begin(t, other, Event{Action: KeyRevoke, Name: "shop-k1", Related: "shop"})
	if err := c.Delete(ctx, key("shop-k1")); err != nil {
		t.Fatal(err)
	}
	if err := kube.Get(t.Context(), client.ObjectKeyFromObject(held), held); err != nil {
		t.Fatal(err)
	}
	if held.DeletionTimestamp == nil || held.Annotations[AnnotationLastAuthor] != other {
		t.Errorf("revoked = %+v", held.ObjectMeta)
	}
	held.Finalizers = nil
	if err := kube.Update(t.Context(), held); err != nil {
		t.Fatal(err)
	}
}

// If the name of a new key cannot be stored the key is not created.
func TestKeyIsNotCreatedWhenItsEntryCannotBeNamed(t *testing.T) {
	e := newEnv(t)
	ctx, _ := e.begin(t, actor, Event{Action: KeyCreate, Related: "shop"})
	databasetest.ReadOnly(t, e.db)
	if err := NewClient(kube).Create(ctx, key("shop-k2")); !errors.Is(err, ErrNotRecorded) {
		t.Errorf("err = %v", err)
	}
	if err := kube.Get(t.Context(), client.ObjectKeyFromObject(key("shop-k2")), &v1alpha1.Key{}); !apierrors.IsNotFound(err) {
		t.Errorf("created: %v", err)
	}
}
