// SPDX-License-Identifier: GPL-3.0-or-later

package remote

import (
	"image"
	"math"
)

// The iPod's front drawn in software, for a front end without a vector
// renderer (the Win32 window): the GTK window's drawing (its shapes and
// colours), each shape antialiased by its distance from the pixel, and the
// screen's picture scaled sharp. Text (the wheel's MENU, a message on the
// screen) is the front end's: MenuLabel and Layout.Screen say where.

// Colour is a colour with alpha, each 0..1.
type Colour struct{ R, G, B, A float64 }

// Shell is an iPod classic's front: silver, or black for a dark style (the
// two the 2009 iPod came in).
type Shell struct {
	Top, Bottom, Edge       Colour // the body's gradient and its rim
	Ring, RingEdge, Label   Colour // the click wheel
	CentreTop, CentreBottom Colour // the centre button
}

var (
	SilverShell = Shell{
		Top: Colour{.93, .935, .945, 1}, Bottom: Colour{.78, .79, .80, 1}, Edge: Colour{.62, .63, .65, 1},
		Ring: Colour{.975, .975, .975, 1}, RingEdge: Colour{.74, .75, .76, 1}, Label: Colour{.60, .62, .64, 1},
		CentreTop: Colour{.91, .915, .925, 1}, CentreBottom: Colour{.80, .81, .82, 1},
	}
	BlackShell = Shell{
		Top: Colour{.25, .255, .27, 1}, Bottom: Colour{.11, .115, .125, 1}, Edge: Colour{.36, .37, .39, 1},
		Ring: Colour{.12, .125, .13, 1}, RingEdge: Colour{.30, .31, .33, 1}, Label: Colour{.62, .63, .66, 1},
		CentreTop: Colour{.22, .225, .235, 1}, CentreBottom: Colour{.14, .145, .155, 1},
	}

	bezelColour  = Colour{.03, .03, .035, 1}
	noScreen     = Colour{.10, .10, .11, 1}
	MessageInk   = Colour{.85, .86, .88, 1} // a message on the empty screen
	pressedShade = Colour{0, 0, 0, .10}
)

// Look is how Paint draws the front.
type Look struct {
	Shell      Shell
	Background Colour // the area around the iPod
	Pressed    string // the button drawn pressed: "select", a ring button, or ""
}

// Screen is the screen's rectangle in the area's pixels.
func (l Layout) Screen() (x, y, w, h float64) {
	return l.X + ScreenX*l.Scale, l.Y + ScreenY*l.Scale, ScreenWidth * l.Scale, ScreenHeight * l.Scale
}

// MenuLabel is where the wheel's MENU goes: its centre, its height (in
// the area's pixels) and colour.
func MenuLabel(l Layout, s Shell) (x, y, height float64, c Colour) {
	labelAt := (WheelRadius + CenterRadius) / 2
	return l.X + WheelX*l.Scale, l.Y + (WheelY-labelAt)*l.Scale, 2.6 * l.Scale, s.Label
}

