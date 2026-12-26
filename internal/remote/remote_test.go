// SPDX-License-Identifier: GPL-3.0-or-later

package remote

import (
	"encoding/binary"
	"errors"
	"image/color"
	"testing"
	"time"
)

// fakePlugin answers the remote plugin's requests (src/features/remote.c)
// from a frame and its layers' planes. staleReads: how many LAYER reads
// answer STALE before the iPod settles; each one moves the state on.
type fakePlugin struct {
	columns, rows uint32
	state         uint32
	frame         Frame
	planes        [][][]byte
	staleReads    int
	inputs        [][2]uint32
	pending       [][]byte // what the next BulkIns return
	badTag        bool
}

func (f *fakePlugin) BulkOut(ep uint8, data []byte, _ time.Duration) (int, error) {
	if ep != 0x04 || len(data) != 16 || string(data[:4]) != "BWRQ" {
		return 0, errors.New("fake: bad request")
	}
	what, tag := binary.LittleEndian.Uint16(data[4:]), binary.LittleEndian.Uint16(data[6:])
	a, b := binary.LittleEndian.Uint32(data[8:]), binary.LittleEndian.Uint32(data[12:])
	status, payload := uint32(statusOK), []byte(nil)
	switch what {
	case whatInfo:
		payload = make([]byte, 32)
		for i, v := range []uint32{1, f.columns, f.rows, f.state, 1234} {
			binary.LittleEndian.PutUint32(payload[4*i:], v)
		}
	case whatFrame:
		payload = make([]byte, 16+36*len(f.frame.Layers))
		binary.LittleEndian.PutUint32(payload, f.state)
		binary.LittleEndian.PutUint32(payload[4:], f.frame.Background)
		binary.LittleEndian.PutUint32(payload[8:], uint32(len(f.frame.Layers)))
		for i, l := range f.frame.Layers {
			p := payload[16+36*i:]
			p[0], p[1], p[2], p[3] = l.Kind, l.Format, l.Blend, l.Alpha
			for at, v := range map[int]uint16{4: uint16(l.X), 6: uint16(l.Y), 8: l.Columns, 10: l.Rows,
				12: l.Stride, 14: l.Skip, 20: l.Left, 22: l.Top, 24: l.Right, 26: l.Bottom, 28: l.ChromaStride} {
				binary.LittleEndian.PutUint16(p[at:], v)
			}
			binary.LittleEndian.PutUint32(p[16:], l.Bytes)
			binary.LittleEndian.PutUint32(p[32:], l.ChromaBytes)
		}
	case whatLayer:
		index, plane := int(a&0xff), int(a>>8)
		switch {
		case b != f.state:
			status = statusStale
		case f.staleReads > 0:
			f.staleReads--
			f.state++
			status = statusStale
		case index >= len(f.planes) || plane >= len(f.planes[index]):
			status = statusBad
		default:
			payload = f.planes[index][plane]
		}
	case whatInput:
		f.inputs = append(f.inputs, [2]uint32{a, b})
	default:
		status = statusUnknown
	}
	if f.badTag {
		tag++
	}
	head := make([]byte, 16)
	copy(head, "BWRP")
	binary.LittleEndian.PutUint16(head[4:], what)
	binary.LittleEndian.PutUint16(head[6:], tag)
	binary.LittleEndian.PutUint32(head[8:], status)
	binary.LittleEndian.PutUint32(head[12:], uint32(len(payload)))
	f.pending = append(f.pending, head)
	if len(payload) > 0 {
		f.pending = append(f.pending, payload)
	}
	return len(data), nil
}

func (f *fakePlugin) BulkIn(ep uint8, length int, _ time.Duration) ([]byte, error) {
	if ep != 0x81 || len(f.pending) == 0 {
		return nil, errors.New("fake: nothing to read")
	}
	out := f.pending[0]
	f.pending = f.pending[1:]
	if len(out) > length {
		out = out[:length]
	}
	return out, nil
}

