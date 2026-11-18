// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package win32

import (
	"syscall"
	"unsafe"
)

// The Win32 calls the GUI makes, straight through syscall: user32, gdi32
// and comctl32 (version 6, from the manifest tools/winres links in).

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	comctl32 = syscall.NewLazyDLL("comctl32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")

	procRegisterClassExW           = user32.NewProc("RegisterClassExW")
	procCreateWindowExW            = user32.NewProc("CreateWindowExW")
	procDefWindowProcW             = user32.NewProc("DefWindowProcW")
	procDestroyWindow              = user32.NewProc("DestroyWindow")
	procShowWindow                 = user32.NewProc("ShowWindow")
	procGetMessageW                = user32.NewProc("GetMessageW")
	procTranslateMessage           = user32.NewProc("TranslateMessage")
	procDispatchMessageW           = user32.NewProc("DispatchMessageW")
	procIsDialogMessageW           = user32.NewProc("IsDialogMessageW")
	procPostMessageW               = user32.NewProc("PostMessageW")
	procSendMessageW               = user32.NewProc("SendMessageW")
	procPostQuitMessage            = user32.NewProc("PostQuitMessage")
	procSetWindowPos               = user32.NewProc("SetWindowPos")
	procGetClientRect              = user32.NewProc("GetClientRect")
	procSetWindowTextW             = user32.NewProc("SetWindowTextW")
	procEnableWindow               = user32.NewProc("EnableWindow")
	procInvalidateRect             = user32.NewProc("InvalidateRect")
	procRedrawWindow               = user32.NewProc("RedrawWindow")
	procSetScrollInfo              = user32.NewProc("SetScrollInfo")
	procGetScrollInfo              = user32.NewProc("GetScrollInfo")
	procLoadCursorW                = user32.NewProc("LoadCursorW")
	procLoadImageW                 = user32.NewProc("LoadImageW")
	procDestroyIcon                = user32.NewProc("DestroyIcon")
	procGetDpiForWindow            = user32.NewProc("GetDpiForWindow")
	procGetDpiForSystem            = user32.NewProc("GetDpiForSystem")
	procSetTimer                   = user32.NewProc("SetTimer")
	procMessageBoxW                = user32.NewProc("MessageBoxW")
	procGetDC                      = user32.NewProc("GetDC")
	procReleaseDC                  = user32.NewProc("ReleaseDC")
	procDrawTextW                  = user32.NewProc("DrawTextW")
	procDrawIconEx                 = user32.NewProc("DrawIconEx")
	procFillRect                   = user32.NewProc("FillRect")
	procBeginPaint                 = user32.NewProc("BeginPaint")
	procEndPaint                   = user32.NewProc("EndPaint")
	procGetSysColor                = user32.NewProc("GetSysColor")
	procGetSysColorBrush           = user32.NewProc("GetSysColorBrush")
	procSystemParametersInfoForDpi = user32.NewProc("SystemParametersInfoForDpi")
	procGetSystemMetricsForDpi     = user32.NewProc("GetSystemMetricsForDpi")
	procAdjustWindowRectExForDpi   = user32.NewProc("AdjustWindowRectExForDpi")
	procSetForegroundWindow        = user32.NewProc("SetForegroundWindow")
	procGetWindowTextLengthW       = user32.NewProc("GetWindowTextLengthW")
	procSetFocus                   = user32.NewProc("SetFocus")
	procCreateFontIndirectW        = gdi32.NewProc("CreateFontIndirectW")
	procDeleteObject               = gdi32.NewProc("DeleteObject")
	procSelectObject               = gdi32.NewProc("SelectObject")
	procSetTextColor               = gdi32.NewProc("SetTextColor")
	procSetBkColor                 = gdi32.NewProc("SetBkColor")
	procSetBkMode                  = gdi32.NewProc("SetBkMode")
	procCreateSolidBrush           = gdi32.NewProc("CreateSolidBrush")
	procGetModuleHandleW           = kernel32.NewProc("GetModuleHandleW")
	procInitCommonControlsEx       = comctl32.NewProc("InitCommonControlsEx")
	procShellExecuteW              = shell32.NewProc("ShellExecuteW")
	procBeginDeferWindowPos        = user32.NewProc("BeginDeferWindowPos")
	procDeferWindowPos             = user32.NewProc("DeferWindowPos")
	procEndDeferWindowPos          = user32.NewProc("EndDeferWindowPos")
)

