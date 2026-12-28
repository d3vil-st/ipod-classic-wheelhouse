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
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"slices"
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
//   - the bundle must match its golden (again, if pinned): schema v2's
//     bundle_sha512_256, the SHA-512/256 before its stamp; v1's
//     firmware_mse_sha256, the stamped bundle's SHA-256. A mismatch fails
//     closed.
func BuildBundle(lr *LoadedRecipe, stockOsos, stockMSE []byte) ([]byte, error) {
	return BuildBundleDonor(lr, stockOsos, stockMSE, nil)
}

// BuildBundleDonor is BuildBundle for a recipe that needs donor pieces
// of another firmware (lr.DonorSlices); BuildBundle passes none.
func BuildBundleDonor(lr *LoadedRecipe, stockOsos, stockMSE []byte, donor DonorBytes) ([]byte, error) {
	return BuildBundleStock(lr, NewStock(stockOsos, stockMSE), donor)
}

// Stock is Apple's osos and MSE with their sha256, hashed once (NewStock):
// building many recipes on the same firmware (the recipes audit) checks
// each recipe's input pins against these instead of hashing ~105 MB again.
// The bytes are only read.
type Stock struct {
	Osos, MSE       []byte
	ososSHA, mseSHA string
}

// NewStock hashes Apple's osos and MSE once.
func NewStock(osos, mse []byte) *Stock {
	a, b := sha256.Sum256(osos), sha256.Sum256(mse)
	return &Stock{Osos: osos, MSE: mse, ososSHA: hex.EncodeToString(a[:]), mseSHA: hex.EncodeToString(b[:])}
}

// BuildBundleStock is BuildBundleDonor on inputs hashed once (NewStock).
func BuildBundleStock(lr *LoadedRecipe, stock *Stock, donor DonorBytes) ([]byte, error) {
	if lr == nil {
		return nil, fmt.Errorf("BuildBundle: nil recipe")
	}
	if lr.IsPP() {
		return nil, fmt.Errorf("BuildBundle %s/%s: %w", lr.Firmware, lr.Profile, ErrPPRecipe)
	}
	stockOsos, stockMSE := stock.Osos, stock.MSE

	if want := lr.InputsOsosSHA256; want != "" && stock.ososSHA != want {
		return nil, fmt.Errorf("stock osos sha256 = %s; recipe pins %s", stock.ososSHA, want)
	}
	if want := lr.InputsMSESHA256; want != "" && stock.mseSHA != want {
		return nil, fmt.Errorf("stock MSE sha256 = %s; recipe pins %s", stock.mseSHA, want)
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
		if err := patchGlyphs(mse, lr.MSE.CJKGlyphs); err != nil {
			return nil, err
		}
	}

	if lr.Plugins != nil {
		return buildPlugins(lr, mse)
	}

	if lr.BundleHashV2 {
		// Schema v2: one SHA-512/256 pass names the bundle (its stamp) and
		// checks it against the golden; the stamped bundle follows from it.
		var full string
		if lr.MSE.StampHash {
			_, _, h, err := StampBundle(mse)
			if err != nil {
				return nil, fmt.Errorf("StampBundle: %w", err)
			}
			full = h
		} else {
			sum := sha512.Sum512_256(mse)
			full = hex.EncodeToString(sum[:])
		}
		if want := lr.BundleSHA512256; want != "" && full != want {
			return nil, fmt.Errorf("bundle MSE sha512/256 = %s (before its stamp); recipe pins %s",
				full, want)
		}
		return mse, nil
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

// patchGlyphs is the cjk_glyphs op: the signal meter's glyphs into each
// ppem's CJK font.
func patchGlyphs(mse []byte, g *MSECJKGlyphs) error {
	for _, ppem := range g.Ppems {
		path := strings.ReplaceAll(g.FontTemplate, "{ppem}", fmt.Sprintf("%d", ppem))
		pp := ppem
		if err := PatchRsrcFile(mse, path, func(b []byte) ([]byte, error) {
			return PatchCJK(b, pp)
		}); err != nil {
			return fmt.Errorf("PatchRsrcFile %s: %w", path, err)
		}
	}
	return nil
}

// buildPlugins finishes a base's bundle: the base is checked against the
// recipe's golden (bluewheel records the base with no plugin in it), then
// the selected plugins' files go into the rsrc volume (each checked by its
// sha256 when the recipe loaded, and read back here), the glyphs their
// plugins need into the CJK fonts, and the stamp over the result, as
// bluewheel's build.py base --plugins builds it.
func buildPlugins(lr *LoadedRecipe, mse []byte) ([]byte, error) {
	if !lr.BundleHashV2 {
		return nil, fmt.Errorf("a base recipe has schema v2")
	}
	sum := sha512.Sum512_256(mse)
	if got, want := hex.EncodeToString(sum[:]), lr.BundleSHA512256; want != "" && got != want {
		return nil, fmt.Errorf("base bundle sha512/256 = %s (before its plugins); recipe pins %s", got, want)
	}
	selected := lr.Selected
	if selected == nil {
		var err error
		if selected, err = lr.Plugins.Select(nil); err != nil {
			return nil, err
		}
	}
	glyphs, err := lr.Plugins.applyPlugins(mse, selected, lr.Off)
	if err != nil {
		return nil, err
	}
	var done []string
	for _, g := range glyphs {
		if key := fmt.Sprint(g.FontTemplate, g.Ppems); !slices.Contains(done, key) {
			done = append(done, key)
			if err := patchGlyphs(mse, g); err != nil {
				return nil, err
			}
		}
	}
	if lr.MSE.StampHash {
		if _, _, _, err := StampBundle(mse); err != nil {
			return nil, fmt.Errorf("StampBundle: %w", err)
		}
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
