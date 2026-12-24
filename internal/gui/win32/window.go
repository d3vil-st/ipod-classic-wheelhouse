// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package win32

import (
	"errors"
	"os"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/platform"
)

const (
	mainClass  = "wheelhouse.main"
	pageClass  = "wheelhouse.page"
	paintClass = "wheelhouse.paint"

	iconID = 1 // tools/winres: the icon group

	topBar = 52 // dip: the back button and the page title
)

// window is the app's one window: a top bar (Back, the page's title) over
// the page on top of the navigation stack.
type window struct {
	hwnd     uintptr
	instance uintptr
	dpi      int
	fonts    [nFonts]uintptr
	icons    []uintptr // the window's icons, freed on a DPI change
	logo     uintptr   // the welcome page's icon, at its size
	back     uintptr
	heading  uintptr
	stack    []*page
	nextID   uint16
	running  bool // a flow is writing to the iPod: no going back, no closing
	flows    int  // flows ended: the start page reads the iPod again after one
	be       backend
	demo     bool

	mu    sync.Mutex
	queue []func()

	timers map[uintptr]func()
}

var app *window

const backID = 1000

// Run opens the window and runs the message loop until it closes. It
// returns the process exit code.
//
// WHEELHOUSE_GUI_DEMO=1 runs it against a simulated iPod (demo.go); =shots
// also clicks through the install, saving the homepage's screenshots
// (shots.go).
func Run() int {
	runtime.LockOSThread() // windows belong to the thread that made them
	openDiag()
	defer recoverCrash(0)
	demo := os.Getenv("WHEELHOUSE_GUI_DEMO") != ""
	diag("demo %v, args %q", demo, os.Args[1:])
	if !demo {
		err := platform.HoldInstanceLock()
		diag("instance lock: %v", err)
		if errors.Is(err, platform.ErrAlreadyRunning) {
			messageBox(0, "WheelHouse is already running",
				"Another WheelHouse is using the iPod: on the command line, or another copy of it. "+
					"Only one may use the iPod at a time. Close it, then open WheelHouse again.", mbIconWarning)
			return 1
		}
	}
	icc := struct{ Size, ICC uint32 }{8, 0x4000 | 0x20 | 0x8000 | 0xFF} // standard, progress, link, Win95 classes
	call(procInitCommonControlsEx, ptr(&icc))

	w := &window{be: logged(realBackend()), demo: demo, timers: map[uintptr]func(){}, nextID: 1000}
	if demo {
		w.be = demoBackend
	}
	app = w
	w.instance = call(procGetModuleHandleW, 0)
	proc := syscall.NewCallback(wndProc)
	cursor := call(procLoadCursorW, 0, idcArrow)
	background := call(procGetSysColorBrush, colorWindow)
	for _, name := range []string{mainClass, pageClass, paintClass, screenClass} {
		wc := wndClassEx{WndProc: proc, Instance: w.instance, Cursor: cursor,
			Background: background, ClassName: utf16(name)}
		wc.Size = uint32(unsafe.Sizeof(wc))
		if name == mainClass || name == screenClass {
			wc.Icon = call(procLoadImageW, w.instance, iconID, imageIcon, 0, 0, 0x40) // LR_DEFAULTSIZE
		}
		call(procRegisterClassExW, ptr(&wc))
	}

	// 600 x 720 dip: fits a laptop screen; longer pages scroll.
	dpi := int(call(procGetDpiForSystem))
	r := rect{0, 0, int32(600 * dpi / 96), int32(720 * dpi / 96)}
	call(procAdjustWindowRectExForDpi, ptr(&r), wsOverlappedWindow, 0, 0, uintptr(dpi))
	w.hwnd = call(procCreateWindowExW, wsExControlParent,
		uintptr(unsafe.Pointer(utf16(mainClass))), uintptr(unsafe.Pointer(utf16("WheelHouse"))),
		wsOverlappedWindow|wsClipChildren, cwUseDefault, cwUseDefault,
		uintptr(r.Right-r.Left), uintptr(r.Bottom-r.Top), 0, 0, w.instance, 0)
	if w.hwnd == 0 {
		diag("CreateWindowEx failed: %v", syscall.GetLastError())
		return 1
	}
	w.dpi = int(call(procGetDpiForWindow, w.hwnd))
	w.makeFonts()
	w.back = call(procCreateWindowExW, 0, uintptr(unsafe.Pointer(utf16("BUTTON"))),
		uintptr(unsafe.Pointer(utf16("‹ Back"))), wsChild|wsTabStop|bsPushButton,
		0, 0, 0, 0, w.hwnd, backID, w.instance, 0)
	w.heading = call(procCreateWindowExW, 0, uintptr(unsafe.Pointer(utf16("STATIC"))), 0,
		wsChild|wsVisible|ssLeft|ssNoPrefix, 0, 0, 0, 0, w.hwnd, 0, w.instance, 0)
	w.setFonts()
	if dpi != w.dpi { // opened on another monitor than the primary
		w.resizeFor(dpi)
	}

	w.push(w.welcomePage())
	call(procShowWindow, w.hwnd, swShowNormal)
	call(procSetForegroundWindow, w.hwnd)
	diag("window shown (dpi %d)", w.dpi)
	if os.Getenv("WHEELHOUSE_GUI_DEMO") == "shots" {
		w.autoplayShots()
	}

	var m msg
	for {
		r := int32(call(procGetMessageW, ptr(&m), 0, 0, 0))
		if r <= 0 {
			if r < 0 {
				diag("GetMessage failed: %v", syscall.GetLastError())
			} else {
				diag("message loop ended (WM_QUIT %d)", m.WParam)
			}
			break
		}
		if call(procIsDialogMessageW, w.hwnd, ptr(&m)) != 0 { // Tab, arrows, Space
			continue
		}
		call(procTranslateMessage, ptr(&m))
		call(procDispatchMessageW, ptr(&m))
	}
	return 0
}

