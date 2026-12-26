// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package win32

import (
	"strings"
	"unsafe"
)

// The widgets: Windows' own controls (STATIC, BUTTON, EDIT, the progress
// bar), the buttons drawn here in Windows 11's look (custom draw: they stay
// what they are to the keyboard and to a screen reader), and a few painted
// ones. Pages lay them out: a scrolling column of rows, each row one or more
// controls side by side. Sizes are in device-independent pixels (dip),
// scaled to the window's DPI.

type fontRole int

const (
	fBody fontRole = iota
	fBold
	fHeading
	fCaption
	fMono
	fIcon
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
		return theme.dim
	case cError:
		return theme.bad
	case cSuccess:
		return theme.good
	case cWarning:
		return theme.warn
	case cAccent:
		return theme.accent
	}
	return theme.text
}

type kind int

const (
	kLabel     kind = iota
	kButton         // a button
	kDefButton      // the page's main one
	kGlyph          // a small one with a sign for a text (Back, the menu)
	// Rows that are one control: a card with a title, a line under it, and at
	// its right what a click does.
	kTool     // a button's label (value)
	kSwitch   // on or off: a check box
	kRadio    // one of several
	kMenu     // a menu's choice (value)
	kExpander // more rows below
	kLog
	kField
	kProgress
	kPaint
)

func (k kind) card() bool { return k >= kTool && k <= kExpander }

func (k kind) drawn() bool { return k >= kButton && k <= kExpander }

// The signs of Windows' icon font (Segoe Fluent Icons, Segoe MDL2 Assets).
const (
	glyphBack = "\uE72B"
	glyphMenu = "\uE713"
	glyphHelp = "\uE897"
)

// control is one native window on a page.
type control struct {
	hwnd    uintptr
	id      uint16
	kind    kind
	font    fontRole
	color   colorRole
	text    string // as shown; a card's title
	line    string // a card's second line
	value   string // a tool's or a menu's, at the right
	open    bool   // an expander's
	height  int    // dip: a log's or a progress bar's
	page    *page  // nil: the window's own
	onClick func()
	// Painted controls: their height for a width, and their drawing.
	measure func(hdc uintptr, width int) int
	paint   func(hdc uintptr, r rect)
}

func (c *control) bg() uint32 {
	if c.page == nil {
		return theme.bg
	}
	return c.page.bg()
}

// dress gives the parts Windows draws the theme's colours.
func (c *control) dress() {
	switch c.kind {
	case kLog:
		dressScroll(c.hwnd)
	case kProgress:
		sendMessage(c.hwnd, pbmSetBarColour, 0, uintptr(theme.accent))
		sendMessage(c.hwnd, pbmSetBkColour, 0, uintptr(theme.track))
	}
}

// set changes a control's text, and lays its page out again (it may wrap
// to another height).
func (c *control) set(text string) {
	if c.text == text {
		return
	}
	c.text = text
	setText(c.hwnd, winText(c.spoken()))
	c.changed()
}

// setLine changes a card's second line, setValue what is at its right.
func (c *control) setLine(line string) {
	if c.line != line {
		c.line = line
		setText(c.hwnd, winText(c.spoken()))
		c.changed()
	}
}

func (c *control) setValue(value string) {
	if c.value != value {
		c.value = value
		setText(c.hwnd, winText(c.spoken()))
		c.changed()
	}
}

func (c *control) changed() {
	call(procInvalidateRect, c.hwnd, 0, 1)
	if c.page != nil {
		c.page.relayout()
	}
}

// spoken is the control's window text, which a screen reader reads: all a
// card shows.
func (c *control) spoken() string {
	if !c.kind.card() {
		return c.text
	}
	parts := []string{c.text}
	if c.kind == kMenu {
		parts[0] += ": " + c.value
	}
	if c.line != "" {
		parts = append(parts, c.line)
	}
	return strings.Join(parts, ". ")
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
	ctls    []*control
	widths  []int // dip per control: 0 shares the rest, -1 is the control's natural width
	gap     int   // dip above
	indent  int   // dip
	hidden  bool
	atRight bool
}

