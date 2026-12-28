// SPDX-License-Identifier: GPL-3.0-or-later

//go:build gtk

package gtk

import (
	"image"
	"math"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/gui/gtk/ui"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/remote"
)

// The screen window: the iPod's screen and buttons over USB (the Screen
// sharing plugin; internal/remote), drawn as an iPod classic, its click
// wheel working with the mouse. Its own goroutine owns the USB interface
// (remote.Session).

// screenKeys are the keys the window takes (remote.KeyRows, KeyButton).
var screenKeys = map[uint]remote.Key{
	ui.KeyUp: remote.KeyUp, ui.KeyDown: remote.KeyDown, ui.KeyLeft: remote.KeyLeft, ui.KeyRight: remote.KeyRight,
	ui.KeyReturn: remote.KeyEnter, ui.KeyKPEnter: remote.KeyEnter, ui.KeyEscape: remote.KeyEscape,
	ui.KeyBackSpace: remote.KeyEscape, ui.KeySpace: remote.KeySpace,
	ui.KeyPageUp: remote.KeyPageUp, ui.KeyPageDown: remote.KeyPageDown,
}

// ringSeen is a file that is there once the user has turned the drawn wheel:
// the bubble that points at it is for the first time only.
func ringSeen() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "wheelhouse", "ring-seen")
}