// s scales dip to the window's pixels.
func (w *window) s(dip int) int { return dip * w.dpi / 96 }

// post runs f on the window's thread (flows report from their own).
func (w *window) post(f func()) {
	w.mu.Lock()
	w.queue = append(w.queue, f)
	w.mu.Unlock()
	call(procPostMessageW, w.hwnd, wmApp, 0, 0)
}

func (w *window) drain() {
	w.mu.Lock()
	q := w.queue
	w.queue = nil
	w.mu.Unlock()
	for _, f := range q {
		f()
	}
}

// every runs f on the window's thread every ms milliseconds.
func (w *window) every(id uintptr, ms int, f func()) {
	w.timers[id] = f
	call(procSetTimer, w.hwnd, id, uintptr(ms), 0)
}

func (w *window) makeFonts() {
	for i, f := range w.fonts {
		if f != 0 {
			call(procDeleteObject, f)
			w.fonts[i] = 0
		}
	}
	var ncm nonClientMetrics
	ncm.Size = uint32(unsafe.Sizeof(ncm))
	call(procSystemParametersInfoForDpi, spiGetNonClientMetrics, uintptr(ncm.Size), ptr(&ncm), 0, uintptr(w.dpi))
	base := ncm.MessageFont
	if base.Height == 0 {
		base.Height = int32(-12 * w.dpi / 96)
		copy(base.FaceName[:], syscall.StringToUTF16("Segoe UI"))
	}
	base.Height = base.Height * 11 / 10 // a touch larger than the 9 pt default: easier reading
	base.Quality = 5                    // ClearType
	mk := func(scale float64, weight int32, face string) uintptr {
		lf := base
		lf.Height = int32(float64(base.Height) * scale)
		if weight != 0 {
			lf.Weight = weight
		}
		if face != "" {
			lf.FaceName = [32]uint16{}
			copy(lf.FaceName[:31], syscall.StringToUTF16(face))
		}
		return call(procCreateFontIndirectW, ptr(&lf))
	}
	w.fonts[fBody] = mk(1, 0, "")
	w.fonts[fBold] = mk(1, 600, "")
	w.fonts[fHeading] = mk(1.3, 600, "")
	w.fonts[fTitle] = mk(2.1, 600, "")
	w.fonts[fCaption] = mk(0.9, 0, "")
	w.fonts[fMono] = mk(1, 0, "Consolas")
	w.fonts[fSymbol] = mk(1.1, 0, "Segoe UI Symbol")

	for _, ic := range w.icons {
		call(procDestroyIcon, ic)
	}
	big := call(procGetSystemMetricsForDpi, smCxIcon, uintptr(w.dpi))
	small := call(procGetSystemMetricsForDpi, smCxSmIcon, uintptr(w.dpi))
	ib := call(procLoadImageW, w.instance, iconID, imageIcon, big, big, 0)
	is := call(procLoadImageW, w.instance, iconID, imageIcon, small, small, 0)
	w.logo = call(procLoadImageW, w.instance, iconID, imageIcon, uintptr(w.s(56)), uintptr(w.s(56)), 0)
	w.icons = []uintptr{ib, is, w.logo}
	sendMessage(w.hwnd, wmSetIcon, 1, ib)
	sendMessage(w.hwnd, wmSetIcon, 0, is)
}

