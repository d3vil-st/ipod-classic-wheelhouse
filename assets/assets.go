// SPDX-License-Identifier: GPL-3.0-only

// Package assets holds the build-time inputs wheelhouse embeds. The
// recipes directory is filled before `go build` (make recipes-fetch /
// recipes-local) and is never committed; see payloads/recipes/README.md.
package assets

import (
	"embed"
	"io/fs"
)

//go:embed all:payloads/recipes
var recipes embed.FS

// Recipes is the embedded recipe tree: <firmware>/<profile>/recipe.json
// plus blobs. It holds only README.md in a build without recipes.
var Recipes fs.FS = mustSub(recipes, "payloads/recipes")

func mustSub(fsys fs.FS, dir string) fs.FS {
	sub, err := fs.Sub(fsys, dir)
	if err != nil {
		panic(err)
	}
	return sub
}
