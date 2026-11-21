// SPDX-License-Identifier: GPL-3.0-or-later

package flow

import "testing"

// TestDiskPatchGate: freeboot's Disk Mode patch rides along on 1.1.2 sets
// with lba48 (its 2.0.4 pieces are the recipe's own, so donors() asks for
// nothing more), and not on 2.0.4.
func TestDiskPatchGate(t *testing.T) {
	src112 := newRecipeSource("", "1.1.2", "full")
	lr, err := src112.load()
	if err != nil {
		t.Skipf("no embedded 1.1.2 full recipe: %v", err)
	}
	dp, err := src112.diskPatch(lr)
	if err != nil || dp == nil {
		t.Fatalf("1.1.2 full: disk patch %v, %v; want it", dp, err)
	}
	_, recipeSlices, _ := lr.Donor()
	ranges, err := src112.donors()
	if err != nil || len(ranges) != len(recipeSlices) {
		t.Fatalf("1.1.2 full: %d donor ranges (%v), recipe has %d", len(ranges), err, len(recipeSlices))
	}
	donor := make([][]byte, len(ranges))
	for i, s := range recipeSlices {
		donor[i] = make([]byte, s.Size) // not the pinned bytes: the blob must refuse them
	}
	if _, err := src112.diskBlob(donor); err == nil {
		t.Fatal("disk blob built from donor pieces that miss their pins")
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