// Window styles.
const (
	wsOverlappedWindow = 0x00CF0000
	wsChild            = 0x40000000
	wsVisible          = 0x10000000
	wsVScroll          = 0x00200000
	wsTabStop          = 0x00010000
	wsGroup            = 0x00020000
	wsClipChildren     = 0x02000000
	wsClipSiblings     = 0x04000000

	wsExControlParent = 0x00010000

	cwUseDefault = 0x80000000
)

// Messages.
const (
	wmDestroy        = 0x0002
	wmSize           = 0x0005
	wmPaint          = 0x000F
	wmClose          = 0x0010
	wmEraseBkgnd     = 0x0014
	wmGetMinMaxInfo  = 0x0024
	wmSetFont        = 0x0030
	wmSetIcon        = 0x0080
	wmNotify         = 0x004E
	wmCommand        = 0x0111
	wmTimer          = 0x0113
	wmVScroll        = 0x0115
	wmCtlColorEdit   = 0x0133
	wmCtlColorBtn    = 0x0135
	wmCtlColorStatic = 0x0138
	wmMouseWheel     = 0x020A
	wmSetRedraw      = 0x000B
	wmDpiChanged     = 0x02E0
	wmApp            = 0x8000
)

// Controls.
const (
	bsPushButton    = 0x0
	bsDefPushButton = 0x1
	bsAutoCheckBox  = 0x3
	bsRadioButton   = 0x4
	bsMultiLine     = 0x2000
	bmGetCheck      = 0x00F0
	bmSetCheck      = 0x00F1
	bnClicked       = 0

	ssLeft     = 0x0
	ssCenter   = 0x1
	ssNoPrefix = 0x80

	esMultiLine   = 0x4
	esAutoVScroll = 0x40
	esAutoHScroll = 0x80
	esReadOnly    = 0x800
	emSetSel      = 0x00B1
	emScrollCaret = 0x00B7
	emReplaceSel  = 0x00C2
	emSetLimit    = 0x00C5

	pbmSetPos     = 0x0402
	pbmSetRange32 = 0x0406

	nmClick  = ^uint32(1) // NM_CLICK (-2)
	nmReturn = ^uint32(3) // NM_RETURN (-4)
)

// Scrolling, showing, positioning, drawing.
const (
	sbVert          = 1
	sifRange        = 0x1
	sifPage         = 0x2
	sifPos          = 0x4
	sifTrackPos     = 0x10
	sbLineUp        = 0
	sbLineDown      = 1
	sbPageUp        = 2
	sbPageDown      = 3
	sbThumbTrack    = 5
	sbThumbPosition = 4
	sbTop           = 6
	sbBottom        = 7

	swHide       = 0
	swShowNormal = 1
	swShow       = 5

	swpNoSize       = 0x1
	swpNoMove       = 0x2
	swpNoZOrder     = 0x4
	swpNoActivate   = 0x10
	swpShowWindow   = 0x40
	swpHideWindow   = 0x80
	rdwInvalidate   = 0x1
	rdwErase        = 0x4
	rdwAllChildren  = 0x80
	rdwFrame        = 0x400
	colorWindow     = 5
	colorWindowText = 8
	colorGrayText   = 17
	colorHighlight  = 13

	dtCenter     = 0x1
	dtWordBreak  = 0x10
	dtSingleLine = 0x20
	dtCalcRect   = 0x400
	dtNoPrefix   = 0x800
	dtEditCtl    = 0x2000
	transparent  = 1

	imageIcon   = 1
	idcArrow    = 32512
	diNormal    = 0x3
	smCxMenuChk = 71
	smCxIcon    = 11
	smCxSmIcon  = 49

	spiGetNonClientMetrics = 0x0029

	mbOK          = 0x0
	mbIconError   = 0x10
	mbIconWarning = 0x30
	mbIconInfo    = 0x40
	mbYesNo       = 0x4
	mbDefButton2  = 0x100
	idYes         = 6
)