func newFake() *fakePlugin {
	// A 4x2 screen: a grey background, an opaque RGB565 layer in the left
	// half (red, green) and a half-transparent ARGB pixel at (3, 1).
	rgb565 := make([]byte, 2*2*2)
	binary.LittleEndian.PutUint16(rgb565[0:], 0xF800) // red
	binary.LittleEndian.PutUint16(rgb565[2:], 0x07E0) // green
	binary.LittleEndian.PutUint16(rgb565[4:], 0x001F) // blue
	binary.LittleEndian.PutUint16(rgb565[6:], 0xFFFF) // white
	argb := []byte{0, 0, 255, 128}                    // blue 0, green 0, red 255, alpha 128
	return &fakePlugin{
		columns: 4, rows: 2, state: 7,
		frame: Frame{Background: 0x404040, Layers: []Layer{
			{Kind: KindPixels, Format: 3, Blend: 1, Columns: 2, Rows: 2, Stride: 4, Bytes: 8},
			{Kind: KindPixels, Format: 7, Blend: 5, X: 3, Y: 1, Columns: 1, Rows: 1, Stride: 4, Bytes: 4},
		}},
		planes: [][][]byte{{rgb565}, {argb}},
	}
}

func at(t *testing.T, s *Screen, x, y int) color.RGBA {
	t.Helper()
	img, err := s.Picture()
	if err != nil {
		t.Fatal(err)
	}
	return img.RGBAAt(x, y)
}

func TestPicture(t *testing.T) {
	f := newFake()
	s, err := NewScreen(New(f, 0x81, 0x04))
	if err != nil || s.Columns != 4 || s.Rows != 2 {
		t.Fatalf("NewScreen: %+v, %v", s, err)
	}
	img, err := s.Picture()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		x, y int
		want color.RGBA
	}{
		{0, 0, color.RGBA{255, 0, 0, 255}},
		{1, 0, color.RGBA{0, 255, 0, 255}},
		{0, 1, color.RGBA{0, 0, 255, 255}},
		{1, 1, color.RGBA{255, 255, 255, 255}},
		{2, 0, color.RGBA{0x40, 0x40, 0x40, 255}},                       // the background
		{3, 1, color.RGBA{(255*128 + 64*127 + 127) / 255, 32, 32, 255}}, // red at alpha 128 over grey
	} {
		if got := img.RGBAAt(c.x, c.y); got != c.want {
			t.Errorf("(%d, %d) = %v, want %v", c.x, c.y, got, c.want)
		}
	}
	if fresh, err := s.Fresh(); err != nil || fresh {
		t.Errorf("Fresh right after the picture: %v, %v", fresh, err)
	}
	f.state++
	if fresh, _ := s.Fresh(); !fresh {
		t.Error("a new frame is not fresh")
	}
}

func TestPictureRetriesAStaleFrame(t *testing.T) {
	f := newFake()
	f.staleReads = 2 // two frames change under the reading; the third is whole
	s, _ := NewScreen(New(f, 0x81, 0x04))
	if got := at(t, s, 0, 0); got != (color.RGBA{255, 0, 0, 255}) {
		t.Fatalf("after two stale reads: %v", got)
	}
	f.staleReads = 100 // never settles: the last whole picture again
	binary.LittleEndian.PutUint16(f.planes[0][0], 0x001F)
	if got := at(t, s, 0, 0); got != (color.RGBA{255, 0, 0, 255}) {
		t.Fatalf("never settled: %v, want the last whole picture", got)
	}
	if fresh, _ := s.Fresh(); !fresh {
		t.Error("a picture that is not whole counts as fresh")
	}
}

func TestBlankBeforeAnyPicture(t *testing.T) {
	f := newFake()
	f.staleReads = 100
	s, _ := NewScreen(New(f, 0x81, 0x04))
	if got := at(t, s, 0, 0); got != (color.RGBA{0, 0, 0, 255}) {
		t.Fatalf("blank: %v", got)
	}
}

