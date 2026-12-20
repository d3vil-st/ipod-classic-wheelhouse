// SPDX-License-Identifier: GPL-3.0-or-later

//go:build gtk

package gtk

import (
	"errors"
	"fmt"
	"image"
	"time"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/gui/gtk/ui"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/remote"
)

// The screen window: the iPod's screen and buttons over USB (the Screen
// over USB plugin; internal/remote). Its own goroutine owns the USB
// interface: it opens it (again after the iPod goes away), reads a picture
// whenever the iPod shows a new frame, and sends the keys and the wheel
// the window takes. The disk stays the system's.

// screenScale is the window's pixels for each of the iPod's.
const screenScale = 2

// screenEvent is a button down or up, or the wheel turned by rows.
type screenEvent struct {
	button string
	down   bool
	rows   int
}

// screenKeys are the keys for the iPod's buttons, as remote.py has them:
// the arrows are the click wheel's four buttons as it lies.
var screenKeys = map[uint]string{
	ui.KeyUp: "menu", ui.KeyEscape: "menu", ui.KeyBackSpace: "menu",
	ui.KeyDown: "play", ui.KeySpace: "play",
	ui.KeyLeft: "previous", ui.KeyRight: "next",
	ui.KeyReturn: "select", ui.KeyKPEnter: "select",
}

// remoteDevice is what the screen's goroutine talks to: the iPod's
// interface (device.RemoteDevice) or the demo's.
type remoteDevice interface {
	remote.Transport
	Close() error
}

// openScreen opens the screen window (one at a time).
func (w *window) openScreen() {
	if w.screen != nil {
		w.screen.Present()
		return
	}
	win := ui.NewApplicationWindow(w.win.Application())
	win.SetTitle("iPod Screen")
	win.SetDefaultSize(320*screenScale+48, 240*screenScale+170)
	w.screen = win

	pic := ui.NewPicture()
	pic.SetCanShrink(false)
	pic.SetHAlign(ui.AlignCenter)
	status := label("Looking for the iPod…", "dim-label")
	status.SetHAlign(ui.AlignCenter)
	status.SetXAlign(0.5)
	hint := label("Arrows: Menu, Play/Pause, Previous, Next · Enter: the centre button · "+
		"mouse wheel or Page Up/Down: the click wheel", "dim-label", "caption")
	hint.SetHAlign(ui.AlignCenter)
	hint.SetXAlign(0.5)
	access := button("USB access…", "pill")
	access.SetVisible(false)
	access.ConnectClicked(func() {
		w.nav.Push(w.accessStepsPage())
		w.win.Present()
	})
	box := vbox(12)
	box.Append(pic)
	box.Append(status)
	box.Append(access)
	box.Append(hint)
	win.SetContent(w.chrome(box))

	events := make(chan screenEvent, 64)
	stop := make(chan struct{})
	send := func(e screenEvent) {
		select {
		case events <- e:
		default: // the iPod is behind: drop it rather than block the UI
		}
	}
	held := map[string]bool{}
	win.OnKey(func(key uint, down bool) bool {
		switch key {
		case ui.KeyPageUp, ui.KeyPageDown:
			if down {
				send(screenEvent{rows: map[uint]int{ui.KeyPageUp: -1, ui.KeyPageDown: 1}[key]})
			}
			return true
		}
		button, ok := screenKeys[key]
		if !ok || held[button] == down { // not ours, or the key's auto-repeat
			return ok
		}
		held[button] = down
		send(screenEvent{button: button, down: down})
		return true
	})
	scrolled := 0.0
	win.OnScroll(func(_, dy float64) bool {
		scrolled += dy
		for scrolled >= 1 || scrolled <= -1 {
			step := 1
			if scrolled < 0 {
				step = -1
			}
			scrolled -= float64(step)
			send(screenEvent{rows: step})
		}
		return true
	})
	win.ConnectCloseRequest(func() bool {
		close(stop)
		w.screen = nil
		return false
	})

	show := func(img *image.RGBA) {
		ui.IdleAdd(func() {
			if w.screen == win {
				big := scaleUp(img, screenScale)
				pic.SetRGBA(big.Rect.Dx(), big.Rect.Dy(), big.Stride, big.Pix)
			}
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
// until stop closes (nil) or the iPod fails (its error).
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
	tick := time.NewTicker(time.Second / 30)
	defer tick.Stop()
	shown := time.Time{}
	for {
		select {
		case <-stop:
			return nil
		case e := <-events:
			if e.rows != 0 {
				err = c.Wheel(e.rows * remote.WheelStep)
			} else if e.down || down[e.button] {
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
		case <-tick.C:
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

// scaleUp makes each pixel n wide and high (the iPod's pixels as they are,
// not smoothed by the toolkit's scaling).
func scaleUp(img *image.RGBA, n int) *image.RGBA {
	b := img.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, b.Dx()*n, b.Dy()*n))
	for y := range out.Rect.Dy() {
		row := img.Pix[(y/n)*img.Stride:]
		dst := out.Pix[y*out.Stride:]
		for x := range out.Rect.Dx() {
			copy(dst[4*x:4*x+4], row[4*(x/n):4*(x/n)+4])
		}
	}
	return out
}
