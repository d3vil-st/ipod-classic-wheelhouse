// SPDX-License-Identifier: GPL-3.0-or-later

package remote

import (
	"math"
	"testing"
)

func TestHitTest(t *testing.T) {
	for _, c := range []struct {
		x, y float64
		part Part
		btn  string
	}{
		{WheelX, WheelY, PartCenter, ""},
		{WheelX, WheelY - 15, PartRing, "menu"},
		{WheelX + 15, WheelY, PartRing, "next"},
		{WheelX, WheelY + 15, PartRing, "play"},
		{WheelX - 15, WheelY, PartRing, "previous"},
		{ScreenX + 1, ScreenY + 1, PartScreen, ""},
		{1, 1, PartNone, ""},
	} {
		part, angle := HitTest(c.x, c.y)
		if part != c.part || (part == PartRing && RingButton(angle) != c.btn) {
			t.Errorf("HitTest(%v, %v) = %v, %v (%s)", c.x, c.y, part, angle, RingButton(angle))
		}
	}
}

func TestTurned(t *testing.T) {
	// Clockwise across the left (angle π to -π): a small positive move.
	if d := Turned(math.Pi-0.1, -math.Pi+0.1); math.Abs(d-0.2) > 1e-9 {
		t.Errorf("across π: %v", d)
	}
	if d := Turned(0.3, 0.1); math.Abs(d+0.2) > 1e-9 {
		t.Errorf("anticlockwise: %v", d)
	}
}

func TestFitAndBlocks(t *testing.T) {
	l := Fit(BodyWidth*10, BodyHeight*20, 0)
	if l.Scale != 10 || l.X != 0 || l.Y != (BodyHeight*20-BodyHeight*10)/2 {
		t.Errorf("Fit = %+v", l)
	}
	if x, y := l.ToMM(l.X, l.Y); x != 0 || y != 0 {
		t.Errorf("ToMM(corner) = %v, %v", x, y)
	}
	for _, c := range []struct {
		width float64
		k     int
		exact bool
	}{{320, 1, true}, {400, 2, false}, {640, 2, true}, {200, 1, false}, {960.2, 3, true}} {
		if k, exact := ScreenBlocks(c.width, 320); k != c.k || exact != c.exact {
			t.Errorf("ScreenBlocks(%v) = %d, %v; want %d, %v", c.width, k, exact, c.k, c.exact)
		}
	}
}