// setFonts gives every control the font of its role (after a DPI change).
func (w *window) setFonts() {
	sendMessage(w.back, wmSetFont, w.fonts[fBody], 1)
	sendMessage(w.heading, wmSetFont, w.fonts[fHeading], 1)
	for _, c := range byHwnd {
		sendMessage(c.hwnd, wmSetFont, w.fonts[c.font], 1)
	}
}

// resizeFor keeps the window's size in dip when its DPI is not the one
// it was made for.
func (w *window) resizeFor(old int) {
	var r rect
	call(procGetClientRect, w.hwnd, ptr(&r))
	r.Right = r.Right * int32(w.dpi) / int32(old)
	r.Bottom = r.Bottom * int32(w.dpi) / int32(old)
	call(procAdjustWindowRectExForDpi, ptr(&r), wsOverlappedWindow, 0, 0, uintptr(w.dpi))
	call(procSetWindowPos, w.hwnd, 0, 0, 0, uintptr(r.Right-r.Left), uintptr(r.Bottom-r.Top),
		swpNoMove|swpNoZOrder|swpNoActivate)
}

// --- navigation ---------------------------------------------------------

func (w *window) top() *page {
	if len(w.stack) == 0 {
		return nil
	}
	return w.stack[len(w.stack)-1]
}

func (w *window) isTop(p *page) bool { return w.top() == p }

func (w *window) push(p *page) {
	if t := w.top(); t != nil {
		show(t.hwnd, false)
	}
	if len(w.stack) == 0 {
		p.isRoot = true
	}
	w.stack = append(w.stack, p)
	w.showTop()
}

func (w *window) pop() {
	if w.running || len(w.stack) <= 1 {
		return
	}
	w.close(w.top())
	w.stack = w.stack[:len(w.stack)-1]
	w.showTop()
}

func (w *window) popToRoot() {
	for len(w.stack) > 1 {
		w.close(w.top())
		w.stack = w.stack[:len(w.stack)-1]
	}
	w.showTop()
}

func (w *window) close(p *page) {
	if p.onClose != nil {
		p.onClose()
	}
	p.forget()
	call(procDestroyWindow, p.hwnd)
}

func (w *window) showTop() {
	p := w.top()
	w.sizeChildren()
	show(p.hwnd, true)
	p.layout()
	w.updateBar()
}

// updateBar shows the page's title, and Back where going back is allowed.
func (w *window) updateBar() {
	p := w.top()
	if p == nil {
		return
	}
	setText(w.heading, p.title)
	show(w.back, len(w.stack) > 1 && !w.running)
	w.sizeChildren()
}

func (w *window) setTitle(p *page, title string) {
	p.title = title
	if w.isTop(p) {
		setText(w.heading, title)
	}
}

// sizeChildren places the top bar and the page.
func (w *window) sizeChildren() {
	var r rect
	call(procGetClientRect, w.hwnd, ptr(&r))
	s := w.s
	x := s(16)
	if len(w.stack) > 1 && !w.running {
		call(procSetWindowPos, w.back, 0, uintptr(s(12)), uintptr(s(10)), uintptr(s(84)), uintptr(s(32)), swpNoZOrder)
		x = s(108)
	}
	call(procSetWindowPos, w.heading, 0, uintptr(x), uintptr(s(14)), uintptr(max(int(r.Right)-x-s(16), 0)),
		uintptr(s(28)), swpNoZOrder)
	if p := w.top(); p != nil {
		call(procSetWindowPos, p.hwnd, 0, 0, uintptr(s(topBar)), uintptr(r.Right),
			uintptr(max(int(r.Bottom)-s(topBar), 0)), swpNoZOrder)
	}
}

// --- messages -----------------------------------------------------------