// Paint draws the front laid out by l over all of img: the background,
// the body, the screen's black window and the empty screen, the click
// wheel with its icons; PaintScreen then draws a picture into the screen.
func Paint(img *image.RGBA, l Layout, look Look) {
	b := img.Bounds()
	c := look.Shell
	fillRect(img, b, look.Background)
	mm := func(v float64) float64 { return v * l.Scale }
	px, py := func(v float64) float64 { return l.X + mm(v) }, func(v float64) float64 { return l.Y + mm(v) }
	line := math.Max(1, mm(0.3))

	// The body: a gradient, its rim inside the edge.
	bx, by, bw, bh, br := px(0), py(0), mm(BodyWidth), mm(BodyHeight), mm(BodyRadius)
	body := func(x, y float64) float64 { return roundRect(x, y, bx, by, bw, bh, br) }
	paint(img, bx, by, bw, bh, cover(body), vertical(by, bh, c.Top, c.Bottom))
	paint(img, bx, by, bw, bh, band(body, math.Max(1, mm(0.35))), flat(c.Edge))

	// The screen in its black window.
	m := BezelMargin
	wx0, wy0, ww, wh := px(ScreenX-m), py(ScreenY-m), mm(ScreenWidth+2*m), mm(ScreenHeight+2*m)
	paint(img, wx0, wy0, ww, wh, cover(func(x, y float64) float64 {
		return roundRect(x, y, wx0, wy0, ww, wh, mm(1.4))
	}), flat(bezelColour))
	sx, sy, sw, sh := l.Screen()
	paint(img, sx, sy, sw, sh, cover(func(x, y float64) float64 {
		return roundRect(x, y, sx, sy, sw, sh, 0)
	}), flat(noScreen))

	// The click wheel: its ring, the pressed quarter darker, the icons.
	cx, cy, r := px(WheelX), py(WheelY), mm(WheelRadius)
	ring := func(x, y float64) float64 { return math.Hypot(x-cx, y-cy) - r }
	paint(img, cx-r, cy-r, 2*r, 2*r, cover(ring), flat(c.Ring))
	paint(img, cx-r, cy-r, 2*r, 2*r, band(ring, line), flat(c.RingEdge))
	if q, ok := map[string]float64{"next": 0, "play": math.Pi / 2, "previous": math.Pi,
		"menu": 3 * math.Pi / 2}[look.Pressed]; ok {
		a0, a1, rr := q-math.Pi/4, q+math.Pi/4, r-line
		paint(img, cx-rr, cy-rr, 2*rr, 2*rr, cover(func(x, y float64) float64 {
			dx, dy := x-cx, y-cy
			return math.Max(math.Hypot(dx, dy)-rr, math.Max(dx*math.Sin(a0)-dy*math.Cos(a0),
				-dx*math.Sin(a1)+dy*math.Cos(a1)))
		}), flat(pressedShade))
	}
	labelAt := mm((WheelRadius + CenterRadius) / 2)
	icon := mm(1.5)                       // half an icon's height
	triangle := func(x, y, dir float64) { // pointing right (dir 1) or left (-1)
		pts := []float64{x - dir*icon*0.8, y - icon, x + dir*icon*0.8, y, x - dir*icon*0.8, y + icon}
		paint(img, x-icon, y-icon, 2*icon, 2*icon, cover(func(px, py float64) float64 {
			return polygon(px, py, pts)
		}), flat(c.Label))
	}
	bar := func(x, y float64) {
		paint(img, x-icon*0.2, y-icon, icon*0.4, 2*icon, cover(func(px, py float64) float64 {
			return roundRect(px, py, x-icon*0.2, y-icon, icon*0.4, 2*icon, 0)
		}), flat(c.Label))
	}
	nx, ny := cx+labelAt, cy // next: ▶▶|
	triangle(nx-icon*1.3, ny, 1)
	triangle(nx+icon*0.2, ny, 1)
	bar(nx+icon*1.25, ny)
	rx := cx - labelAt // previous: |◀◀
	triangle(rx+icon*1.3, ny, -1)
	triangle(rx-icon*0.2, ny, -1)
	bar(rx-icon*1.25, ny)
	pbx, pby := cx, cy+labelAt // play/pause: ▶||
	triangle(pbx-icon*0.9, pby, 1)
	bar(pbx+icon*0.75, pby)
	bar(pbx+icon*1.55, pby)

	// The centre button.
	cr := mm(CenterRadius)
	centre := func(x, y float64) float64 { return math.Hypot(x-cx, y-cy) - cr }
	paint(img, cx-cr, cy-cr, 2*cr, 2*cr, cover(centre), vertical(cy-cr, 2*cr, c.CentreTop, c.CentreBottom))
	paint(img, cx-cr, cy-cr, 2*cr, 2*cr, band(centre, math.Max(1, mm(0.25))), flat(c.RingEdge))
	if look.Pressed == "select" {
		paint(img, cx-cr, cy-cr, 2*cr, 2*cr, cover(centre), flat(Colour{0, 0, 0, .12}))
	}
}

// PaintScreen draws frame (the iPod's picture) into the screen of the
// front l lays out, each of its pixels the area it covers: sharp, a pixel
// on the boundary of two blending them by how much of each it takes.
func PaintScreen(img *image.RGBA, l Layout, frame *image.RGBA) {
	sx, sy, sw, sh := l.Screen()
	fw, fh := frame.Rect.Dx(), frame.Rect.Dy()
	b := img.Bounds()
	x0, x1 := max(b.Min.X, int(math.Round(sx))), min(b.Max.X, int(math.Round(sx+sw)))
	y0, y1 := max(b.Min.Y, int(math.Round(sy))), min(b.Max.Y, int(math.Round(sy+sh)))
	if x1 <= x0 || y1 <= y0 {
		return
	}
	cols := spans(x0, x1, sx, sw, fw)
	rows := spans(y0, y1, sy, sh, fh)
	for y := y0; y < y1; y++ {
		ry := rows[y-y0]
		dst := img.Pix[img.PixOffset(x0, y):]
		for x := x0; x < x1; x++ {
			cx := cols[x-x0]
			var acc [3]float64
			for _, row := range [2]struct {
				i int
				w float64
			}{{ry.i, 1 - ry.w}, {ry.i + 1, ry.w}} {
				if row.w == 0 {
					continue
				}
				src := frame.Pix[frame.PixOffset(frame.Rect.Min.X, frame.Rect.Min.Y+row.i):]
				for _, col := range [2]struct {
					i int
					w float64
				}{{cx.i, 1 - cx.w}, {cx.i + 1, cx.w}} {
					if col.w == 0 {
						continue
					}
					p := src[4*col.i:]
					w := row.w * col.w
					acc[0] += w * float64(p[0])
					acc[1] += w * float64(p[1])
					acc[2] += w * float64(p[2])
				}
			}
			o := 4 * (x - x0)
			dst[o], dst[o+1], dst[o+2], dst[o+3] = uint8(acc[0]+0.5), uint8(acc[1]+0.5), uint8(acc[2]+0.5), 255
		}
	}
}

// span is a device pixel's share of the source: source pixel i, and the
// part w of it that is i+1's.
type span struct {
	i int
	w float64
}

