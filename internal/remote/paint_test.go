// SPDX-License-Identifier: GPL-3.0-or-later

package remote

import (
	"image"
	"image/png"
	"os"
	"testing"
	"time"
)

// TestPaint: the body, the screen's picture (pixel for pixel at a whole
// multiple) and the pressed button land where the layout puts them.
// WHEELHOUSE_PAINT_PNG=<file> saves the picture to look at.
func TestPaint(t *testing.T) {
	d := NewDemo()
	c := New(d, DemoIn, DemoOut)
	s, err := NewScreen(c)
	if err != nil {
		t.Fatal(err)
	}
	frame, err := s.Picture()
	if err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rect(0, 0, 440, 760))
	l := Fit(440, 760, 1)
	start := time.Now()
	Paint(img, l, Look{Shell: SilverShell, Background: Colour{1, 1, 1, 1}, Pressed: "menu"})
	painted := time.Since(start)
	PaintScreen(img, l, frame)
	t.Logf("painted in %v, the screen in %v", painted, time.Since(start)-painted)
	if p := os.Getenv("WHEELHOUSE_PAINT_PNG"); p != "" {
		f, _ := os.Create(p)
		png.Encode(f, img)
		f.Close()
	}
	at := func(mx, my float64) [4]uint8 {
		x, y := int(l.X+mx*l.Scale), int(l.Y+my*l.Scale)
		o := img.PixOffset(x, y)
		return [4]uint8(img.Pix[o : o+4])
	}
	if p := at(-0.5, -0.5); p != [4]uint8{255, 255, 255, 255} {
		t.Errorf("outside the body: %v", p)
	}
	if p := at(BodyWidth/2, 4); p[0] < 200 || p[0] > 245 {
		t.Errorf("the body's top: %v", p)
	}
	// The picture's middle pixel, where the screen shows it.
	sx, sy, sw, sh := l.Screen()
	x, y := int(sx+sw/2), int(sy+sh/2)
	fx, fy := int((float64(x)+0.5-sx)/sw*320), int((float64(y)+0.5-sy)/sh*240)
	got := img.Pix[img.PixOffset(x, y):][:3]
	want := frame.Pix[frame.PixOffset(fx, fy):][:3]
	for i := range 3 {
		if d := int(got[i]) - int(want[i]); d > 40 || d < -40 {
			t.Fatalf("screen middle %v, picture %v", got, want)
		}
	}
	// Menu pressed: the ring's top darker than its bottom.
	r := (WheelRadius + CenterRadius) / 2
	if top, bottom := at(WheelX, WheelY-r+3), at(WheelX, WheelY+r-3); top[0] >= bottom[0] {
		t.Errorf("menu pressed: top %v, bottom %v", top, bottom)
	}

	// At a whole multiple, each of the picture's pixels is a block.
	big := image.NewRGBA(image.Rect(0, 0, 640, 480))
	PaintScreen(big, Layout{Scale: 640 / ScreenWidth, X: -ScreenX * 640 / ScreenWidth, Y: -ScreenY * 640 / ScreenWidth}, frame)
	for _, p := range [][2]int{{0, 0}, {101, 57}, {319, 239}} {
		want := frame.Pix[frame.PixOffset(p[0], p[1]):][:3]
		for _, q := range [][2]int{{2 * p[0], 2 * p[1]}, {2*p[0] + 1, 2*p[1] + 1}} {
			if got := big.Pix[big.PixOffset(q[0], q[1]):][:3]; string(got) != string(want) {
				t.Fatalf("pixel %v at %v: %v, want %v", p, q, got, want)
			}
		}
	}
}