// ipodView is the drawn iPod: its picture, what is pressed, and where the
// last drawing put it (for the mouse).
type ipodView struct {
	area    *ui.Canvas
	frame   *image.RGBA // the iPod's last picture
	texture *ui.Texture // the frame blown up by blocks (ui textures), for that k
	blocks  int
	layout  remote.Layout
	pressed string // "select", a ring button, or "" (drawn pressed)
	// What shows that the ring turns: the bubble (coach), arrows with the
	// pointer over it (hover), a thumb while it is dragged, at an angle.
	coach, hover, turning bool
	angle                 float64
	// message is said on the screen while there is no picture: why there is
	// none ("No iPod connected", "No screen sharing", …).
	message string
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
	extra := 100
	if w.demo {
		extra += 40
	}
	win.SetDefaultSize(int(math.Ceil((remote.BodyWidth+4)*320/remote.ScreenWidth))+24,
		int(math.Ceil((remote.BodyHeight+4)*320/remote.ScreenWidth))+extra)
	w.screen = win

	view := &ipodView{message: "Looking for the iPod…", coach: !w.shots}
	if seen := ringSeen(); seen != "" {
		if _, err := os.Stat(seen); err == nil {
			view.coach = false
		}
	}
	view.area = ui.NewCanvas(view.draw)
	view.area.SetHExpand(true)
	view.area.SetVExpand(true)
	view.area.SetSizeRequest(200, 330)
	status := label("", "dim-label", "caption")
	status.SetVisible(false)
	status.SetHAlign(ui.AlignCenter)
	status.SetXAlign(0.5)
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
	// The keys are the iPod's: it has the focus, not the header's "?", which
	// would open on Enter and Space (Tab still goes there).
	controls := controlsButton()
	controls.OnPopoverClosed(func() { ui.IdleAdd(func() { view.area.GrabFocus() }) })
	view.area.SetFocusable(true)
	win.SetContent(w.chromeWith(box, controls))
	view.area.GrabFocus()

	events := make(chan remote.Event, 256)
	stop := make(chan struct{})
	send := func(e remote.Event) {
		select {
		case events <- e:
		default: // the iPod is behind: drop it rather than block the UI
		}
	}
	press := func(button string, down bool) {
		send(remote.Event{Button: button, Down: down})
		if down {
			view.pressed = button
		} else {
			view.pressed = ""
		}
		view.area.QueueDraw()
	}

	// The keyboard.
	held := map[uint]string{}
	win.OnKey(func(key uint, down, ctrl bool) bool {
		k, ok := screenKeys[key]
		if !ok {
			return false
		}
		if rows := remote.KeyRows(k); rows != 0 {
			if down {
				send(remote.Event{Steps: rows * remote.WheelStep, Keys: true})
			}
			return true
		}
		if !down {
			if button, ok := held[key]; ok {
				delete(held, key)
				press(button, false)
			}
			return true
		}
		if _, repeat := held[key]; !repeat {
			held[key] = remote.KeyButton(k, ctrl)
			press(held[key], true)
		}
		return true
	})

	// A mouse wheel's notch moves a row; a touchpad's pixels the wheel's
	// steps, so a swipe moves as far as it goes.
	var scroll remote.Scroll
	win.OnScroll(func(_, dy float64, surface bool) bool {
		if steps := scroll.Add(dy, surface); steps != 0 {
			send(remote.Event{Steps: steps})
		}
		return true
	})

	// The mouse on the drawn iPod (remote.Gesture): the centre button; the
	// ring, clicked or dragged round; the screen, dragged up and down.
	var (
		gesture        remote.Gesture
		startX, startY float64
	)
	pointer := func(f func()) { // the view follows the gesture
		f()
		if gesture.Turning && view.coach {
			view.coach = false
			if seen := ringSeen(); seen != "" {
				if os.MkdirAll(filepath.Dir(seen), 0o755) == nil {
					_ = os.WriteFile(seen, nil, 0o644)
				}
			}
		}
		if view.pressed != gesture.Pressed || gesture.Turning || view.turning {
			view.pressed, view.turning, view.angle = gesture.Pressed, gesture.Turning, gesture.Angle
			view.area.QueueDraw()
		}
	}
	cursor := ""
	view.area.OnMotion(func(x, y float64, in bool) {
		part := remote.PartNone
		if in {
			part, _ = remote.HitTest(view.layout.ToMM(x, y))
		}
		if hover := part == remote.PartRing; hover != view.hover {
			view.hover = hover
			view.area.QueueDraw()
		}
		c := map[remote.Part]string{remote.PartRing: "grab", remote.PartScreen: "ns-resize", remote.PartCenter: "pointer"}[part]
		if view.turning {
			c = "grabbing"
		}
		if c != cursor {
			cursor = c
			view.area.SetCursor(c)
		}
	})
	view.area.OnDrag(func(phase int, x, y float64) {
		switch phase {
		case ui.DragBegin:
			startX, startY = x, y
			mx, my := view.layout.ToMM(x, y)
			pointer(func() { gesture.Begin(mx, my, send) })
		case ui.DragUpdate:
			mx, my := view.layout.ToMM(startX+x, startY+y)
			pointer(func() { gesture.Move(mx, my, send) })
		case ui.DragEnd:
			pointer(func() { gesture.End(send) })
		}
	})

	win.ConnectCloseRequest(func() bool {
		close(stop)
		w.screen = nil
		view.texture.Unref()
		return false
	})

	// alive is when the iPod last answered (UnixNano); the window's watchdog
	// below says so when it stops, even if a USB call never returns.
	var alive atomic.Int64
	show := func(img *image.RGBA) {
		alive.Store(time.Now().UnixNano())
		ui.IdleAdd(func() {
			if w.screen != win {
				return
			}
			view.frame, view.message = img, ""
			view.texture.Unref()
			view.texture = nil // made for its size when drawn
			view.area.QueueDraw()
		})
	}
	// say puts a state on the iPod's screen (its picture gone: an old one
	// would look frozen) and, under the iPod, its details.
	say := func(screen, caption string, needsAccess bool) {
		ui.IdleAdd(func() {
			if w.screen != win {
				return
			}
			status.SetText(caption)
			status.SetVisible(caption != "")
			access.SetVisible(needsAccess)
			if screen != "" {
				view.frame, view.message = nil, screen
				view.texture.Unref()
				view.texture = nil
				view.area.QueueDraw()
			}
		})
	}
	ui.TimeoutAdd(1000, func() bool {
		if w.screen != win {
			return false
		}
		if view.frame != nil && time.Since(time.Unix(0, alive.Load())) > remote.QuietAfter {
			view.frame, view.message = nil, "The iPod is not answering\nIs it still connected?"
			view.texture.Unref()
			view.texture = nil
			view.area.QueueDraw()
		}
		return true
	})
	open := func() (remote.Device, uint8, uint8, error) {
		if w.demo {
			return remote.NewDemo(), remote.DemoIn, remote.DemoOut, nil
		}
		d, err := device.OpenScreenSharing()
		if err != nil {
			return nil, 0, 0, err
		}
		return d, d.In, d.Out, nil
	}
	advice := func(err error) (string, string, bool) {
		return device.ScreenAdvice(err, currentAccess() != accessDirect)
	}
	go remote.Session{Open: open, Show: show, Say: say, Advice: advice}.Run(events, stop)
	win.Present()
}

// shellColours are an iPod classic's front: silver, or black for a dark
// style (the two the 2009 iPod came in).
type shellColours struct {
	top, bottom, edge       ui.RGBA // the body's gradient and its rim
	ring, ringEdge, label   ui.RGBA // the click wheel
	centreTop, centreBottom ui.RGBA // the centre button
}

