// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package win32

import (
	"strings"
	"unsafe"
)

// The widgets: native controls (STATIC, BUTTON, EDIT, SysLink, the
// progress bar) and two drawn here (the header, the banners), laid out
// by pages: a scrolling column of rows, each row one or more controls side
// by side. Sizes are in device-independent pixels (dip), scaled to the
// window's DPI.

type fontRole int

const (
	fBody fontRole = iota
	fBold
	fHeading
	fTitle
	fCaption
	fMono
	fSymbol
	nFonts
)

type colorRole int

const (
	cText colorRole = iota
	cDim
	cError
	cSuccess
	cWarning
	cAccent
)

func (c colorRole) rgb() uint32 {
	switch c {
	case cDim:
		return uint32(call(procGetSysColor, colorGrayText))
	case cError:
		return rgb(196, 43, 28)
	case cSuccess:
		return rgb(16, 124, 16)
	case cWarning:
		return rgb(157, 93, 0)
	case cAccent:
		return uint32(call(procGetSysColor, colorHighlight))
	}
	return uint32(call(procGetSysColor, colorWindowText))
}

type kind int

const (
	kLabel kind = iota
	kButton
	kDefButton
	kCheck
	kRadio
	kLog
	kField
	kProgress
	kLink
	kPaint
)

// control is one native window on a page.
type control struct {
	hwnd    uintptr
	id      uint16
	kind    kind
	font    fontRole
	color   colorRole
	text    string // as shown (a link's without its markup)
	height  int    // dip: a log's or a progress bar's
	page    *page
	onClick func()
	// Drawn controls: their height for a width, and their drawing.
	measure func(hdc uintptr, width int) int
	paint   func(hdc uintptr, r rect)
}

// set changes a control's text, and lays its page out again (it may wrap
// to another height).
func (c *control) set(text string) {
	if c.text == text {
		return
	}
	c.text = text
	switch c.kind {
	case kLink:
		setText(c.hwnd, "<a>"+text+"</a>")
	case kPaint:
		call(procInvalidateRect, c.hwnd, 0, 1)
	default:
		setText(c.hwnd, winText(text))
	}
	c.page.relayout()
}

func (c *control) setColor(color colorRole) {
	c.color = color
	call(procInvalidateRect, c.hwnd, 0, 1)
}

func (c *control) enable(on bool) { enable(c.hwnd, on) }

func (c *control) checked() bool { return sendMessage(c.hwnd, bmGetCheck, 0, 0) == 1 }

func (c *control) check(on bool) {
	v := uintptr(0)
	if on {
		v = 1
	}
	sendMessage(c.hwnd, bmSetCheck, v, 0)
}

