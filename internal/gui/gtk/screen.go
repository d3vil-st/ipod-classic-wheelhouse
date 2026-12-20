// SPDX-License-Identifier: GPL-3.0-or-later

//go:build gtk

package gtk

import (
	"errors"
	"fmt"
	"image"
	"math"
	"time"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/gui/gtk/ui"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/remote"
)

// The screen window: the iPod's screen and buttons over USB (the Screen
// over USB plugin; internal/remote), drawn as an iPod classic, its click
// wheel working with the mouse. Its own goroutine owns the USB interface:
// it opens it (again after the iPod goes away), reads a picture whenever
// the iPod shows a new frame, and sends the keys and the wheel the window
// takes. The disk stays the system's.

// screenEvent is a button down or up, or the click wheel turned by steps.
type screenEvent struct {
	button string
	down   bool
	steps  int
}

// screenKeys are the keys for the iPod's buttons, as remote.py has them:
// the arrows are the click wheel's four buttons as it lies.
var screenKeys = map[uint]string{
	ui.KeyUp: "menu", ui.KeyEscape: "menu", ui.KeyBackSpace: "menu",
	ui.KeyDown: "play", ui.KeySpace: "play",
	ui.KeyLeft: "previous", ui.KeyRight: "next",
	ui.KeyReturn: "select", ui.KeyKPEnter: "select",
}

const (
	// touchpadPixelsPerStep: a touchpad's smooth scroll, in pixels, for each
	// of the click wheel's steps (4 a row: 16 pixels move a list by a row).
	touchpadPixelsPerStep = 4.0
	// ringClickTurn: a press on the ring that turns less than this (radians)
	// is a click of the button under it, not a turn of the wheel.
	ringClickTurn = 0.12
	// wheelPace: the click wheel's turns go to the iPod at most this often,
	// as remote.py sends them (turns the iPod's UI has not read yet count as
	// one), each of at most 32 steps.
	wheelPace = 20 * time.Millisecond
)

// remoteDevice is what the screen's goroutine talks to: the iPod's
// interface (device.RemoteDevice) or the demo's.
type remoteDevice interface {
	remote.Transport
	Close() error
}

// ipodView is the drawn iPod: its picture, what is pressed, and where the
// last drawing put it (for the mouse).
type ipodView struct {
	area    *ui.DrawingArea
	picture *ui.Pixels
	layout  remote.Layout
	pressed string // "select", a ring button, or "" (drawn pressed)
}

