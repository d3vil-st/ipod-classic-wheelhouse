// SPDX-License-Identifier: GPL-3.0-or-later

package bundle

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"testing"
)

// Test env vars — Apple-derived or bluewheel-derived inputs, so they
// never ship in-tree. Same convention as freeboot/tools/onb_patch/run_test.sh.
const (
	envStockMSE   = "WHEELHOUSE_TEST_STOCK_MSE_204"
	envPatchedOs  = "WHEELHOUSE_TEST_PATCHED_OSOS_ALBUMYEAR_204"
	envGoldenMSE  = "WHEELHOUSE_TEST_GOLDEN_ALBUMYEAR_204"
	helpMSESHA    = "0b36bdb4b93685a4cb24153201a96f44124d9f50eb7c6239e203d3e917405942"
	helpOsosSHA   = "cce7f921c20874623a5cab46e125feffaec10014347170c4ad1d8cb61bd58de3"
	helpGoldenSHA = "69ce4084cb01801d68da55d6140b51fe529fffb9fb99b1331596793bfe884d95"
)

// TestAssembleAlbumyear2_0_4Golden proves Assemble() is byte-identical
// with bluewheel/toolkit/bundle.py:assemble() on a real albumyear/2.0.4
// build — the first and riskiest piece of wheelhouse's OSOS applier.
//
// Oracle produced by:
//
//	cd <bluewheel checkout>
//	python3 build.py albumyear --fw 2.0.4 --inputs inputs/2.0.4
//	# -> build/2.0.4/albumyear/{osos.bin, firmware-albumyear.mse}
//
// Skips cleanly if the three inputs aren't on this host, because they
// are reconstructed from the user's own device and Apple servers (the
// "no Apple bytes in tree" rule).
func TestAssembleAlbumyear2_0_4Golden(t *testing.T) {
	stockPath := os.Getenv(envStockMSE)
	ososPath := os.Getenv(envPatchedOs)
	goldenPath := os.Getenv(envGoldenMSE)
	if stockPath == "" || ososPath == "" || goldenPath == "" {
		t.Skipf("set %s, %s, %s to run the golden test "+
			"(Apple-/bluewheel-derived; not in repo)",
			envStockMSE, envPatchedOs, envGoldenMSE)
	}
	stock := mustRead(t, stockPath)
	osos := mustRead(t, ososPath)
	golden := mustRead(t, goldenPath)
	expectSHA(t, "stock MSE", stock, helpMSESHA)
	expectSHA(t, "patched osos", osos, helpOsosSHA)
	expectSHA(t, "golden MSE", golden, helpGoldenSHA)

	got, err := Assemble(stock, osos)
	if err != nil {
		t.Fatalf("Assemble: %v", err)
	}
	if len(got) != len(golden) {
		t.Fatalf("Assemble length = %d, golden length = %d", len(got), len(golden))
	}
	if !bytes.Equal(got, golden) {
		// Narrow down for a useful failure: first diff and a short
		// span around it, because 93 MB of hex would help no one.
		diff := -1
		for i := range got {
			if got[i] != golden[i] {
				diff = i
				break
			}
		}
		lo := diff - 16
		if lo < 0 {
			lo = 0
		}
		hi := diff + 16
		if hi > len(got) {
			hi = len(got)
		}
		t.Fatalf("Assemble != golden; first diff at %#x\n got: %x\ngold: %x",
			diff, got[lo:hi], golden[lo:hi])
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return b
}

// expectSHA guards against a stale input accidentally paired with the
// test env vars: the oracle only means something against its pinned
// bytes.
func expectSHA(t *testing.T, label string, data []byte, want string) {
	t.Helper()
	got := sha256.Sum256(data)
	if hex.EncodeToString(got[:]) != want {
		t.Fatalf("%s sha256 = %x; want %s (input does not match the "+
			"pinned test oracle)",
			label, got, want)
	}
}
