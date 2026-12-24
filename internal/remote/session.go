// SPDX-License-Identifier: GPL-3.0-or-later

package remote

import (
	"image"
	"math"
	"time"
)

// A screen window's link to the iPod, shared by the front ends (the GTK and
// Win32 windows, and `wheelhouse remote serve` for the macOS app): it opens
// the iPod's interface (again after the iPod goes away), reads a picture
// whenever the iPod shows a new frame, and sends the buttons and the wheel
// the window takes.

// Event is a button down or up, or the click wheel turned by steps.
type Event struct {
	Button string // a Buttons name
	Down   bool
	Steps  int
}

// Device is the interface a session talks to: the iPod's
// (device.RemoteDevice) or the demo's.
type Device interface {
	Transport
	Close() error
}

const (
	// TouchpadPixelsPerStep: a touchpad's smooth scroll, in pixels, for each
	// of the click wheel's steps (4 a row: 16 pixels move a list by a row).
	TouchpadPixelsPerStep = 4.0
	// RingClickTurn: a press on the ring that turns less than this (radians)
	// is a click of the button under it, not a turn of the wheel.
	RingClickTurn = 0.12
	// WheelPace: the click wheel's turns go to the iPod at most this often,
	// as remote.py sends them (turns the iPod's UI has not read yet count as
	// one), each of at most 32 steps.
	WheelPace = 20 * time.Millisecond
	// QuietAfter: a window whose iPod has answered nothing for this long
	// says so, even if a USB call never returns.
	QuietAfter = 3 * time.Second
)

// Session is what a window gives the link: how to open the iPod (the
// device and its two endpoints), where its pictures go, and how it says a
// state. Say gets what the drawn screen says until the next picture ("":
// the picture stays), the details under the iPod, and whether USB access
// is the problem; Advice turns a failed open into those.
type Session struct {
	Open   func() (dev Device, in, out uint8, err error)
	Show   func(*image.RGBA)
	Say    func(screen, caption string, needsAccess bool)
	Advice func(error) (screen, caption string, needsAccess bool)
}

// Run is the session's goroutine, until stop closes.
func (s Session) Run(events <-chan Event, stop <-chan struct{}) {
	stopped := func(d time.Duration) bool {
		select {
		case <-stop:
			return true
		case <-time.After(d):
			return false
		}
	}
	for {
		dev, in, out, err := s.Open()
		if err != nil {
			s.Say(s.Advice(err))
			if stopped(time.Second) {
				return
			}
			continue
		}
		err = s.serve(New(dev, in, out), events, stop)
		dev.Close()
		if err == nil {
			return // the window closed
		}
		s.Say("The iPod stopped answering\nLooking for it again…", err.Error(), false)
		if stopped(time.Second) {
			return
		}
	}
}

// serve shows the iPod's pictures and sends it the window's buttons and
// wheel until stop closes (nil) or the iPod fails (its error).
func (s Session) serve(c *Client, events <-chan Event, stop <-chan struct{}) error {
	screen, err := NewScreen(c)
	if err != nil {
		return err
	}
	s.Say("Connected", "", false)
	down := map[string]bool{}
	defer func() { // no button stays held on the iPod
		for button := range down {
			c.Input(InputUp, int32(Buttons[button]))
		}
	}()
	frames := time.NewTicker(time.Second / 30)
	defer frames.Stop()
	wheel := time.NewTicker(WheelPace)
	defer wheel.Stop()
	shown, steps := time.Time{}, 0
	for {
		select {
		case <-stop:
			return nil
		case e := <-events:
			code, known := Buttons[e.Button]
			switch {
			case e.Steps != 0:
				steps += e.Steps // sent at the wheel's pace
			case known && (e.Down || down[e.Button]):
				kind := uint32(InputUp)
				if e.Down {
					kind = InputDown
				}
				err = c.Input(kind, int32(code))
				if e.Down {
					down[e.Button] = true
				} else {
					delete(down, e.Button)
				}
			}
		case <-wheel.C:
			if steps != 0 {
				part := max(-32, min(32, steps))
				steps -= part
				err = c.Input(InputWheel, int32(part))
			}
		case <-frames.C:
			fresh, ferr := screen.Fresh()
			if ferr != nil {
				return ferr
			}
			// A picture also every half second unasked, as remote.py does:
			// a frame the state does not tell.
			if fresh || time.Since(shown) > time.Second/2 {
				img, perr := screen.Picture()
				if perr != nil {
					return perr
				}
				s.Show(img)
				shown = time.Now()
			}
		}
		if err != nil {
			return err
		}
	}
}

// Gesture follows a pointer on the drawn iPod: on the centre button, a
// press of Select; on the ring, a click of the button under it or, dragged
// round, the wheel turned. Points are in millimetres of the front
// (Layout.ToMM). Pressed is the button to draw pressed ("" for none).
type Gesture struct {
	Pressed string

	grabbed           Part
	angle, turned, at float64
}

// Begin is the pointer going down at (x, y).
func (g *Gesture) Begin(x, y float64, send func(Event)) {
	g.grabbed, g.angle = HitTest(x, y)
	g.turned, g.at, g.Pressed = 0, 0, ""
	switch g.grabbed {
	case PartCenter:
		g.Pressed = "select"
		send(Event{Button: "select", Down: true})
	case PartRing:
		g.Pressed = RingButton(g.angle)
	}
}

// Move is the pointer, held down, at (x, y).
func (g *Gesture) Move(x, y float64, send func(Event)) {
	if g.grabbed != PartRing {
		return
	}
	now := math.Atan2(y-WheelY, x-WheelX)
	d := Turned(g.angle, now)
	g.angle, g.turned = now, g.turned+math.Abs(d)
	if g.turned >= RingClickTurn {
		g.Pressed = "" // a turn, not a click
	}
	g.at += d / (2 * math.Pi) * WheelStepsPerTurn
	if steps := int(g.at); steps != 0 {
		g.at -= float64(steps)
		send(Event{Steps: steps})
	}
}

// End is the pointer going up.
func (g *Gesture) End(send func(Event)) {
	switch {
	case g.grabbed == PartCenter:
		send(Event{Button: "select", Down: false})
	case g.grabbed == PartRing && g.turned < RingClickTurn && g.Pressed != "":
		send(Event{Button: g.Pressed, Down: true})
		send(Event{Button: g.Pressed, Down: false})
	}
	g.grabbed, g.Pressed = PartNone, ""
}

// Scroll turns scrolling into the wheel's steps: a mouse wheel's notch
// moves a row, a touchpad's pixels the steps (TouchpadPixelsPerStep), so a
// swipe moves as far as it goes.
type Scroll struct{ acc float64 }

// Add is a scroll by dy (notches, or pixels for a touchpad); the steps to
// send now.
func (s *Scroll) Add(dy float64, touchpad bool) int {
	if touchpad {
		s.acc += dy / TouchpadPixelsPerStep
	} else {
		s.acc += dy * WheelStep
	}
	steps := int(s.acc)
	s.acc -= float64(steps)
	return steps
}