var (
	silverShell = shellColours{
		top: ui.RGBA{R: .93, G: .935, B: .945, A: 1}, bottom: ui.RGBA{R: .78, G: .79, B: .80, A: 1}, edge: ui.RGBA{R: .62, G: .63, B: .65, A: 1},
		ring: ui.RGBA{R: .975, G: .975, B: .975, A: 1}, ringEdge: ui.RGBA{R: .74, G: .75, B: .76, A: 1}, label: ui.RGBA{R: .60, G: .62, B: .64, A: 1},
		centreTop: ui.RGBA{R: .91, G: .915, B: .925, A: 1}, centreBottom: ui.RGBA{R: .80, G: .81, B: .82, A: 1},
	}
	blackShell = shellColours{
		top: ui.RGBA{R: .25, G: .255, B: .27, A: 1}, bottom: ui.RGBA{R: .11, G: .115, B: .125, A: 1}, edge: ui.RGBA{R: .36, G: .37, B: .39, A: 1},
		ring: ui.RGBA{R: .12, G: .125, B: .13, A: 1}, ringEdge: ui.RGBA{R: .30, G: .31, B: .33, A: 1}, label: ui.RGBA{R: .62, G: .63, B: .66, A: 1},
		centreTop: ui.RGBA{R: .22, G: .225, B: .235, A: 1}, centreBottom: ui.RGBA{R: .14, G: .145, B: .155, A: 1},
	}
)

// draw paints the iPod as large as the area takes it, with render nodes the
// renderer draws at the display's own scale; the screen's picture sharp
// (remote.ScreenBlocks: blown up by whole blocks, then filtered to its size
// in device pixels), as the iPod's LCD shows each pixel once.
func (v *ipodView) draw(s *ui.Snapshot, width, height int) {
	l := remote.Fit(float64(width), float64(height), 1.0)
	v.layout = l
	c := silverShell
	if ui.Dark() {
		c = blackShell
	}
	mm := func(x float64) float64 { return x * l.Scale }
	px, py := func(x float64) float64 { return l.X + mm(x) }, func(y float64) float64 { return l.Y + mm(y) }
	line := math.Max(1, mm(0.3))

	// The body.
	s.FillRoundedGradient(px(0), py(0), mm(remote.BodyWidth), mm(remote.BodyHeight), mm(remote.BodyRadius),
		c.top, c.bottom)
	s.BorderRounded(px(0), py(0), mm(remote.BodyWidth), mm(remote.BodyHeight), mm(remote.BodyRadius),
		math.Max(1, mm(0.35)), c.edge)

	// The screen, in its black window.
	m := remote.BezelMargin
	s.FillRounded(px(remote.ScreenX-m), py(remote.ScreenY-m), mm(remote.ScreenWidth+2*m),
		mm(remote.ScreenHeight+2*m), mm(1.4), ui.RGBA{R: .03, G: .03, B: .035, A: 1})
	sx, sy, sw, sh := px(remote.ScreenX), py(remote.ScreenY), mm(remote.ScreenWidth), mm(remote.ScreenHeight)
	if f := v.frame; f != nil {
		k, exact := remote.ScreenBlocks(sw*v.area.SurfaceScale(), f.Rect.Dx())
		if v.texture == nil || v.blocks != k {
			v.texture.Unref()
			big := f
			if k > 1 {
				big = blocks(f, k)
			}
			v.texture, v.blocks = ui.NewTexture(big.Rect.Dx(), big.Rect.Dy(), big.Stride, big.Pix), k
		}
		s.Texture(v.texture, sx, sy, sw, sh, exact)
	} else {
		s.FillRounded(sx, sy, sw, sh, 0, ui.RGBA{R: .10, G: .10, B: .11, A: 1})
		if v.message != "" {
			s.TextBlock(v.area, v.message, sx+sw/2, sy+sh/2, sw*0.84, sh/16, true, ui.RGBA{R: .85, G: .86, B: .88, A: 1})
		}
	}

	// The click wheel: its ring, the pressed quarter darker, the labels.
	wx, wy := px(remote.WheelX), py(remote.WheelY)
	s.FillCircle(wx, wy, mm(remote.WheelRadius), c.ring)
	s.BorderCircle(wx, wy, mm(remote.WheelRadius), line, c.ringEdge)
	if q, ok := map[string]float64{"next": 0, "play": math.Pi / 2, "previous": math.Pi,
		"menu": 3 * math.Pi / 2}[v.pressed]; ok {
		s.FillWedge(wx, wy, mm(remote.WheelRadius)-line, q-math.Pi/4, q+math.Pi/4, ui.RGBA{R: 0, G: 0, B: 0, A: .10})
	}
	labelAt := (remote.WheelRadius + remote.CenterRadius) / 2
	s.TextCentred(v.area, "MENU", wx, wy-mm(labelAt), mm(2.6), c.label)
	icon := mm(1.5)                       // half an icon's height
	triangle := func(x, y, dir float64) { // pointing right (dir 1) or left (-1)
		s.FillPolygon([]float64{x - dir*icon*0.8, y - icon, x + dir*icon*0.8, y, x - dir*icon*0.8, y + icon}, c.label)
	}
	bar := func(x, y float64) { s.FillRounded(x-icon*0.2, y-icon, icon*0.4, 2*icon, 0, c.label) }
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

	v.drawCue(s, wx, wy, mm)

	// The centre button.
	s.FillCircleGradient(wx, wy, mm(remote.CenterRadius), c.centreTop, c.centreBottom)
	s.BorderCircle(wx, wy, mm(remote.CenterRadius), math.Max(1, mm(0.25)), c.ringEdge)
	if v.pressed == "select" {
		s.FillCircle(wx, wy, mm(remote.CenterRadius), ui.RGBA{R: 0, G: 0, B: 0, A: .12})
	}
}

