// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package win32

import (
	"os"
	"syscall"
	"unsafe"
)

// The app's look: Windows 11's colours, light or dark as Windows is set, or
// the system's own in a high-contrast theme. The controls are Windows' own
// (keyboard, focus and screen readers work as anywhere) and drawn here
// (draw.go), so nothing but Windows itself is needed.

type palette struct {
	bg, foot, card, cardHot, cardLine  uint32 // the page, the bar under it, a row's card
	text, dim, off                     uint32 // text, second text, disabled text
	accent, accentHot, accentDown      uint32
	onAccent                           uint32
	button, buttonHot, buttonDown      uint32
	buttonLine, buttonBase             uint32
	outline, track                     uint32 // a switch's outline when off; a progress bar's track
	good, bad, warn                    uint32
	noticeInfo, noticeGood, noticeWarn uint32
	noticeBad                          uint32
}

func hex(v uint32) uint32 { return v>>16&0xff | v&0xff00 | v&0xff<<16 } // 0xRRGGBB as a COLORREF

var (
	lightPalette = palette{
		bg: hex(0xf3f3f3), foot: hex(0xeaeaea), card: hex(0xfbfbfb), cardHot: hex(0xf6f6f6), cardLine: hex(0xe5e5e5),
		text: hex(0x1b1b1b), dim: hex(0x5d5d5d), off: hex(0xa0a0a0),
		accent: hex(0x005fb8), accentHot: hex(0x1a6fbf), accentDown: hex(0x3381c6), onAccent: hex(0xffffff),
		button: hex(0xfefefe), buttonHot: hex(0xf7f7f7), buttonDown: hex(0xf1f1f1), buttonLine: hex(0xd6d6d6), buttonBase: hex(0xbcbcbc),
		outline: hex(0x767676), track: hex(0xc8c8c8),
		good: hex(0x0f7b0f), bad: hex(0xc42b1c), warn: hex(0x9d5d00),
		noticeInfo: hex(0xe3edf8), noticeGood: hex(0xdff6dd), noticeWarn: hex(0xfff4ce), noticeBad: hex(0xfde7e9),
	}
	darkPalette = palette{
		bg: hex(0x202020), foot: hex(0x1a1a1a), card: hex(0x2b2b2b), cardHot: hex(0x323232), cardLine: hex(0x3a3a3a),
		text: hex(0xffffff), dim: hex(0xc5c5c5), off: hex(0x787878),
		accent: hex(0x60cdff), accentHot: hex(0x5bbee9), accentDown: hex(0x56afd6), onAccent: hex(0x000000),
		button: hex(0x373737), buttonHot: hex(0x3e3e3e), buttonDown: hex(0x313131), buttonLine: hex(0x474747), buttonBase: hex(0x474747),
		outline: hex(0x9d9d9d), track: hex(0x5a5a5a),
		good: hex(0x6ccb5f), bad: hex(0xff99a4), warn: hex(0xfce100),
		noticeInfo: hex(0x25384a), noticeGood: hex(0x393d1b), noticeWarn: hex(0x433519), noticeBad: hex(0x442726),
	}

	theme     = lightPalette
	themeDark bool
)

var (
	advapi32 = syscall.NewLazyDLL("advapi32.dll")
	uxtheme  = syscall.NewLazyDLL("uxtheme.dll")
	ntdll    = syscall.NewLazyDLL("ntdll.dll")

	procRegGetValueW           = advapi32.NewProc("RegGetValueW")
	procSetWindowTheme         = uxtheme.NewProc("SetWindowTheme")
	procDwmSetWindowAttribute  = dwmapi.NewProc("DwmSetWindowAttribute")
	procGetProcAddress         = kernel32.NewProc("GetProcAddress")
	procSystemParametersInfoW  = user32.NewProc("SystemParametersInfoW")
	procRtlGetNtVersionNumbers = ntdll.NewProc("RtlGetNtVersionNumbers")
	brushes                    = map[uint32]uintptr{}
	wmSettingChange            = uint32(0x001A)
	wmSysColorChange           = uint32(0x0015)
	hkcu                       = uintptr(0x80000001)
	personalize                = `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`
	dwmwaUseImmersiveDark      = uintptr(20)
	dwmwaCaptionColour         = uintptr(35)
	preferredAppMode           = uintptr(135) // uxtheme's SetPreferredAppMode, by ordinal: dark menus
	flushMenuThemes            = uintptr(136)
	firstBuildWithDarkMenus    = uint32(18362)
	spiGetHighContrast         = uintptr(0x42)
)