// openScreen opens the screen window (one at a time).
func (w *window) openScreen() {
	if w.screen != nil {
		w.screen.Present()
		return
	}
	win := ui.NewApplicationWindow(w.win.Application())
	win.SetTitle("iPod Screen")
	// The iPod at its screen's own size (one window pixel for each of the
	// screen's: sharp, two device pixels each on a display of scale 2), with
	// the window's header, the demo's banner and the two captions below it.
	extra := 200
	if w.demo {
		extra += 40
	}
	win.SetDefaultSize(int(math.Ceil((remote.BodyWidth+4)*320/remote.ScreenWidth))+24,
		int(math.Ceil((remote.BodyHeight+4)*320/remote.ScreenWidth))+extra)
	w.screen = win

	view := &ipodView{area: ui.NewDrawingArea()}
	view.area.SetHExpand(true)
	view.area.SetVExpand(true)
	view.area.SetSizeRequest(200, 330)
	view.area.SetDrawFunc(view.draw)
	status := label("Looking for the iPod…", "dim-label", "caption")
	status.SetHAlign(ui.AlignCenter)
	status.SetXAlign(0.5)
	hint := label("Click or drag the wheel, or the mouse wheel or touchpad · arrows and Enter: the buttons",
		"dim-label", "caption")
	hint.SetHAlign(ui.AlignCenter)
	hint.SetXAlign(0.5)
	access := button("USB access…", "pill")
	access.SetVisible(false)
	access.ConnectClicked(func() {
		w.nav.Push(w.accessStepsPage())
		w.win.Present()
	})
	box := ui.NewBox(ui.OrientationVertical, 6)
	box.SetMarginBottom(12)
	box.SetMarginStart(12)
	box.SetMarginEnd(12)
	box.Append(view.area)
	box.Append(status)
	box.Append(access)
	box.Append(hint)
	win.SetContent(w.chrome(box))

	events := make(chan screenEvent, 256)
	stop := make(chan struct{})
	send := func(e screenEvent) {
		select {
		case events <- e:
		default: // the iPod is behind: drop it rather than block the UI
		}
	}
	press := func(button string, down bool) {
		send(screenEvent{button: button, down: down})
		if down {
			view.pressed = button
		} else {
			view.pressed = ""
		}
		view.area.QueueDraw()
	}

	// The keyboard.
	held := map[string]bool{}
	win.OnKey(func(key uint, down bool) bool {
		switch key {
		case ui.KeyPageUp, ui.KeyPageDown:
			if down {
				send(screenEvent{steps: map[uint]int{ui.KeyPageUp: -1, ui.KeyPageDown: 1}[key] * remote.WheelStep})
			}
			return true
		}
		button, ok := screenKeys[key]
		if !ok || held[button] == down { // not ours, or the key's auto-repeat
			return ok
		}
		held[button] = down
		press(button, down)
		return true
	})

	// A mouse wheel's notch moves a row; a touchpad's pixels the wheel's
	// steps, so a swipe moves as far as it goes.
	scrolled := 0.0
	win.OnScroll(func(_, dy float64, surface bool) bool {
		if surface {
			scrolled += dy / touchpadPixelsPerStep
		} else {
			scrolled += dy * remote.WheelStep
		}
		if steps := int(scrolled); steps != 0 {
			scrolled -= float64(steps)
			send(screenEvent{steps: steps})
		}
		return true
	})

	// The mouse on the drawn iPod: the centre button; the ring, a click of
	// the button under it or, dragged round, the wheel turned.
	var (
		grabbed           remote.Part
		startX, startY    float64
		angle, turned, at float64
	)
	view.area.OnDrag(func(phase int, x, y float64) {
		switch phase {
		case ui.DragBegin:
			startX, startY = x, y
			mx, my := view.layout.ToMM(x, y)
			grabbed, angle = remote.HitTest(mx, my)
			turned, at = 0, 0
			if grabbed == remote.PartCenter {
				press("select", true)
			}
			if grabbed == remote.PartRing {
				view.pressed = remote.RingButton(angle)
				view.area.QueueDraw()
			}
		case ui.DragUpdate:
			if grabbed != remote.PartRing {
				return
			}
			mx, my := view.layout.ToMM(startX+x, startY+y)
			now := math.Atan2(my-remote.WheelY, mx-remote.WheelX)
			d := remote.Turned(angle, now)
			angle, turned = now, turned+math.Abs(d)
			if turned >= ringClickTurn && view.pressed != "" {
				view.pressed = "" // a turn, not a click
				view.area.QueueDraw()
			}
			at += d / (2 * math.Pi) * remote.WheelStepsPerTurn
			if steps := int(at); steps != 0 {
				at -= float64(steps)
				send(screenEvent{steps: steps})
			}
		case ui.DragEnd:
			switch {
			case grabbed == remote.PartCenter:
				press("select", false)
			case grabbed == remote.PartRing && turned < ringClickTurn:
				button := view.pressed
				send(screenEvent{button: button, down: true})
				send(screenEvent{button: button, down: false})
				view.pressed = ""
				view.area.QueueDraw()
			}
			grabbed = remote.PartNone
		}
	})

	win.ConnectCloseRequest(func() bool {
		close(stop)
		w.screen = nil
		view.picture.Destroy()
		return false
	})

	show := func(img *image.RGBA) {
		ui.IdleAdd(func() {
			if w.screen != win {
				return
			}
			b := img.Bounds()
			if view.picture == nil || view.picture.W != b.Dx() || view.picture.H != b.Dy() {
				view.picture.Destroy()
				view.picture = ui.NewPixels(b.Dx(), b.Dy())
			}
			view.picture.SetRGBA(img.Pix, img.Stride)
			view.area.QueueDraw()
		})
	}
	say := func(text string, needsAccess bool) {
		ui.IdleAdd(func() {
			if w.screen == win {
				status.SetText(text)
				access.SetVisible(needsAccess)
			}
		})
	}
	open := func() (remoteDevice, error) {
		if w.demo {
			return remote.NewDemo(), nil
		}
		return device.OpenRemote(0)
	}
	go runScreen(open, events, stop, show, say)
	win.Present()
}

// shellColours are an iPod classic's front: silver, or black for a dark
// style (the two the 2009 iPod came in).
type shellColours struct {
	top, bottom, edge       [3]float64 // the body's gradient and its rim
	ring, ringEdge, label   [3]float64 // the click wheel
	centreTop, centreBottom [3]float64 // the centre button
}

var (
	silverShell = shellColours{
		top: [3]float64{.93, .935, .945}, bottom: [3]float64{.78, .79, .80}, edge: [3]float64{.62, .63, .65},
		ring: [3]float64{.975, .975, .975}, ringEdge: [3]float64{.74, .75, .76}, label: [3]float64{.60, .62, .64},
		centreTop: [3]float64{.91, .915, .925}, centreBottom: [3]float64{.80, .81, .82},
	}
	blackShell = shellColours{
		top: [3]float64{.25, .255, .27}, bottom: [3]float64{.11, .115, .125}, edge: [3]float64{.36, .37, .39},
		ring: [3]float64{.12, .125, .13}, ringEdge: [3]float64{.30, .31, .33}, label: [3]float64{.62, .63, .66},
		centreTop: [3]float64{.22, .225, .235}, centreBottom: [3]float64{.14, .145, .155},
	}
)

