// SPDX-License-Identifier: GPL-3.0-or-later

package remote

import (
	"image"
	"image/color"
	"image/draw"
	"slices"
	"testing"
	"time"
)

func TestWheelQueue(t *testing.T) {
	now := time.Unix(1000, 0)
	var q wheelQueue
	drain := func(d time.Duration) (got []int32) {
		for end := now.Add(d); now.Before(end); now = now.Add(WheelPace) {
			if input, v, ok := q.next(now); ok {
				if (input == InputWheel) != (q.on == kindOther) {
					t.Fatalf("input %d on screen kind %d", input, q.on)
				}
				got = append(got, v)
			}
		}
		return got
	}
	check := func(what string, want ...int32) {
		t.Helper()
		if got := drain(2 * time.Second); !slices.Equal(got, want) {
			t.Fatalf("%s: %v, want %v", what, got, want)
		}
	}

	// The wheel itself: a first turn, then a row each, at the UI's pace.
	q.add(3*WheelStep, false)
	if got := drain(turnPace - WheelPace); len(got) != 1 {
		t.Fatalf("%d turns within one reading of the wheel", len(got))
	}
	check("the rest", 4, 4)
	q.add(-WheelStep, false)
	check("the other way", -6)
	q.add(100*WheelStep, false)
	if got := drain(5 * time.Second); len(got) != turnsKept {
		t.Fatalf("a long turn went on for %d rows", len(got))
	}

	// A list: a key for each row, none dropped; a drag's steps add up. One
	// picture without the highlight doesn't end it.
	q.see(kindList, now)
	q.see(kindOther, now.Add(listGone/2))
	if q.on != kindList {
		t.Fatal("a half-drawn picture ended the list")
	}
	for range 3 {
		q.add(1, false)
		check("part of a row")
	}
	q.add(1, false)
	check("the row", keyListDown)
	q.add(30*WheelStep, false)
	if got := drain(time.Second); len(got) != 30 {
		t.Fatalf("30 rows: %d keys", len(got))
	}
	q.add(-5*WheelStep, true)
	q.add(WheelStep, true)
	check("turned back", keyListDown)

	// Now Playing: clockwise is louder, and so is the Up key.
	q.see(kindVolume, now)
	if q.on != kindVolume {
		t.Fatal("the list stayed on Now Playing")
	}
	q.add(WheelStep, false)
	check("clockwise", keyVolumeUp)
	q.add(-WheelStep, true)
	check("the Up key", keyVolumeUp)
	q.add(WheelStep, true)
	check("the Down key", keyVolumeDown)
}

// An iPod with video takes the list's keys on every screen; only the Up and
// Down keys turn round on Now Playing.
func TestWheelQueueVideo(t *testing.T) {
	now := time.Unix(1000, 0)
	q := wheelQueue{video: true}
	send := func(steps int, keys bool) (got []int32) {
		q.add(steps, keys)
		for range 10 {
			now = now.Add(WheelPace)
			if input, v, ok := q.next(now); ok {
				if input != InputPress {
					t.Fatalf("input %d", input)
				}
				got = append(got, v)
			}
		}
		return got
	}
	for _, c := range []struct {
		on   kind
		keys bool
		want int32
	}{{kindOther, false, keyListDown}, {kindList, false, keyListDown}, {kindList, true, keyListDown},
		{kindVolume, false, keyListDown}, {kindVolume, true, keyListUp}} {
		q.on = c.on
		if got := send(2*WheelStep, c.keys); !slices.Equal(got, []int32{c.want, c.want}) {
			t.Errorf("screen %d, keys %v: %#x, want %#x twice", c.on, c.keys, got, c.want)
		}
	}
}