// page is a scrolling column of rows, the window's content while it is
// on top of the navigation stack.
type page struct {
	w       *window
	foot    *page // the bar under the page: its buttons, at the right
	isFoot  bool
	dialog  *dialog // the page is a dialog's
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

func (w *window) newPage(title string) *page { return w.newPageIn(w.hwnd, title, wsVScroll) }

func (w *window) newPageIn(parent uintptr, title string, style uintptr) *page {
	p := &page{w: w, title: title}
	p.hwnd = call(procCreateWindowExW, wsExControlParent,
		uintptr(unsafe.Pointer(utf16(pageClass))), 0,
		wsChild|wsClipChildren|style, 0, 0, 0, 0, parent, 0, w.instance, 0)
	pages[p.hwnd] = p
	dressScroll(p.hwnd)
	return p
}

func (p *page) bg() uint32 {
	switch {
	case p.isFoot:
		return theme.foot
	case p.dialog != nil:
		return theme.card
	}
	return theme.bg
}

// buttons puts buttons into the bar under the page, in place of those
// there; none: no bar.
func (p *page) buttons(make func(f *page) []*control) {
	if p.foot != nil {
		old := p.foot
		p.foot = nil
		old.forget()
		call(procDestroyWindow, old.hwnd)
	}
	if make != nil {
		f := p.w.newPageIn(p.w.hwnd, "", 0)
		f.isFoot = true
		f.row(0, make(f)...)
		p.foot = f
	}
	if p.w.isTop(p) {
		p.show(true)
		p.w.sizeChildren()
	}
}

func (p *page) show(on bool) {
	show(p.hwnd, on)
	if p.foot != nil {
		show(p.foot.hwnd, on)
	}
}

// add creates a control on the page (shown by the next layout).
func (p *page) add(k kind, text string, font fontRole, color colorRole) *control {
	c := p.w.addTo(p.hwnd, k, text, font, color)
	c.page = p
	p.ctls = append(p.ctls, c)
	return c
}

func (w *window) addTo(parent uintptr, k kind, text string, font fontRole, color colorRole) *control {
	class := "STATIC"
	style := uintptr(wsChild)
	switch k {
	case kLabel:
		style |= ssLeft | ssNoPrefix
	case kButton, kGlyph, kTool, kMenu, kExpander:
		class, style = "BUTTON", style|bsPushButton|wsTabStop
	case kDefButton:
		class, style = "BUTTON", style|bsDefPushButton|wsTabStop
	case kSwitch:
		class, style = "BUTTON", style|bsAutoCheckBox|wsTabStop
	case kRadio:
		class, style = "BUTTON", style|bsRadioButton|wsTabStop
	case kLog:
		class, style = "EDIT", style|esMultiLine|esReadOnly|esAutoVScroll|wsVScroll|wsTabStop
	case kField:
		class, style = "EDIT", style|esReadOnly|esAutoHScroll
	case kProgress:
		class, style = "msctls_progress32", style|pbsSmooth
	case kPaint:
		class = paintClass
	}
	w.nextID++
	c := &control{id: w.nextID, kind: k, font: font, color: color, text: text}
	c.hwnd = call(procCreateWindowExW, 0, uintptr(unsafe.Pointer(utf16(class))),
		uintptr(unsafe.Pointer(utf16(winText(text)))), style, 0, 0, 0, 0,
		parent, uintptr(c.id), w.instance, 0)
	sendMessage(c.hwnd, wmSetFont, w.fonts[font], 0)
	switch k {
	case kLog:
		sendMessage(c.hwnd, emSetLimit, 0, 0)
		c.height = 180
	case kProgress:
		call(procSetWindowTheme, c.hwnd, ptrString(""), ptrString("")) // flat, in our colours
		sendMessage(c.hwnd, pbmSetRange32, 0, 1000)
		c.height = 4
	}
	c.dress()
	controls[c.id] = c
	byHwnd[c.hwnd] = c
	return c
}

// card adds a row that is one control (kTool to kExpander).
func (p *page) card(k kind, title, line, value string, onClick func()) *control {
	c := p.add(k, title, fBody, cText)
	c.line, c.value, c.onClick = line, value, onClick
	setText(c.hwnd, winText(c.spoken()))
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
func (r *row) right() *row            { r.atRight = true; return r }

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

// banner is a painted box with a title and text: what to do now, or how a
// flow ended.
func (p *page) banner(title, text string, color colorRole) *control {
	c := p.add(kPaint, text, fBody, color)
	b := &bannerText{title: title}
	banners[c] = b
	w := p.w
	left, right := 44, 16
	c.measure = func(hdc uintptr, width int) int {
		s := w.s
		inner := width - s(left+right)
		h := s(26) + w.textHeight(hdc, fBody, c.text, inner)
		if b.title != "" {
			h += w.textHeight(hdc, fBold, b.title, inner) + s(2)
		}
		return h
	}
	c.paint = func(hdc uintptr, r rect) {
		s := w.s
		notice, mark := bannerColors(c.color)
		g := newGfx(hdc)
		g.round(0, 0, float64(r.Right), float64(r.Bottom), float64(s(4)), notice)
		g.roundLine(0, 0, float64(r.Right), float64(r.Bottom), float64(s(4)), 1, theme.cardLine)
		cx, cy, u := float64(s(22)), float64(s(23)), float64(w.dpi)/96
		g.circle(cx, cy, 8*u, mark, 1)
		on := theme.bg
		switch c.color {
		case cSuccess:
			g.line(1.6*u, on, cx-3.2*u, cy+.2*u, cx-1*u, cy+2.4*u, cx+3.4*u, cy-2.4*u)
		case cError:
			g.line(1.6*u, on, cx-2.5*u, cy-2.5*u, cx+2.5*u, cy+2.5*u)
			g.line(1.6*u, on, cx+2.5*u, cy-2.5*u, cx-2.5*u, cy+2.5*u)
		case cWarning:
			g.line(1.7*u, on, cx, cy-3.8*u, cx, cy+.8*u)
			g.circle(cx, cy+3.6*u, 1.1*u, on, 1)
		default:
			g.line(1.7*u, on, cx, cy-.8*u, cx, cy+3.8*u)
			g.circle(cx, cy-3.6*u, 1.1*u, on, 1)
		}
		g.close()
		box := rect{int32(s(left)), int32(s(13)), r.Right - int32(s(right)), r.Bottom}
		if b.title != "" {
			w.put(hdc, fBold, theme.text, b.title, box, wrapped)
			box.Top += int32(w.textHeight(hdc, fBold, b.title, int(box.Right-box.Left)) + s(2))
		}
		w.put(hdc, fBody, theme.text, c.text, box, wrapped)
	}
	return c
}

type bannerText struct{ title string }

func (c *control) setBanner(title, text string, color colorRole) {
	banners[c].title = title
	c.color = color
	c.text = text
	setText(c.hwnd, winText(title+". "+text))
	c.changed()
}

func bannerColors(c colorRole) (notice, mark uint32) {
	switch c {
	case cSuccess:
		return theme.noticeGood, theme.good
	case cWarning:
		return theme.noticeWarn, theme.warn
	case cError:
		return theme.noticeBad, theme.bad
	}
	return theme.noticeInfo, theme.accent
}

func fill(hdc uintptr, r rect, color uint32) { call(procFillRect, hdc, ptr(&r), brush(color)) }

// --- the drawn buttons ----------------------------------------------------

// customDraw is NMCUSTOMDRAW.
type customDraw struct {
	Hdr   nmhdr
	Stage uint32
	Hdc   uintptr
	Rc    rect
	Item  uintptr
	State uint32
	Param uintptr
}

const (
	nmCustomDraw    = ^uint32(11) // NM_CUSTOMDRAW (-12)
	cddsPrePaint    = 1
	cdrfSkipDefault = 4
	cdisSelected    = 0x1
	cdisDisabled    = 0x4
	cdisFocus       = 0x10
	cdisHot         = 0x40
	wmQueryUIState  = 0x0129
	uisfHideFocus   = 1
)

// onCustomDraw draws one of our buttons when Windows is about to.
func (w *window) onCustomDraw(lp uintptr) (uintptr, bool) {
	cd := at[customDraw](lp)
	c := byHwnd[cd.Hdr.From]
	if c == nil || !c.kind.drawn() || cd.Stage != cddsPrePaint {
		return 0, false
	}
	var r rect
	call(procGetClientRect, c.hwnd, ptr(&r))
	buffered(cd.Hdc, r, func(dc uintptr) {
		fill(dc, r, c.bg())
		focus := cd.State&cdisFocus != 0 && sendMessage(c.hwnd, wmQueryUIState, 0, 0)&uisfHideFocus == 0
		if c.kind.card() {
			w.drawCard(dc, c, r, cd.State)
		} else {
			w.drawButton(dc, c, r, cd.State)
		}
		if focus {
			g := newGfx(dc)
			g.roundLine(0, 0, float64(r.Right), float64(r.Bottom), float64(w.s(5)), 2*float64(w.dpi)/96, theme.text)
			g.close()
		}
	})
	return cdrfSkipDefault, true
}

// buttonFace draws a button's shape and returns its text's colour.
func (w *window) buttonFace(g *gfx, x, y, width, height float64, main bool, state uint32) uint32 {
	r := float64(w.s(4))
	hot, down, off := state&cdisHot != 0, state&cdisSelected != 0, state&cdisDisabled != 0
	if main && !off {
		face := theme.accent
		switch {
		case down:
			face = theme.accentDown
		case hot:
			face = theme.accentHot
		}
		g.round(x, y, width, height, r, face)
		return theme.onAccent
	}
	face, ink := theme.button, theme.text
	switch {
	case off:
		face, ink = theme.buttonDown, theme.off
	case down:
		face, ink = theme.buttonDown, theme.dim
	case hot:
		face = theme.buttonHot
	}
	g.round(x, y, width, height, r, theme.buttonBase) // its lower edge, a little darker
	g.round(x, y, width, height-1, r, theme.buttonLine)
	g.round(x+1, y+1, width-2, height-2, r-1, face)
	return ink
}

func (w *window) drawButton(dc uintptr, c *control, r rect, state uint32) {
	width, height := float64(r.Right), float64(r.Bottom)
	g := newGfx(dc)
	if c.kind == kGlyph { // no face until the pointer is there
		if state&(cdisHot|cdisSelected) != 0 {
			g.round(0, 0, width, height, float64(w.s(4)), theme.cardLine)
		}
		g.close()
		w.put(dc, fIcon, theme.text, c.value, r, dtCenter|dtSingleLine|dtVCenter)
		return
	}
	ink := w.buttonFace(g, 0, 0, width, height, c.kind == kDefButton, state)
	g.close()
	w.put(dc, fBody, ink, c.text, r, dtCenter|oneLine)
}

// drawCard draws a card row: its title and line, and at the right what a
// click does.
func (w *window) drawCard(dc uintptr, c *control, r rect, state uint32) {
	s, u := w.s, float64(w.dpi)/96
	width, height := float64(r.Right), float64(r.Bottom)
	off := state&cdisDisabled != 0
	face := theme.card
	if state&(cdisHot|cdisSelected) != 0 && !off {
		face = theme.cardHot
	}
	g := newGfx(dc)
	g.round(0, 0, width, height, 4*u, theme.cardLine)
	g.round(1, 1, width-2, height-2, 4*u-1, face)
	mid := height / 2
	left, right := s(16), int(r.Right)-s(16)
	ink, value := theme.text, rect{}
	switch c.kind {
	case kTool, kMenu:
		pad := 13
		bw := w.textWidth(dc, fBody, c.value) + s(2*pad)
		if c.kind == kMenu {
			bw += s(22)
		}
		x := right - bw
		ink = w.buttonFace(g, float64(x), mid-16*u, float64(bw), 32*u, false, state)
		value = rect{int32(x + s(pad)), int32(mid - 16*u), int32(right - s(pad)), int32(mid + 16*u)}
		if c.kind == kMenu {
			g.chevron(float64(right-s(pad))-4*u, mid, 9*u, 1.2*u, ink, false)
		}
		right = x - s(12)
	case kSwitch:
		on := sendMessage(c.hwnd, bmGetCheck, 0, 0) == 1
		x := float64(right) - 40*u
		if on {
			back := theme.accent
			if off {
				back = theme.off
			}
			g.round(x, mid-10*u, 40*u, 20*u, 10*u, back)
			g.circle(x+30*u, mid, 6*u, theme.onAccent, 1)
		} else {
			g.roundLine(x, mid-10*u, 40*u, 20*u, 10*u, u, theme.outline)
			g.circle(x+10*u, mid, 6*u, theme.outline, 1)
		}
		right = int(x) - s(12)
	case kRadio:
		on := sendMessage(c.hwnd, bmGetCheck, 0, 0) == 1
		cx := float64(left) + 10*u
		if on {
			g.circle(cx, mid, 10*u, theme.accent, 1)
			g.circle(cx, mid, 4.5*u, theme.onAccent, 1)
		} else {
			g.roundLine(cx-10*u, mid-10*u, 20*u, 20*u, 10*u, u, theme.outline)
		}
		left += s(32)
	case kExpander:
		g.chevron(float64(right)-6*u, mid, 11*u, 1.3*u, theme.text, c.open)
		right -= s(24)
	}
	g.close()
	if c.kind == kTool || c.kind == kMenu {
		w.put(dc, fBody, ink, c.value, value, dtSingleLine|dtVCenter)
	}
	title, line := theme.text, theme.dim
	if off {
		title, line = theme.off, theme.off
	}
	th := w.textHeight(dc, fBody, c.text, right-left)
	lh := 0
	if c.line != "" {
		lh = w.textHeight(dc, fCaption, c.line, right-left) + s(1)
	}
	y := (int(r.Bottom) - th - lh) / 2
	w.put(dc, fBody, title, c.text, rect{int32(left), int32(y), int32(right), r.Bottom}, wrapped)
	w.put(dc, fCaption, line, c.line, rect{int32(left), int32(y + th + s(1)), int32(right), r.Bottom}, wrapped)
}

// cardHeight is a card's height at a width: its texts wrap.
func (w *window) cardHeight(hdc uintptr, c *control, width int) int {
	s := w.s
	inner := width - s(32)
	switch c.kind {
	case kTool, kMenu:
		inner -= w.textWidth(hdc, fBody, c.value) + s(26+12)
		if c.kind == kMenu {
			inner -= s(22)
		}
	case kSwitch:
		inner -= s(52)
	case kRadio:
		inner -= s(32)
	case kExpander:
		inner -= s(24)
	}
	h := w.textHeight(hdc, fBody, c.text, inner)
	if c.line != "" {
		h += w.textHeight(hdc, fCaption, c.line, inner) + s(1)
	}
	return max(h+s(20), s(52))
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
	if p.hwnd == 0 || (!p.w.isTop(p) && p.dialog == nil && !p.isFoot) {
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
	margin := s(24)
	if p.dialog != nil {
		margin = s(16) // and the dialog's own edge
	}
	width := max(min(cw-2*margin, s(600)), s(160))
	x0 := (cw - width) / 2
	hdc := call(procGetDC, p.hwnd)
	var places []placement
	var hidden []*control
	y := s(8)
	if p.isFoot {
		y = s(14)
	}
	for _, r := range p.rows {
		if r.hidden {
			hidden = append(hidden, r.ctls...)
			continue
		}
		y += s(r.gap)
		x := x0 + s(r.indent)
		avail := width - s(r.indent)
		if p.isFoot || r.atRight { // buttons at the right, each its own width
			x = x0 + width + s(8)
			for _, c := range r.ctls {
				x -= w.natural(hdc, c) + s(8)
			}
			for _, c := range r.ctls {
				n, h := w.natural(hdc, c), w.height(hdc, c, 0)
				places = append(places, placement{c, x, y, n, h})
				x += n + s(8)
			}
			y += s(32)
			continue
		}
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
	if p.dialog != nil {
		p.content = y + s(8)
	}
	p.scroll = min(max(p.scroll, 0), max(p.content-ch, 0))
	if p.dialog == nil && !p.isFoot {
		si := scrollInfo{Mask: sifRange | sifPage | sifPos, Max: int32(p.content - 1), Page: uint32(ch), Pos: int32(p.scroll)}
		si.Size = uint32(unsafe.Sizeof(si))
		call(procSetScrollInfo, p.hwnd, sbVert, ptr(&si), 1)
	}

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
	case kButton, kDefButton, kGlyph:
		return s(32)
	case kTool, kSwitch, kRadio, kMenu, kExpander:
		return w.cardHeight(hdc, c, width)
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
	switch c.kind {
	case kButton, kDefButton:
		return max(w.textWidth(hdc, c.font, c.text)+w.s(28), w.s(76))
	case kGlyph:
		return w.s(36)
	}
	return w.textWidth(hdc, c.font, c.text) + w.s(4)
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
	if p.foot != nil {
		p.foot.forget()
		call(procDestroyWindow, p.foot.hwnd)
		p.foot = nil
	}
}

// at reads the structure a message's lParam points to.
func at[T any](p uintptr) *T { return *(**T)(unsafe.Pointer(&p)) }
