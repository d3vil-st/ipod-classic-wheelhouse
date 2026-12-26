// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package win32

import (
	"image"
	"math"
	"syscall"
	"unsafe"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/remote"
)

// Drawing: shapes with GDI+ (antialiased; part of Windows), text with GDI.

var (
	gdiplus = syscall.NewLazyDLL("gdiplus.dll")

	procGdiplusStartup          = gdiplus.NewProc("GdiplusStartup")
	procGdipCreateFromHDC       = gdiplus.NewProc("GdipCreateFromHDC")
	procGdipDeleteGraphics      = gdiplus.NewProc("GdipDeleteGraphics")
	procGdipSetSmoothingMode    = gdiplus.NewProc("GdipSetSmoothingMode")
	procGdipSetPixelOffsetMode  = gdiplus.NewProc("GdipSetPixelOffsetMode")
	procGdipCreateSolidFill     = gdiplus.NewProc("GdipCreateSolidFill")
	procGdipDeleteBrush         = gdiplus.NewProc("GdipDeleteBrush")
	procGdipCreatePen1          = gdiplus.NewProc("GdipCreatePen1")
	procGdipSetPenLineCap197819 = gdiplus.NewProc("GdipSetPenLineCap197819")
	procGdipSetPenLineJoin      = gdiplus.NewProc("GdipSetPenLineJoin")
	procGdipDeletePen           = gdiplus.NewProc("GdipDeletePen")
	procGdipCreatePath          = gdiplus.NewProc("GdipCreatePath")
	procGdipDeletePath          = gdiplus.NewProc("GdipDeletePath")
	procGdipAddPathArc          = gdiplus.NewProc("GdipAddPathArc")
	procGdipAddPathLine2        = gdiplus.NewProc("GdipAddPathLine2")
	procGdipClosePathFigure     = gdiplus.NewProc("GdipClosePathFigure")
	procGdipFillPath            = gdiplus.NewProc("GdipFillPath")
	procGdipDrawPath            = gdiplus.NewProc("GdipDrawPath")

	procGetTextFaceW = gdi32.NewProc("GetTextFaceW")

	gdipToken uintptr
)

func startDrawing() {
	in := struct {
		Version    uint32
		Callback   uintptr
		NoThread   int32
		NoExternal int32
	}{Version: 1}
	if r := call(procGdiplusStartup, ptr(&gdipToken), ptr(&in), 0); r != 0 {
		diag("GdiplusStartup: %d", r)
	}
}

// gfx draws shapes into a DC; its sizes are pixels, a pixel's edges at whole
// numbers. Close it before drawing text over them.
type gfx struct{ g uintptr }

func newGfx(hdc uintptr) *gfx {
	g := &gfx{}
	call(procGdipCreateFromHDC, hdc, ptr(&g.g))
	call(procGdipSetSmoothingMode, g.g, 4)   // antialiased
	call(procGdipSetPixelOffsetMode, g.g, 4) // half
	return g
}

func (g *gfx) close() { call(procGdipDeleteGraphics, g.g) }

// real passes a float to GDI+ (a 32-bit one, by its bits: Go hands an
// argument over in both registers it may be looked for in).
func real(v float64) uintptr { return uintptr(math.Float32bits(float32(v))) }

func argb(c uint32, alpha float64) uintptr {
	return uintptr(uint32(alpha*255+.5)<<24 | c&0xff<<16 | c&0xff00 | c>>16&0xff)
}

// path runs f with a path to add to, then fills and strokes it.
func (g *gfx) path(f func(p uintptr), fill func(p uintptr)) {
	var p uintptr
	call(procGdipCreatePath, 0, ptr(&p))
	f(p)
	fill(p)
	call(procGdipDeletePath, p)
}

func (g *gfx) filled(c uint32, alpha float64) func(uintptr) {
	return func(p uintptr) {
		var b uintptr
		call(procGdipCreateSolidFill, argb(c, alpha), ptr(&b))
		call(procGdipFillPath, g.g, b, p)
		call(procGdipDeleteBrush, b)
	}
}

func (g *gfx) stroked(c uint32, width float64) func(uintptr) {
	return func(p uintptr) {
		var pen uintptr
		call(procGdipCreatePen1, argb(c, 1), real(width), 2, ptr(&pen)) // UnitPixel
		call(procGdipSetPenLineCap197819, pen, 2, 2, 0)                 // round ends
		call(procGdipSetPenLineJoin, pen, 2)
		call(procGdipDrawPath, g.g, pen, p)
		call(procGdipDeletePen, pen)
	}
}

func roundPath(x, y, w, h, r float64) func(uintptr) {
	r = min(r, w/2, h/2)
	return func(p uintptr) {
		d := 2 * r
		for _, a := range [][3]float64{{x, y, 180}, {x + w - d, y, 270}, {x + w - d, y + h - d, 0}, {x, y + h - d, 90}} {
			call(procGdipAddPathArc, p, real(a[0]), real(a[1]), real(d), real(d), real(a[2]), real(90))
		}
		call(procGdipClosePathFigure, p)
	}
}

func (g *gfx) round(x, y, w, h, r float64, c uint32) {
	g.path(roundPath(x, y, w, h, r), g.filled(c, 1))
}

// roundLine is a rounded rectangle's line, inside its edge.
func (g *gfx) roundLine(x, y, w, h, r, width float64, c uint32) {
	i := width / 2
	g.path(roundPath(x+i, y+i, w-width, h-width, r-i), g.stroked(c, width))
}

