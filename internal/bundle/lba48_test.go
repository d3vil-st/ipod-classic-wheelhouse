// SPDX-License-Identifier: GPL-3.0-or-later

package bundle

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strings"
	"testing"
)

// donorFrom cuts a recipe's donor slices out of a plaintext donor osos.bin
// (on a dev box; on a user's machine they come from the device decrypt).
func donorFrom(t *testing.T, lr *LoadedRecipe, donorOsos []byte) DonorBytes {
	t.Helper()
	_, slices, op := lr.Donor()
	d := DonorBytes{}
	for _, s := range slices {
		at := op.FileOffset(s)
		d[s.Source] = append([]byte(nil), donorOsos[at:at+int(s.Size)]...)
	}
	return d
}

// TestLBA48Full1_1_2Golden: the 1.1.2 full recipe (bluewheel bakes lba48
// in) applied to the stock 1.1.2 inputs plus 2.0.4 donor slices must give
// bluewheel's patched osos and bundle byte for byte.
func TestLBA48Full1_1_2Golden(t *testing.T) {
	dir := os.Getenv("WHEELHOUSE_TEST_RECIPE_FULL_112")
	ososPath, msePath := os.Getenv("WHEELHOUSE_TEST_STOCK_OSOS_112"), os.Getenv("WHEELHOUSE_TEST_STOCK_MSE_112")
	donorPath := os.Getenv(envStockOsos204)
	if dir == "" || ososPath == "" || msePath == "" || donorPath == "" {
		t.Skipf("set WHEELHOUSE_TEST_RECIPE_FULL_112, WHEELHOUSE_TEST_STOCK_{OSOS,MSE}_112, %s", envStockOsos204)
	}
	lr, err := LoadRecipeDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	fw, slices, _ := lr.Donor()
	if fw != "2.0.4" || len(slices) != 3 {
		t.Fatalf("Donor() = %s, %d slices", fw, len(slices))
	}
	read := func(p string) []byte {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	osos, mse, donorOsos := read(ososPath), read(msePath), read(donorPath)
	donor := donorFrom(t, lr, donorOsos)

	out, err := BuildBundleDonor(lr, osos, mse, donor)
	if err != nil {
		t.Fatalf("BuildBundleDonor: %v", err)
	}
	sum := sha256.Sum256(out)
	if got := hex.EncodeToString(sum[:]); got != lr.FirmwareMseSHA256 {
		t.Fatalf("bundle %s, want %s", got, lr.FirmwareMseSHA256)
	}

	if _, err := BuildBundle(lr, osos, mse); err == nil || !strings.Contains(err.Error(), "not provided") {
		t.Fatalf("no donor: want 'not provided', got %v", err)
	}
	bad := DonorBytes{}
	for k, v := range donor {
		bad[k] = append([]byte(nil), v...)
	}
	bad[slices[0].Source][7] ^= 1
	if _, err := BuildBundleDonor(lr, osos, mse, bad); err == nil || !strings.Contains(err.Error(), "sha256") {
		t.Fatalf("tampered donor: want sha256 error, got %v", err)
	}
}
