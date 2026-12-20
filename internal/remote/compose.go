// SPDX-License-Identifier: GPL-3.0-or-later

package remote

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
)

// Compose blends a frame's layers, lowest first, over its background into a
// columns x rows picture, as remote.py's renderer (SDL's) does: blend 1
// copies the layer as it is; any other blends by each pixel's alpha, times
// the layer's Alpha for blend 9. A video layer's part Left..Right,
// Top..Bottom is scaled to its place by the nearest pixel, its colours
// BT.601's. planes[i] are layer i's planes (Layer.Planes of them).
func Compose(columns, rows int, f Frame, planes [][][]byte) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, columns, rows))
	bg := color.RGBA{uint8(f.Background >> 16), uint8(f.Background >> 8), uint8(f.Background), 255}
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = bg.R, bg.G, bg.B, 255
	}
	for i, l := range f.Layers {
		if i >= len(planes) || len(planes[i]) < l.Planes() {
			continue
		}
		mod := uint32(255)
		if l.Blend == 9 {
			mod = uint32(l.Alpha)
		}
		put := func(x, y int, r, g, b, a uint8) {
			if x < 0 || y < 0 || x >= columns || y >= rows {
				return
			}
			p := img.Pix[y*img.Stride+4*x:]
			if l.Blend == 1 {
				p[0], p[1], p[2] = r, g, b
				return
			}
			alpha := uint32(a) * mod / 255
			mix := func(src, dst uint8) uint8 {
				return uint8((uint32(src)*alpha + uint32(dst)*(255-alpha) + 127) / 255)
			}
			p[0], p[1], p[2] = mix(r, p[0]), mix(g, p[1]), mix(b, p[2])
		}
		switch l.Kind {
		case KindPixels:
			drawPixels(l, planes[i][0], put)
		case KindVideo:
			drawVideo(l, planes[i], put)
		}
	}
	return img
}

// expand5 and expand6 widen a 5- or 6-bit channel to 8 bits, the top bits
// repeated below (as SDL does).
func expand5(v uint16) uint8 { return uint8(v<<3 | v>>2) }
func expand6(v uint16) uint8 { return uint8(v<<2 | v>>4) }

func drawPixels(l Layer, data []byte, put func(x, y int, r, g, b, a uint8)) {
	bpp := map[uint8]int{3: 2, 6: 4, 7: 4}[l.Format]
	if bpp == 0 {
		return // a format remote.py doesn't draw either
	}
	for row := range int(l.Rows) {
		for col := range int(l.Columns) {
			at := int(l.Skip) + row*int(l.Stride) + col*bpp
			if at+bpp > len(data) {
				return
			}
			x, y := int(l.X)+col, int(l.Y)+row
			switch l.Format {
			case 3:
				v := binary.LittleEndian.Uint16(data[at:])
				put(x, y, expand5(v>>11), expand6(v>>5&63), expand5(v&31), 255)
			case 6: // blue, green, red, unused
				put(x, y, data[at+2], data[at+1], data[at], 255)
			case 7: // blue, green, red, alpha
				put(x, y, data[at+2], data[at+1], data[at], data[at+3])
			}
		}
	}
}

func clamp(v int32) uint8 {
	return uint8(max(0, min(255, v)))
}

// yuv is BT.601's limited-range YCbCr to RGB, in fixed point.
func yuv(y, u, v uint8) (r, g, b uint8) {
	c, d, e := (int32(y)-16)*298, int32(u)-128, int32(v)-128
	return clamp((c + 409*e + 128) >> 8), clamp((c - 100*d - 208*e + 128) >> 8), clamp((c + 516*d + 128) >> 8)
}

func drawVideo(l Layer, planes [][]byte, put func(x, y int, r, g, b, a uint8)) {
	sw, sh := int(l.Right)-int(l.Left), int(l.Bottom)-int(l.Top)
	if sw <= 0 || sh <= 0 || l.Columns == 0 || l.Rows == 0 {
		return
	}
	luma, cb, cr := planes[0], planes[1], planes[2]
	for dy := range int(l.Rows) {
		sy := int(l.Top) + dy*sh/int(l.Rows)
		for dx := range int(l.Columns) {
			sx := int(l.Left) + dx*sw/int(l.Columns)
			at, chroma := sy*int(l.Stride)+sx, sy/2*int(l.ChromaStride)+sx/2
			if at >= len(luma) || chroma >= len(cb) || chroma >= len(cr) {
				continue
			}
			r, g, b := yuv(luma[at], cb[chroma], cr[chroma])
			put(int(l.X)+dx, int(l.Y)+dy, r, g, b, 255)
		}
	}
}

// Screen reads the iPod's pictures whole: Picture is the picture on the
// screen now, Fresh whether the iPod has shown a new one since.
type Screen struct {
	c             *Client
	Columns, Rows int
	state         uint32
	whole         bool // the last picture is the frame of `state`
	last          *image.RGBA
}

// tries is how often Picture reads a frame the iPod keeps changing under
// it before it gives the last whole one again.
const tries = 4

// NewScreen asks the iPod its screen's size.
func NewScreen(c *Client) (*Screen, error) {
	info, err := c.Info()
	if err != nil {
		return nil, err
	}
	if info.Columns == 0 || info.Rows == 0 || info.Columns > 4096 || info.Rows > 4096 {
		return nil, fmt.Errorf("remote: a screen of %dx%d", info.Columns, info.Rows)
	}
	return &Screen{c: c, Columns: int(info.Columns), Rows: int(info.Rows)}, nil
}

// Fresh reports whether the iPod shows a frame other than the last
// picture's (or the last picture was not whole).
func (s *Screen) Fresh() (bool, error) {
	info, err := s.c.Info()
	if err != nil {
		return false, err
	}
	return !s.whole || info.State != s.state, nil
}

// Picture is the picture on the screen now: the layers of one frame, read
// between two equal states. If the iPod keeps showing new frames under the
// reading, the last whole picture comes again (a blank one before any).
func (s *Screen) Picture() (*image.RGBA, error) {
	for range tries {
		f, err := s.c.Frame()
		if err != nil {
			return nil, err
		}
		planes, stale := make([][][]byte, len(f.Layers)), false
		for i, l := range f.Layers {
			for p := range l.Planes() {
				data, err := s.c.LayerData(i, p, f.State)
				if errors.Is(err, ErrStale) {
					stale = true
					break
				}
				if err != nil {
					return nil, err
				}
				planes[i] = append(planes[i], data)
			}
			if stale {
				break
			}
		}
		if stale {
			continue
		}
		info, err := s.c.Info()
		if err != nil {
			return nil, err
		}
		if info.State == f.State {
			s.last, s.state, s.whole = Compose(s.Columns, s.Rows, f, planes), f.State, true
			return s.last, nil
		}
	}
	s.whole = false    // not what is shown: look again at the next chance
	if s.last == nil { // black, as remote.py shows it
		return Compose(s.Columns, s.Rows, Frame{}, nil), nil
	}
	return s.last, nil
}
