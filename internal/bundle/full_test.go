// SPDX-License-Identifier: GPL-3.0-or-later

package bundle

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"testing"
)

// Test env vars for the full/2.0.4 oracle. Same convention as the
// albumyear test (freeboot/tools/onb_patch/run_test.sh): the inputs
// are Apple- or bluewheel-derived and never ship in-tree.
const (
	envFullPatchedOs = "WHEELHOUSE_TEST_PATCHED_OSOS_FULL_204"
	envFullCfwExtra  = "WHEELHOUSE_TEST_CFW_EXTRA_FULL_204"
	envFullGoldenMSE = "WHEELHOUSE_TEST_GOLDEN_FULL_204"
	helpFullOsosSHA  = "874234ecbe37c6c6971a9ff87c0311bb50218a801cc6fd456fc098f744c0c332"
	helpFullExtraSHA = "ac3227c3faa653ef80e20269ac67e0077f9716f5ddd916ff6e2663f4afa53499"
	helpFullGoldenSHA = "f5c67481f0fe08173ed98aa1eee35c1f33073d11afc0123ab919fc80c1df1a52"
)

// TestAssembleFull2_0_4Golden proves the full MSE pipeline is
// byte-identical with bluewheel on the `full`/2.0.4 build — the hardest
// Classic profile, exercising FAT writes (CFW_EXTRA.BIN) and the CJK
// signal-meter glyph patch alongside the bare MSE assembly.
//
// Oracle:
//
//	cd <bluewheel checkout>
//	python3 build.py full --fw 2.0.4 --inputs inputs/2.0.4
//	# -> build/2.0.4/full/{osos.bin, CFW_EXTRA.BIN, firmware-full.mse}
//
// Skips cleanly when the inputs aren't present (the "no Apple bytes in
// tree" rule).
//
// Steps mirror bluewheel/build.py for 2.0.4+bluetooth.ui:
//   1. Assemble(stock, patched_osos) → base MSE
//   2. AddRsrcFile("CFW_EXTRA.BIN")
//   3. PatchRsrcFile("Resources/Fonts/CJK16.ttf", PatchCJK(16))
//   4. PatchRsrcFile("Resources/Fonts/CJK11.ttf", PatchCJK(11))
//   5. StampHash — no-op on this build (no CFW Info placeholder), but
//      exercised regardless.
func TestAssembleFull2_0_4Golden(t *testing.T) {
	stockPath := os.Getenv(envStockMSE)
	ososPath := os.Getenv(envFullPatchedOs)
	extraPath := os.Getenv(envFullCfwExtra)
	goldenPath := os.Getenv(envFullGoldenMSE)
	if stockPath == "" || ososPath == "" || extraPath == "" || goldenPath == "" {
		t.Skipf("set %s, %s, %s, %s to run the full/2.0.4 oracle "+
			"(Apple-/bluewheel-derived; not in repo)",
			envStockMSE, envFullPatchedOs, envFullCfwExtra, envFullGoldenMSE)
	}
	stock := mustRead(t, stockPath)
	osos := mustRead(t, ososPath)
	extra := mustRead(t, extraPath)
	golden := mustRead(t, goldenPath)
	expectSHA(t, "stock MSE", stock, helpMSESHA)
	expectSHA(t, "patched osos", osos, helpFullOsosSHA)
	expectSHA(t, "CFW_EXTRA.BIN", extra, helpFullExtraSHA)
	expectSHA(t, "golden MSE", golden, helpFullGoldenSHA)

	mse, err := Assemble(stock, osos)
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
	digest, replaced, err := StampHash(mse)
	if err != nil {
		t.Fatalf("StampHash: %v", err)
	}
	if replaced != 0 {
		t.Logf("StampHash replaced %d placeholder(s); digest %s", replaced, digest)
	}

	if len(mse) != len(golden) {
		t.Fatalf("result length = %d, golden = %d", len(mse), len(golden))
	}
	if !bytes.Equal(mse, golden) {
		// Narrow the failure window to the first diff — a 93 MB hex
		// diff would help no one.
		at := -1
		for i := range mse {
			if mse[i] != golden[i] {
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
			"got sha256 = %s", at, mse[lo:hi], golden[lo:hi],
			hex.EncodeToString(gsum[:]))
	}
}

// ppemStr avoids pulling in strconv just for the two ppems we use.
func ppemStr(p int) string {
	switch p {
	case 11:
		return "11"
	case 16:
		return "16"
	}
	return "?"
}
