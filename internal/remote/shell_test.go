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

func TestFitIsSharp(t *testing.T) {
	// Room for the screen at 1.5x on a display of scale 2: 3 device
	// pixels each, so 1.5 window pixels.
	l := Fit(BodyWidth*480/ScreenWidth+20, 2000, 2, 320, 0)
	if got := l.Scale * ScreenWidth * 2; math.Abs(got-960) > 1e-6 {
		t.Errorf("screen %v device pixels across, want 960", got)
	}
	// Too small for one device pixel each: it shrinks to fit.
	small := Fit(100, 2000, 1, 320, 0)
	if math.Abs(small.Scale-100/BodyWidth) > 1e-9 {
		t.Errorf("small scale %v", small.Scale)
	}
	if x, y := l.ToMM(l.X, l.Y); x != 0 || y != 0 {
		t.Errorf("ToMM(corner) = %v, %v", x, y)
	}
}
