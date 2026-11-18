// SPDX-License-Identifier: GPL-3.0-or-later

package bundle

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// TestBuildBundleFull2_0_4Golden proves BuildFromRecipeDir reproduces
// firmware-full.mse (f5c67481...) byte-for-byte straight from the user's
// stock osos + stock MSE — the whole install-time pipeline, driven by
// nothing but the emitted recipe dir and the two stock inputs. This is
// the shape internal/flow's OSOS flash step will run.
func TestBuildBundleFull2_0_4Golden(t *testing.T) {
	stockOsosPath := os.Getenv(envStockOsos204)
	stockMSEPath := os.Getenv(envStockMSE)
	bwRoot := os.Getenv(envBluewheelRoot)
	if stockOsosPath == "" || stockMSEPath == "" || bwRoot == "" {
		t.Skipf("set %s, %s and %s to run the full/2.0.4 BuildBundle oracle",
			envStockOsos204, envStockMSE, envBluewheelRoot)
	}
	dir := filepath.Join(bwRoot, "build/2.0.4/full")
	if _, err := os.Stat(filepath.Join(dir, "recipe.json")); errors.Is(err, fs.ErrNotExist) {
		t.Skipf("no recipe.json in %s — run `python3 build.py full --fw 2.0.4 --emit-recipe`", dir)
	}

	stockOsos := mustRead(t, stockOsosPath)
	stockMSE := mustRead(t, stockMSEPath)

	got, err := BuildFromRecipeDir(dir, stockOsos, stockMSE)
	if err != nil {
		t.Fatalf("BuildFromRecipeDir: %v", err)
	}

	goldenPath := filepath.Join(dir, "firmware-full.mse")
	golden := mustRead(t, goldenPath)
	expectSHA(t, "golden MSE", golden, helpFullGoldenSHA)
	if gotSHA := sha256Hex(got); gotSHA != helpFullGoldenSHA {
		at := -1
		for i := range got {
			if i >= len(golden) || got[i] != golden[i] {
				at = i
				break
			}
		}
		t.Fatalf("output sha256 = %s; want %s; first diff at %#x",
			gotSHA, helpFullGoldenSHA, at)
	}
	if !bytes.Equal(got, golden) {
		t.Fatal("sha256 matched but byte-compare failed — impossible")
	}
}

// TestBuildBundleAlbumyear2_0_4Golden exercises the lighter MSE recipe —
// no rsrc_add, no CJK glyph patch — so the "optional step" wiring is
// covered too.
func TestBuildBundleAlbumyear2_0_4Golden(t *testing.T) {
	stockOsosPath := os.Getenv(envStockOsos204)
	stockMSEPath := os.Getenv(envStockMSE)
	bwRoot := os.Getenv(envBluewheelRoot)
	if stockOsosPath == "" || stockMSEPath == "" || bwRoot == "" {
		t.Skipf("set %s, %s and %s", envStockOsos204, envStockMSE, envBluewheelRoot)
	}
	dir := filepath.Join(bwRoot, "build/2.0.4/albumyear")
	if _, err := os.Stat(filepath.Join(dir, "recipe.json")); errors.Is(err, fs.ErrNotExist) {
		t.Skipf("no recipe.json in %s", dir)
	}
	stockOsos := mustRead(t, stockOsosPath)
	stockMSE := mustRead(t, stockMSEPath)

	got, err := BuildFromRecipeDir(dir, stockOsos, stockMSE)
	if err != nil {
		t.Fatalf("BuildFromRecipeDir: %v", err)
	}
	goldenPath := filepath.Join(dir, "firmware-albumyear.mse")
	golden := mustRead(t, goldenPath)
	if !bytes.Equal(got, golden) {
		t.Fatalf("output != %s", goldenPath)
	}
}