// readTheme picks the palette Windows is set to; true when it changed.
func readTheme() bool {
	dark, contrast := wantsDark(), highContrast()
	next := lightPalette
	if dark {
		next = darkPalette
	}
	if contrast {
		dark = false
		next = systemPalette()
	}
	changed := next != theme || dark != themeDark
	theme, themeDark = next, dark
	return changed
}

// wantsDark: Settings › Personalisation › Colours, "Choose your mode" for
// apps (WHEELHOUSE_GUI_SCHEME, for the screenshots, comes first).
func wantsDark() bool {
	switch os.Getenv("WHEELHOUSE_GUI_SCHEME") {
	case "dark":
		return true
	case "light":
		return false
	}
	var light, size uint32 = 1, 4
	const dword = 0x10 // RRF_RT_REG_DWORD
	if call(procRegGetValueW, hkcu, ptrString(personalize), ptrString("AppsUseLightTheme"), dword, 0, ptr(&light), ptr(&size)) != 0 {
		return false
	}
	return light == 0
}

func highContrast() bool {
	hc := struct {
		Size, Flags uint32
		Scheme      uintptr
	}{}
	hc.Size = uint32(unsafe.Sizeof(hc))
	return call(procSystemParametersInfoW, spiGetHighContrast, uintptr(hc.Size), ptr(&hc), 0) != 0 && hc.Flags&1 != 0
}

// systemPalette is a high-contrast theme's: its own colours only.
func systemPalette() palette {
	c := func(i uintptr) uint32 { return uint32(call(procGetSysColor, i)) }
	window, text := c(colorWindow), c(colorWindowText)
	mark, onMark := c(colorHighlight), c(14)
	return palette{bg: window, foot: window, card: window, cardHot: window, cardLine: text, text: text, dim: text,
		off: c(colorGrayText), accent: mark, accentHot: mark, accentDown: mark, onAccent: onMark,
		button: window, buttonHot: window, buttonDown: window, buttonLine: text, buttonBase: text,
		outline: text, track: c(colorGrayText), good: text, bad: text, warn: text,
		noticeInfo: window, noticeGood: window, noticeWarn: window, noticeBad: window}
}

// dressMenus makes the popup menus dark in dark mode, on the Windows
// versions that can.
func dressMenus() {
	var major, minor, build uint32
	call(procRtlGetNtVersionNumbers, ptr(&major), ptr(&minor), ptr(&build))
	if build&0xffff < firstBuildWithDarkMenus || uxtheme.Load() != nil {
		return
	}
	mode := uintptr(3) // forced light
	if themeDark {
		mode = 2 // forced dark
	}
	if f := call(procGetProcAddress, uxtheme.Handle(), preferredAppMode); f != 0 {
		_, _, _ = syscall.SyscallN(f, mode)
	}
	if f := call(procGetProcAddress, uxtheme.Handle(), flushMenuThemes); f != 0 {
		_, _, _ = syscall.SyscallN(f)
	}
}

// dressFrame gives a window's title bar the page's colour.
func dressFrame(hwnd uintptr) {
	dark := int32(0)
	if themeDark {
		dark = 1
	}
	call(procDwmSetWindowAttribute, hwnd, dwmwaUseImmersiveDark, ptr(&dark), 4)
	bg := theme.bg
	call(procDwmSetWindowAttribute, hwnd, dwmwaCaptionColour, ptr(&bg), 4) // Windows 11; elsewhere refused
}

// dressScroll gives a window's scroll bar the theme's look.
func dressScroll(hwnd uintptr) {
	name := "Explorer"
	if themeDark {
		name = "DarkMode_Explorer"
	}
	call(procSetWindowTheme, hwnd, ptrString(name), 0)
}

func brush(colour uint32) uintptr {
	b := brushes[colour]
	if b == 0 {
		b = call(procCreateSolidBrush, uintptr(colour))
		brushes[colour] = b
	}
	return b
}

// retheme takes over a changed setting.
func (w *window) retheme() {
	if !readTheme() {
		return
	}
	dressMenus()
	dressFrame(w.hwnd)
	if screenWin != nil {
		dressFrame(screenWin.hwnd)
		screenWin.shell = nil
	}
	for _, p := range pages {
		dressScroll(p.hwnd)
	}
	for _, c := range byHwnd {
		c.dress()
	}
	w.closeDialogPicture()
	call(procRedrawWindow, w.hwnd, 0, 0, rdwInvalidate|rdwErase|rdwAllChildren|rdwFrame)
	if screenWin != nil {
		screenWin.invalidate()
	}
}
