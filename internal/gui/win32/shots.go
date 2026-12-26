// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package win32

import (
	"errors"
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/flow"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/remote"
)

// The homepage's screenshots (WHEELHOUSE_GUI_DEMO=shots): the demo, clicked
// through on a timer as the GTK app's autoplayShots, saving the window at
// each page as <WHEELHOUSE_GUI_SHOTS>/<name>-<light|dark>.png
// (WHEELHOUSE_GUI_SCHEME); the x- ones are for looking at, not for the
// homepage.

var (
	dwmapi = syscall.NewLazyDLL("dwmapi.dll")

	procGetWindowRect          = user32.NewProc("GetWindowRect")
	procPrintWindow            = user32.NewProc("PrintWindow")
	procCreateCompatibleBitmap = gdi32.NewProc("CreateCompatibleBitmap")
	procGetDIBits              = gdi32.NewProc("GetDIBits")
	procDwmGetWindowAttribute  = dwmapi.NewProc("DwmGetWindowAttribute")
)

const (
	shotsTimer = 0x5307

	pwRenderFullContent      = 2 // PrintWindow: what DWM composes, frame included
	dwmwaExtendedFrameBounds = 9 // the visible frame, without the invisible resize border
	dibRGBColors             = 0
	biRGB                    = 0
	bitmapInfoHeaderSize     = 40
)

// (bitmapInfoHeader, CreateCompatibleDC and DeleteDC: screen.go's.)

// autoplayShots runs the screenshot demo: the same pages, at the same
// times, as the GTK app's.
func (w *window) autoplayShots() {
	dir := os.Getenv("WHEELHOUSE_GUI_SHOTS")
	if dir == "" {
		dir = "."
	}
	shotHwnd := func(hwnd uintptr, name string) {
		scheme := "light"
		if themeDark {
			scheme = "dark"
		}
		path := filepath.Join(dir, name+"-"+scheme+".png")
		err := capture(hwnd, path)
		diag("shot %s: %v", path, err)
		fmt.Println("shot", name, err)
	}
	shot := func(name string) { shotHwnd(w.hwnd, name) }
	shotOf = func(s *screenWindow, name string) {
		if s == nil {
			fmt.Println("shot", name, "no window")
			return
		}
		shotHwnd(s.hwnd, name)
	}
	// Top left, so the whole window is on a small screen (a CI runner's).
	call(procSetWindowPos, w.hwnd, 0, 0, 0, 0, 0, swpNoSize|swpNoZOrder)
	plan := map[int]func(){
		2: func() { shot("welcome") },
		3: func() { w.push(w.detectPage()) },
		9: func() { shot("choose") },
		// With the keyboard, as a user would: Tab to a switch, Space turns it.
		8: func() {
			call(procSetForegroundWindow, w.hwnd)
			call(procSetFocusTo, w.top().ctls[3].hwnd)
			go keys(vkTab)
		},
		10: func() {
			shot("x-focus")
			c := byHwnd[call(procGetFocus)]
			if c == nil || c.kind != kSwitch {
				diag("check: FAILED: Tab reached no switch (%+v)", c)
			} else {
				was := c.checked()
				go func() {
					keys(vkSpace)
					w.post(func() { diag("check: Space on %q: %v -> %v", c.text, was, c.checked()) })
					keys(vkSpace)
				}()
			}
			w.press("Advanced")
			w.post(func() { w.post(func() { w.top().scrollTo(1 << 20) }) })
		},
		11: func() { shot("x-advanced") },
		12: func() { w.confirmInstall("2.0.4", "full", "everything", demoInfo().FireWireGUID) },
		14: func() { shot("confirm") },
		16: func() { w.click("Install") },
		18: func() { shot("x-instruct") },
		28: func() { shot("progress") }, // flashing
		36: func() { shot("done") },
		37: func() { w.openScreen() }, // the iPod Screen, on the demo's pretend iPod
		41: func() { shotOf(screenWin, "screen") },
		42: func() {
			if s := screenWin; s != nil { // what shows only while it is used
				s.coach, s.help = true, false
				s.invalidate()
			}
		},
		43: func() { shotOf(screenWin, "screen-coach") },
		44: func() {
			if s := screenWin; s != nil {
				s.coach, s.help = false, true
				s.invalidate()
			}
		},
		45: func() { shotOf(screenWin, "screen-help") },
		46: func() { // the ring dragged with the real mouse, a quarter turn: 24 steps
			if s := screenWin; s != nil {
				s.help = false
				s.sent = 0
				s.invalidate()
				go s.dragRing(-90, 0, func() { shotOf(s, "x-drag") })
			}
		},
		48: func() {
			if s := screenWin; s != nil {
				diag("check: a quarter turn of the ring sent %d steps (24 are right)", s.sent)
				s.sent = 0
				go keys(vkDown, vkDown)
			}
		},
		49: func() {
			if s := screenWin; s != nil {
				diag("check: Down twice sent %d steps (8 are right)", s.sent)
				call(procPostMessageW, s.hwnd, wmClose, 0, 0)
			}
		},
		50: func() { w.popToRoot() },
		51: func() { w.press("About this iPod") },
		52: func() { shot("x-about") },
		53: func() { w.about() },
		54: func() { shot("x-version"); call(procSetForegroundWindow, w.hwnd); go keys(vkEscape) },
		55: func() {
			diag("check: Escape closed the dialog: %v", w.dialog == nil)
			w.closeDialog()
			w.runFlow("Installing", flow.Stages["install"], func(ui flow.UI) error {
				ui.Step(1, 8, "Read the iPod")
				ui.Step(6, 8, "Flash the custom firmware")
				return flow.WithOutcome(errors.New("the iPod stopped answering (demo)"), true, "")
			})
		},
		56: func() { w.press("Details") },
		57: func() { shot("x-failed") },
		58: func() { call(procPostMessageW, w.hwnd, wmClose, 0, 0) },
	}
	t := 0
	w.every(shotsTimer, 1000, func() {
		t++
		if f := plan[t]; f != nil {
			f()
		}
	})
}

