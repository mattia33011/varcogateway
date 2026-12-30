// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package database_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const module = "github.com/mattia33011/varcogateway/"

// The controller must keep working when the database is broken, so nothing but
// the panel may use it, directly or through the panel. A new package is checked
// without being listed here.
func TestOnlyThePanelDependsOnTheDatabase(t *testing.T) {
	panel := []string{"cmd/varco", "internal/auth", "internal/database", "internal/database/databasetest", "internal/history", "internal/httpapi", "internal/replicas", "internal/server"}
	forbidden := []string{"modernc.org/sqlite", "github.com/jackc/pgx/v5", "github.com/jackc/pgx/v5/stdlib"}
	for _, name := range panel {
		forbidden = append(forbidden, module+name)
	}

	checked := 0
	// Reading the sources, so that the test cache notices new ones.
	for _, root := range []string{"../../api", "../../cmd", "../../internal"} {
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			name := strings.TrimPrefix(filepath.ToSlash(filepath.Dir(path)), "../../")
			if slices.Contains(panel, name) {
				return nil
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
			if err != nil {
				return err
			}
			checked++
			for _, spec := range file.Imports {
				imported, err := strconv.Unquote(spec.Path.Value)
				if err != nil {
					return err
				}
				if slices.Contains(forbidden, imported) {
					t.Errorf("%s imports %s", path, imported)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if checked < 10 {
		t.Errorf("only %d files checked", checked)
	}
}
