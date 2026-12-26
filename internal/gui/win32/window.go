// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package win32

import (
	"errors"
	"math"
	"os"
	"runtime"
	"strconv"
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

	topBar  = 48 // dip: Back and the page's title (not on the start page)
	footBar = 60 // dip: the bar with a page's buttons
)

// window is the app's one window: a top bar (Back, the page's title) over
// the page on top of the navigation stack.
type window struct {
	hwnd     uintptr
	instance uintptr
	dpi      int
	asDPI    int // the demo: this DPI, whatever the display\'s
	fonts    [nFonts]uintptr
	icons    []uintptr // the window's icons, freed on a DPI change
	back     *control
	heading  *control
	dialog   *dialog // the open one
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
	icc := struct{ Size, ICC uint32 }{8, 0x4000 | 0x20 | 0xFF} // standard, progress, Win95 classes
	call(procInitCommonControlsEx, ptr(&icc))
	startDrawing()
	readTheme()
	dressMenus()

	w := &window{be: logged(realBackend()), demo: demo, timers: map[uintptr]func(){}, nextID: 1000}
	if demo {
		w.be = demoBackend
	}
	app = w
	w.instance = call(procGetModuleHandleW, 0)
	proc := syscall.NewCallback(wndProc)
	cursor := call(procLoadCursorW, 0, idcArrow)
	for _, name := range []string{mainClass, pageClass, paintClass, dialogClass, screenClass} {
		wc := wndClassEx{WndProc: proc, Instance: w.instance, Cursor: cursor, ClassName: utf16(name)}
		wc.Size = uint32(unsafe.Sizeof(wc))
		if name == mainClass || name == screenClass {
			wc.Icon = call(procLoadImageW, w.instance, iconID, imageIcon, 0, 0, 0x40) // LR_DEFAULTSIZE
		}
		call(procRegisterClassExW, ptr(&wc))
	}

	// 600 x 720 dip: fits a laptop screen; longer pages scroll.
	dpi := int(call(procGetDpiForSystem))
	if d, err := strconv.Atoi(os.Getenv("WHEELHOUSE_GUI_DPI")); demo && err == nil {
		dpi, w.asDPI = d, d // for the screenshots: as on a display of this scale
	}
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
	if w.asDPI != 0 {
		w.dpi = w.asDPI
	}
	w.makeFonts()
	dressFrame(w.hwnd)
	w.back = w.addTo(w.hwnd, kGlyph, "Back", fIcon, cText)
	w.back.value = glyphBack
	w.back.onClick = w.pop
	w.heading = w.addTo(w.hwnd, kLabel, "", fHeading, cText)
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
	// Windows 11's sizes (14, 12, 20), as much larger as the message font is
	// than its usual 12 (Settings › Accessibility › Text size).
	scale := max(float64(-ncm.MessageFont.Height)*96/12/float64(w.dpi), 1)
	base := logFont{Weight: 400, CharSet: 1, Quality: 5} // ClearType
	icons := w.firstFace("Segoe Fluent Icons", "Segoe MDL2 Assets")
	mk := func(dip float64, weight int32, face string) uintptr {
		lf := base
		lf.Height = -int32(math.Round(dip * scale * float64(w.dpi) / 96))
		lf.Weight = weight
		copy(lf.FaceName[:31], syscall.StringToUTF16(face))
		return call(procCreateFontIndirectW, ptr(&lf))
	}
	w.fonts[fBody] = mk(14, 400, "Segoe UI")
	w.fonts[fBold] = mk(14, 600, "Segoe UI Semibold")
	w.fonts[fHeading] = mk(20, 600, "Segoe UI Semibold")
	w.fonts[fCaption] = mk(12, 400, "Segoe UI")
	w.fonts[fMono] = mk(13, 400, "Consolas")
	w.fonts[fIcon] = mk(16, 400, icons)

	for _, ic := range w.icons {
		call(procDestroyIcon, ic)
	}
	big := call(procGetSystemMetricsForDpi, smCxIcon, uintptr(w.dpi))
	small := call(procGetSystemMetricsForDpi, smCxSmIcon, uintptr(w.dpi))
	ib := call(procLoadImageW, w.instance, iconID, imageIcon, big, big, 0)
	is := call(procLoadImageW, w.instance, iconID, imageIcon, small, small, 0)
	w.icons = []uintptr{ib, is}
	sendMessage(w.hwnd, wmSetIcon, 1, ib)
	sendMessage(w.hwnd, wmSetIcon, 0, is)
}

// firstFace is the first of the fonts this Windows has.
func (w *window) firstFace(faces ...string) string {
	hdc := call(procGetDC, 0)
	defer call(procReleaseDC, 0, hdc)
	for _, face := range faces {
		lf := logFont{Height: -20, CharSet: 1}
		copy(lf.FaceName[:31], syscall.StringToUTF16(face))
		f := call(procCreateFontIndirectW, ptr(&lf))
		old := call(procSelectObject, hdc, f)
		var got [64]uint16
		call(procGetTextFaceW, hdc, uintptr(len(got)), uintptr(unsafe.Pointer(&got[0])))
		call(procSelectObject, hdc, old)
		call(procDeleteObject, f)
		if syscall.UTF16ToString(got[:]) == face {
			return face
		}
	}
	return faces[len(faces)-1]
}

