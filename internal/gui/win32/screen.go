// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package win32

import (
	"image"
	"math"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/remote"
)

// The iPod Screen window: the iPod's screen and buttons over USB (the
// Screen sharing plugin; internal/remote), drawn as an iPod classic, as the
// GTK app's. A session's goroutine owns the USB interface
// (remote.Session); the iPod's front is painted in software
// (remote.Paint) into a DIB section, the text over it with GDI.

const screenClass = "wheelhouse.screen"

var (
	procCreateCompatibleDC = gdi32.NewProc("CreateCompatibleDC")
	procCreateDIBSection   = gdi32.NewProc("CreateDIBSection")
	procBitBlt             = gdi32.NewProc("BitBlt")
	procDeleteDC           = gdi32.NewProc("DeleteDC")
	procSetCapture         = user32.NewProc("SetCapture")
	procReleaseCapture     = user32.NewProc("ReleaseCapture")
	procKillTimer          = user32.NewProc("KillTimer")
	procGetKeyState        = user32.NewProc("GetKeyState")
)

const (
	wmKeyDown        = 0x0100
	wmKeyUp          = 0x0101
	wmMouseMove      = 0x0200
	wmLButtonDown    = 0x0201
	wmLButtonUp      = 0x0202
	wmCaptureChanged = 0x0215
	mkLButton        = 0x1
	srcCopy          = 0x00CC0020

	screenWatchdog = 1 // the screen window's timer
)

// screenKeys are the keys the window takes (remote.KeyRows, KeyButton).
var screenKeys = map[uintptr]remote.Key{
	0x26: remote.KeyUp, 0x28: remote.KeyDown, 0x25: remote.KeyLeft, 0x27: remote.KeyRight,
	0x0D: remote.KeyEnter, 0x1B: remote.KeyEscape, 0x08: remote.KeyEscape, // Escape, Backspace
	0x20: remote.KeySpace, 0x21: remote.KeyPageUp, 0x22: remote.KeyPageDown,
}

const vkControl = 0x11

// screenWindow is the open iPod Screen window (one at a time).
type screenWindow struct {
	hwnd    uintptr
	events  chan remote.Event
	stop    chan struct{}
	alive   atomic.Int64 // when the iPod last answered (UnixNano)
	gesture remote.Gesture
	scroll  remote.Scroll
	held    map[uintptr]string // the button each key held down presses
	pressed string             // drawn pressed: the gesture's or a key's

	frame            *image.RGBA // the iPod's last picture
	message, caption string      // with no picture, what its screen says; the details under it

	// The drawing: the front painted for a size and a pressed button, the
	// DIB section it goes into, and the fonts by height.
	layout   remote.Layout
	shell    *image.RGBA
	shellFor struct {
		w, h    int
		pressed string
	}
	memDC, dib uintptr
	bits       []byte
	dibW, dibH int
	fonts      map[int32]uintptr
}

var screenWin *screenWindow

