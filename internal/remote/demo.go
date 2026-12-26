// SPDX-License-Identifier: GPL-3.0-or-later

package remote

import (
	"encoding/binary"
	"errors"
	"image"
	_ "image/png" // DemoScreen's
	"os"
	"sync"
	"time"
)

// Demo is a pretend iPod for the GUIs' demo mode: the remote plugin's side
// of the protocol over a 320x240 screen of one RGB565 layer, a list of
// rows whose highlight the wheel, Previous and Next move, Select colours
// and Menu sends back to the top. Its endpoints are DemoIn and DemoOut.
type Demo struct {
	mu       sync.Mutex
	state    uint32
	row      int
	steps    int // the wheel's steps since the last row
	selected map[int]bool
	pending  [][]byte
	screen   []byte // a picture in place of the list (DemoScreen)
}

// DemoScreen names the environment variable with a PNG for the demo to show
// in place of its list: a screen grab of an iPod (320x240, or a multiple,
// as in docs/screenshots), for the homepage's pictures of the apps, which
// are taken where there is no iPod.
const DemoScreen = "WHEELHOUSE_GUI_DEMO_SCREEN"

// The demo's endpoints.
const (
	DemoIn  = 0x81
	DemoOut = 0x04
)

const (
	demoColumns, demoRows = 320, 240
	demoListRows          = 8
)

// NewDemo is a Demo at the top of its list.
func NewDemo() *Demo {
	return &Demo{state: 1, selected: map[int]bool{}, screen: demoPicture(os.Getenv(DemoScreen))}
}

// demoPicture reads a PNG as the demo's layer; nil without one that fits.
func demoPicture(path string) []byte {
	if path == "" {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		return nil
	}
	b := img.Bounds()
	scale := b.Dx() / demoColumns
	if scale == 0 || b.Dx() != demoColumns*scale || b.Dy() != demoRows*scale {
		return nil
	}
	px := make([]byte, 0, demoColumns*demoRows*2)
	for y := range demoRows {
		for x := range demoColumns {
			r, g, bl, _ := img.At(b.Min.X+x*scale, b.Min.Y+y*scale).RGBA() // 16 bits each
			px = binary.LittleEndian.AppendUint16(px, uint16(r>>11<<11|g>>10<<5|bl>>11))
		}
	}
	return px
}

func (d *Demo) move(rows int) {
	d.row = max(0, min(demoListRows-1, d.row+rows))
	d.state++
}

// demoHighlight is the iPod's own highlight (screenKind), at y of a row.
func demoHighlight(y int) uint16 {
	r, g, b := 9-y/3, 0xA4-y*60/26, 0xE1-y*13/26
	return uint16(r>>3)<<11 | uint16(g>>2)<<5 | uint16(b>>3)
}

// picture draws the screen: a title bar, the rows, the highlighted one blue.
func (d *Demo) picture() []byte {
	if d.screen != nil {
		return d.screen
	}
	px := make([]byte, demoColumns*demoRows*2)
	rgb := func(r, g, b uint8) uint16 { return uint16(r>>3)<<11 | uint16(g>>2)<<5 | uint16(b>>3) }
	put := func(x, y int, c uint16) { binary.LittleEndian.PutUint16(px[2*(y*demoColumns+x):], c) }
	for y := range demoRows {
		for x := range demoColumns {
			c := rgb(255, 255, 255)
			switch row := (y - 22) / 27; {
			case y < 22:
				c = rgb(200, 205, 215) // the title bar
				if x > 140 && x < 180 && y > 8 && y < 14 {
					c = rgb(60, 60, 70)
				}
			case row < demoListRows && row == d.row:
				c = demoHighlight((y - 22) % 27)
			case row < demoListRows && y%27 == 21:
				c = rgb(225, 225, 230) // between rows
			}
			if row := (y - 22) / 27; y >= 22 && row < demoListRows && x > 12 && x < 12+20*(3+row%4) &&
				(y-22)%27 > 9 && (y-22)%27 < 16 {
				c = rgb(30, 30, 30) // a row's "text"
				if row == d.row {
					c = rgb(255, 255, 255)
				}
				if d.selected[row] {
					c = rgb(230, 90, 40)
				}
			}
			put(x, y, c)
		}
	}
	return px
}

func (d *Demo) BulkOut(endpoint uint8, data []byte, _ time.Duration) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if endpoint != DemoOut || len(data) != 16 || string(data[:4]) != requestMagic {
		return 0, errors.New("demo: not a request")
	}
	what, tag := binary.LittleEndian.Uint16(data[4:]), binary.LittleEndian.Uint16(data[6:])
	a, b := binary.LittleEndian.Uint32(data[8:]), binary.LittleEndian.Uint32(data[12:])
	status, payload := uint32(statusOK), []byte(nil)
	switch what {
	case whatInfo:
		payload = make([]byte, 32)
		for i, v := range []uint32{1, demoColumns, demoRows, d.state, uint32(time.Now().UnixMicro())} {
			binary.LittleEndian.PutUint32(payload[4*i:], v)
		}
	case whatFrame:
		payload = make([]byte, 16+layerBytes)
		binary.LittleEndian.PutUint32(payload, d.state)
		binary.LittleEndian.PutUint32(payload[8:], 1)
		l := payload[16:]
		l[0], l[1], l[2] = KindPixels, 3, 1
		binary.LittleEndian.PutUint16(l[8:], demoColumns)
		binary.LittleEndian.PutUint16(l[10:], demoRows)
		binary.LittleEndian.PutUint16(l[12:], demoColumns*2)
		binary.LittleEndian.PutUint32(l[16:], demoColumns*demoRows*2)
	case whatLayer:
		if b != d.state {
			status = statusStale
		} else {
			payload = d.picture()
		}
	case whatInput:
		switch a {
		case InputPress, InputDown:
			switch b {
			case Buttons["next"], keyListDown:
				d.move(1)
			case Buttons["previous"], keyListUp:
				d.move(-1)
			case Buttons["menu"]:
				d.move(-demoListRows)
			case Buttons["select"]:
				d.selected[d.row] = !d.selected[d.row]
				d.state++
			}
		case InputWheel:
			d.steps += int(int32(b))
			if rows := d.steps / WheelStep; rows != 0 {
				d.steps -= rows * WheelStep
				d.move(rows)
			}
		}
	default:
		status = statusUnknown
	}
	head := make([]byte, 16)
	copy(head, replyMagic)
	binary.LittleEndian.PutUint16(head[4:], what)
	binary.LittleEndian.PutUint16(head[6:], tag)
	binary.LittleEndian.PutUint32(head[8:], status)
	binary.LittleEndian.PutUint32(head[12:], uint32(len(payload)))
	d.pending = append(d.pending, head)
	if len(payload) > 0 {
		d.pending = append(d.pending, payload)
	}
	return len(data), nil
}

func (d *Demo) BulkIn(endpoint uint8, length int, _ time.Duration) ([]byte, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if endpoint != DemoIn || len(d.pending) == 0 {
		return nil, errors.New("demo: nothing to read")
	}
	out := d.pending[0]
	d.pending = d.pending[1:]
	if len(out) > length {
		out = out[:length]
	}
	return out, nil
}

// Close does nothing; it is there for the GUIs' device interface.
func (d *Demo) Close() error { return nil }
