// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"bytes"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

const (
	indexFile = "index.html"
	// assetsDir holds files with a content hash in their name, as built by Vite.
	assetsDir = "assets/"
)

// webPanel serves the files of the panel. Any other address gets the index,
// because the panel routes on the client.
func webPanel(files fs.FS) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		// Dot files are not part of the panel.
		if strings.HasPrefix(name, ".") || strings.Contains(name, "/.") {
			http.NotFound(w, r)
			return
		}
		data, ok := readFile(files, name)
		if !ok {
			// A missing asset is an error, not an address of the panel.
			if strings.HasPrefix(name, assetsDir) {
				http.NotFound(w, r)
				return
			}
			name = indexFile
			if data, ok = readFile(files, name); !ok {
				http.Error(w, "The web panel is not included in this build.", http.StatusNotFound)
				return
			}
		}
		cache := "no-cache"
		if strings.HasPrefix(name, assetsDir) {
			cache = "public, max-age=31536000, immutable"
		}
		w.Header().Set("Cache-Control", cache)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
	})
}

// readFile returns the content of a regular file.
func readFile(files fs.FS, name string) ([]byte, bool) {
	data, err := fs.ReadFile(files, name)
	return data, err == nil
}