func wndProc(hwnd uintptr, m uint32, wp, lp uintptr) uintptr {
	defer recoverCrash(m)
	w := app
	if w != nil && hwnd == w.hwnd && w.hwnd != 0 {
		if r, ok := w.mainProc(m, wp, lp); ok {
			return r
		}
	} else if s := screenWin; s != nil && hwnd == s.hwnd {
		if r, ok := s.proc(m, wp, lp); ok {
			return r
		}
	} else if p := pages[hwnd]; p != nil {
		if r, ok := p.proc(m, wp, lp); ok {
			return r
		}
	} else if c := byHwnd[hwnd]; c != nil && c.kind == kPaint {
		switch m {
		case wmEraseBkgnd:
			return 1
		case wmPaint:
			var ps paintStruct
			hdc := call(procBeginPaint, hwnd, ptr(&ps))
			var r rect
			call(procGetClientRect, hwnd, ptr(&r))
			fill(hdc, r, uint32(call(procGetSysColor, colorWindow)))
			c.paint(hdc, r)
			call(procEndPaint, hwnd, ptr(&ps))
			return 0
		}
	}
	return call(procDefWindowProcW, hwnd, uintptr(m), wp, lp)
}

func (w *window) mainProc(m uint32, wp, lp uintptr) (uintptr, bool) {
	switch m {
	case wmSize:
		w.sizeChildren()
		if p := w.top(); p != nil {
			p.layout()
		}
		return 0, true
	case wmGetMinMaxInfo:
		mm := at[minMaxInfo](lp)
		mm.MinTrackSize = point{int32(w.s(440)), int32(w.s(420))}
		return 0, true
	case wmDpiChanged:
		old := w.dpi
		w.dpi = hiword(wp)
		if w.dpi == 0 {
			w.dpi = old
		}
		w.makeFonts()
		w.setFonts()
		r := at[rect](lp)
		call(procSetWindowPos, w.hwnd, 0, uintptr(r.Left), uintptr(r.Top),
			uintptr(r.Right-r.Left), uintptr(r.Bottom-r.Top), swpNoZOrder|swpNoActivate)
		w.sizeChildren()
		if p := w.top(); p != nil {
			p.layout()
		}
		return 0, true
	case wmClose:
		diag("close asked (running %v)", w.running)
		if w.running {
			messageBox(w.hwnd, "WheelHouse", "WheelHouse is writing to the iPod: wait until it is done.", mbIconWarning)
			return 0, true
		}
		call(procDestroyWindow, w.hwnd)
		return 0, true
	case wmDestroy:
		diag("window destroyed")
		call(procPostQuitMessage, 0)
		return 0, true
	case wmMouseWheel: // over the top bar, or nothing focused: scroll the page
		if p := w.top(); p != nil {
			p.onWheel(wp)
		}
		return 0, true
	case wmApp:
		w.drain()
		return 0, true
	case wmTimer:
		if f := w.timers[wp]; f != nil {
			f()
		}
		return 0, true
	case wmCommand:
		if loword(wp) == backID {
			w.pop()
			return 0, true
		}
	case wmCtlColorStatic, wmCtlColorBtn:
		return colorFor(wp, lp), true
	}
	return 0, false
}

func (p *page) proc(m uint32, wp, lp uintptr) (uintptr, bool) {
	switch m {
	case wmSize:
		p.layout()
		return 0, true
	case wmVScroll:
		p.onVScroll(wp)
		return 0, true
	case wmMouseWheel:
		p.onWheel(wp)
		return 0, true
	case wmCommand:
		if c := controls[uint16(loword(wp))]; c != nil && hiword(wp) == bnClicked && c.onClick != nil {
			c.onClick()
		}
		return 0, true
	case wmNotify:
		nm := at[nmhdr](lp)
		if nm.Code == nmClick || nm.Code == nmReturn {
			if c := controls[uint16(nm.ID)]; c != nil && c.onClick != nil {
				c.onClick()
			}
		}
		return 0, true
	case wmCtlColorStatic, wmCtlColorBtn, wmCtlColorEdit:
		return colorFor(wp, lp), true
	}
	return 0, false
}

// colorFor answers WM_CTLCOLOR*: the window's background, and the
// control's text colour.
func colorFor(hdc, hwnd uintptr) uintptr {
	color := cText
	if c := byHwnd[hwnd]; c != nil {
		color = c.color
	}
	call(procSetTextColor, hdc, uintptr(color.rgb()))
	call(procSetBkColor, hdc, call(procGetSysColor, colorWindow))
	return call(procGetSysColorBrush, colorWindow)
}
