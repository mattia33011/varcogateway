// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

// Package web embeds the built web panel into the binary. Only a placeholder is
// committed in dist: without a build of the panel there is nothing to serve.
package web

import (
	"embed"
	"io/fs"
)

// all: keeps the placeholder, without which an unbuilt dist would not compile.
//
//go:embed all:dist
var dist embed.FS

// Dist returns the files of the built web panel.
func Dist() (fs.FS, error) {
	return fs.Sub(dist, "dist")
}