// spans are the device pixels from p0 to p1 over the source's n pixels,
// drawn from `at`, `size` device pixels long.
func spans(p0, p1 int, at, size float64, n int) []span {
	out := make([]span, p1-p0)
	k := float64(n) / size // source pixels per device pixel
	for p := p0; p < p1; p++ {
		u0, u1 := (float64(p)-at)*k, (float64(p+1)-at)*k
		i := int(math.Floor(u0))
		s := span{i: max(0, min(n-1, i))}
		if edge := float64(i + 1); u1 > edge+1e-9 && i+1 < n && i >= 0 {
			s.w = (u1 - edge) / (u1 - u0)
		}
		out[p-p0] = s
	}
	return out
}

// --- shapes ---------------------------------------------------------------

// roundRect is the signed distance from (x, y) to a rectangle with
// rounded corners (negative inside).
func roundRect(x, y, rx, ry, w, h, r float64) float64 {
	qx := math.Abs(x-(rx+w/2)) - (w/2 - r)
	qy := math.Abs(y-(ry+h/2)) - (h/2 - r)
	return math.Hypot(math.Max(qx, 0), math.Max(qy, 0)) + math.Min(math.Max(qx, qy), 0) - r
}

// polygon is the distance from (x, y) to a convex polygon (x0, y0, x1, …),
// measured from its edges' lines: exact inside and along the edges, what
// the antialiasing takes.
func polygon(x, y float64, pts []float64) float64 {
	n := len(pts) / 2
	area := 0.0
	for i := range n {
		j := (i + 1) % n
		area += pts[2*i]*pts[2*j+1] - pts[2*j]*pts[2*i+1]
	}
	d := math.Inf(-1)
	for i := range n {
		j := (i + 1) % n
		ex, ey := pts[2*j]-pts[2*i], pts[2*j+1]-pts[2*i+1]
		l := math.Hypot(ex, ey)
		nx, ny := ey/l, -ex/l // outward for a clockwise polygon (y down)
		if area < 0 {
			nx, ny = -nx, -ny
		}
		d = math.Max(d, (x-pts[2*i])*nx+(y-pts[2*i+1])*ny)
	}
	return d
}

// cover is a shape's coverage of the pixel centred at (x, y).
func cover(dist func(x, y float64) float64) func(x, y float64) float64 {
	return func(x, y float64) float64 { return math.Max(0, math.Min(1, 0.5-dist(x, y))) }
}

// band is the coverage of a shape's rim, width wide inside its edge.
func band(dist func(x, y float64) float64, width float64) func(x, y float64) float64 {
	return func(x, y float64) float64 {
		d := dist(x, y)
		return math.Max(0, math.Min(1, 0.5-d)) - math.Max(0, math.Min(1, 0.5-(d+width)))
	}
}

func flat(c Colour) func(x, y float64) Colour { return func(float64, float64) Colour { return c } }

// vertical is a gradient from top (at y0) to bottom (y0+h).
func vertical(y0, h float64, top, bottom Colour) func(x, y float64) Colour {
	return func(_, y float64) Colour {
		t := math.Max(0, math.Min(1, (y-y0)/h))
		return Colour{top.R + (bottom.R-top.R)*t, top.G + (bottom.G-top.G)*t,
			top.B + (bottom.B-top.B)*t, top.A + (bottom.A-top.A)*t}
	}
}

// paint blends a shape inside (x, y, w, h) over img: each pixel by its
// coverage, in the colour at its centre.
func paint(img *image.RGBA, x, y, w, h float64, coverage func(x, y float64) float64, colour func(x, y float64) Colour) {
	b := img.Bounds()
	x0, x1 := max(b.Min.X, int(math.Floor(x))-1), min(b.Max.X, int(math.Ceil(x+w))+1)
	y0, y1 := max(b.Min.Y, int(math.Floor(y))-1), min(b.Max.Y, int(math.Ceil(y+h))+1)
	for py := y0; py < y1; py++ {
		for px := x0; px < x1; px++ {
			fx, fy := float64(px)+0.5, float64(py)+0.5
			a := coverage(fx, fy)
			if a <= 0 {
				continue
			}
			c := colour(fx, fy)
			a *= c.A
			o := img.PixOffset(px, py)
			p := img.Pix[o : o+4 : o+4]
			p[0] = uint8(float64(p[0])*(1-a) + c.R*255*a + 0.5)
			p[1] = uint8(float64(p[1])*(1-a) + c.G*255*a + 0.5)
			p[2] = uint8(float64(p[2])*(1-a) + c.B*255*a + 0.5)
			p[3] = 255
		}
	}
}

// fillRect fills r with c, opaque.
func fillRect(img *image.RGBA, r image.Rectangle, c Colour) {
	r = r.Intersect(img.Bounds())
	v := [4]uint8{uint8(c.R*255 + 0.5), uint8(c.G*255 + 0.5), uint8(c.B*255 + 0.5), 255}
	for y := r.Min.Y; y < r.Max.Y; y++ {
		row := img.Pix[img.PixOffset(r.Min.X, y):]
		for x := range r.Dx() {
			copy(row[4*x:4*x+4], v[:])
		}
	}
}
