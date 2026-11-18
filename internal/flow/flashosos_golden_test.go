// SPDX-License-Identifier: GPL-3.0-or-later

package flow

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"testing"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/bundle"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
)

// TestFlashOSOSHostInputsGolden covers the host-only half of
// `wheelhouse flash-osos` — the stock inputs from the IPSW + plaintext
// osos caches, then the recipe build — without opening any USB device.
// Env-gated: needs the pins, a populated cache and a recipe dir.
func TestFlashOSOSHostInputsGolden(t *testing.T) {
	pins := os.Getenv("WHEELHOUSE_TEST_FIRMWARE_JSON")
	recipe := os.Getenv("WHEELHOUSE_TEST_RECIPE_FULL_204")
	want := os.Getenv("WHEELHOUSE_TEST_GOLDEN_FULL_204_SHA")
	if pins == "" || recipe == "" || want == "" {
		t.Skip("set WHEELHOUSE_TEST_FIRMWARE_JSON, WHEELHOUSE_TEST_RECIPE_FULL_204, WHEELHOUSE_TEST_GOLDEN_FULL_204_SHA")
	}
	t.Setenv("WHEELHOUSE_FIRMWARE_JSON", pins)

	in, err := device.LoadCachedFirmware("2.0.4", nil)
	if err != nil {
		t.Fatalf("LoadCachedFirmware: %v", err)
	}
	mse, osos := in.MSE, in.Osos
	out, err := bundle.BuildFromRecipeDir(recipe, osos, mse)
	if err != nil {
		t.Fatalf("BuildFromRecipeDir: %v", err)
	}
	sum := sha256.Sum256(out)
	if got := hex.EncodeToString(sum[:]); got != want {
		t.Fatalf("bundle sha256 %s, want %s", got, want)
	}
}
