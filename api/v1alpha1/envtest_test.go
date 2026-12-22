// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package v1alpha1_test

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/go-logr/logr"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	ctrllog "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/yaml"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
)

// crdDir holds the generated definitions, as the chart will install them.
const crdDir = "../../deploy/chart/templates/crds"

const namespace = "default"

// kube talks to the API server of the test environment. It refuses unknown
// fields, as kubectl does by default.
var kube client.Client

// lenient lets the API server drop unknown fields instead of refusing them.
var lenient client.Client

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
	for _, add := range []func(*runtime.Scheme) error{v1alpha1.AddToScheme, apiextensionsv1.AddToScheme} {
		if err := add(scheme); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
	}

	env := &envtest.Environment{
		Scheme:                scheme,
		CRDDirectoryPaths:     []string{crdDir},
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

	c, err := client.New(config, client.Options{Scheme: scheme})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	kube = client.WithFieldValidation(c, metav1.FieldValidationStrict)
	lenient = client.WithFieldValidation(c, metav1.FieldValidationIgnore)
	return m.Run()
}

// object builds a resource from the YAML of everything below its metadata.
func object(t *testing.T, kind, name, body string) *unstructured.Unstructured {
	t.Helper()
	content := map[string]any{}
	if err := yaml.Unmarshal([]byte(body), &content); err != nil {
		t.Fatalf("parse the body: %v", err)
	}
	u := &unstructured.Unstructured{Object: content}
	u.SetAPIVersion(v1alpha1.GroupVersion.String())
	u.SetKind(kind)
	u.SetNamespace(namespace)
	u.SetName(name)
	return u
}

// create stores the object and removes it when the test ends.
func create(ctx context.Context, t *testing.T, c client.Client, o client.Object) error {
	t.Helper()
	err := c.Create(ctx, o)
	if err == nil {
		t.Cleanup(func() {
			if err := kube.Delete(context.Background(), o); client.IgnoreNotFound(err) != nil {
				t.Errorf("delete %s: %v", o.GetName(), err)
			}
		})
	}
	return err
}

func mustCreate(ctx context.Context, t *testing.T, o client.Object) {
	t.Helper()
	if err := create(ctx, t, kube, o); err != nil {
		t.Fatalf("create %s: %v", o.GetName(), err)
	}
}

// rejected fails unless the API server refused the data and said why. want is a
// part of the message, usually the path of the offending field.
func rejected(t *testing.T, err error, want string) {
	t.Helper()
	switch {
	case err == nil:
		t.Fatalf("accepted, want a rejection mentioning %q", want)
	case !apierrors.IsInvalid(err) && !apierrors.IsBadRequest(err):
		t.Fatalf("unexpected error: %v", err)
	case !strings.Contains(err.Error(), want):
		t.Fatalf("rejected without mentioning %q: %v", want, err)
	}
}