// setFonts gives every control the font of its role (after a DPI change).
func (w *window) setFonts() {
	for _, c := range byHwnd {
		sendMessage(c.hwnd, wmSetFont, w.fonts[c.font], 1)
		c.dress() // the margins go with the font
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
		t.show(false)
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
	p.show(true)
	p.layout()
	w.updateBar()
}

// updateBar shows the page's title, and Back where going back is allowed.
func (w *window) updateBar() {
	p := w.top()
	if p == nil {
		return
	}
	w.heading.set(p.title)
	show(w.heading.hwnd, !p.isRoot)
	show(w.back.hwnd, !p.isRoot && !w.running)
	w.sizeChildren()
}

func (w *window) setTitle(p *page, title string) {
	p.title = title
	if w.isTop(p) {
		w.heading.set(title)
	}
}

// sizeChildren places the top bar, the page and the bar under it.
func (w *window) sizeChildren() {
	p := w.top()
	if p == nil {
		return
	}
	var r rect
	call(procGetClientRect, w.hwnd, ptr(&r))
	s := w.s
	place := func(hwnd uintptr, x, y, width, height int) {
		call(procSetWindowPos, hwnd, 0, uintptr(x), uintptr(y), uintptr(max(width, 0)), uintptr(max(height, 0)), swpNoZOrder|swpNoActivate)
	}
	W, H := int(r.Right), int(r.Bottom)
	top, foot := s(8), 0
	if !p.isRoot {
		top = s(topBar)
		x := s(24)
		if !w.running {
			place(w.back.hwnd, s(8), s(8), s(36), s(32))
			x = s(52)
		}
		place(w.heading.hwnd, x, s(10), W-x-s(16), s(30))
	}
	if p.foot != nil {
		foot = s(footBar)
		place(p.foot.hwnd, 0, H-foot, W, foot)
		p.foot.layout()
	}
	place(p.hwnd, 0, top, W, H-top-foot)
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
	} else if w != nil && w.dialog != nil && hwnd == w.dialog.hwnd {
		switch m {
		case wmPaint:
			w.dialog.paint(w)
			return 0
		case wmEraseBkgnd:
			return 1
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
			buffered(hdc, r, func(dc uintptr) {
				fill(dc, r, c.bg())
				c.paint(dc, r)
			})
			call(procEndPaint, hwnd, ptr(&ps))
			return 0
		}
	}
	return call(procDefWindowProcW, hwnd, uintptr(m), wp, lp)
}

func (w *window) mainProc(m uint32, wp, lp uintptr) (uintptr, bool) {
	switch m {
	case wmEraseBkgnd:
		var r rect
		call(procGetClientRect, w.hwnd, ptr(&r))
		fill(wp, r, theme.bg)
		return 1, true
	case wmSettingChange, wmSysColorChange:
		w.retheme()
		return 0, false
	case wmNotify:
		return w.onCustomDraw(lp)
	case wmSize:
		w.sizeChildren()
		if p := w.top(); p != nil {
			p.layout()
		}
		w.closeDialogPicture()
		w.sizeDialog()
		return 0, true
	case wmGetMinMaxInfo:
		mm := at[minMaxInfo](lp)
		mm.MinTrackSize = point{int32(w.s(440)), int32(w.s(420))}
		if w.asDPI != 0 {
			mm.MaxTrackSize = point{8000, 8000} // larger than the runner's screen
		}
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
		w.sizeDialog()
		return 0, true
	case wmClose:
		diag("close asked (running %v)", w.running)
		if w.running {
			if w.dialog == nil {
				w.ask("WheelHouse is working on the iPod", "Wait until it is done, or stop it where that is possible.", choice{text: "OK", main: true})
			}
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
		if loword(wp) == idCancel { // Escape
			if d := w.dialog; d != nil {
				d.cancel()
			} else {
				w.pop()
			}
			return 0, true
		}
		if c := controls[uint16(loword(wp))]; c != nil && hiword(wp) == bnClicked && c.onClick != nil {
			c.onClick()
			return 0, true
		}
	case wmCtlColorStatic, wmCtlColorBtn:
		return colorFor(wp, lp), true
	}
	return 0, false
}

func (p *page) proc(m uint32, wp, lp uintptr) (uintptr, bool) {
	switch m {
	case wmEraseBkgnd:
		var r rect
		call(procGetClientRect, p.hwnd, ptr(&r))
		fill(wp, r, p.bg())
		if p.isFoot {
			r.Bottom = 1
			fill(wp, r, theme.cardLine)
		}
		return 1, true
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
		if at[nmhdr](lp).Code == nmCustomDraw {
			return p.w.onCustomDraw(lp)
		}
		return 0, true
	case wmCtlColorStatic, wmCtlColorBtn, wmCtlColorEdit:
		return colorFor(wp, lp), true
	}
	return 0, false
}

// colorFor answers WM_CTLCOLOR*: the control's background and its text's
// colour.
func colorFor(hdc, hwnd uintptr) uintptr {
	color, bg := cText.rgb(), theme.bg
	if c := byHwnd[hwnd]; c != nil {
		color, bg = c.color.rgb(), c.bg()
		if c.kind == kLog {
			bg = theme.card
		}
	}
	call(procSetTextColor, hdc, uintptr(color))
	call(procSetBkColor, hdc, uintptr(bg))
	return brush(bg)
}

const idCancel = 2 // IDCANCEL: what IsDialogMessage makes of Escape