// openScreen opens the iPod Screen window, or brings it to the front.
func (w *window) openScreen() {
	if s := screenWin; s != nil {
		call(procShowWindow, s.hwnd, swShowNormal)
		call(procSetForegroundWindow, s.hwnd)
		return
	}
	s := &screenWindow{events: make(chan remote.Event, 256), stop: make(chan struct{}),
		held: map[uintptr]string{}, fonts: map[int32]uintptr{}, message: "Looking for the iPod…"}
	// The iPod at its screen's own size (a pixel for each of the screen's
	// at 100%), and the two captions below it.
	r := rect{0, 0, int32(w.s(int(math.Ceil((remote.BodyWidth + 4) * 320 / remote.ScreenWidth)))),
		int32(w.s(int(math.Ceil((remote.BodyHeight+4)*320/remote.ScreenWidth)) + screenFooter))}
	call(procAdjustWindowRectExForDpi, ptr(&r), wsOverlappedWindow, 0, 0, uintptr(w.dpi))
	screenWin = s
	s.hwnd = call(procCreateWindowExW, 0, ptrString(screenClass), ptrString("iPod Screen"),
		wsOverlappedWindow, cwUseDefault, cwUseDefault, uintptr(r.Right-r.Left), uintptr(r.Bottom-r.Top),
		0, 0, w.instance, 0)
	if s.hwnd == 0 {
		diag("iPod Screen: CreateWindowEx failed: %v", syscall.GetLastError())
		screenWin = nil
		return
	}
	if len(w.icons) > 1 {
		sendMessage(s.hwnd, wmSetIcon, 1, w.icons[0])
		sendMessage(s.hwnd, wmSetIcon, 0, w.icons[1])
	}
	call(procSetTimer, s.hwnd, screenWatchdog, 1000, 0)

	show := func(img *image.RGBA) {
		s.alive.Store(time.Now().UnixNano())
		w.post(func() {
			if screenWin != s {
				return
			}
			s.frame, s.message = img, ""
			s.invalidate()
		})
	}
	say := func(screen, caption string, _ bool) {
		w.post(func() {
			if screenWin != s {
				return
			}
			s.caption = caption
			if screen != "" {
				s.frame, s.message = nil, screen
			}
			s.invalidate()
		})
	}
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
		screen, caption, access := device.ScreenAdvice(err, false)
		if access { // Windows binds its own WinUSB driver to the iPod's screen interface
			screen = "No USB access\nWindows didn't let WheelHouse open the iPod's screen: connect it again."
		}
		return screen, caption, access
	}
	go remote.Session{Open: open, Show: show, Say: say, Advice: advice}.Run(s.events, s.stop)
	call(procShowWindow, s.hwnd, swShowNormal)
	call(procSetForegroundWindow, s.hwnd)
}

// screenFooter: the room under the iPod for the two captions (dip).
const screenFooter = 52

func (s *screenWindow) invalidate() { call(procInvalidateRect, s.hwnd, 0, 0) }

// send hands an event to the session (dropped if the iPod is behind).
func (s *screenWindow) send(e remote.Event) {
	select {
	case s.events <- e:
	default:
	}
}

// follow redraws when the gesture's pressed button changed.
func (s *screenWindow) follow() {
	if s.pressed != s.gesture.Pressed {
		s.pressed = s.gesture.Pressed
		s.invalidate()
	}
}

func (s *screenWindow) proc(m uint32, wp, lp uintptr) (uintptr, bool) {
	pointer := func() (float64, float64) { // the mouse, in millimetres of the front
		return s.layout.ToMM(float64(int16(loword(lp))), float64(int16(hiword(lp))))
	}
	switch m {
	case wmEraseBkgnd:
		return 1, true
	case wmPaint:
		var ps paintStruct
		hdc := call(procBeginPaint, s.hwnd, ptr(&ps))
		s.paint(hdc)
		call(procEndPaint, s.hwnd, ptr(&ps))
		return 0, true
	case wmSize:
		s.invalidate()
		return 0, true
	case wmGetMinMaxInfo:
		mm := at[minMaxInfo](lp)
		mm.MinTrackSize = point{int32(app.s(220)), int32(app.s(380))}
		return 0, true
	case wmDpiChanged:
		r := at[rect](lp)
		call(procSetWindowPos, s.hwnd, 0, uintptr(r.Left), uintptr(r.Top),
			uintptr(r.Right-r.Left), uintptr(r.Bottom-r.Top), swpNoZOrder|swpNoActivate)
		s.invalidate()
		return 0, true
	case wmLButtonDown:
		call(procSetCapture, s.hwnd)
		x, y := pointer()
		s.gesture.Begin(x, y, s.send)
		s.follow()
		return 0, true
	case wmMouseMove:
		if wp&mkLButton != 0 {
			x, y := pointer()
			s.gesture.Move(x, y, s.send)
			s.follow()
		}
		return 0, true
	case wmLButtonUp:
		s.gesture.End(s.send)
		s.follow()
		call(procReleaseCapture)
		return 0, true
	case wmCaptureChanged:
		s.gesture.End(s.send) // nothing after a button up
		s.follow()
		return 0, true
	case wmMouseWheel:
		// WHEEL_DELTA (120) a notch, up positive; a precision touchpad's in
		// smaller parts. Down the list is the wheel clockwise.
		if steps := s.scroll.Add(-float64(int16(hiword(wp)))/120, false); steps != 0 {
			s.send(remote.Event{Steps: steps})
		}
		return 0, true
	case wmKeyDown, wmKeyUp:
		down := m == wmKeyDown
		k, ok := screenKeys[wp]
		if !ok {
			return 0, false
		}
		if rows := remote.KeyRows(k); rows != 0 {
			if down {
				s.send(remote.Event{Steps: rows * remote.WheelStep, Keys: true})
			}
			return 0, true
		}
		button, held := s.held[wp]
		if held == down { // the key's auto-repeat, or a key let go that wasn't pressed here
			return 0, true
		}
		if down {
			ctrl := int16(call(procGetKeyState, vkControl)) < 0
			button = remote.KeyButton(k, ctrl)
			s.held[wp], s.pressed = button, button
		} else {
			delete(s.held, wp)
			s.pressed = ""
		}
		s.send(remote.Event{Button: button, Down: down})
		s.invalidate()
		return 0, true
	case wmTimer:
		if wp == screenWatchdog && s.frame != nil &&
			time.Since(time.Unix(0, s.alive.Load())) > remote.QuietAfter {
			s.frame, s.message = nil, "The iPod is not answering\nIs it still connected?"
			s.invalidate()
		}
		return 0, true
	case wmClose:
		close(s.stop)
		call(procKillTimer, s.hwnd, screenWatchdog)
		screenWin = nil
		call(procDestroyWindow, s.hwnd)
		s.free()
		return 0, true
	}
	return 0, false
}

