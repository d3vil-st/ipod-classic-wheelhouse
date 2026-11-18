// SPDX-License-Identifier: GPL-3.0-or-later

package bundle

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

// TestFullPipeline2_0_4Golden proves the whole OSOS step in Go: from the
// user's stock decrypted osos + stock MSE to the final firmware-full.mse,
// without any bluewheel-patched intermediates. It composes every piece
// shipped so far — PatchOSOS, Assemble, AddRsrcFile, PatchCJK,
// PatchRsrcFile, StampHash — in the same order bluewheel's build.py runs
// them, and expects the exact sha256 the device-tested golden carries.
//
// This is the "end-to-end golden check (full/2.0.4 MSE)". The Recipe still
// comes from bluewheel's .work/ tree for now; swapping that for a
// committed recipe is step 4 (bluewheel --emit-recipe), on bluewheel.
//
// Oracle:
//
//	cd <bluewheel checkout>
//	python3 build.py full --fw 2.0.4 --inputs inputs/2.0.4
//
// Skips when the four inputs aren't on this host.
func TestFullPipeline2_0_4Golden(t *testing.T) {
	stockOsosPath := os.Getenv(envStockOsos204)
	stockMSEPath := os.Getenv(envStockMSE)
	bwRoot := os.Getenv(envBluewheelRoot)
	if stockOsosPath == "" || stockMSEPath == "" || bwRoot == "" {
		t.Skipf("set %s, %s and %s to run the full/2.0.4 end-to-end oracle",
			envStockOsos204, envStockMSE, envBluewheelRoot)
	}

	stockOsos := mustRead(t, stockOsosPath)
	stockMSE := mustRead(t, stockMSEPath)
	if got := sha256Hex(stockOsos); got != stockOsos204DecSHA {
		t.Fatalf("stock osos sha256 = %s; want %s", got, stockOsos204DecSHA)
	}
	expectSHA(t, "stock MSE", stockMSE, helpMSESHA)

	recipe := loadRecipe(t, bwRoot, "2.0.4", "full")

	// Step 1: OSOS image patch (wheelhouse's Go port).
	patchedOsos, err := PatchOSOS(stockOsos, recipe)
	if err != nil {
		t.Fatalf("PatchOSOS: %v", err)
	}
	if got := sha256Hex(patchedOsos); got != patchedFull204 {
		t.Fatalf("patched osos sha256 = %s; want %s", got, patchedFull204)
	}

	// Steps 2–5: MSE assembly, CFW_EXTRA injection, CJK glyph patch,
	// bundle hash stamp — all wheelhouse-native, taking CFW_EXTRA.BIN from
	// bluewheel's build output (that blob is bluewheel's own bytes, not
	// Apple's; it will live in the recipe once step 4 lands).
	extraPath := filepath.Join(bwRoot, "build/2.0.4/full/CFW_EXTRA.BIN")
	extra := mustRead(t, extraPath)
	expectSHA(t, "CFW_EXTRA.BIN", extra, helpFullExtraSHA)

	mse, err := Assemble(stockMSE, patchedOsos)
	if err != nil {
		t.Fatalf("Assemble: %v", err)
	}
	if err := AddRsrcFile(mse, "CFW_EXTRA.BIN", extra); err != nil {
		t.Fatalf("AddRsrcFile: %v", err)
	}
	for _, ppem := range []int{16, 11} {
		pp := ppem
		path := "Resources/Fonts/CJK" + ppemStr(pp) + ".ttf"
		if err := PatchRsrcFile(mse, path, func(b []byte) ([]byte, error) {
			return PatchCJK(b, pp)
		}); err != nil {
			t.Fatalf("PatchRsrcFile %s: %v", path, err)
		}
	}
	if _, _, err := StampHash(mse); err != nil {
		t.Fatalf("StampHash: %v", err)
	}

	goldenPath := filepath.Join(bwRoot, "build/2.0.4/full/firmware-full.mse")
	golden := mustRead(t, goldenPath)
	expectSHA(t, "golden MSE", golden, helpFullGoldenSHA)

	if gotSHA := sha256Hex(mse); gotSHA != helpFullGoldenSHA {
		// Narrow the failure to the first diff byte so a 93 MB mismatch
		// doesn't print 93 MB of hex.
		at := -1
		for i := range mse {
			if i >= len(golden) || mse[i] != golden[i] {
				at = i
				break
			}
		}
		lo := at - 16
		if lo < 0 {
			lo = 0
		}
		hi := at + 16
		if hi > len(mse) {
			hi = len(mse)
		}
		gsum := sha256.Sum256(mse)
		t.Fatalf("result != golden; first diff at %#x\n got: %x\ngold: %x\n"+
			"got sha256 = %s (want %s)", at, mse[lo:hi], golden[lo:hi],
			hex.EncodeToString(gsum[:]), helpFullGoldenSHA)
	}
	if len(mse) != len(golden) || !bytes.Equal(mse, golden) {
		t.Fatalf("sha256 matched but byte-compare failed — impossible, please investigate")
	}
}