// draw paints the iPod centred in the area, its screen sharp: a whole
// number of device pixels for each of the screen's where it fits, and
// sharp-bilinear between (ui.Cairo.PaintPixels).
func (v *ipodView) draw(cr *ui.Cairo, width, height int) {
	columns := 320
	if v.picture != nil {
		columns = v.picture.W
	}
	// The scale cairo renders at, which is the display's even when it is
	// fractional (150 %), where the widget's scale factor rounds it up.
	l := remote.Fit(float64(width), float64(height), cr.DeviceScale(), columns, 1.0)
	v.layout = l
	c := silverShell
	if ui.Dark() {
		c = blackShell
	}
	mm := func(x float64) float64 { return x * l.Scale }
	px, py := func(x float64) float64 { return l.X + mm(x) }, func(y float64) float64 { return l.Y + mm(y) }
	rgb := func(v [3]float64) { cr.SetSourceRGB(v[0], v[1], v[2]) }

	// The body.
	cr.RoundedRect(px(0), py(0), mm(remote.BodyWidth), mm(remote.BodyHeight), mm(remote.BodyRadius))
	cr.SetLinearGradient(py(0), py(remote.BodyHeight), c.top[0], c.top[1], c.top[2],
		c.bottom[0], c.bottom[1], c.bottom[2])
	cr.FillPreserve()
	rgb(c.edge)
	cr.SetLineWidth(math.Max(1, mm(0.35)))
	cr.Stroke()

	// The screen, in its black window.
	m := remote.BezelMargin
	cr.RoundedRect(px(remote.ScreenX-m), py(remote.ScreenY-m), mm(remote.ScreenWidth+2*m),
		mm(remote.ScreenHeight+2*m), mm(1.4))
	cr.SetSourceRGB(.03, .03, .035)
	cr.Fill()
	if v.picture != nil {
		cr.PaintPixels(v.picture, px(remote.ScreenX), py(remote.ScreenY), mm(remote.ScreenWidth),
			mm(remote.ScreenHeight))
	} else {
		cr.RoundedRect(px(remote.ScreenX), py(remote.ScreenY), mm(remote.ScreenWidth), mm(remote.ScreenHeight), 0)
		cr.SetSourceRGB(.10, .10, .11)
		cr.Fill()
	}

	// The click wheel: its ring, the pressed quarter darker, the labels.
	wx, wy := px(remote.WheelX), py(remote.WheelY)
	cr.NewPath()
	cr.Arc(wx, wy, mm(remote.WheelRadius), 0, 2*math.Pi)
	rgb(c.ring)
	cr.FillPreserve()
	rgb(c.ringEdge)
	cr.SetLineWidth(math.Max(1, mm(0.3)))
	cr.Stroke()
	if q, ok := map[string]float64{"next": 0, "play": math.Pi / 2, "previous": math.Pi,
		"menu": 3 * math.Pi / 2}[v.pressed]; ok {
		cr.NewPath()
		cr.Arc(wx, wy, mm(remote.WheelRadius), q-math.Pi/4, q+math.Pi/4)
		cr.LineTo(wx, wy) // the centre button, drawn after, covers the point
		cr.ClosePath()
		cr.SetSourceRGBA(0, 0, 0, .10)
		cr.Fill()
	}
	labelAt := (remote.WheelRadius + remote.CenterRadius) / 2
	rgb(c.label)
	cr.TextCentred("MENU", wx, wy-mm(labelAt), mm(2.6))
	icon := mm(1.5)                       // half an icon's height
	triangle := func(x, y, dir float64) { // pointing right (dir 1) or left (-1)
		cr.NewPath()
		cr.MoveTo(x-dir*icon*0.8, y-icon)
		cr.LineTo(x+dir*icon*0.8, y)
		cr.LineTo(x-dir*icon*0.8, y+icon)
		cr.ClosePath()
		cr.Fill()
	}
	bar := func(x, y float64) {
		cr.RoundedRect(x-icon*0.2, y-icon, icon*0.4, 2*icon, 0)
		cr.Fill()
	}
	nx, ny := wx+mm(labelAt), wy // next: ▶▶|
	triangle(nx-icon*1.3, ny, 1)
	triangle(nx+icon*0.2, ny, 1)
	bar(nx+icon*1.25, ny)
	rx := wx - mm(labelAt) // previous: |◀◀
	triangle(rx+icon*1.3, ny, -1)
	triangle(rx-icon*0.2, ny, -1)
	bar(rx-icon*1.25, ny)
	bx, by := wx, wy+mm(labelAt) // play/pause: ▶||
	triangle(bx-icon*0.9, by, 1)
	bar(bx+icon*0.75, by)
	bar(bx+icon*1.55, by)

	// The centre button.
	cr.NewPath()
	cr.Arc(wx, wy, mm(remote.CenterRadius), 0, 2*math.Pi)
	cr.SetLinearGradient(wy-mm(remote.CenterRadius), wy+mm(remote.CenterRadius),
		c.centreTop[0], c.centreTop[1], c.centreTop[2], c.centreBottom[0], c.centreBottom[1], c.centreBottom[2])
	cr.FillPreserve()
	rgb(c.ringEdge)
	cr.SetLineWidth(math.Max(1, mm(0.25)))
	cr.Stroke()
	if v.pressed == "select" {
		cr.NewPath()
		cr.Arc(wx, wy, mm(remote.CenterRadius), 0, 2*math.Pi)
		cr.SetSourceRGBA(0, 0, 0, .12)
		cr.Fill()
	}
}

