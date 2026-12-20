// SPDX-License-Identifier: GPL-3.0-or-later

//go:build gtk

package ui

/*
#include <stdlib.h>
#include "canvas.h"
*/
import "C"

import (
	"runtime/cgo"
	"unsafe"
)

// Canvas is a widget drawn with render nodes (canvas.c): shapes, gradients,
// text and textures that the renderer draws at the display's own scale, so
// they stay sharp at a fractional one (a drawing area's cairo does not).
type Canvas struct{ Widget }

//export goSnapshot
func goSnapshot(h C.guintptr, s *C.GtkSnapshot, w, ht C.int) {
	cgo.Handle(h).Value().(func(*Snapshot, int, int))(&Snapshot{s: s}, int(w), int(ht))
}

// NewCanvas is a canvas that draw paints, given its size.
func NewCanvas(draw func(s *Snapshot, width, height int)) *Canvas {
	c := &Canvas{}
	c.Widget = widget(C.wh_canvas_new(C.guintptr(cgo.NewHandle(draw))))
	return c
}

// SurfaceScale is the display's device pixels for each of the widget's,
// fractional where the display's is (1.25 at 125 %).
func (w *Widget) SurfaceScale() float64 { return float64(C.wh_widget_surface_scale(w.w())) }

// RGBA is a colour, each part 0..1.
type RGBA struct{ R, G, B, A float64 }

func (c RGBA) gdk() *C.GdkRGBA {
	return &C.GdkRGBA{red: C.float(c.R), green: C.float(c.G), blue: C.float(c.B), alpha: C.float(c.A)}
}

// Snapshot is the canvas's drawing, valid inside its draw function.
type Snapshot struct{ s *C.GtkSnapshot }

// FillRounded fills a rectangle with corners of radius r.
func (s *Snapshot) FillRounded(x, y, w, h, r float64, c RGBA) {
	C.wh_fill_rounded(s.s, C.double(x), C.double(y), C.double(w), C.double(h), C.double(r), c.gdk())
}

// FillRoundedGradient fills it with a vertical gradient, top to bottom.
func (s *Snapshot) FillRoundedGradient(x, y, w, h, r float64, top, bottom RGBA) {
	C.wh_fill_rounded_gradient(s.s, C.double(x), C.double(y), C.double(w), C.double(h), C.double(r),
		top.gdk(), bottom.gdk())
}

// BorderRounded draws its edge, `width` wide, inside it.
func (s *Snapshot) BorderRounded(x, y, w, h, r, width float64, c RGBA) {
	C.wh_border_rounded(s.s, C.double(x), C.double(y), C.double(w), C.double(h), C.double(r),
		C.double(width), c.gdk())
}

// FillCircle fills the circle (cx, cy, r).
func (s *Snapshot) FillCircle(cx, cy, r float64, c RGBA) { s.FillRounded(cx-r, cy-r, 2*r, 2*r, r, c) }

// FillCircleGradient fills it with a vertical gradient.
func (s *Snapshot) FillCircleGradient(cx, cy, r float64, top, bottom RGBA) {
	s.FillRoundedGradient(cx-r, cy-r, 2*r, 2*r, r, top, bottom)
}

// BorderCircle draws the circle's edge.
func (s *Snapshot) BorderCircle(cx, cy, r, width float64, c RGBA) {
	s.BorderRounded(cx-r, cy-r, 2*r, 2*r, r, width, c)
}

// FillPolygon fills the polygon of the points (x, y pairs).
func (s *Snapshot) FillPolygon(xy []float64, c RGBA) {
	if len(xy) < 6 {
		return
	}
	p := C.malloc(C.size_t(len(xy)) * C.size_t(unsafe.Sizeof(C.double(0))))
	defer C.free(p)
	pts := unsafe.Slice((*C.double)(p), len(xy))
	for i, v := range xy {
		pts[i] = C.double(v)
	}
	C.wh_fill_polygon(s.s, (*C.double)(p), C.int(len(xy)/2), c.gdk())
}

// FillWedge fills the slice of the circle between two angles (radians,
// clockwise).
func (s *Snapshot) FillWedge(cx, cy, r, from, to float64, c RGBA) {
	C.wh_fill_wedge(s.s, C.double(cx), C.double(cy), C.double(r), C.double(from), C.double(to), c.gdk())
}

// TextCentred shows bold sans text px pixels high, centred at (cx, cy), in
// the canvas c's fonts.
func (s *Snapshot) TextCentred(on *Canvas, text string, cx, cy, px float64, c RGBA) {
	t := C.CString(text)
	defer C.free(unsafe.Pointer(t))
	C.wh_text_centred(s.s, on.w(), t, C.double(cx), C.double(cy), C.double(px), c.gdk())
}

// Texture is pixels for the renderer (a GdkTexture).
type Texture struct {
	t    *C.GdkTexture
	W, H int
}

// NewTexture copies red, green, blue, alpha bytes (rows stride apart) into a
// w x h texture.
func NewTexture(w, h, stride int, pix []byte) *Texture {
	if w <= 0 || h <= 0 || len(pix) < stride*(h-1)+4*w {
		return nil
	}
	return &Texture{t: C.wh_texture_new_rgba(C.int(w), C.int(h), (*C.guchar)(unsafe.Pointer(&pix[0])),
		C.gsize(len(pix)), C.gsize(stride)), W: w, H: h}
}

// Unref lets the texture go.
func (t *Texture) Unref() {
	if t != nil && t.t != nil {
		C.g_object_unref(C.gpointer(t.t))
		t.t = nil
	}
}

// Texture draws the texture into the rectangle, by the nearest pixel or
// linearly filtered.
func (s *Snapshot) Texture(t *Texture, x, y, w, h float64, nearest bool) {
	if t == nil || t.t == nil {
		return
	}
	n := C.gboolean(0)
	if nearest {
		n = 1
	}
	C.wh_texture(s.s, t.t, C.double(x), C.double(y), C.double(w), C.double(h), n)
}

// QueueDraw on a canvas asks for it to be drawn again.
func (c *Canvas) QueueDraw() { c.Widget.QueueDraw() }

// TextBlock shows text px pixels high wrapped to width, each line centred,
// the block centred at (cx, cy); its first line bold with heading.
func (s *Snapshot) TextBlock(on *Canvas, text string, cx, cy, width, px float64, heading bool, c RGBA) {
	t := C.CString(text)
	defer C.free(unsafe.Pointer(t))
	h := C.gboolean(0)
	if heading {
		h = 1
	}
	C.wh_text_block(s.s, on.w(), t, C.double(cx), C.double(cy), C.double(width), C.double(px), h, c.gdk())
}
