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
// each page as <WHEELHOUSE_GUI_SHOTS>/<name>-<light|dark>.png
// (WHEELHOUSE_GUI_SCHEME).

var (
	dwmapi = syscall.NewLazyDLL("dwmapi.dll")

	procGetWindowRect          = user32.NewProc("GetWindowRect")
	procPrintWindow            = user32.NewProc("PrintWindow")
	procCreateCompatibleBitmap = gdi32.NewProc("CreateCompatibleBitmap")
	procGetDIBits              = gdi32.NewProc("GetDIBits")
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

// (bitmapInfoHeader, CreateCompatibleDC and DeleteDC: screen.go's.)

// autoplayShots runs the screenshot demo: the same pages, at the same
// times, as the GTK app's.
func (w *window) autoplayShots() {
	dir := os.Getenv("WHEELHOUSE_GUI_SHOTS")
	if dir == "" {
		dir = "."
	}
	shotHwnd := func(hwnd uintptr, name string) {
		scheme := "light"
		if themeDark {
			scheme = "dark"
		}
		path := filepath.Join(dir, name+"-"+scheme+".png")
		err := capture(hwnd, path)
		diag("shot %s: %v", path, err)
		fmt.Println("shot", name, err)
	}
	shot := func(name string) { shotHwnd(w.hwnd, name) }
	shotOf = func(s *screenWindow, name string) {
		if s == nil {
			fmt.Println("shot", name, "no window")
			return
		}
		shotHwnd(s.hwnd, name)
	}
	// Top left, so the whole window is on a small screen (a CI runner's).
	call(procSetWindowPos, w.hwnd, 0, 0, 0, 0, 0, swpNoSize|swpNoZOrder)
	plan := map[int]func(){
		2:  func() { shot("welcome") },
		3:  func() { w.push(w.detectPage()) },
		9:  func() { shot("choose") },
		10: func() { w.top().scrollTo(1 << 20) },
		11: func() { shot("choose2") },
		12: func() { w.confirmInstall("2.0.4", "full", "everything", demoInfo().FireWireGUID) },
		14: func() { shot("confirm") },
		16: func() { w.click("Install") },
		28: func() { shot("progress") }, // flashing
		36: func() { shot("done") },
		37: func() { w.openScreen() }, // the iPod Screen, on the demo's pretend iPod
		41: func() { shotOf(screenWin, "screen") },
		42: func() {
			if s := screenWin; s != nil { // what shows only while it is used
				s.coach, s.help = true, false
				s.invalidate()
			}
		},
		43: func() { shotOf(screenWin, "screen-coach") },
		44: func() {
			if s := screenWin; s != nil {
				s.coach, s.help = false, true
				s.invalidate()
			}
		},
		45: func() { shotOf(screenWin, "screen-help") },
		46: func() {
			if screenWin != nil {
				call(procPostMessageW, screenWin.hwnd, wmClose, 0, 0)
			}
		},
		47: func() { call(procPostMessageW, w.hwnd, wmClose, 0, 0) },
	}
	t := 0
	w.every(shotsTimer, 1000, func() {
		t++
		if f := plan[t]; f != nil {
			f()
		}
	})
}

// click presses the open dialog's button labelled text.
func (w *window) click(text string) {
	if d := w.dialog; d != nil {
		for _, c := range d.p.ctls {
			if c.text == text && c.onClick != nil {
				c.onClick()
				return
			}
		}
	}
	diag("shots: no %q button", text)
}

// shotOf saves the iPod Screen window (autoplayShots sets it).
var shotOf func(*screenWindow, string)

// capture saves a window, frame included, as a PNG.
func capture(hwnd uintptr, path string) error {
	var win, vis rect
	call(procGetWindowRect, hwnd, ptr(&win))
	if call(procDwmGetWindowAttribute, hwnd, dwmwaExtendedFrameBounds, ptr(&vis), unsafe.Sizeof(vis)) != 0 {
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
	ok := call(procPrintWindow, hwnd, mem, pwRenderFullContent)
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