func TestGlobalAlphaAndClipping(t *testing.T) {
	// RGB888 white at blend 9, alpha 64, over black, placed half off the
	// screen's left edge.
	l := Layer{Kind: KindPixels, Format: 6, Blend: 9, Alpha: 64, X: -1, Columns: 2, Rows: 1, Stride: 8}
	img := Compose(2, 1, Frame{Layers: []Layer{l}}, [][][]byte{{{255, 255, 255, 0, 255, 255, 255, 0}}})
	want := uint8((255*64 + 127) / 255)
	if got := img.RGBAAt(0, 0); got != (color.RGBA{want, want, want, 255}) {
		t.Errorf("(0, 0) = %v", got)
	}
	if got := img.RGBAAt(1, 0); got != (color.RGBA{0, 0, 0, 255}) {
		t.Errorf("(1, 0) = %v, want the background", got)
	}
}

func TestVideoLayer(t *testing.T) {
	// A 4x2 luma plane: the left half black (16), the right white (235),
	// grey chroma; its right half (2..4) scaled to 4x2 at (0, 0).
	l := Layer{Kind: KindVideo, Blend: 1, Columns: 4, Rows: 2, Stride: 4, Left: 2, Top: 0, Right: 4,
		Bottom: 2, ChromaStride: 2}
	luma := []byte{16, 16, 235, 235, 16, 16, 235, 235}
	chroma := []byte{128, 128}
	img := Compose(4, 2, Frame{Layers: []Layer{l}}, [][][]byte{{luma, chroma, chroma}})
	for x := range 4 {
		if got := img.RGBAAt(x, 1); got != (color.RGBA{255, 255, 255, 255}) {
			t.Errorf("(%d, 1) = %v, want white", x, got)
		}
	}
	if r, g, b := yuv(16, 128, 128); r != 0 || g != 0 || b != 0 {
		t.Errorf("black: %d %d %d", r, g, b)
	}
}

func TestInputAndWheel(t *testing.T) {
	f := newFake()
	c := New(f, 0x81, 0x04)
	if err := c.Input(InputPress, int32(Buttons["select"])); err != nil {
		t.Fatal(err)
	}
	if err := c.Wheel(-70); err != nil {
		t.Fatal(err)
	}
	want := [][2]uint32{{InputPress, 0x6F}, {InputWheel, uint32(0xffffffe0)}, {InputWheel, uint32(0xffffffe0)},
		{InputWheel, uint32(0xfffffffa)}}
	if len(f.inputs) != len(want) {
		t.Fatalf("inputs %v", f.inputs)
	}
	for i := range want {
		if f.inputs[i] != want[i] {
			t.Errorf("input %d = %#x, want %#x", i, f.inputs[i], want[i])
		}
	}
}

func TestOutOfStep(t *testing.T) {
	f := newFake()
	f.badTag = true
	if _, err := New(f, 0x81, 0x04).Info(); !errors.Is(err, ErrOutOfStep) {
		t.Fatalf("Info with another tag: %v", err)
	}
}

func TestDemo(t *testing.T) {
	d := NewDemo()
	c := New(d, DemoIn, DemoOut)
	s, err := NewScreen(c)
	if err != nil || s.Columns != 320 || s.Rows != 240 {
		t.Fatalf("NewScreen: %v", err)
	}
	blue := color.RGBA{(9 - 1) &^ 7, (0xA4 - 3*60/26) &^ 3, (0xE1 - 3*13/26) &^ 7, 255}
	expand := func(c color.RGBA) color.RGBA { // the 5-6-5 round trip
		return color.RGBA{c.R | c.R>>5, c.G | c.G>>6, c.B | c.B>>5, 255}
	}
	if got := at(t, s, 300, 22+3); got != expand(blue) {
		t.Fatalf("row 0 = %v, want the highlight %v", got, expand(blue))
	}
	if err := c.Wheel(2 * WheelStep); err != nil {
		t.Fatal(err)
	}
	if fresh, _ := s.Fresh(); !fresh {
		t.Fatal("the wheel moved nothing")
	}
	if got := at(t, s, 300, 22+2*27+3); got != expand(blue) {
		t.Fatalf("row 2 after the wheel = %v", got)
	}
}
