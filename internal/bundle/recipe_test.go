// SPDX-License-Identifier: GPL-3.0-or-later

package bundle

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// TestPatchOSOSFromRecipeAlbumyear2_0_4Golden proves wheelhouse's recipe
// loader + applier reproduces albumyear/2.0.4's patched osos byte-for-byte
// from bluewheel's emitted recipe.json alone — no .work tree, no ELF read
// at test time.
func TestPatchOSOSFromRecipeAlbumyear2_0_4Golden(t *testing.T) {
	runRecipeGolden(t, "albumyear", patchedAlbumyear204)
}

// TestPatchOSOSFromRecipeFull2_0_4Golden — same, with .high.
func TestPatchOSOSFromRecipeFull2_0_4Golden(t *testing.T) {
	runRecipeGolden(t, "full", patchedFull204)
}

func runRecipeGolden(t *testing.T, profile, wantSHA string) {
	t.Helper()
	stockPath := os.Getenv(envStockOsos204)
	bwRoot := os.Getenv(envBluewheelRoot)
	if stockPath == "" || bwRoot == "" {
		t.Skipf("set %s and %s to run the %s/2.0.4 recipe oracle",
			envStockOsos204, envBluewheelRoot, profile)
	}

	dir := filepath.Join(bwRoot, "build/2.0.4", profile)
	if _, err := os.Stat(filepath.Join(dir, "recipe.json")); errors.Is(err, fs.ErrNotExist) {
		t.Skipf("no recipe.json in %s — run `python3 build.py %s --fw 2.0.4 --emit-recipe` in bluewheel",
			dir, profile)
	}

	lr, err := LoadRecipeDir(dir)
	if err != nil {
		t.Fatalf("LoadRecipeDir(%s): %v", dir, err)
	}

	stock := mustRead(t, stockPath)
	if got := sha256Hex(stock); got != lr.InputsOsosSHA256 {
		t.Fatalf("stock osos sha256 = %s; recipe pins %s", got, lr.InputsOsosSHA256)
	}
	if lr.InputsOsosSHA256 != stockOsos204DecSHA {
		t.Fatalf("recipe osos pin = %s; test-known pin %s", lr.InputsOsosSHA256, stockOsos204DecSHA)
	}

	got, err := PatchOSOS(stock, lr.Recipe)
	if err != nil {
		t.Fatalf("PatchOSOS: %v", err)
	}
	gotSHA := sha256Hex(got)

	// The recipe's own golden must match what PatchOSOS produced.
	if gotSHA != lr.PatchedOsosSHA256 {
		t.Fatalf("output sha256 = %s; recipe's patched_osos_sha256 = %s",
			gotSHA, lr.PatchedOsosSHA256)
	}
	// And that pin must match the device-tested pin captured in this test.
	if gotSHA != wantSHA {
		t.Fatalf("output sha256 = %s; test-pinned %s", gotSHA, wantSHA)
	}
	// Finally, byte-for-byte against the osos.bin bluewheel wrote in the
	// same emit run — a direct diff of the file, not just a hash.
	goldenPath := filepath.Join(dir, "osos.bin")
	golden := mustRead(t, goldenPath)
	if !bytes.Equal(got, golden) {
		for i := range got {
			if i >= len(golden) || got[i] != golden[i] {
				t.Fatalf("recipe-driven osos != %s; first diff at %#x", goldenPath, i)
			}
		}
		t.Fatalf("length mismatch: got %d, golden %d", len(got), len(golden))
	}

	// Sanity: recipe metadata is well-formed.
	if lr.Firmware != "2.0.4" {
		t.Errorf("firmware = %q; want 2.0.4", lr.Firmware)
	}
	if lr.Profile != profile {
		t.Errorf("profile = %q; want %q", lr.Profile, profile)
	}
	if lr.Generator == "" {
		t.Errorf("generator string is empty")
	}
}

// TestRecipeRejectsMismatchedInput proves the applier's before-check gates
// a different stock osos than the recipe was emitted for. We corrupt one
// byte in the dead zone and expect PatchOSOS to refuse.
func TestRecipeRejectsMismatchedInput(t *testing.T) {
	stockPath := os.Getenv(envStockOsos204)
	bwRoot := os.Getenv(envBluewheelRoot)
	if stockPath == "" || bwRoot == "" {
		t.Skipf("set %s and %s", envStockOsos204, envBluewheelRoot)
	}
	dir := filepath.Join(bwRoot, "build/2.0.4", "albumyear")
	if _, err := os.Stat(filepath.Join(dir, "recipe.json")); errors.Is(err, fs.ErrNotExist) {
		t.Skipf("no recipe.json in %s", dir)
	}
	lr, err := LoadRecipeDir(dir)
	if err != nil {
		t.Fatalf("LoadRecipeDir: %v", err)
	}
	stock := mustRead(t, stockPath)
	// Poke the dead zone (file offset in the recipe) non-zero.
	tampered := append([]byte(nil), stock...)
	tampered[lr.Recipe.Symbols["__payload_file_offset"]] = 0x5A

	if _, err := PatchOSOS(tampered, lr.Recipe); err == nil {
		t.Fatalf("PatchOSOS accepted tampered stock; should have refused")
	}
}

// A trivial smoke so the test file always has something to run without the env.
func TestSha256HexSmoke(t *testing.T) {
	got := sha256Hex([]byte("wheelhouse"))
	sum := sha256.Sum256([]byte("wheelhouse"))
	want := hex.EncodeToString(sum[:])
	if got != want {
		t.Fatalf("sha256Hex = %s; want %s", got, want)
	}
}
