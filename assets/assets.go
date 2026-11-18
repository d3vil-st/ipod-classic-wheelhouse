// SPDX-License-Identifier: GPL-3.0-or-later

// Package assets holds the build-time inputs wheelhouse embeds: the
// recipes (payloads/recipes) and the bootloader installer
// (payloads/install.dfu). Both are filled before `go build` (make
// recipes-fetch / recipes-local, make installer) and are never committed;
// see payloads/README.md. A build without them compiles and has nothing
// to install.
package assets

import (
	"embed"
	"io/fs"
)

//go:embed all:payloads
var payloads embed.FS

// Recipes is the embedded recipe tree: <firmware>/<profile>/recipe.json
// plus blobs. It holds only README.md in a build without recipes.
var Recipes fs.FS = mustSub(payloads, "payloads/recipes")

// InstallDFUName is the bootloader installer's file in payloads.
const InstallDFUName = "install.dfu"

// InstallDFU returns the embedded bootloader installer (freeboot's
// dist/install.dfu), or nil in a build without it.
func InstallDFU() []byte {
	b, err := payloads.ReadFile("payloads/" + InstallDFUName)
	if err != nil {
		return nil
	}
	return b
}

func mustSub(fsys fs.FS, dir string) fs.FS {
	sub, err := fs.Sub(fsys, dir)
	if err != nil {
		panic(err)
	}
	return sub
}
