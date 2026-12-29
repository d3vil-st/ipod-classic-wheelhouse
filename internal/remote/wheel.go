// SPDX-License-Identifier: GPL-3.0-or-later

package remote

import (
	"image"
	"image/color"
	"time"
)

// How a turn of the wheel reaches the iPod, as measured on an iPod classic
// in Screen Sharing (firmware 1.1.2):
//
//   - A list moves one row for each turn it is sent, however large, and its
//     UI reads the wheel some nine times a second: turns sent faster count
//     as one. Its up and down keys move one row each and none are lost,
//     however fast. So on a screen with a highlighted row, rows are keys.
//   - Now Playing ignores the wheel as sent over USB, but takes the volume
//     keys (those of accessories) and shows its volume bar.
//   - Anything else (Cover Flow, a slider, a text) follows the wheel only:
//     turns, at the pace the UI reads them. After a pause or in the other
//     direction the first needs more than a row's steps to count.
//
// Which it is, the picture says (screenKind).
//
// On an iPod with video (firmware 1.3, measured on a 5.5G) the up and down
// keys do on every screen what the wheel does: rows, the letters of a
// search, the volume, seeking. The wheel as sent over USB does less there,
// so all is keys, and the picture only says whether the Up key is louder
// (videoScreenKind).
const (
	keyListUp     = 0x57
	keyListDown   = 0x58
	keyVolumeUp   = 0x18
	keyVolumeDown = 0x19

	turnPace  = 110 * time.Millisecond // between two turns of the wheel
	turnPause = 400 * time.Millisecond // a pause: the next turn is a first one
	turnLead  = 6                      // a first turn's steps
	listGone  = 250 * time.Millisecond // without a highlight this long, a list is gone
	turnsKept = 10                     // rows waiting for the wheel: more would go on after the hand stops
)

// kind is what a screen takes for the wheel.
type kind int

const (
	kindOther  kind = iota // the wheel itself
	kindList               // up and down keys
	kindVolume             // volume keys: Now Playing
)

// screenKind reads a picture of the iPod's screen.
func screenKind(img *image.RGBA) kind {
	if img == nil || img.Rect.Dx() != 320 || img.Rect.Dy() != 240 {
		return kindOther
	}
	// A list's highlighted row: the highlight's gradient, from #09A4E1 down
	// to #0068D4, in a column clear of the rows' text: at the left edge, or
	// beside a cover.
	for _, x := range []int{1, 56, 290, 310} {
		var from, last int // the green where the run began, and above
		for y := 20; y < 240; y++ {
			c := img.RGBAAt(x, y)
			g := int(c.G)
			b := 0xD4 + (g-0x68)*13/60
			switch {
			case c.R > 0x10 || g < 0x64 || g > 0xA8 || int(c.B)-b > 6 || b-int(c.B) > 6:
				from = 0
			case from == 0 || g > last:
				from = g
			case from-g >= 0x28:
				return kindList
			}
			last = g
		}
	}
	// Now Playing's bar (the position, or the volume): its two edges near
	// the right end, grey, or blue where it is filled.
	near := func(c color.RGBA, r, g, b int) bool {
		d := func(x uint8, y int) bool { return int(x)-y < 12 && y-int(x) < 12 }
		return d(c.R, r) && d(c.G, g) && d(c.B, b)
	}
	top, bottom := img.RGBAAt(262, 207), img.RGBAAt(262, 220)
	if (near(top, 0xDB, 0xDB, 0xDB) && near(bottom, 0xBA, 0xBA, 0xBA)) ||
		(near(top, 0x64, 0x83, 0xF0) && near(bottom, 0x4E, 0x8F, 0xCE)) {
		return kindVolume
	}
	return kindOther
}

// videoScreenKind is screenKind for an iPod with video: Now Playing, with
// its volume bar, position or waveform, or anything else, taken as a list.
// Now Playing's bar crosses the screen on row 193, white rows above it and,
// between the two times, below it.
func videoScreenKind(img *image.RGBA) kind {
	if img == nil || img.Rect.Dx() != 320 || img.Rect.Dy() != 240 {
		return kindList
	}
	white := func(x, y int) bool {
		c := img.RGBAAt(x, y)
		return min(c.R, c.G, c.B) >= 250
	}
	for x := 24; x < 280; x++ {
		if white(x, 193) || !white(x, 170) || !white(x, 236) || (x >= 90 && x < 230 && !white(x, 212)) {
			return kindList
		}
	}
	return kindVolume
}

// wheelQueue turns the steps a window takes into what the iPod gets.
type wheelQueue struct {
	video bool      // an iPod with video: keys on every screen
	on    kind      // the screen shown
	list  time.Time // when a picture last showed a list (see)
	steps int       // not sent yet
	last  int       // the last turn's direction (-1, 1; 0: none yet)
	at    time.Time // and when
}

// see takes the kind of a new picture. Pictures taken while the iPod draws
// (its main menu's preview moves all the time) can lack the highlight, so a
// list is left only when none has shown one for listGone.
func (q *wheelQueue) see(k kind, now time.Time) {
	if k == kindList {
		q.list = now
	} else if q.on == kindList && now.Sub(q.list) < listGone {
		return
	}
	q.on = k
}

// add takes steps (positive clockwise: down a list, louder). keys: from the
// Up and Down keys, where up is louder. Steps back drop the ones still
// waiting: the wheel follows the hand, not its past.
func (q *wheelQueue) add(steps int, keys bool) {
	if keys && q.on == kindVolume {
		steps = -steps
	}
	if steps*q.steps < 0 {
		q.steps = 0
	}
	q.steps += steps
	if keep := turnsKept * WheelStep; q.on != kindList {
		q.steps = max(-keep, min(keep, q.steps))
	}
}

// next is the input to send now: a row's (InputPress of a key, or
// InputWheel), or ok false.
func (q *wheelQueue) next(now time.Time) (input uint32, value int32, ok bool) {
	dir := 1
	if q.steps < 0 {
		dir = -1
	}
	if q.steps*dir < WheelStep {
		return 0, 0, false
	}
	pick := func(down, up int32) int32 {
		if dir > 0 {
			return down
		}
		return up
	}
	switch {
	case q.video || q.on == kindList:
		q.steps -= dir * WheelStep
		return InputPress, pick(keyListDown, keyListUp), true
	case q.on == kindVolume:
		q.steps -= dir * WheelStep
		return InputPress, pick(keyVolumeUp, keyVolumeDown), true
	}
	since := now.Sub(q.at)
	if since < turnPace {
		return 0, 0, false
	}
	turn := WheelStep
	if dir != q.last || since > turnPause {
		turn = turnLead
	}
	q.steps -= dir * WheelStep
	q.last, q.at = dir, now
	return InputWheel, int32(dir * turn), true
}
