// SPDX-License-Identifier: GPL-3.0-or-later

package remote

import "math"

// The iPod classic's front, in millimetres from its top left corner, for
// front ends that draw the iPod around its screen: the body (61.8 x
// 103.5), the screen (2.5 inches, 4:3) and the click wheel below it.
const (
	BodyWidth, BodyHeight = 61.8, 103.5
	BodyRadius            = 8.5 // the body's corners

	ScreenX, ScreenY          = 5.5, 8.0
	ScreenWidth, ScreenHeight = 50.8, 38.1
	BezelMargin               = 1.6 // the black window around the screen

	WheelX, WheelY = BodyWidth / 2, 75.5
	WheelRadius    = 19.3 // the click wheel's ring, outside
	CenterRadius   = 7.6  // the centre button
)

// WheelStepsPerTurn is the click wheel's steps in one turn.
const WheelStepsPerTurn = 96

// Part is what a point on the iPod's front is.
type Part int

const (
	PartNone   Part = iota // the body, or outside it
	PartScreen             // the screen
	PartCenter             // the centre button
	PartRing               // the click wheel's ring
)

// HitTest says what the point (x, y), in millimetres, is, and for the ring
// its angle (radians, 0 to the right, growing clockwise as y grows down).
func HitTest(x, y float64) (Part, float64) {
	dx, dy := x-WheelX, y-WheelY
	switch r := math.Hypot(dx, dy); {
	case r <= CenterRadius:
		return PartCenter, 0
	case r <= WheelRadius:
		return PartRing, math.Atan2(dy, dx)
	}
	if x >= ScreenX && x < ScreenX+ScreenWidth && y >= ScreenY && y < ScreenY+ScreenHeight {
		return PartScreen, 0
	}
	return PartNone, 0
}

// RingButton is the button under an angle of the ring (HitTest's): Menu at
// the top, Next on the right, Play/Pause at the bottom, Previous on the left.
func RingButton(angle float64) string {
	switch a := math.Mod(angle+2*math.Pi, 2*math.Pi); {
	case a >= math.Pi/4 && a < 3*math.Pi/4:
		return "play"
	case a >= 3*math.Pi/4 && a < 5*math.Pi/4:
		return "previous"
	case a >= 5*math.Pi/4 && a < 7*math.Pi/4:
		return "menu"
	}
	return "next"
}

// Turned is the angle from `from` to `to` the short way round (radians,
// positive clockwise): a finger's move on the ring between two readings.
func Turned(from, to float64) float64 {
	d := math.Mod(to-from, 2*math.Pi)
	switch {
	case d > math.Pi:
		d -= 2 * math.Pi
	case d < -math.Pi:
		d += 2 * math.Pi
	}
	return d
}

// Layout is where the iPod's front goes in an area (a widget's): Scale is
// pixels per millimetre and (X, Y) the body's top left corner.
type Layout struct {
	Scale, X, Y float64
}

// Fit lays the front out as large as it fits in w x h, centred, margin
// millimetres kept around it.
func Fit(w, h, margin float64) Layout {
	s := math.Min(w/(BodyWidth+2*margin), h/(BodyHeight+2*margin))
	return Layout{Scale: s, X: (w - BodyWidth*s) / 2, Y: (h - BodyHeight*s) / 2}
}

// ScreenBlocks is how a screen columns pixels across, drawn `width` device
// pixels wide, scales sharp ("sharp bilinear", as emulators scale): blown up
// by k, each pixel a k x k block, then filtered down to the width, linearly
// unless the blocks fit it exactly. Nearest-neighbour alone draws some of
// the pixels one device pixel wider than others at any size between two
// multiples: a ladder on edges and text.
func ScreenBlocks(width float64, columns int) (k int, exact bool) {
	k = max(1, int(math.Ceil(width/float64(columns)-0.01)))
	return k, math.Abs(width-float64(k*columns)) < 0.5
}

// ToMM is a pixel point of the area in millimetres of the front.
func (l Layout) ToMM(x, y float64) (float64, float64) {
	return (x - l.X) / l.Scale, (y - l.Y) / l.Scale
}