// cueBlue is what shows that the ring turns.
var cueBlue = ui.RGBA{R: .10, G: .45, B: .91, A: 1}

// drawCue draws on the ring that it can be turned: arrows both ways while
// the pointer is over it, a thumb and its trail while it is, and the first
// time a bubble above it says so.
func (v *ipodView) drawCue(s *ui.Snapshot, wx, wy float64, mm func(float64) float64) {
	at := func(deg, r float64) (float64, float64) {
		sin, cos := math.Sincos(deg * math.Pi / 180)
		return wx + mm(r)*cos, wy + mm(r)*sin
	}
	band := func(from, to, r, width float64, c ui.RGBA) { // a part of a ring
		var xy []float64
		const n = 24
		for i := range n + 1 {
			x, y := at(from+(to-from)*float64(i)/n, r+width/2)
			xy = append(xy, x, y)
		}
		for i := range n + 1 {
			x, y := at(to-(to-from)*float64(i)/n, r-width/2)
			xy = append(xy, x, y)
		}
		s.FillPolygon(xy, c)
	}
	if v.turning {
		deg, r := v.angle*180/math.Pi, (remote.WheelRadius+remote.CenterRadius)/2
		trail := cueBlue
		trail.A = .25
		band(deg-50, deg, r, 7, trail)
		x, y := at(deg, r)
		s.FillCircle(x, y, mm(4), cueBlue)
		return
	}
	if (!v.hover || v.pressed != "") && !v.coach {
		return
	}
	const r = 16.3
	for _, a := range [][3]float64{{-62, -26, 1}, {-118, -154, -1}} {
		band(a[0], a[1], r, .9, cueBlue)
		x1, y1 := at(a[1]+a[2]*7, r)
		x2, y2 := at(a[1]-a[2]*1, r-1.6)
		x3, y3 := at(a[1]-a[2]*1, r+1.6)
		s.FillPolygon([]float64{x1, y1, x2, y2, x3, y3}, cueBlue)
	}
	if v.coach {
		top := wy - mm(remote.WheelY-49.5)
		s.FillRounded(wx-mm(22.5), top, mm(45), mm(8.5), mm(2), cueBlue)
		s.FillPolygon([]float64{wx - mm(2), top + mm(8.4), wx + mm(2), top + mm(8.4), wx, top + mm(10.6)}, cueBlue)
		s.TextCentred(v.area, "Drag round the ring to scroll", wx, top+mm(4.25), mm(2.4), ui.RGBA{R: 1, G: 1, B: 1, A: 1})
	}
}

// controlsButton is the header's "?": how to work the drawn iPod.
func controlsButton() *ui.MenuButton {
	box := ui.NewBox(ui.OrientationVertical, 6)
	box.SetMarginTop(12)
	box.SetMarginBottom(12)
	box.SetMarginStart(12)
	box.SetMarginEnd(12)
	for i, h := range remote.Controls("Ctrl", "Enter", "touchpad") {
		title := label(h.Title, "heading")
		if i > 0 {
			title.SetMarginTop(10)
		}
		box.Append(title)
		for _, row := range h.Rows {
			line := ui.NewBox(ui.OrientationHorizontal, 24)
			what, how := label(row[0]), label(row[1], "dim-label")
			what.SetHExpand(true)
			what.SetWrap(false)
			how.SetWrap(false)
			line.Append(what)
			line.Append(how)
			box.Append(line)
		}
	}
	b := ui.NewMenuButton()
	b.SetLabel("?")
	b.SetTooltipText("Controls")
	b.SetPopover(box)
	return b
}

// blocks makes each pixel of img a k x k block.
func blocks(img *image.RGBA, k int) *image.RGBA {
	b := img.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, b.Dx()*k, b.Dy()*k))
	for y := range out.Rect.Dy() {
		row, dst := img.Pix[(y/k)*img.Stride:], out.Pix[y*out.Stride:]
		for x := range out.Rect.Dx() {
			copy(dst[4*x:4*x+4], row[4*(x/k):4*(x/k)+4])
		}
	}
	return out
}