type point struct{ X, Y int32 }

type rect struct{ Left, Top, Right, Bottom int32 }

type msg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      point
	Private uint32
}

type wndClassEx struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   uintptr
	Icon       uintptr
	Cursor     uintptr
	Background uintptr
	MenuName   *uint16
	ClassName  *uint16
	IconSm     uintptr
}

type scrollInfo struct {
	Size, Mask uint32
	Min, Max   int32
	Page       uint32
	Pos, Track int32
}

type logFont struct {
	Height, Width, Escapement, Orientation, Weight int32
	Italic, Underline, StrikeOut, CharSet          byte
	OutPrecision, ClipPrecision, Quality, Pitch    byte
	FaceName                                       [32]uint16
}

type nonClientMetrics struct {
	Size                                                 uint32
	BorderWidth, ScrollWidth, ScrollHeight, CaptionWidth int32
	CaptionHeight                                        int32
	CaptionFont                                          logFont
	SmCaptionWidth, SmCaptionHeight                      int32
	SmCaptionFont                                        logFont
	MenuWidth, MenuHeight                                int32
	MenuFont, StatusFont, MessageFont                    logFont
	PaddedBorderWidth                                    int32
}

type paintStruct struct {
	Hdc         uintptr
	Erase       int32
	Paint       rect
	Restore     int32
	IncUpdate   int32
	RGBReserved [32]byte
}

type nmhdr struct {
	From uintptr
	ID   uintptr
	Code uint32
}

type minMaxInfo struct {
	Reserved, MaxSize, MaxPosition, MinTrackSize, MaxTrackSize point
}

func utf16(s string) *uint16 {
	p, err := syscall.UTF16PtrFromString(s)
	if err != nil { // a NUL inside: drop it
		p, _ = syscall.UTF16PtrFromString(stripNUL(s))
	}
	return p
}

func stripNUL(s string) string {
	b := []byte(s)
	out := b[:0]
	for _, c := range b {
		if c != 0 {
			out = append(out, c)
		}
	}
	return string(out)
}

// ptrString passes a string to a call that keeps no hold of it.
func ptrString(s string) uintptr { return uintptr(unsafe.Pointer(utf16(s))) }

func call(p *syscall.LazyProc, args ...uintptr) uintptr {
	r, _, _ := p.Call(args...)
	return r
}

func ptr[T any](v *T) uintptr { return uintptr(unsafe.Pointer(v)) }

func sendMessage(h uintptr, m uint32, w, l uintptr) uintptr {
	return call(procSendMessageW, h, uintptr(m), w, l)
}

func setText(h uintptr, s string) { call(procSetWindowTextW, h, uintptr(unsafe.Pointer(utf16(s)))) }

func show(h uintptr, on bool) {
	if on {
		call(procShowWindow, h, swShow)
	} else {
		call(procShowWindow, h, swHide)
	}
}

func enable(h uintptr, on bool) {
	v := uintptr(0)
	if on {
		v = 1
	}
	call(procEnableWindow, h, v)
}

func rgb(r, g, b byte) uint32 { return uint32(r) | uint32(g)<<8 | uint32(b)<<16 }

func loword(v uintptr) int { return int(uint16(v)) }
func hiword(v uintptr) int { return int(uint16(v >> 16)) }

func messageBox(owner uintptr, title, text string, flags uintptr) {
	call(procMessageBoxW, owner, uintptr(unsafe.Pointer(utf16(text))), uintptr(unsafe.Pointer(utf16(title))), flags)
}

// messageBoxYesNo asks a question whose default answer is No.
func messageBoxYesNo(owner uintptr, title, text string) bool {
	return call(procMessageBoxW, owner, uintptr(unsafe.Pointer(utf16(text))), uintptr(unsafe.Pointer(utf16(title))),
		mbYesNo|mbIconWarning|mbDefButton2) == idYes
}

// openURL opens a web page in the user's browser.
func openURL(url string) {
	call(procShellExecuteW, 0, ptrString("open"), ptrString(url), 0, 0, swShowNormal)
}
