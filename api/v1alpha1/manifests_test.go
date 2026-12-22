// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package v1alpha1_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"

	"github.com/mattia33011/varcogateway/api/v1alpha1"
)

const keepAnnotation = "helm.sh/resource-policy"

var crdNames = []string{"accessrequests.varcogateway.dev", "apis.varcogateway.dev", "consumers.varcogateway.dev", "keys.varcogateway.dev"}

// The files are installed by Helm, by kubectl and by the test environment.
func TestManifests(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(crdDir, "*"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, file := range files {
		data, err := os.ReadFile(file) //nolint:gosec // files of the repository
		if err != nil {
			t.Fatal(err)
		}
		// Helm renders everything under templates.
		if strings.Contains(string(data), "{{") {
			t.Errorf("%s: Helm would read '{{' as a template action", file)
		}
		definition := &apiextensionsv1.CustomResourceDefinition{}
		if err := yaml.UnmarshalStrict(data, definition); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		names = append(names, definition.Name)
		if got := definition.Annotations[keepAnnotation]; got != "keep" {
			t.Errorf("%s: annotation %s = %q, want %q", file, keepAnnotation, got, "keep")
		}
		if definition.Spec.Group != "varcogateway.dev" {
			t.Errorf("%s: group = %q", file, definition.Spec.Group)
		}
		if definition.Spec.Scope != apiextensionsv1.NamespaceScoped {
			t.Errorf("%s: scope = %q", file, definition.Spec.Scope)
		}
	}
	slices.Sort(names)
	if !slices.Equal(names, crdNames) {
		t.Errorf("definitions = %v, want %v", names, crdNames)
	}
}

func TestInstalledDefinitions(t *testing.T) {
	for _, name := range crdNames {
		definition := &apiextensionsv1.CustomResourceDefinition{}
		if err := kube.Get(t.Context(), client.ObjectKey{Name: name}, definition); err != nil {
			t.Fatal(err)
		}
		if got := definition.Annotations[keepAnnotation]; got != "keep" {
			t.Errorf("%s: annotation %s = %q, want %q", name, keepAnnotation, got, "keep")
		}
		versions := definition.Spec.Versions
		if len(versions) != 1 || versions[0].Name != v1alpha1.GroupVersion.Version {
			t.Errorf("%s: unexpected versions %+v", name, versions)
		}
	}
}
