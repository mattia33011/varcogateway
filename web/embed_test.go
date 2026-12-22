// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package web

import (
	"io/fs"
	"testing"
)

func TestDistIsEmbedded(t *testing.T) {
	files, err := Dist()
	if err != nil {
		t.Fatal(err)
	}
	// The placeholder, or the files of a build.
	entries, err := fs.ReadDir(files, ".")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) == 0 {
		t.Error("nothing embedded")
	}
}