func (g *gfx) circle(cx, cy, r float64, c uint32, alpha float64) {
	g.path(roundPath(cx-r, cy-r, 2*r, 2*r, r), g.filled(c, alpha))
}

func (g *gfx) arc(cx, cy, r, from, sweep, width float64, c uint32, alpha float64) {
	g.path(func(p uintptr) {
		call(procGdipAddPathArc, p, real(cx-r), real(cy-r), real(2*r), real(2*r), real(from), real(sweep))
	}, func(p uintptr) {
		var pen uintptr
		call(procGdipCreatePen1, argb(c, alpha), real(width), 2, ptr(&pen))
		call(procGdipSetPenLineCap197819, pen, 2, 2, 0)
		call(procGdipDrawPath, g.g, pen, p)
		call(procGdipDeletePen, pen)
	})
}

// line draws through points x0, y0, x1, y1, …
func (g *gfx) line(width float64, c uint32, xy ...float64) {
	pts := make([]float32, len(xy))
	for i, v := range xy {
		pts[i] = float32(v)
	}
	g.path(func(p uintptr) {
		call(procGdipAddPathLine2, p, uintptr(unsafe.Pointer(&pts[0])), uintptr(len(pts)/2))
	}, g.stroked(c, width))
}

// polygon fills the shape through the points.
func (g *gfx) polygon(c uint32, xy ...float64) {
	pts := make([]float32, len(xy))
	for i, v := range xy {
		pts[i] = float32(v)
	}
	g.path(func(p uintptr) {
		call(procGdipAddPathLine2, p, uintptr(unsafe.Pointer(&pts[0])), uintptr(len(pts)/2))
		call(procGdipClosePathFigure, p)
	}, g.filled(c, 1))
}

// chevron points down (up, turned), centred at x, y, size s wide.
func (g *gfx) chevron(x, y, s, width float64, c uint32, up bool) {
	h := s / 4
	if up {
		h = -h
	}
	g.line(width, c, x-s/2, y-h, x, y+h, x+s/2, y-h)
}

// buffered draws r in memory, then shows it at once: no flicker.
func buffered(hdc uintptr, r rect, f func(dc uintptr)) {
	width, height := uintptr(r.Right-r.Left), uintptr(r.Bottom-r.Top)
	if r.Right <= r.Left || r.Bottom <= r.Top {
		return
	}
	dc := call(procCreateCompatibleDC, hdc)
	bmp := call(procCreateCompatibleBitmap, hdc, width, height)
	old := call(procSelectObject, dc, bmp)
	call(procSetBkMode, dc, transparent)
	f(dc)
	call(procBitBlt, hdc, uintptr(r.Left), uintptr(r.Top), width, height, dc, 0, 0, srcCopy)
	call(procSelectObject, dc, old)
	call(procDeleteObject, bmp)
	call(procDeleteDC, dc)
}

// drawImage puts an opaque picture at x, y.
func drawImage(hdc uintptr, img *image.RGBA, x, y int) {
	b := img.Bounds()
	W, H := b.Dx(), b.Dy()
	bmi := bitmapInfoHeader{Size: 40, Width: int32(W), Height: -int32(H), Planes: 1, BitCount: 32}
	var bits unsafe.Pointer
	dib := call(procCreateDIBSection, hdc, ptr(&bmi), 0, ptr(&bits), 0, 0)
	if dib == 0 || bits == nil {
		return
	}
	px := unsafe.Slice((*byte)(bits), W*H*4)
	for i := 0; i < len(px); i += 4 {
		px[i], px[i+1], px[i+2], px[i+3] = img.Pix[i+2], img.Pix[i+1], img.Pix[i], 255
	}
	dc := call(procCreateCompatibleDC, hdc)
	old := call(procSelectObject, dc, dib)
	call(procBitBlt, hdc, uintptr(x), uintptr(y), uintptr(W), uintptr(H), dc, 0, 0, srcCopy)
	call(procSelectObject, dc, old)
	call(procDeleteDC, dc)
	call(procDeleteObject, dib)
}

func colourOf(c uint32) remote.Colour {
	return remote.Colour{R: float64(c&0xff) / 255, G: float64(c>>8&0xff) / 255, B: float64(c>>16&0xff) / 255, A: 1}
}

// ipodPicture is the iPod beside a page's heading, height px high on bg.
func ipodPicture(height int, bg uint32) *image.RGBA {
	width := int(math.Ceil(float64(height) * remote.BodyWidth / remote.BodyHeight))
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	remote.Paint(img, remote.Fit(float64(width), float64(height), 0), remote.Look{Shell: remote.SilverShell, Background: colourOf(bg)})
	return img
}

// put draws text in r: one line, centred on it, cut short with an ellipsis,
// or (wrap) as many as it takes from the top; its colour is c.
func (w *window) put(dc uintptr, f fontRole, c uint32, text string, r rect, flags uintptr) {
	call(procSelectObject, dc, w.fonts[f])
	call(procSetTextColor, dc, uintptr(c))
	call(procDrawTextW, dc, uintptr(unsafe.Pointer(utf16(text))), ^uintptr(0), ptr(&r), flags|dtNoPrefix)
}

const (
	dtRight    = 0x2
	dtEllipsis = 0x8000
	oneLine    = dtSingleLine | dtVCenter | dtEllipsis
	wrapped    = dtWordBreak | dtEditCtl
)