// free deletes the drawing's GDI objects.
func (s *screenWindow) free() {
	if s.memDC != 0 {
		call(procDeleteDC, s.memDC)
	}
	if s.dib != 0 {
		call(procDeleteObject, s.dib)
	}
	for _, f := range s.fonts {
		call(procDeleteObject, f)
	}
	s.memDC, s.dib, s.bits, s.fonts = 0, 0, nil, map[int32]uintptr{}
}

// font is Segoe UI at height pixels (weight 400 or 600).
func (s *screenWindow) font(height int32, weight int32) uintptr {
	key := height*1000 + weight
	if f := s.fonts[key]; f != 0 {
		return f
	}
	lf := logFont{Height: -height, Weight: weight, Quality: 5}
	copy(lf.FaceName[:31], syscall.StringToUTF16("Segoe UI"))
	f := call(procCreateFontIndirectW, ptr(&lf))
	s.fonts[key] = f
	return f
}

// paint draws the window: the iPod's front (painted again only for a new
// size or button), its picture or what its screen says, the captions.
func (s *screenWindow) paint(hdc uintptr) {
	var r rect
	call(procGetClientRect, s.hwnd, ptr(&r))
	W, H := int(r.Right), int(r.Bottom)
	if W <= 0 || H <= 0 {
		return
	}
	footer := app.s(screenFooter)
	s.layout = remote.Fit(float64(W), float64(max(1, H-footer)), 1.0)
	bg := uint32(call(procGetSysColor, colorWindow)) // 0x00BBGGRR
	if s.shell == nil || s.shellFor.w != W || s.shellFor.h != H || s.shellFor.pressed != s.pressed {
		s.shell = image.NewRGBA(image.Rect(0, 0, W, H))
		remote.Paint(s.shell, s.layout, remote.Look{Shell: remote.SilverShell, Pressed: s.pressed,
			Background: remote.Colour{R: float64(bg&0xff) / 255, G: float64(bg>>8&0xff) / 255,
				B: float64(bg>>16&0xff) / 255, A: 1}})
		s.shellFor.w, s.shellFor.h, s.shellFor.pressed = W, H, s.pressed
	}
	img := s.shell
	if s.frame != nil {
		img = image.NewRGBA(s.shell.Rect)
		copy(img.Pix, s.shell.Pix)
		remote.PaintScreen(img, s.layout, s.frame)
	}

	// The DIB section, top-down BGRA, for this size.
	if s.dib == 0 || s.dibW != W || s.dibH != H {
		if s.memDC == 0 {
			s.memDC = call(procCreateCompatibleDC, hdc)
		}
		if s.dib != 0 {
			call(procDeleteObject, s.dib)
		}
		bmi := bitmapInfoHeader{Size: 40, Width: int32(W), Height: -int32(H), Planes: 1, BitCount: 32}
		var bits unsafe.Pointer
		s.dib = call(procCreateDIBSection, hdc, ptr(&bmi), 0, ptr(&bits), 0, 0)
		if s.dib == 0 || bits == nil {
			diag("iPod Screen: CreateDIBSection failed: %v", syscall.GetLastError())
			s.dib = 0
			return
		}
		s.bits = unsafe.Slice((*byte)(bits), W*H*4)
		s.dibW, s.dibH = W, H
		call(procSelectObject, s.memDC, s.dib)
	}
	for i := 0; i < len(s.bits); i += 4 {
		s.bits[i], s.bits[i+1], s.bits[i+2], s.bits[i+3] = img.Pix[i+2], img.Pix[i+1], img.Pix[i], 255
	}

	dc := s.memDC
	call(procSetBkMode, dc, transparent)
	// MENU, on the wheel.
	mx, my, mh, mc := remote.MenuLabel(s.layout, remote.SilverShell)
	call(procSelectObject, dc, s.font(int32(math.Round(mh)), 600))
	call(procSetTextColor, dc, uintptr(colourRef(mc)))
	text(dc, "MENU", rect{int32(mx - mh*4), int32(my - mh), int32(mx + mh*4), int32(my + mh)}, dtCenter|dtSingleLine|dtVCenter)
	// What the screen says while there is no picture.
	if s.frame == nil && s.message != "" {
		sx, sy, sw, sh := s.layout.Screen()
		lines := strings.SplitN(s.message, "\n", 2)
		big, small := int32(math.Max(8, sh/11)), int32(math.Max(7, sh/15))
		box := rect{int32(sx + sw*0.08), 0, int32(sx + sw*0.92), 0}
		call(procSetTextColor, dc, uintptr(colourRef(remote.MessageInk)))
		heights := []int{}
		for i, l := range lines {
			f := s.font(small, 400)
			if i == 0 {
				f = s.font(big, 600)
			}
			call(procSelectObject, dc, f)
			c := box
			call(procDrawTextW, dc, uintptr(unsafe.Pointer(utf16(l))), ^uintptr(0), ptr(&c),
				dtCalcRect|dtWordBreak|dtNoPrefix|dtCenter)
			heights = append(heights, int(c.Bottom-c.Top))
		}
		total := 0
		for _, h := range heights {
			total += h + int(small)/2
		}
		y := int32(sy + (sh-float64(total))/2)
		for i, l := range lines {
			f := s.font(small, 400)
			if i == 0 {
				f = s.font(big, 600)
			}
			call(procSelectObject, dc, f)
			c := rect{box.Left, y, box.Right, y + int32(heights[i])}
			text(dc, l, c, dtCenter|dtWordBreak)
			y += int32(heights[i]) + small/2
		}
	}
	// Under the iPod: the details, and how to work it.
	call(procSetTextColor, dc, uintptr(cDim.rgb()))
	cap := int32(app.s(12))
	call(procSelectObject, dc, s.font(cap, 400))
	bottom := int32(H) - int32(app.s(6))
	hint := "Drag round the wheel's ring, or scroll\n↑ ↓ move   → open   ← back   Space play"
	text(dc, hint, rect{int32(app.s(8)), bottom - 2*cap - int32(app.s(4)), int32(W - app.s(8)), bottom}, dtCenter|dtWordBreak)
	if s.caption != "" {
		text(dc, s.caption, rect{int32(app.s(8)), bottom - 4*cap - int32(app.s(8)), int32(W - app.s(8)),
			bottom - 2*cap - int32(app.s(4))}, dtCenter|dtWordBreak)
	}
	call(procBitBlt, hdc, 0, 0, uintptr(W), uintptr(H), dc, 0, 0, srcCopy)
}

const dtVCenter = 0x4

// text draws s in r.
func text(dc uintptr, s string, r rect, flags uintptr) {
	call(procDrawTextW, dc, uintptr(unsafe.Pointer(utf16(s))), ^uintptr(0), ptr(&r), flags|dtNoPrefix)
}

// colourRef is c as GDI's 0x00BBGGRR.
func colourRef(c remote.Colour) uint32 {
	return uint32(c.R*255+0.5) | uint32(c.G*255+0.5)<<8 | uint32(c.B*255+0.5)<<16
}

type bitmapInfoHeader struct {
	Size                       uint32
	Width, Height              int32
	Planes, BitCount           uint16
	Compression, SizeImage     uint32
	XPelsPerMeter, YPelsPerMtr int32
	ClrUsed, ClrImportant      uint32
}
