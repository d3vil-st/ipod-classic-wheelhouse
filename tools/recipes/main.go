// SPDX-License-Identifier: GPL-3.0-or-later

// Command recipes fills assets/payloads/recipes/recipes.tar.zst, the
// archive `go build` embeds, from bluewheel --emit-recipe output. It is the
// only way recipes get there (make recipes-fetch / recipes-local call it);
// nothing it writes is committed.
//
//	go run ./tools/recipes import [-out dir] [-allow-dev] <src>...   # each src: a recipe dir or a tree of them
//	go run ./tools/recipes pack   [-out dir]
//	go run ./tools/recipes clean  [-out dir]
//	go run ./tools/recipes list   [-out dir]
//
// import loads every recipe with the same loader the installer uses (blob
// sizes and hashes checked), refuses one that is not fully pinned or not
// from a bluewheel release (bluewheel_version "v0.2.0", not a development
// build's "v0.2.1+dev-1a2b3c4", told by its "+dev-" marker; -allow-dev, for
// local development only, takes those too: scripts/recipes.sh passes it
// under RECIPES_ALLOW_DEV_BLUEWHEEL=1, which it refuses in CI; a version
// that is neither is always refused), and
// copies recipe.json plus exactly the blobs it names into the staging tree
// <out>/<firmware>/<profile>/ (default build/recipes), replacing any
// earlier copy; then it packs the whole staging tree (bundle.Pack: one
// zstd stream over a window as large as the tar, which stores the many
// feature combinations' shared bytes once) into the embedded archive.
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/bundle"
)

const (
	defaultOut = "build/recipes"
	archive    = "assets/payloads/recipes/" + bundle.ArchiveName
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	fset := flag.NewFlagSet(os.Args[1], flag.ExitOnError)
	out := fset.String("out", defaultOut, "staging tree of recipes, packed into "+archive)
	replace := fset.Bool("replace", false, "import: empty the staging tree first (a full rebuild)")
	allowDev := fset.Bool("allow-dev", false, "import: also take recipes from a bluewheel development build "+
		"(local development only; releases embed bluewheel releases only)")
	if err := fset.Parse(os.Args[2:]); err != nil {
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "import":
		if fset.NArg() == 0 {
			usage()
		}
		if *replace {
			err = os.RemoveAll(*out)
		}
		if err == nil {
			err = importAll(*out, fset.Args(), *allowDev)
		}
		if err == nil {
			err = pack(*out)
		}
	case "pack":
		err = pack(*out)
	case "clean":
		err = clean(*out)
	case "list":
		err = list(*out)
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "recipes:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: recipes import [-out dir] [-replace] [-allow-dev] <src>... | pack | clean | list  [-out dir]")
	os.Exit(2)
}

// findRecipes returns every directory under src holding a recipe.json.
func findRecipes(src string) ([]string, error) {
	var dirs []string
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && d.Name() == "recipe.json" {
			dirs = append(dirs, filepath.Dir(p))
		}
		return nil
	})
	if err == nil && len(dirs) == 0 {
		err = fmt.Errorf("%s: no recipe.json found", src)
	}
	return dirs, err
}

func importAll(out string, srcs []string, allowDev bool) error {
	var dirs []string
	for _, src := range srcs {
		found, err := findRecipes(src)
		if err != nil {
			return err
		}
		dirs = append(dirs, found...)
	}
	// Validate everything first: one bad recipe imports nothing.
	type job struct {
		dir string
		lr  *bundle.LoadedRecipe
	}
	var jobs []job
	seen := map[bundle.RecipeID]string{}
	for _, dir := range dirs {
		lr, err := bundle.LoadRecipeDir(dir)
		if err != nil {
			return fmt.Errorf("%s: %w", dir, err)
		}
		if err := bundle.CheckEmbeddable(lr); err != nil {
			return fmt.Errorf("%s: %w", dir, err)
		}
		switch {
		case bundle.IsRelease(lr.Version):
		case bundle.IsDevelopment(lr.Version) && allowDev:
		case bundle.IsDevelopment(lr.Version):
			return fmt.Errorf("%s: built by bluewheel %q, a development build, not a release "+
				"(vMAJOR.MINOR.PATCH): wheelhouse embeds bluewheel releases only; build the "+
				"recipes from a bluewheel checkout at a release tag", dir, lr.Version)
		default:
			return fmt.Errorf("%s: built by bluewheel %q, neither a release (vMAJOR.MINOR.PATCH) "+
				"nor a development build (vMAJOR.MINOR.PATCH+dev-<commit>): rebuild the recipes "+
				"with a current bluewheel", dir, lr.Version)
		}
		id := bundle.RecipeID{Firmware: lr.Firmware, Profile: lr.Profile}
		if !fs.ValidPath(id.Firmware) || !fs.ValidPath(id.Profile) ||
			filepath.Base(id.Firmware) != id.Firmware || filepath.Base(id.Profile) != id.Profile {
			return fmt.Errorf("%s: firmware/profile %q is not a plain name", dir, id)
		}
		if prev, dup := seen[id]; dup {
			return fmt.Errorf("%s and %s are both %s", prev, dir, id)
		}
		seen[id] = dir
		jobs = append(jobs, job{dir, lr})
	}
	for _, j := range jobs {
		id := bundle.RecipeID{Firmware: j.lr.Firmware, Profile: j.lr.Profile}
		if err := install(out, j.dir, id, j.lr.Files); err != nil {
			return err
		}
		fmt.Printf("imported %s (%s %.16s…) from %s\n", id, outputName(j.lr), j.lr.OutputSHA256(), j.dir)
	}
	return nil
}

