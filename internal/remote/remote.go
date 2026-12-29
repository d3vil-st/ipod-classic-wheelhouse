// SPDX-License-Identifier: GPL-3.0-or-later

// Package remote is the computer's side of bluewheel's remote plugin
// (src/features/remote.c; bluewheel's remote.py is the reference client):
// the iPod's screen and buttons over a USB interface of its own (vendor class
// 0xff, 'B', 'W'), in the Screen Sharing mode of the iPod's Settings > USB
// Mode, where the iPod is a USB device of its own with no disk (05ac:1362).
//
// A request is 16 bytes out, its answer 16 bytes in and then, in a
// transfer of its own, the bytes the answer announces. INFO says the
// screen's size and a state number that changes with every new frame;
// FRAME lists the display engine's layers; LAYER reads one layer's bytes
// (stale when the iPod has shown another frame since); INPUT presses the
// buttons and turns the wheel. The computer blends the layers itself
// (Compose).
package remote

import (
	"encoding/binary"
	"errors"
	"fmt"
	"time"
)

// The interface's USB class, subclass and protocol.
const (
	InterfaceClass    = 0xff
	InterfaceSubclass = 'B'
	InterfaceProtocol = 'W'
)

// Requests and answers.
const (
	whatInfo  = 1
	whatFrame = 2
	whatLayer = 3
	whatInput = 4

	statusOK      = 0
	statusUnknown = 1
	statusBad     = 2
	statusStale   = 3

	requestMagic = "BWRQ"
	replyMagic   = "BWRP"
)

// Input kinds (INPUT's a).
const (
	InputPress = 0 // a key pressed and released
	InputDown  = 1
	InputUp    = 2
	InputWheel = 3 // the click wheel turned by b of its steps (signed, 96 a turn)
)

// Buttons are the iPod's buttons by name, as their key codes.
var Buttons = map[string]uint32{"menu": 0x6E, "play": 0x10, "previous": 0x59, "next": 0x5A, "select": 0x6F}

// WheelStep is the wheel's steps that move a list by one row.
const WheelStep = 4

// Layer kinds.
const (
	KindPixels = 1
	KindVideo  = 2
)

// Transport is the interface's two bulk endpoints (device.RemoteDevice).
type Transport interface {
	BulkOut(endpoint uint8, data []byte, timeout time.Duration) (int, error)
	BulkIn(endpoint uint8, length int, timeout time.Duration) ([]byte, error)
}

// Client talks to the plugin over a Transport.
type Client struct {
	t       Transport
	in, out uint8
	tag     uint16
	Timeout time.Duration // each transfer's (default 2 s)
}

// Video reports whether the iPod is one with video (firmware 1.3): the
// remote plugin has other endpoints there than on an iPod classic (0x82 in
// and 0x01 out; 0x81 and 0x04), the disk's of each (bluewheel's README).
func (c *Client) Video() bool { return c.in == 0x82 }

// New is a Client on t's endpoints in and out.
func New(t Transport, in, out uint8) *Client {
	return &Client{t: t, in: in, out: out, Timeout: 2 * time.Second}
}

// ErrStale: the iPod showed another frame since the FRAME a LAYER names.
var ErrStale = errors.New("remote: the iPod has shown another frame")

// ErrOutOfStep: an answer that is not the request's (another client, or a
// transfer lost).
var ErrOutOfStep = errors.New("remote: an answer out of step")

func (c *Client) ask(what uint16, a, b uint32) ([]byte, error) {
	c.tag++
	req := make([]byte, 16)
	copy(req, requestMagic)
	binary.LittleEndian.PutUint16(req[4:], what)
	binary.LittleEndian.PutUint16(req[6:], c.tag)
	binary.LittleEndian.PutUint32(req[8:], a)
	binary.LittleEndian.PutUint32(req[12:], b)
	if n, err := c.t.BulkOut(c.out, req, c.Timeout); err != nil {
		return nil, err
	} else if n != len(req) {
		return nil, fmt.Errorf("remote: request %d: %d of 16 bytes sent", what, n)
	}
	head, err := c.t.BulkIn(c.in, 16, c.Timeout)
	if err != nil {
		return nil, err
	}
	if len(head) != 16 || string(head[:4]) != replyMagic ||
		binary.LittleEndian.Uint16(head[4:]) != what || binary.LittleEndian.Uint16(head[6:]) != c.tag {
		return nil, fmt.Errorf("%w (%x)", ErrOutOfStep, head)
	}
	status, length := binary.LittleEndian.Uint32(head[8:]), binary.LittleEndian.Uint32(head[12:])
	var data []byte
	if length > 0 {
		if data, err = c.t.BulkIn(c.in, int(length), c.Timeout); err != nil {
			return nil, err
		}
		if len(data) != int(length) {
			return nil, fmt.Errorf("remote: %d of %d bytes", len(data), length)
		}
	}
	switch status {
	case statusOK:
		return data, nil
	case statusStale:
		return nil, ErrStale
	case statusUnknown:
		return nil, fmt.Errorf("remote: request %d (%#x, %#x): unknown request", what, a, b)
	case statusBad:
		return nil, fmt.Errorf("remote: request %d (%#x, %#x): bad argument", what, a, b)
	}
	return nil, fmt.Errorf("remote: request %d (%#x, %#x): status %d", what, a, b, status)
}

