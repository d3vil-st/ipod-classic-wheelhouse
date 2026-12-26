// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package win32

import (
	"unsafe"
)

// Dialogs, as Windows 11's apps have them: inside the window, over the page,
// which is dimmed and doesn't answer until the dialog is closed.

const dialogClass = "wheelhouse.dialog"

type dialog struct {
	hwnd    uintptr // over the whole window: the page's picture, dimmed
	p       *page   // the box
	box     rect
	picture uintptr // a bitmap; 0: plain
	focus   uintptr // had the focus before
	cancel  func()  // Escape
}

var (
	procSetFocusTo = user32.NewProc("SetFocus")
	procGetFocus   = user32.NewProc("GetFocus")
	procBringTop   = user32.NewProc("BringWindowToTop")
)

// choice is a dialog's button.
type choice struct {
	text string
	main bool
	do   func()
}

// ask opens a dialog; its first choice is what Escape does, and has the
// focus. It closes before the choice runs.
func (w *window) ask(title, body string, choices ...choice) *dialog {
	w.closeDialog()
	d := &dialog{focus: call(procGetFocus)}
	d.takePicture(w)
	d.hwnd = call(procCreateWindowExW, wsExControlParent, ptrString(dialogClass), ptrString(title),
		wsChild|wsClipChildren|wsClipSiblings, 0, 0, 0, 0, w.hwnd, 0, w.instance, 0)
	d.p = w.newPageIn(d.hwnd, title, 0)
	d.p.dialog = d
	d.p.row(8, d.p.label(title, fHeading, cText))
	d.p.row(10, d.p.label(body, fBody, cText))
	var buttons []*control
	for _, c := range choices {
		c := c
		do := func() {
			w.closeDialog()
			if c.do != nil {
				c.do()
			}
		}
		if d.cancel == nil {
			d.cancel = do
		}
		b := d.p.button(c.text, c.main, do)
		buttons = append(buttons, b)
	}
	d.p.row(22, buttons...).right()
	w.dialog = d
	w.pageEnabled(false)
	w.sizeDialog()
	show(d.p.hwnd, true)
	show(d.hwnd, true)
	call(procBringTop, d.hwnd)
	call(procSetFocusTo, buttons[0].hwnd)
	return d
}

func (w *window) closeDialog() {
	d := w.dialog
	if d == nil {
		return
	}
	w.dialog = nil
	w.pageEnabled(true)
	d.p.forget()
	call(procDestroyWindow, d.hwnd)
	d.dropPicture()
	if d.focus != 0 {
		call(procSetFocusTo, d.focus)
	}
}

// pageEnabled: what is under a dialog takes no clicks and no keys.
func (w *window) pageEnabled(on bool) {
	if p := w.top(); p != nil {
		enable(p.hwnd, on)
		if p.foot != nil {
			enable(p.foot.hwnd, on)
		}
	}
	w.back.enable(on)
}

// sizeDialog places the dialog's box in the middle of the window.
func (w *window) sizeDialog() {
	d := w.dialog
	if d == nil {
		return
	}
	s := w.s
	var r rect
	call(procGetClientRect, w.hwnd, ptr(&r))
	call(procSetWindowPos, d.hwnd, 0, 0, 0, uintptr(r.Right), uintptr(r.Bottom), 0) // on top
	width, edge := min(s(440), int(r.Right)-s(32)), s(8)
	place := func(height int) {
		height = min(height, int(r.Bottom)-s(32)-2*edge)
		x, y := (int(r.Right)-width)/2, (int(r.Bottom)-height)/2
		d.box = rect{int32(x), int32(y - edge), int32(x + width), int32(y + height + edge)}
		call(procSetWindowPos, d.p.hwnd, 0, uintptr(x+edge), uintptr(y), uintptr(width-2*edge), uintptr(height), swpNoZOrder)
	}
	place(s(200))
	d.p.layout() // says how high it is at this width
	place(d.p.content)
	d.p.layout()
	call(procInvalidateRect, d.hwnd, 0, 0)
}

// takePicture keeps what the window shows, dimmed.
func (d *dialog) takePicture(w *window) {
	var r rect
	call(procGetClientRect, w.hwnd, ptr(&r))
	W, H := int(r.Right), int(r.Bottom)
	if W <= 0 || H <= 0 {
		return
	}
	hdc := call(procGetDC, w.hwnd)
	bmi := bitmapInfoHeader{Size: 40, Width: int32(W), Height: -int32(H), Planes: 1, BitCount: 32}
	var bits unsafe.Pointer
	dib := call(procCreateDIBSection, hdc, ptr(&bmi), 0, ptr(&bits), 0, 0)
	if dib != 0 && bits != nil {
		dc := call(procCreateCompatibleDC, hdc)
		old := call(procSelectObject, dc, dib)
		const clientOnly = 1
		call(procPrintWindow, w.hwnd, dc, clientOnly|pwRenderFullContent)
		call(procSelectObject, dc, old)
		call(procDeleteDC, dc)
		for i, v := range unsafe.Slice((*byte)(bits), W*H*4) {
			unsafe.Slice((*byte)(bits), W*H*4)[i] = byte(int(v) * 7 / 10)
		}
		d.picture = dib
	}
	call(procReleaseDC, w.hwnd, hdc)
}

func (d *dialog) dropPicture() {
	if d.picture != 0 {
		call(procDeleteObject, d.picture)
		d.picture = 0
	}
}

// closeDialogPicture: the window changed its size or its colours, so its
// picture is no longer right: a plain ground.
func (w *window) closeDialogPicture() {
	if w.dialog != nil {
		w.dialog.dropPicture()
		call(procInvalidateRect, w.dialog.hwnd, 0, 1)
	}
}

func (d *dialog) paint(w *window) {
	var ps paintStruct
	hdc := call(procBeginPaint, d.hwnd, ptr(&ps))
	var r rect
	call(procGetClientRect, d.hwnd, ptr(&r))
	buffered(hdc, r, func(dc uintptr) {
		ground := theme.bg
		fill(dc, r, uint32(ground&0xff*7/10|ground>>8&0xff*7/10<<8|ground>>16&0xff*7/10<<16))
		if d.picture != 0 {
			src := call(procCreateCompatibleDC, dc)
			old := call(procSelectObject, src, d.picture)
			call(procBitBlt, dc, 0, 0, uintptr(r.Right), uintptr(r.Bottom), src, 0, 0, srcCopy)
			call(procSelectObject, src, old)
			call(procDeleteDC, src)
		}
		g := newGfx(dc)
		b := d.box
		x, y, width, height := float64(b.Left), float64(b.Top), float64(b.Right-b.Left), float64(b.Bottom-b.Top)
		g.round(x-1, y-1, width+2, height+2, float64(w.s(9)), theme.cardLine)
		g.round(x, y, width, height, float64(w.s(8)), theme.card)
		g.close()
	})
	call(procEndPaint, d.hwnd, ptr(&ps))
}
