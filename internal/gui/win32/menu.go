// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package win32

var (
	procCreatePopupMenu = user32.NewProc("CreatePopupMenu")
	procAppendMenuW     = user32.NewProc("AppendMenuW")
	procTrackPopupMenu  = user32.NewProc("TrackPopupMenu")
	procDestroyMenu     = user32.NewProc("DestroyMenu")
)

// popup opens a menu under a control's right end; the item chosen, or -1.
// checked: the item with the mark, -1 for none.
func (w *window) popup(c *control, items []string, checked int) int {
	menu := call(procCreatePopupMenu)
	defer call(procDestroyMenu, menu)
	for i, text := range items {
		flags := uintptr(0)
		if i == checked {
			flags = 0x8 // MF_CHECKED
		}
		call(procAppendMenuW, menu, flags, uintptr(i+1), ptrString(text))
	}
	var r rect
	call(procGetWindowRect, c.hwnd, ptr(&r))
	y := r.Bottom
	if c.kind == kMenu {
		y = (r.Top+r.Bottom)/2 + int32(w.s(18))
		r.Right -= int32(w.s(16))
	}
	const rightAlign, returnCommand = 0x8, 0x100
	return int(call(procTrackPopupMenu, menu, rightAlign|returnCommand, uintptr(r.Right), uintptr(y), 0, w.hwnd, 0)) - 1
}
