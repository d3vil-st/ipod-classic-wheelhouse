// SPDX-License-Identifier: GPL-3.0-or-later

// Package bundle applies a bluewheel-emitted recipe to the user's own
// decrypted OSOS + stock MSE, producing the patched firmware bundle to
// flash. The recipe is a list of ops with expected input hashes (see
// recipe.go); the assembler drops aupd, adds
// CFW_EXTRA.BIN into rsrc, patches the CJK fonts if the build asks for
// it, and stamps the bundle hash — all on wheelhouse's own Go port of
// bluewheel/toolkit/{image,bundle,glyphs,stamp}.py.
package bundle

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

// BuildFromRecipeDir is a one-shot entry: load a recipe dir off disk,
// apply it, return the flashable MSE.
func BuildFromRecipeDir(recipeDir string, stockOsos, stockMSE []byte) ([]byte, error) {
	lr, err := LoadRecipeDir(recipeDir)
	if err != nil {
		return nil, err
	}
	return BuildBundle(lr, stockOsos, stockMSE)
}

// BuildBundle is the real deal: given a loaded recipe and the user's own
// stock bytes, it runs PatchOSOS + the MSE-level ops and returns the
// flashable firmware bundle. Every check that keeps us from writing an
// untested image lives here:
//
//   - stock osos / stock MSE sha256 must match the pins in recipe.inputs
//     (unless the recipe pins them empty — e.g. for a development build).
//   - PatchOSOS enforces the dead-zone-zero assert and each hook's
//     stock-before snippet.
//   - the final MSE sha256 must match recipe.goldens.firmware_mse_sha256
//     (again, if pinned); mismatch fails closed.
func BuildBundle(lr *LoadedRecipe, stockOsos, stockMSE []byte) ([]byte, error) {
	return BuildBundleDonor(lr, stockOsos, stockMSE, nil)
}

// BuildBundleDonor is BuildBundle for a recipe that needs donor pieces
// of another firmware (lr.DonorSlices); BuildBundle passes none.
func BuildBundleDonor(lr *LoadedRecipe, stockOsos, stockMSE []byte, donor DonorBytes) ([]byte, error) {
	if lr == nil {
		return nil, fmt.Errorf("BuildBundle: nil recipe")
	}
	if lr.IsPP() {
		return nil, fmt.Errorf("BuildBundle %s/%s: %w", lr.Firmware, lr.Profile, ErrPPRecipe)
	}

	if err := checkSHA("stock osos", stockOsos, lr.InputsOsosSHA256); err != nil {
		return nil, err
	}
	if err := checkSHA("stock MSE", stockMSE, lr.InputsMSESHA256); err != nil {
		return nil, err
	}

	patchedOsos, err := PatchOSOSDonor(stockOsos, lr.Recipe, donor)
	if err != nil {
		return nil, fmt.Errorf("PatchOSOS: %w", err)
	}
	if err := checkSHA("patched osos", patchedOsos, lr.PatchedOsosSHA256); err != nil {
		return nil, err
	}

	mse, err := Assemble(stockMSE, patchedOsos)
	if err != nil {
		return nil, fmt.Errorf("Assemble: %w", err)
	}

	// Drop list is advisory today — Assemble already drops `aupd` by
	// design (that's how bluewheel assembles). We still check the recipe
	// isn't asking for something we don't support.
	for _, name := range lr.MSE.Drop {
		if name != "aupd" {
			return nil, fmt.Errorf("MSE recipe asks to drop %q; only \"aupd\" is supported", name)
		}
	}
	if lr.MSE.OsosFormat != 0 && lr.MSE.OsosFormat != 4 {
		return nil, fmt.Errorf("MSE recipe asks for osos_format=%d; only 4 is supported",
			lr.MSE.OsosFormat)
	}

	if lr.MSE.RsrcAdd != nil {
		if err := AddRsrcFile(mse, lr.MSE.RsrcAdd.Name, lr.MSE.RsrcAdd.Blob); err != nil {
			return nil, fmt.Errorf("AddRsrcFile %s: %w", lr.MSE.RsrcAdd.Name, err)
		}
	}

	if lr.MSE.CJKGlyphs != nil {
		for _, ppem := range lr.MSE.CJKGlyphs.Ppems {
			path := strings.ReplaceAll(lr.MSE.CJKGlyphs.FontTemplate, "{ppem}",
				fmt.Sprintf("%d", ppem))
			pp := ppem
			if err := PatchRsrcFile(mse, path, func(b []byte) ([]byte, error) {
				return PatchCJK(b, pp)
			}); err != nil {
				return nil, fmt.Errorf("PatchRsrcFile %s: %w", path, err)
			}
		}
	}

	if lr.MSE.StampHash {
		if _, _, err := StampHash(mse); err != nil {
			return nil, fmt.Errorf("StampHash: %w", err)
		}
	}

	if err := checkSHA("bundle MSE", mse, lr.FirmwareMseSHA256); err != nil {
		return nil, err
	}
	return mse, nil
}

// checkSHA returns nil if want is empty (no pin) or data's sha256 matches
// want, and a descriptive error otherwise.
func checkSHA(label string, data []byte, want string) error {
	if want == "" {
		return nil
	}
	sum := sha256.Sum256(data)
	got := hex.EncodeToString(sum[:])
	if got != want {
		return fmt.Errorf("%s sha256 = %s; recipe pins %s", label, got, want)
	}
	return nil
}