func TestVideoScreenKind(t *testing.T) {
	screen := func(bars ...image.Rectangle) *image.RGBA {
		img := image.NewRGBA(image.Rect(0, 0, 320, 240))
		draw.Draw(img, img.Rect, image.White, image.Point{}, draw.Src)
		for _, r := range bars {
			draw.Draw(img, r, image.NewUniform(color.RGBA{0x5A, 0x9A, 0xEF, 255}), image.Point{}, draw.Src)
		}
		return img
	}
	for _, c := range []struct {
		name string
		img  *image.RGBA
		want kind
	}{
		{"the thin line of a waveform not learned", screen(image.Rect(20, 192, 310, 194)), kindVolume},
		{"the volume bar, the times gone", screen(image.Rect(10, 188, 288, 206)), kindVolume},
		{"the times below the bar", screen(image.Rect(20, 192, 310, 194), image.Rect(20, 206, 52, 218), image.Rect(262, 206, 310, 218)), kindVolume},
		{"a list on the row there", screen(image.Rect(0, 192, 314, 216)), kindList},
		{"the search's letters", screen(image.Rect(0, 168, 320, 240)), kindList},
		{"an empty page", screen(), kindList},
		{"no picture", nil, kindList},
	} {
		if got := videoScreenKind(c.img); got != c.want {
			t.Errorf("%s: kind %d, want %d", c.name, got, c.want)
		}
	}
}

// The screens as the iPod draws them, reduced to what screenKind reads.
func TestScreenKind(t *testing.T) {
	blank := func() *image.RGBA {
		img := image.NewRGBA(image.Rect(0, 0, 320, 240))
		draw.Draw(img, img.Rect, image.White, image.Point{}, draw.Src)
		return img
	}
	fill := func(img *image.RGBA, r image.Rectangle, c color.RGBA) {
		draw.Draw(img, r, image.NewUniform(c), image.Point{}, draw.Src)
	}
	list := blank()
	for y := range 24 { // the highlight's gradient
		fill(list, image.Rect(0, 69+y, 160, 70+y), color.RGBA{uint8(9 - y/3), uint8(0xA4 - y*60/23), uint8(0xE1 - y*13/23), 255})
	}
	playing := blank()
	fill(playing, image.Rect(58, 207, 270, 221), color.RGBA{0xE6, 0xE6, 0xE6, 255})
	fill(playing, image.Rect(58, 207, 270, 208), color.RGBA{0xDB, 0xDB, 0xDB, 255})
	fill(playing, image.Rect(58, 220, 270, 221), color.RGBA{0xBA, 0xBA, 0xBA, 255})
	cover := blank() // Cover Flow with a blue cover at the edge
	for x := range 60 {
		fill(cover, image.Rect(x, 40, x+1, 160), color.RGBA{5, uint8(0x70 + x/2), 0xD8, 255})
	}
	for _, c := range []struct {
		name string
		img  *image.RGBA
		want kind
	}{{"a list", list, kindList}, {"Now Playing", playing, kindVolume}, {"Cover Flow", cover, kindOther},
		{"nothing", blank(), kindOther}, {"no picture", nil, kindOther}} {
		if got := screenKind(c.img); got != c.want {
			t.Errorf("%s: kind %d, want %d", c.name, got, c.want)
		}
	}
}

func TestScreenDrag(t *testing.T) {
	steps := 0
	send := func(e Event) {
		if e.Button != "" {
			t.Fatalf("a drag on the screen sent a button: %+v", e)
		}
		steps += e.Steps
	}
	var g Gesture
	g.Begin(30, 20, send)
	for i := 1; i <= 40; i++ {
		g.Move(30, 20+3*ScreenRow*float64(i)/40+0.001, send)
	}
	g.End(send)
	if steps != 3*WheelStep {
		t.Fatalf("three rows down: %d steps, want %d", steps, 3*WheelStep)
	}
}

func TestKeys(t *testing.T) {
	for _, c := range []struct {
		key    Key
		ctrl   bool
		button string
		rows   int
	}{
		{KeyUp, false, "", -1}, {KeyDown, false, "", 1}, {KeyPageDown, false, "", PageRows},
		{KeyLeft, false, "menu", 0}, {KeyEscape, false, "menu", 0},
		{KeyRight, false, "select", 0}, {KeyEnter, false, "select", 0}, {KeySpace, false, "play", 0},
		{KeyLeft, true, "previous", 0}, {KeyRight, true, "next", 0},
	} {
		if b, n := KeyButton(c.key, c.ctrl), KeyRows(c.key); b != c.button || n != c.rows {
			t.Errorf("key %d (ctrl %v): %q, %d rows; want %q, %d", c.key, c.ctrl, b, n, c.button, c.rows)
		}
	}
}