const (
	vkTab    = 0x09
	vkEscape = 0x1B
	vkSpace  = 0x20
	vkDown   = 0x28
)

var (
	procKeybdEvent     = user32.NewProc("keybd_event")
	procMouseEvent     = user32.NewProc("mouse_event")
	procSetCursorPos   = user32.NewProc("SetCursorPos")
	procClientToScreen = user32.NewProc("ClientToScreen")
)

// keys types keys, as a keyboard does.
func keys(codes ...uintptr) {
	for _, k := range codes {
		call(procKeybdEvent, k, 0, 0, 0)
		time.Sleep(30 * time.Millisecond)
		call(procKeybdEvent, k, 0, 2, 0)
		time.Sleep(60 * time.Millisecond)
	}
}

// dragRing drags the drawn ring between two angles (degrees, clockwise from
// the right) as a mouse does; halfway is called on the way.
func (s *screenWindow) dragRing(from, to float64, halfway func()) {
	const down, up, n = 0x2, 0x4, 40
	call(procSetForegroundWindow, s.hwnd)
	l := s.layout
	for i := range n + 1 {
		sin, cos := math.Sincos((from + (to-from)*float64(i)/n) * math.Pi / 180)
		r := (remote.WheelRadius + remote.CenterRadius) / 2 * l.Scale
		pt := point{int32(l.X + remote.WheelX*l.Scale + r*cos), int32(l.Y + remote.WheelY*l.Scale + r*sin)}
		call(procClientToScreen, s.hwnd, ptr(&pt))
		call(procSetCursorPos, uintptr(pt.X), uintptr(pt.Y))
		time.Sleep(15 * time.Millisecond)
		switch i {
		case 0:
			call(procMouseEvent, down, 0, 0, 0, 0)
		case n / 2:
			app.post(halfway)
			time.Sleep(200 * time.Millisecond)
		}
	}
	call(procMouseEvent, up, 0, 0, 0, 0)
}

// press clicks the top page's control labelled text.
func (w *window) press(text string) {
	for _, c := range w.top().ctls {
		if c.text == text && c.onClick != nil {
			c.onClick()
			return
		}
	}
	diag("shots: no %q", text)
}

// click presses the open dialog's button labelled text.
func (w *window) click(text string) {
	if d := w.dialog; d != nil {
		for _, c := range d.p.ctls {
			if c.text == text && c.onClick != nil {
				c.onClick()
				return
			}
		}
	}
	diag("shots: no %q button", text)
}

// shotOf saves the iPod Screen window (autoplayShots sets it).
var shotOf func(*screenWindow, string)

// capture saves a window, frame included, as a PNG.
func capture(hwnd uintptr, path string) error {
	var win, vis rect
	call(procGetWindowRect, hwnd, ptr(&win))
	if call(procDwmGetWindowAttribute, hwnd, dwmwaExtendedFrameBounds, ptr(&vis), unsafe.Sizeof(vis)) != 0 {
		vis = win
	}
	width, height := int(win.Right-win.Left), int(win.Bottom-win.Top)
	screen := call(procGetDC, 0)
	defer call(procReleaseDC, 0, screen)
	mem := call(procCreateCompatibleDC, screen)
	defer call(procDeleteDC, mem)
	bmp := call(procCreateCompatibleBitmap, screen, uintptr(width), uintptr(height))
	if bmp == 0 {
		return fmt.Errorf("CreateCompatibleBitmap %dx%d failed", width, height)
	}
	defer call(procDeleteObject, bmp)
	old := call(procSelectObject, mem, bmp)
	ok := call(procPrintWindow, hwnd, mem, pwRenderFullContent)
	call(procSelectObject, mem, old)
	if ok == 0 {
		return fmt.Errorf("PrintWindow failed")
	}

	bi := bitmapInfoHeader{Size: bitmapInfoHeaderSize, Width: int32(width), Height: -int32(height), // top-down
		Planes: 1, BitCount: 32, Compression: biRGB}
	px := make([]byte, width*height*4)
	if call(procGetDIBits, mem, bmp, 0, uintptr(height), uintptr(unsafe.Pointer(&px[0])), ptr(&bi), dibRGBColors) == 0 {
		return fmt.Errorf("GetDIBits failed")
	}
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for i := 0; i < len(px); i += 4 { // BGRx -> RGBA
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = px[i+2], px[i+1], px[i], 0xff
	}
	visible := image.Rect(int(vis.Left-win.Left), int(vis.Top-win.Top),
		int(vis.Right-win.Left), int(vis.Bottom-win.Top)).Intersect(img.Bounds())

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := png.Encode(f, img.SubImage(visible)); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