// Info is what the iPod says about itself.
type Info struct {
	Version       uint32 // the protocol's
	Columns, Rows uint32 // the screen's size
	State         uint32 // changes whenever the iPod shows a new frame
	Usec          uint32 // the iPod's clock
}

// Info asks INFO.
func (c *Client) Info() (Info, error) {
	data, err := c.ask(whatInfo, 0, 0)
	if err != nil {
		return Info{}, err
	}
	if len(data) < 20 {
		return Info{}, fmt.Errorf("remote: INFO is %d bytes", len(data))
	}
	u := func(i int) uint32 { return binary.LittleEndian.Uint32(data[4*i:]) }
	return Info{Version: u(0), Columns: u(1), Rows: u(2), State: u(3), Usec: u(4)}, nil
}

// Layer is one of the display engine's layers, as the plugin describes it.
// Pixels: Bytes hold Rows rows of Stride bytes, the first pixel Skip bytes
// in, Columns pixels of Format (3: 16 bits, 5-6-5; 6: 32 bits; 7: 32 bits
// with alpha). Video: plane 0 is luma (rows of Stride), planes 1 and 2 the
// blue and red chroma (half the size each way, rows of ChromaStride); the
// part Left..Right, Top..Bottom of them is scaled to Columns x Rows.
type Layer struct {
	Kind, Format             uint8
	Blend                    uint8 // 1: as it is; 5: by each pixel's alpha; 9: by Alpha
	Alpha                    uint8
	X, Y                     int16 // where on the screen
	Columns, Rows            uint16
	Stride, Skip             uint16
	Bytes                    uint32
	Left, Top, Right, Bottom uint16
	ChromaStride             uint16
	ChromaBytes              uint32
}

// Planes is how many planes LAYER reads of the layer.
func (l Layer) Planes() int {
	if l.Kind == KindVideo {
		return 3
	}
	return 1
}

// Frame is what is on the screen: its state, the colour under every layer
// (0xRRGGBB) and the layers, lowest first.
type Frame struct {
	State      uint32
	Background uint32
	Layers     []Layer
}

const layerBytes = 36

// Frame asks FRAME.
func (c *Client) Frame() (Frame, error) {
	data, err := c.ask(whatFrame, 0, 0)
	if err != nil {
		return Frame{}, err
	}
	return parseFrame(data)
}

func parseFrame(data []byte) (Frame, error) {
	if len(data) < 16 {
		return Frame{}, fmt.Errorf("remote: FRAME is %d bytes", len(data))
	}
	f := Frame{State: binary.LittleEndian.Uint32(data), Background: binary.LittleEndian.Uint32(data[4:])}
	count := int(binary.LittleEndian.Uint32(data[8:]))
	if count > 16 || len(data) < 16+count*layerBytes {
		return Frame{}, fmt.Errorf("remote: FRAME of %d layers is %d bytes", count, len(data))
	}
	for i := range count {
		b := data[16+i*layerBytes:]
		u16 := func(at int) uint16 { return binary.LittleEndian.Uint16(b[at:]) }
		f.Layers = append(f.Layers, Layer{
			Kind: b[0], Format: b[1], Blend: b[2], Alpha: b[3],
			X: int16(u16(4)), Y: int16(u16(6)),
			Columns: u16(8), Rows: u16(10), Stride: u16(12), Skip: u16(14),
			Bytes: binary.LittleEndian.Uint32(b[16:]),
			Left:  u16(20), Top: u16(22), Right: u16(24), Bottom: u16(26),
			ChromaStride: u16(28),
			ChromaBytes:  binary.LittleEndian.Uint32(b[32:]),
		})
	}
	return f, nil
}

// LayerData asks LAYER: plane `plane` of the layer at `index` in the FRAME
// of `state`; ErrStale when the iPod has shown another frame since.
func (c *Client) LayerData(index, plane int, state uint32) ([]byte, error) {
	return c.ask(whatLayer, uint32(index)|uint32(plane)<<8, state)
}

// Input asks INPUT: kind (InputPress, InputDown, InputUp, InputWheel) and
// its value (a key code, or the wheel's steps).
func (c *Client) Input(kind uint32, value int32) error {
	_, err := c.ask(whatInput, kind, uint32(value))
	return err
}

// Wheel turns the click wheel by steps (96 a turn; WheelStep a row), in
// turns of at most 32 as the plugin takes them.
func (c *Client) Wheel(steps int) error {
	for steps != 0 {
		part := max(-32, min(32, steps))
		if err := c.Input(InputWheel, int32(part)); err != nil {
			return err
		}
		steps -= part
	}
	return nil
}