// install copies files into <out>/<fw>/<profile> via a sibling temp dir,
// so an interrupted import never leaves a half-written recipe embedded.
func install(out, src string, id bundle.RecipeID, files []string) error {
	parent := filepath.Join(out, id.Firmware)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(parent, "."+id.Profile+".import-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	for _, name := range files {
		data, err := os.ReadFile(filepath.Join(src, name))
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(tmp, name), data, 0o644); err != nil {
			return err
		}
	}
	if err := os.Chmod(tmp, 0o755); err != nil { // MkdirTemp creates it 0700
		return err
	}
	final := filepath.Join(parent, id.Profile)
	if err := os.RemoveAll(final); err != nil {
		return err
	}
	return os.Rename(tmp, final)
}

// pack writes the staging tree as the embedded archive, and checks it
// reads back to the same tree.
func pack(out string) error {
	var buf bytes.Buffer
	if err := bundle.Pack(&buf, os.DirFS(out)); err != nil {
		return err
	}
	back, err := bundle.Unpack(buf.Bytes())
	if err != nil {
		return err
	}
	var total int64
	n := 0
	err = fs.WalkDir(os.DirFS(out), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() || strings.Count(p, "/") != 2 {
			return err
		}
		want, err := os.ReadFile(filepath.Join(out, p))
		if err != nil {
			return err
		}
		got, err := fs.ReadFile(back, p)
		if err != nil || !bytes.Equal(got, want) {
			return fmt.Errorf("%s does not read back from the archive", p)
		}
		total += int64(len(want))
		n++
		return nil
	})
	if err != nil {
		return err
	}
	tmp := archive + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, archive); err != nil {
		return err
	}
	fmt.Printf("packed %d files (%.1f MB) into %s: %.2f MB\n", n, float64(total)/1e6, archive,
		float64(buf.Len())/1e6)
	return nil
}

// clean empties the staging tree and removes the archive (and anything
// else but the README in the embedded directory).
func clean(out string) error {
	if err := os.RemoveAll(out); err != nil {
		return err
	}
	fmt.Println("removed", out)
	dir := filepath.Dir(archive)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.Name() == "README.md" {
			continue
		}
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			return err
		}
		fmt.Println("removed", filepath.Join(dir, e.Name()))
	}
	return nil
}

func list(out string) error {
	firmwares, err := os.ReadDir(out)
	if err != nil {
		return err
	}
	var lines []string
	for _, f := range firmwares {
		if !f.IsDir() {
			continue
		}
		profiles, _ := os.ReadDir(filepath.Join(out, f.Name()))
		for _, p := range profiles {
			dir := filepath.Join(out, f.Name(), p.Name())
			lr, err := bundle.LoadRecipeDir(dir)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err == nil {
				err = bundle.CheckEmbeddable(lr)
			}
			status := "ok"
			if err != nil {
				status = err.Error()
			} else {
				status = fmt.Sprintf("ok, %s %.16s…, %s", outputName(lr), lr.OutputSHA256(), lr.Generator)
			}
			lines = append(lines, fmt.Sprintf("%s/%s: %s", f.Name(), p.Name(), status))
		}
	}
	sort.Strings(lines)
	if len(lines) == 0 {
		fmt.Println("no recipes in", out)
	}
	for _, l := range lines {
		fmt.Println(l)
	}
	return nil
}

// outputName says what OutputSHA256 names: the Classic's bundle, the iPod
// with video's osos image.
func outputName(lr *bundle.LoadedRecipe) string {
	if lr.IsPP() {
		return "osos"
	}
	return "bundle"
}
