// SPDX-License-Identifier: GPL-3.0-or-later

package bundle

import "testing"

// Pinned encodings — each one cross-checked against bluewheel's Python:
//
//	from toolkit.image import arm_bl
//	arm_bl(address, target, condition, link)
//
// The four kinds image.py emits are covered: forward BL, backward BL, a
// conditional CALL (NE = 0x1) and a plain B.
func TestArmBL(t *testing.T) {
	cases := []struct {
		name                string
		address, target     uint32
		condition           uint32
		link                bool
		want                uint32
	}{
		{"forward_bl_al", 0x08000100, 0x08001000, 0xE, true, 0xEB0003BE},
		{"backward_bl_al", 0x08001000, 0x08000100, 0xE, true, 0xEBFFFC3E},
		{"call_cond_ne", 0x08000100, 0x08000200, 0x1, true, 0x1B00003E},
		{"branch_al", 0x08000100, 0x08000200, 0xE, false, 0xEA00003E},
		{"self_minus_8_bl", 0x08001000, 0x08000FF8, 0xE, true, 0xEBFFFFFC},
		// Range extremes (not boundary-exact, just safely inside).
		{"max_forward_bl", 0x08000000, 0x08000000 + (1<<25) - 4, 0xE, true, 0xEB7FFFFD},
	}
	for _, c := range cases {
		got, err := ArmBL(c.address, c.target, c.condition, c.link)
		if err != nil {
			t.Errorf("%s: unexpected error: %v", c.name, err)
			continue
		}
		if got != c.want {
			t.Errorf("%s: ArmBL(%#x -> %#x, cond=%#x, link=%v) = %#010x; want %#010x",
				c.name, c.address, c.target, c.condition, c.link, got, c.want)
		}
	}
}

func TestArmBLRejectsOutOfRangeAndMisaligned(t *testing.T) {
	bad := []struct {
		name            string
		address, target uint32
	}{
		{"unaligned_address", 0x08000002, 0x08001000},
		{"unaligned_target", 0x08000000, 0x08001002},
		{"too_far_forward", 0x08000000, 0x0A000100},
		{"too_far_backward", 0x0A000100, 0x08000000},
	}
	for _, c := range bad {
		if _, err := ArmBL(c.address, c.target, 0xE, true); err == nil {
			t.Errorf("%s: expected error, got nil", c.name)
		}
	}
}