// winText: Windows controls break lines at CRLF.
func winText(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") }

// row is a line of the page: its controls side by side.
type row struct {
	ctls   []*control
	widths []int // dip per control: 0 shares the rest, -1 is the control's natural width
	gap    int   // dip above
	indent int   // dip
	hidden bool
}

// page is a scrolling column of rows, the window's content while it is
// on top of the navigation stack.
type page struct {
	w       *window
	title   string
	hwnd    uintptr
	rows    []*row
	ctls    []*control
	scroll  int // px
	content int // px
	laying  bool
	again   bool
	pending bool
	onClose func() // when the page is closed (popped)
	isRoot  bool
}

func (w *window) newPage(title string) *page {
	p := &page{w: w, title: title}
	p.hwnd = call(procCreateWindowExW, wsExControlParent,
		uintptr(unsafe.Pointer(utf16(pageClass))), 0,
		wsChild|wsVScroll|wsClipChildren, 0, 0, 0, 0, w.hwnd, 0, w.instance, 0)
	pages[p.hwnd] = p
	return p
}

// add creates a control on the page (shown by the next layout).
func (p *page) add(k kind, text string, font fontRole, color colorRole) *control {
	w := p.w
	class := "STATIC"
	style := uintptr(wsChild)
	ex := uintptr(0)
	shown := text
	switch k {
	case kLabel:
		style |= ssLeft | ssNoPrefix
	case kButton:
		class, style = "BUTTON", style|bsPushButton|wsTabStop
	case kDefButton:
		class, style = "BUTTON", style|bsDefPushButton|wsTabStop
	case kCheck:
		class, style = "BUTTON", style|bsAutoCheckBox|bsMultiLine|wsTabStop
	case kRadio:
		class, style = "BUTTON", style|bsRadioButton|bsMultiLine|wsTabStop
	case kLog:
		class, style, ex = "EDIT", style|esMultiLine|esReadOnly|esAutoVScroll|wsVScroll|wsTabStop, 0x200 // client edge
	case kField:
		class, style = "EDIT", style|esReadOnly|esAutoHScroll
	case kProgress:
		class = "msctls_progress32"
	case kLink:
		class, style = "SysLink", style|wsTabStop
		shown = "<a>" + text + "</a>"
	case kPaint:
		class = paintClass
	}
	w.nextID++
	c := &control{id: w.nextID, kind: k, font: font, color: color, text: text, page: p}
	c.hwnd = call(procCreateWindowExW, ex, uintptr(unsafe.Pointer(utf16(class))),
		uintptr(unsafe.Pointer(utf16(winText(shown)))), style, 0, 0, 0, 0,
		p.hwnd, uintptr(c.id), w.instance, 0)
	sendMessage(c.hwnd, wmSetFont, w.fonts[font], 0)
	switch k {
	case kLog:
		sendMessage(c.hwnd, emSetLimit, 0, 0)
		c.height = 160
	case kProgress:
		sendMessage(c.hwnd, pbmSetRange32, 0, 1000)
		c.height = 14
	}
	controls[c.id] = c
	byHwnd[c.hwnd] = c
	p.ctls = append(p.ctls, c)
	return c
}

// row adds a row of controls; widths as in row.widths.
func (p *page) row(gap int, ctls ...*control) *row {
	r := &row{ctls: ctls, gap: gap}
	p.rows = append(p.rows, r)
	return r
}

func (r *row) width(dips ...int) *row { r.widths = dips; return r }
func (r *row) indented(dip int) *row  { r.indent = dip; return r }
func (r *row) hide() *row             { r.hidden = true; return r }

// Shortcuts for the common rows.
func (p *page) label(text string, font fontRole, color colorRole) *control {
	return p.add(kLabel, text, font, color)
}

func (p *page) text(gap int, text string) *control {
	c := p.label(text, fBody, cText)
	p.row(gap, c)
	return c
}

func (p *page) dim(gap int, text string) *control {
	c := p.label(text, fCaption, cDim)
	p.row(gap, c)
	return c
}

func (p *page) heading(gap int, text string) *control {
	c := p.label(text, fHeading, cText)
	p.row(gap, c)
	return c
}

func (p *page) button(text string, def bool, onClick func()) *control {
	k := kButton
	if def {
		k = kDefButton
	}
	c := p.add(k, text, fBody, cText)
	c.onClick = onClick
	return c
}

// banner is a drawn box with a title and text: what to do now, or how a
// flow ended.
func (p *page) banner(title, text string, color colorRole) *control {
	c := p.add(kPaint, text, fBody, color)
	b := &bannerText{title: title}
	banners[c] = b
	w := p.w
	c.measure = func(hdc uintptr, width int) int {
		s := w.s
		inner := width - s(28)
		h := s(20) + w.textHeight(hdc, fBody, c.text, inner)
		if b.title != "" {
			h += w.textHeight(hdc, fBold, b.title, inner) + s(2)
		}
		return h
	}
	c.paint = func(hdc uintptr, r rect) {
		s := w.s
		bg, bar := bannerColors(c.color)
		fill(hdc, r, bg)
		fill(hdc, rect{r.Left, r.Top, r.Left + int32(s(4)), r.Bottom}, bar)
		call(procSetBkMode, hdc, transparent)
		call(procSetTextColor, hdc, uintptr(cText.rgb()))
		y := int32(s(10))
		inner := r.Right - int32(s(28))
		if b.title != "" {
			y += int32(w.drawText(hdc, fBold, b.title, rect{int32(s(16)), y, int32(s(16)) + inner, r.Bottom})) + int32(s(2))
		}
		w.drawText(hdc, fBody, c.text, rect{int32(s(16)), y, int32(s(16)) + inner, r.Bottom})
	}
	return c
}

type bannerText struct{ title string }

func (c *control) setBanner(title, text string, color colorRole) {
	banners[c].title = title
	c.color = color
	c.text = "" // force set to redraw and relayout
	c.set(text)
}

func bannerColors(c colorRole) (bg, bar uint32) {
	switch c {
	case cSuccess:
		return rgb(223, 246, 221), cSuccess.rgb()
	case cWarning:
		return rgb(255, 244, 206), cWarning.rgb()
	case cError:
		return rgb(253, 231, 233), cError.rgb()
	}
	return rgb(229, 241, 251), cAccent.rgb()
}

func fill(hdc uintptr, r rect, color uint32) {
	brush := call(procCreateSolidBrush, uintptr(color))
	call(procFillRect, hdc, ptr(&r), brush)
	call(procDeleteObject, brush)
}

// relayout lays the page out once the current message is handled (several
// changes in a row cost one layout).
func (p *page) relayout() {
	if p.pending {
		return
	}
	p.pending = true
	p.w.post(func() {
		p.pending = false
		p.layout()
	})
}

// layout places the visible rows in a column at most 560 dip wide,
// centred, and sets the scroll range.
func (p *page) layout() {
	if p.hwnd == 0 || !p.w.isTop(p) {
		return
	}
	if p.laying { // the scroll bar came or went: lay out again after
		p.again = true
		return
	}
	p.laying = true
	defer func() { p.laying = false }()
	for {
		p.again = false
		p.place()
		if !p.again {
			return
		}
	}
}

type placement struct {
	c          *control
	x, y, w, h int
}

func (p *page) place() {
	w := p.w
	s := w.s
	var rc rect
	call(procGetClientRect, p.hwnd, ptr(&rc))
	cw, ch := int(rc.Right), int(rc.Bottom)
	width := cw - 2*s(24)
	if width > s(560) {
		width = s(560)
	}
	if width < s(160) {
		width = s(160)
	}
	x0 := (cw - width) / 2
	hdc := call(procGetDC, p.hwnd)
	var places []placement
	var hidden []*control
	y := s(8)
	for _, r := range p.rows {
		if r.hidden {
			hidden = append(hidden, r.ctls...)
			continue
		}
		y += s(r.gap)
		x := x0 + s(r.indent)
		avail := width - s(r.indent)
		n := len(r.ctls)
		gap := s(12)
		ws := make([]int, n)
		used, flex := gap*(n-1), 0
		for i, c := range r.ctls {
			spec := 0
			if i < len(r.widths) {
				spec = r.widths[i]
			}
			switch {
			case spec > 0:
				ws[i] = s(spec)
			case spec < 0:
				ws[i] = w.natural(hdc, c)
			default:
				flex++
			}
			used += ws[i]
		}
		share := 0
		if flex > 0 {
			share = max((avail-used)/flex, s(40))
		}
		h := 0
		hs := make([]int, n)
		for i, c := range r.ctls {
			if ws[i] == 0 {
				ws[i] = share
			}
			hs[i] = w.height(hdc, c, ws[i])
			h = max(h, hs[i])
		}
		for i, c := range r.ctls {
			places = append(places, placement{c, x, y, ws[i], hs[i]})
			x += ws[i] + gap
		}
		y += h
	}
	call(procReleaseDC, p.hwnd, hdc)
	p.content = y + s(24)
	p.scroll = min(max(p.scroll, 0), max(p.content-ch, 0))
	si := scrollInfo{Mask: sifRange | sifPage | sifPos, Max: int32(p.content - 1), Page: uint32(ch), Pos: int32(p.scroll)}
	si.Size = uint32(unsafe.Sizeof(si))
	call(procSetScrollInfo, p.hwnd, sbVert, ptr(&si), 1)

	dwp := call(procBeginDeferWindowPos, uintptr(len(places)+len(hidden)))
	for _, pl := range places {
		dwp = call(procDeferWindowPos, dwp, pl.c.hwnd, 0, uintptr(pl.x), uintptr(pl.y-p.scroll),
			uintptr(pl.w), uintptr(pl.h), swpNoZOrder|swpNoActivate|swpShowWindow)
	}
	for _, c := range hidden {
		dwp = call(procDeferWindowPos, dwp, c.hwnd, 0, 0, 0, 0, 0,
			swpNoZOrder|swpNoActivate|swpNoMove|swpNoSize|swpHideWindow)
	}
	call(procEndDeferWindowPos, dwp)
	call(procRedrawWindow, p.hwnd, 0, 0, rdwInvalidate|rdwErase|rdwAllChildren)
}

// height is a control's height, in px, at a width.
func (w *window) height(hdc uintptr, c *control, width int) int {
	s := w.s
	switch c.kind {
	case kLabel:
		return w.textHeight(hdc, c.font, c.text, width)
	case kLink:
		return w.textHeight(hdc, c.font, c.text, width) + s(2)
	case kButton, kDefButton:
		return s(32)
	case kCheck, kRadio:
		box := int(call(procGetSystemMetricsForDpi, smCxMenuChk, uintptr(w.dpi)))
		return max(w.textHeight(hdc, c.font, c.text, width-box-s(8)), box) + s(4)
	case kField:
		return w.textHeight(hdc, c.font, "Ag", 1<<15) + s(2)
	case kLog, kProgress:
		return s(c.height)
	case kPaint:
		return c.measure(hdc, width)
	}
	return s(20)
}

// natural is the width a control wants: a button its label and padding.
func (w *window) natural(hdc uintptr, c *control) int {
	tw := w.textWidth(hdc, c.font, c.text)
	switch c.kind {
	case kButton, kDefButton:
		return max(tw+w.s(48), w.s(120))
	case kCheck, kRadio:
		return tw + int(call(procGetSystemMetricsForDpi, smCxMenuChk, uintptr(w.dpi))) + w.s(12)
	}
	return tw + w.s(4)
}

func (w *window) textHeight(hdc uintptr, f fontRole, text string, width int) int {
	if text == "" {
		return 0
	}
	call(procSelectObject, hdc, w.fonts[f])
	r := rect{Right: int32(max(width, 1))}
	call(procDrawTextW, hdc, uintptr(unsafe.Pointer(utf16(text))), ^uintptr(0), ptr(&r),
		dtCalcRect|dtWordBreak|dtNoPrefix|dtEditCtl)
	return int(r.Bottom)
}

func (w *window) textWidth(hdc uintptr, f fontRole, text string) int {
	call(procSelectObject, hdc, w.fonts[f])
	r := rect{}
	call(procDrawTextW, hdc, uintptr(unsafe.Pointer(utf16(text))), ^uintptr(0), ptr(&r),
		dtCalcRect|dtSingleLine|dtNoPrefix)
	return int(r.Right)
}

// drawText draws wrapped text in r and returns its height.
func (w *window) drawText(hdc uintptr, f fontRole, text string, r rect) int {
	call(procSelectObject, hdc, w.fonts[f])
	return int(call(procDrawTextW, hdc, uintptr(unsafe.Pointer(utf16(text))), ^uintptr(0), ptr(&r),
		dtWordBreak|dtNoPrefix|dtEditCtl))
}

// scrollTo scrolls the page (px from the top).
func (p *page) scrollTo(pos int) {
	if pos == p.scroll {
		return
	}
	p.scroll = pos
	p.layout()
}

func (p *page) onVScroll(wp uintptr) {
	var si scrollInfo
	si.Size = uint32(unsafe.Sizeof(si))
	si.Mask = sifRange | sifPage | sifPos | sifTrackPos
	call(procGetScrollInfo, p.hwnd, sbVert, ptr(&si))
	pos := p.scroll
	line := p.w.s(40)
	switch loword(wp) {
	case sbLineUp:
		pos -= line
	case sbLineDown:
		pos += line
	case sbPageUp:
		pos -= int(si.Page)
	case sbPageDown:
		pos += int(si.Page)
	case sbThumbTrack, sbThumbPosition:
		pos = int(si.Track)
	case sbTop:
		pos = 0
	case sbBottom:
		pos = p.content
	}
	p.scrollTo(pos)
}

func (p *page) onWheel(wp uintptr) {
	delta := int(int16(hiword(wp)))
	p.scrollTo(p.scroll - delta*p.w.s(48)/120)
}

// The windows' controls, by ID and handle, and the drawn ones' extras.
var (
	controls = map[uint16]*control{}
	byHwnd   = map[uintptr]*control{}
	pages    = map[uintptr]*page{}
	banners  = map[*control]*bannerText{}
)

// forget drops a closed page's controls.
func (p *page) forget() {
	for _, c := range p.ctls {
		delete(controls, c.id)
		delete(byHwnd, c.hwnd)
		delete(banners, c)
	}
	delete(pages, p.hwnd)
}

// at reads the structure a message's lParam points to.
func at[T any](p uintptr) *T { return *(**T)(unsafe.Pointer(&p)) }
