// SPDX-License-Identifier: GPL-3.0-or-later

package flow

import "testing"

// TestDiskPatchGate: freeboot's Disk Mode patch rides along on 1.1.2 and
// 2.0.1 sets with lba48 (its 2.0.4 pieces are the recipe's own, so donors()
// asks for nothing more), and not on 2.0.4.
func TestDiskPatchGate(t *testing.T) {
	for _, fw := range []string{"1.1.2", "2.0.1"} {
		src := newRecipeSource("", fw, "full")
		lr, err := src.load()
		if err != nil {
			t.Skipf("no embedded %s full recipe: %v", fw, err)
		}
		dp, err := src.diskPatch(lr)
		if err != nil || dp == nil || dp.ONB != fw {
			t.Fatalf("%s full: disk patch %v, %v; want it", fw, dp, err)
		}
		_, recipeSlices, _ := lr.Donor()
		ranges, err := src.donors()
		if err != nil || len(ranges) != len(recipeSlices) {
			t.Fatalf("%s full: %d donor ranges (%v), recipe has %d", fw, len(ranges), err, len(recipeSlices))
		}
		donor := make([][]byte, len(ranges))
		for i, s := range recipeSlices {
			donor[i] = make([]byte, s.Size) // not the pinned bytes: the blob must refuse them
		}
		if _, err := src.diskBlob(donor); err == nil {
			t.Fatal(fw + ": disk blob built from donor pieces that miss their pins")
		}
	}

	src204 := newRecipeSource("", "2.0.4", "full")
	lr204, err := src204.load()
	if err != nil {
		t.Skipf("no embedded 2.0.4 full recipe: %v", err)
	}
	if dp, err := src204.diskPatch(lr204); dp != nil || err != nil {
		t.Fatalf("2.0.4: disk patch %v, %v; want none", dp, err)
	}
	if blob, err := src204.diskBlob(nil); blob != nil || err != nil {
		t.Fatalf("2.0.4: disk blob %d bytes, %v; want none", len(blob), err)
	}
}
