// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package win32

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

// The homepage's screenshots (WHEELHOUSE_GUI_DEMO=shots): the demo, clicked
// through on a timer as the GTK app's autoplayShots, saving the window at
// each page as <WHEELHOUSE_GUI_SHOTS>/<name>-light.png. Win32's controls
// have no dark style, so there is one scheme.

var (
	dwmapi = syscall.NewLazyDLL("dwmapi.dll")

	procGetWindowRect          = user32.NewProc("GetWindowRect")
	procPrintWindow            = user32.NewProc("PrintWindow")
	procCreateCompatibleDC     = gdi32.NewProc("CreateCompatibleDC")
	procCreateCompatibleBitmap = gdi32.NewProc("CreateCompatibleBitmap")
	procGetDIBits              = gdi32.NewProc("GetDIBits")
	procDeleteDC               = gdi32.NewProc("DeleteDC")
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

type bitmapInfoHeader struct {
	Size          uint32
	Width, Height int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

// autoplayShots runs the screenshot demo: the same pages, at the same
// times, as the GTK app's.
func (w *window) autoplayShots() {
	dir := os.Getenv("WHEELHOUSE_GUI_SHOTS")
	if dir == "" {
		dir = "."
	}
	shot := func(name string) {
		path := filepath.Join(dir, name+"-light.png")
		err := w.capture(path)
		diag("shot %s: %v", path, err)
		fmt.Println("shot", name, err)
	}
	// Top left, so the whole window is on a small screen (a CI runner's).
	call(procSetWindowPos, w.hwnd, 0, 0, 0, 0, 0, swpNoSize|swpNoZOrder)
	plan := map[int]func(){
		2:  func() { shot("welcome") },
		3:  func() { w.push(w.detectPage()) },
		9:  func() { shot("choose") },
		12: func() { w.push(w.confirmInstallPage("2.0.4", "full", "everything", demoInfo().FireWireGUID)) },
		14: func() { shot("confirm") },
		16: func() { w.click("Install") },
		28: func() { shot("progress") }, // flashing
		36: func() { shot("done") },
		38: func() { call(procPostMessageW, w.hwnd, wmClose, 0, 0) },
	}
	t := 0
	w.every(shotsTimer, 1000, func() {
		t++
		if f := plan[t]; f != nil {
			f()
		}
	})
}

// click presses the top page's button labelled text.
func (w *window) click(text string) {
	if p := w.top(); p != nil {
		for _, c := range p.ctls {
			if (c.kind == kButton || c.kind == kDefButton) && c.text == text && c.onClick != nil {
				c.onClick()
				return
			}
		}
	}
	diag("shots: no %q button", text)
}

// capture saves the window, frame included, as a PNG.
func (w *window) capture(path string) error {
	var win, vis rect
	call(procGetWindowRect, w.hwnd, ptr(&win))
	if call(procDwmGetWindowAttribute, w.hwnd, dwmwaExtendedFrameBounds, ptr(&vis), unsafe.Sizeof(vis)) != 0 {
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
	ok := call(procPrintWindow, w.hwnd, mem, pwRenderFullContent)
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