// runScreen is the screen window's goroutine, until stop closes.
func runScreen(open func() (remoteDevice, error), events <-chan screenEvent, stop <-chan struct{},
	show func(*image.RGBA), say func(string, bool)) {
	stopped := func(d time.Duration) bool {
		select {
		case <-stop:
			return true
		case <-time.After(d):
			return false
		}
	}
	for {
		dev, err := open()
		if err != nil {
			say(screenAdvice(err))
			if stopped(time.Second) {
				return
			}
			continue
		}
		in, out := uint8(remote.DemoIn), uint8(remote.DemoOut)
		if d, ok := dev.(*device.RemoteDevice); ok {
			in, out = d.In, d.Out
		}
		err = serveScreen(remote.New(dev, in, out), events, stop, show, say)
		dev.Close()
		if err == nil {
			return // the window closed
		}
		say(fmt.Sprintf("The iPod stopped answering (%v). Looking for it again…", err), false)
		if stopped(time.Second) {
			return
		}
	}
}

// serveScreen shows the iPod's pictures and sends it the window's buttons
// and wheel until stop closes (nil) or the iPod fails (its error).
func serveScreen(c *remote.Client, events <-chan screenEvent, stop <-chan struct{},
	show func(*image.RGBA), say func(string, bool)) error {
	s, err := remote.NewScreen(c)
	if err != nil {
		return err
	}
	say("Connected. The iPod shows its menus once the computer has ejected its disk.", false)
	down := map[string]bool{}
	defer func() { // no button stays held on the iPod
		for button := range down {
			c.Input(remote.InputUp, int32(remote.Buttons[button]))
		}
	}()
	frames := time.NewTicker(time.Second / 30)
	defer frames.Stop()
	wheel := time.NewTicker(wheelPace)
	defer wheel.Stop()
	shown, steps := time.Time{}, 0
	for {
		select {
		case <-stop:
			return nil
		case e := <-events:
			switch {
			case e.steps != 0:
				steps += e.steps // sent at the wheel's pace
			case e.down || down[e.button]:
				kind := uint32(remote.InputUp)
				if e.down {
					kind = remote.InputDown
				}
				err = c.Input(kind, int32(remote.Buttons[e.button]))
				if e.down {
					down[e.button] = true
				} else {
					delete(down, e.button)
				}
			}
		case <-wheel.C:
			if steps != 0 {
				part := max(-32, min(32, steps))
				steps -= part
				err = c.Input(remote.InputWheel, int32(part))
			}
		case <-frames.C:
			fresh, ferr := s.Fresh()
			if ferr != nil {
				return ferr
			}
			// A picture also every half second unasked, as remote.py does:
			// a frame the state does not tell.
			if fresh || time.Since(shown) > time.Second/2 {
				img, perr := s.Picture()
				if perr != nil {
					return perr
				}
				show(img)
				shown = time.Now()
			}
		}
		if err != nil {
			return err
		}
	}
}

// screenAdvice says why the iPod's screen can't be opened and what to do,
// and whether it is USB access (the access steps help).
func screenAdvice(err error) (string, bool) {
	switch {
	case errors.Is(err, device.ErrNoRemoteInterface):
		return "This iPod has no screen interface. It needs the Screen over USB plugin, and on the " +
			"iPod Settings › USB Mode › Screen; then take the cable out and put it in again.", false
	case currentAccess() != accessDirect:
		return "WheelHouse can't open the iPod's USB device as this user (" + err.Error() + ").", true
	}
	return "Connect the iPod (" + err.Error() + ").", false
}
