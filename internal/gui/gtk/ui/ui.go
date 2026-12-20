// SPDX-License-Identifier: GPL-3.0-or-later

//go:build gtk

// Package ui is the GUI's binding to GTK 4 and libadwaita: only the calls
// it makes, straight through cgo. A general binding (gotk4) compiles all
// of GTK and takes about half an hour to build from scratch; this takes
// seconds, so the Flatpak, the snap and CI need no cache.
//
// Names follow the C API's, as gotk4 spells them (adw.NewActionRow is
// NewActionRow, gtk_widget_set_visible is (*Widget).SetVisible). Widgets
// are owned by GTK (by their parent once added): the Go values are plain
// pointers, never freed from Go.
//
// Call it from the GTK main thread only; IdleAdd hands work over from
// other goroutines.
package ui

/*
#cgo pkg-config: gtk4 libadwaita-1
#cgo LDFLAGS: -lm
#include <stdlib.h>
#include <adwaita.h>
#include <math.h>

extern void goSignal(gpointer, gpointer, guintptr);
extern gboolean goSignalBool(gpointer, guintptr);
extern gboolean goSource(guintptr);

static void tSignal2(gpointer a, gpointer d) { goSignal(a, NULL, (guintptr)d); }
static void tSignal3(gpointer a, gpointer b, gpointer d) { goSignal(a, b, (guintptr)d); }
static gboolean tSignalBool(gpointer a, gpointer d) { return goSignalBool(a, (guintptr)d); }
static gboolean tSource(gpointer d) { return goSource((guintptr)d); }

static void connect(gpointer o, const char *s, int args, guintptr h) {
	GCallback cb = args == 3 ? G_CALLBACK(tSignal3) : G_CALLBACK(tSignal2);
	g_signal_connect_data(o, s, cb, (gpointer)h, NULL, 0);
}
static void connectBool(gpointer o, const char *s, guintptr h) {
	g_signal_connect_data(o, s, G_CALLBACK(tSignalBool), (gpointer)h, NULL, 0);
}
static void idleAdd(guintptr h) { g_idle_add(tSource, (gpointer)h); }
static void timeoutAdd(guint ms, guintptr h) { g_timeout_add(ms, tSource, (gpointer)h); }

extern gboolean goKey(guintptr, guint, gboolean);
extern gboolean goScroll(guintptr, double, double, gboolean);
static gboolean tKeyPressed(GtkEventControllerKey *c, guint keyval, guint code, GdkModifierType s, gpointer d) {
	return goKey((guintptr)d, keyval, TRUE);
}
static void tKeyReleased(GtkEventControllerKey *c, guint keyval, guint code, GdkModifierType s, gpointer d) {
	goKey((guintptr)d, keyval, FALSE);
}
static void addKeyController(GtkWidget *w, guintptr h) {
	GtkEventController *c = gtk_event_controller_key_new();
	g_signal_connect_data(c, "key-pressed", G_CALLBACK(tKeyPressed), (gpointer)h, NULL, 0);
	g_signal_connect_data(c, "key-released", G_CALLBACK(tKeyReleased), (gpointer)h, NULL, 0);
	gtk_widget_add_controller(w, c);
}
static gboolean tScroll(GtkEventControllerScroll *c, double dx, double dy, gpointer d) {
	return goScroll((guintptr)d, dx, dy,
	                gtk_event_controller_scroll_get_unit(c) == GDK_SCROLL_UNIT_SURFACE);
}
static void addScrollController(GtkWidget *w, guintptr h) {
	GtkEventController *c = gtk_event_controller_scroll_new(GTK_EVENT_CONTROLLER_SCROLL_VERTICAL);
	g_signal_connect_data(c, "scroll", G_CALLBACK(tScroll), (gpointer)h, NULL, 0);
	gtk_widget_add_controller(w, c);
}
extern void goDraw(guintptr, cairo_t *, int, int);
static void tDraw(GtkDrawingArea *a, cairo_t *cr, int w, int h, gpointer d) { goDraw((guintptr)d, cr, w, h); }
static void setDrawFunc(GtkWidget *a, guintptr h) {
	gtk_drawing_area_set_draw_func(GTK_DRAWING_AREA(a), tDraw, (gpointer)h, NULL);
}
extern void goDrag(guintptr, int, double, double);
static void tDragBegin(GtkGestureDrag *g, double x, double y, gpointer d) { goDrag((guintptr)d, 0, x, y); }
static void tDragUpdate(GtkGestureDrag *g, double x, double y, gpointer d) { goDrag((guintptr)d, 1, x, y); }
static void tDragEnd(GtkGestureDrag *g, double x, double y, gpointer d) { goDrag((guintptr)d, 2, x, y); }
static void addDrag(GtkWidget *w, guintptr h) {
	GtkGesture *g = gtk_gesture_drag_new();
	g_signal_connect_data(g, "drag-begin", G_CALLBACK(tDragBegin), (gpointer)h, NULL, 0);
	g_signal_connect_data(g, "drag-update", G_CALLBACK(tDragUpdate), (gpointer)h, NULL, 0);
	g_signal_connect_data(g, "drag-end", G_CALLBACK(tDragEnd), (gpointer)h, NULL, 0);
	gtk_widget_add_controller(w, GTK_EVENT_CONTROLLER(g));
}
// RGBA bytes into a cairo RGB24 surface (blue, green, red, unused in memory).
static void imageSetRGBA(cairo_surface_t *s, const guchar *pix, int w, int h, int stride) {
	cairo_surface_flush(s);
	guchar *data = cairo_image_surface_get_data(s);
	int ds = cairo_image_surface_get_stride(s);
	for (int y = 0; y < h; y++)
		for (int x = 0; x < w; x++) {
			const guchar *p = pix + y * stride + 4 * x;
			guchar *q = data + y * ds + 4 * x;
			q[0] = p[2]; q[1] = p[1]; q[2] = p[0]; q[3] = 255;
		}
	cairo_surface_mark_dirty(s);
}
// The picture into the rectangle, "sharp bilinear" (as emulators scale): blown
// up by the nearest whole factor at or above the rectangle's size in device
// pixels, each pixel a block, then smoothed down to the rectangle. At a whole
// multiple that is the blocks alone; at any other size every pixel stays the
// same width, where nearest-neighbour alone draws some one device pixel wide
// and some two (jagged text at a display's fractional scale).
static void paintImage(cairo_t *cr, cairo_surface_t *s, double x, double y, double w, double h) {
	int iw = cairo_image_surface_get_width(s), ih = cairo_image_surface_get_height(s);
	double dw = w, dh = h;
	cairo_user_to_device_distance(cr, &dw, &dh);
	dw = fabs(dw);
	int k = (int)ceil(dw / iw - 0.01);
	if (k < 1)
		k = 1;
	cairo_surface_t *src = s;
	if (k > 1) {
		src = cairo_image_surface_create(CAIRO_FORMAT_RGB24, iw * k, ih * k);
		cairo_t *big = cairo_create(src);
		cairo_scale(big, k, k);
		cairo_set_source_surface(big, s, 0, 0);
		cairo_pattern_set_filter(cairo_get_source(big), CAIRO_FILTER_NEAREST);
		cairo_paint(big);
		cairo_destroy(big);
	}
	int exact = fabs(dw - (double)iw * k) < 0.5;
	cairo_save(cr);
	cairo_rectangle(cr, x, y, w, h);
	cairo_clip(cr);
	cairo_translate(cr, x, y);
	cairo_scale(cr, w / (iw * k), h / (ih * k));
	cairo_set_source_surface(cr, src, 0, 0);
	cairo_pattern_set_filter(cairo_get_source(cr), exact ? CAIRO_FILTER_NEAREST : CAIRO_FILTER_GOOD);
	cairo_paint(cr);
	cairo_restore(cr);
	if (src != s)
		cairo_surface_destroy(src);
}
// The device pixels for each unit cairo draws in (the display's scale, which
// may be fractional).
static double deviceScale(cairo_t *cr) {
	double dx = 1, dy = 0;
	cairo_user_to_device_distance(cr, &dx, &dy);
	return hypot(dx, dy);
}
static void showTextCentred(cairo_t *cr, const char *t, double x, double y) {
	cairo_text_extents_t e;
	cairo_text_extents(cr, t, &e);
	cairo_move_to(cr, x - e.width / 2 - e.x_bearing, y - e.height / 2 - e.y_bearing);
	cairo_show_text(cr, t);
}
static gboolean styleDark(void) { return adw_style_manager_get_dark(adw_style_manager_get_default()); }

static void pictureSetRGBA(GtkPicture *p, int w, int h, const guchar *data, gsize len, gsize stride) {
	GBytes *b = g_bytes_new(data, len);
	GdkTexture *t = gdk_memory_texture_new(w, h, GDK_MEMORY_R8G8B8A8, b, stride);
	g_bytes_unref(b);
	gtk_picture_set_paintable(p, GDK_PAINTABLE(t));
	g_object_unref(t);
}
static void timeoutSecondsAdd(guint s, guintptr h) { g_timeout_add_seconds(s, tSource, (gpointer)h); }

static gboolean isButton(gpointer p) { return GTK_IS_BUTTON(p); }
*/
import "C"

import (
	"runtime/cgo"
	"unsafe"
)

// --- objects, signals, the main loop -------------------------------------

// Object is a GObject.
type Object struct{ p unsafe.Pointer }

func (o *Object) ptr() C.gpointer { return C.gpointer(o.p) }

// connect: f is func(), func(*Variant) (3-argument signals: a GAction's
// "activate"), func(string) (3-argument signals with a string: an alert
// dialog's "response") or, with ret, func() bool.
func (o *Object) connect(signal string, args int, f any) {
	s := C.CString(signal)
	defer C.free(unsafe.Pointer(s))
	C.connect(o.ptr(), s, C.int(args), C.guintptr(cgo.NewHandle(f)))
}

// NotifyProperty runs f when the property changes ("notify::<name>").
func (o *Object) NotifyProperty(name string, f func()) { o.connect("notify::"+name, 3, f) }

//export goSignal
func goSignal(self, arg C.gpointer, h C.guintptr) {
	switch f := cgo.Handle(h).Value().(type) {
	case func():
		f()
	case func(*Variant):
		f(&Variant{Object{unsafe.Pointer(arg)}})
	case func(string):
		f(C.GoString((*C.char)(unsafe.Pointer(arg))))
	}
}

//export goSignalBool
func goSignalBool(self C.gpointer, h C.guintptr) C.gboolean {
	return gbool(cgo.Handle(h).Value().(func() bool)())
}

//export goSource
func goSource(h C.guintptr) C.gboolean {
	handle := cgo.Handle(h)
	if handle.Value().(func() bool)() {
		return 1
	}
	handle.Delete()
	return 0
}

// IdleAdd runs f once on the main loop; safe from any goroutine.
func IdleAdd(f func()) {
	C.idleAdd(C.guintptr(cgo.NewHandle(func() bool { f(); return false })))
}

// TimeoutAdd runs f every ms milliseconds while it returns true.
func TimeoutAdd(ms uint, f func() bool) {
	C.timeoutAdd(C.guint(ms), C.guintptr(cgo.NewHandle(f)))
}

//export goKey
func goKey(h C.guintptr, keyval C.guint, down C.gboolean) C.gboolean {
	return gbool(cgo.Handle(h).Value().(func(uint, bool) bool)(uint(keyval), down != 0))
}

//export goScroll
func goScroll(h C.guintptr, dx, dy C.double, surface C.gboolean) C.gboolean {
	return gbool(cgo.Handle(h).Value().(func(float64, float64, bool) bool)(float64(dx), float64(dy), surface != 0))
}

// OnKey runs f for each key pressed (down) and released on the widget (and,
// on a window, its children); f returns true when it took a press.
func (w *Widget) OnKey(f func(keyval uint, down bool) bool) {
	C.addKeyController(w.w(), C.guintptr(cgo.NewHandle(f)))
}

// OnScroll runs f for each vertical scroll over the widget (dy > 0: down):
// in a mouse wheel's notches, or with surface true in pixels (a touchpad's
// smooth scrolling); f returns true when it took it.
func (w *Widget) OnScroll(f func(dx, dy float64, surface bool) bool) {
	C.addScrollController(w.w(), C.guintptr(cgo.NewHandle(f)))
}

// The keys a key controller reports (gdk/gdkkeysyms.h).
const (
	KeyBackSpace = 0xff08
	KeyReturn    = 0xff0d
	KeyEscape    = 0xff1b
	KeyLeft      = 0xff51
	KeyUp        = 0xff52
	KeyRight     = 0xff53
	KeyDown      = 0xff54
	KeyPageUp    = 0xff55
	KeyPageDown  = 0xff56
	KeyKPEnter   = 0xff8d
	KeySpace     = 0x20
)

// TimeoutSecondsAdd runs f every s seconds while it returns true.
func TimeoutSecondsAdd(s uint, f func() bool) {
	C.timeoutSecondsAdd(C.guint(s), C.guintptr(cgo.NewHandle(f)))
}

// MarkupEscapeText makes text safe where markup is expected.
func MarkupEscapeText(text string) string {
	c := C.CString(text)
	defer C.free(unsafe.Pointer(c))
	e := C.g_markup_escape_text(c, -1)
	defer C.g_free(C.gpointer(e))
	return C.GoString(e)
}

// Variant is a GVariant (an action's parameter; unused here).
type Variant struct{ Object }

func gbool(b bool) C.gboolean {
	if b {
		return 1
	}
	return 0
}

// cstr runs f with s as a C string.
func cstr(s string, f func(*C.char)) {
	c := C.CString(s)
	defer C.free(unsafe.Pointer(c))
	f(c)
}

// --- widgets --------------------------------------------------------------

// Widget is a GtkWidget; every widget type embeds it.
type Widget struct{ Object }

// Widgetter is any widget.
type Widgetter interface{ base() *Widget }

func (w *Widget) base() *Widget { return w }

// BaseWidget is the GtkWidget of any widget.
func BaseWidget(w Widgetter) *Widget { return w.base() }

func (w *Widget) w() *C.GtkWidget { return (*C.GtkWidget)(w.p) }

func wid(w Widgetter) *C.GtkWidget {
	if w == nil {
		return nil
	}
	return w.base().w()
}

func widget(p *C.GtkWidget) Widget { return Widget{Object{unsafe.Pointer(p)}} }

func (w *Widget) SetVisible(v bool)   { C.gtk_widget_set_visible(w.w(), gbool(v)) }
func (w *Widget) Visible() bool       { return C.gtk_widget_get_visible(w.w()) != 0 }
func (w *Widget) SetSensitive(v bool) { C.gtk_widget_set_sensitive(w.w(), gbool(v)) }
func (w *Widget) Sensitive() bool     { return C.gtk_widget_get_sensitive(w.w()) != 0 }
func (w *Widget) SetHExpand(v bool)   { C.gtk_widget_set_hexpand(w.w(), gbool(v)) }
func (w *Widget) SetVExpand(v bool)   { C.gtk_widget_set_vexpand(w.w(), gbool(v)) }
func (w *Widget) SetHAlign(a Align)   { C.gtk_widget_set_halign(w.w(), C.GtkAlign(a)) }
func (w *Widget) SetVAlign(a Align)   { C.gtk_widget_set_valign(w.w(), C.GtkAlign(a)) }
func (w *Widget) SetMarginTop(m int)  { C.gtk_widget_set_margin_top(w.w(), C.int(m)) }
func (w *Widget) SetMarginBottom(m int) {
	C.gtk_widget_set_margin_bottom(w.w(), C.int(m))
}
func (w *Widget) SetMarginStart(m int) { C.gtk_widget_set_margin_start(w.w(), C.int(m)) }
func (w *Widget) SetMarginEnd(m int)   { C.gtk_widget_set_margin_end(w.w(), C.int(m)) }
func (w *Widget) SetSizeRequest(x, y int) {
	C.gtk_widget_set_size_request(w.w(), C.int(x), C.int(y))
}
func (w *Widget) SetOpacity(o float64) { C.gtk_widget_set_opacity(w.w(), C.double(o)) }
func (w *Widget) AddCSSClass(c string) {
	cstr(c, func(s *C.char) { C.gtk_widget_add_css_class(w.w(), s) })
}
func (w *Widget) RemoveCSSClass(c string) {
	cstr(c, func(s *C.char) { C.gtk_widget_remove_css_class(w.w(), s) })
}
func (w *Widget) SetTooltipText(t string) {
	cstr(t, func(s *C.char) { C.gtk_widget_set_tooltip_text(w.w(), s) })
}
func (w *Widget) Activate() bool { return C.gtk_widget_activate(w.w()) != 0 }

// FirstChild and NextSibling walk the widget tree (nil at the end).
func (w *Widget) FirstChild() *Widget { return orNil(C.gtk_widget_get_first_child(w.w())) }
func (w *Widget) NextSibling() *Widget {
	return orNil(C.gtk_widget_get_next_sibling(w.w()))
}

func orNil(p *C.GtkWidget) *Widget {
	if p == nil {
		return nil
	}
	w := widget(p)
	return &w
}

// AsButton is the widget as a button, if it is one.
func (w *Widget) AsButton() (*Button, bool) {
	if C.isButton(w.ptr()) == 0 {
		return nil, false
	}
	return &Button{*w}, true
}

// Clipboard is the widget's display's clipboard.
func (w *Widget) Clipboard() *Clipboard {
	return &Clipboard{Object{unsafe.Pointer(C.gtk_widget_get_clipboard(w.w()))}}
}

// Clipboard is a GdkClipboard.
type Clipboard struct{ Object }

func (c *Clipboard) SetText(t string) {
	cstr(t, func(s *C.char) { C.gdk_clipboard_set_text((*C.GdkClipboard)(c.p), s) })
}

// Align is GtkAlign.
type Align int

const (
	AlignFill   Align = C.GTK_ALIGN_FILL
	AlignStart  Align = C.GTK_ALIGN_START
	AlignEnd    Align = C.GTK_ALIGN_END
	AlignCenter Align = C.GTK_ALIGN_CENTER
)

// Orientation is GtkOrientation.
type Orientation int

const (
	OrientationHorizontal Orientation = C.GTK_ORIENTATION_HORIZONTAL
	OrientationVertical   Orientation = C.GTK_ORIENTATION_VERTICAL
)

// --- containers -------------------------------------------------------------

type Box struct{ Widget }

func NewBox(o Orientation, spacing int) *Box {
	return &Box{widget(C.gtk_box_new(C.GtkOrientation(o), C.int(spacing)))}
}
func (b *Box) Append(c Widgetter) { C.gtk_box_append((*C.GtkBox)(b.p), wid(c)) }
func (b *Box) Remove(c Widgetter) { C.gtk_box_remove((*C.GtkBox)(b.p), wid(c)) }
func (b *Box) SetHomogeneous(v bool) {
	C.gtk_box_set_homogeneous((*C.GtkBox)(b.p), gbool(v))
}

type ScrolledWindow struct{ Widget }

// PolicyType is GtkPolicyType.
type PolicyType int

const (
	PolicyAlways    PolicyType = C.GTK_POLICY_ALWAYS
	PolicyAutomatic PolicyType = C.GTK_POLICY_AUTOMATIC
	PolicyNever     PolicyType = C.GTK_POLICY_NEVER
)

func NewScrolledWindow() *ScrolledWindow {
	return &ScrolledWindow{widget(C.gtk_scrolled_window_new())}
}
func (s *ScrolledWindow) sw() *C.GtkScrolledWindow { return (*C.GtkScrolledWindow)(s.p) }
func (s *ScrolledWindow) SetPolicy(h, v PolicyType) {
	C.gtk_scrolled_window_set_policy(s.sw(), C.GtkPolicyType(h), C.GtkPolicyType(v))
}
func (s *ScrolledWindow) SetChild(c Widgetter) { C.gtk_scrolled_window_set_child(s.sw(), wid(c)) }
func (s *ScrolledWindow) SetMinContentHeight(h int) {
	C.gtk_scrolled_window_set_min_content_height(s.sw(), C.int(h))
}

type Stack struct{ Widget }

func NewStack() *Stack { return &Stack{widget(C.gtk_stack_new())} }
func (s *Stack) AddNamed(c Widgetter, name string) {
	cstr(name, func(n *C.char) { C.gtk_stack_add_named((*C.GtkStack)(s.p), wid(c), n) })
}
func (s *Stack) SetVisibleChildName(name string) {
	cstr(name, func(n *C.char) { C.gtk_stack_set_visible_child_name((*C.GtkStack)(s.p), n) })
}

type Expander struct{ Widget }

func NewExpander(label string) *Expander {
	var p *C.GtkWidget
	cstr(label, func(l *C.char) { p = C.gtk_expander_new(l) })
	return &Expander{widget(p)}
}
func (e *Expander) SetChild(c Widgetter) { C.gtk_expander_set_child((*C.GtkExpander)(e.p), wid(c)) }

// --- labels and text --------------------------------------------------------

type Label struct{ Widget }

func NewLabel(text string) *Label {
	var p *C.GtkWidget
	cstr(text, func(t *C.char) { p = C.gtk_label_new(t) })
	return &Label{widget(p)}
}
func (l *Label) l() *C.GtkLabel { return (*C.GtkLabel)(l.p) }
func (l *Label) SetText(t string) {
	cstr(t, func(s *C.char) { C.gtk_label_set_text(l.l(), s) })
}
func (l *Label) Text() string        { return C.GoString(C.gtk_label_get_text(l.l())) }
func (l *Label) SetWrap(v bool)      { C.gtk_label_set_wrap(l.l(), gbool(v)) }
func (l *Label) SetXAlign(x float32) { C.gtk_label_set_xalign(l.l(), C.float(x)) }
func (l *Label) SetSelectable(v bool) {
	C.gtk_label_set_selectable(l.l(), gbool(v))
}
func (l *Label) SetWrapMode(m WrapMode) {
	C.gtk_label_set_wrap_mode(l.l(), C.PangoWrapMode(m))
}

// WrapMode is PangoWrapMode (TextView.SetWrapMode maps it to GtkWrapMode).
type WrapMode int

const (
	WrapChar     WrapMode = C.PANGO_WRAP_CHAR
	WrapWord     WrapMode = C.PANGO_WRAP_WORD
	WrapWordChar WrapMode = C.PANGO_WRAP_WORD_CHAR
)

type TextView struct{ Widget }

func NewTextView() *TextView            { return &TextView{widget(C.gtk_text_view_new())} }
func (t *TextView) tv() *C.GtkTextView  { return (*C.GtkTextView)(t.p) }
func (t *TextView) SetEditable(v bool)  { C.gtk_text_view_set_editable(t.tv(), gbool(v)) }
func (t *TextView) SetMonospace(v bool) { C.gtk_text_view_set_monospace(t.tv(), gbool(v)) }

// SetWrapMode takes the labels' wrap modes, as GTK's equivalents.
func (t *TextView) SetWrapMode(m WrapMode) {
	gm := C.GTK_WRAP_WORD_CHAR
	switch m {
	case WrapChar:
		gm = C.GTK_WRAP_CHAR
	case WrapWord:
		gm = C.GTK_WRAP_WORD
	}
	C.gtk_text_view_set_wrap_mode(t.tv(), C.GtkWrapMode(gm))
}
func (t *TextView) Buffer() *TextBuffer {
	return &TextBuffer{Object{unsafe.Pointer(C.gtk_text_view_get_buffer(t.tv()))}}
}

type TextBuffer struct{ Object }

// TextIter is a position in a buffer.
type TextIter struct{ it C.GtkTextIter }

func (b *TextBuffer) EndIter() *TextIter {
	var i TextIter
	C.gtk_text_buffer_get_end_iter((*C.GtkTextBuffer)(b.p), &i.it)
	return &i
}
func (b *TextBuffer) Insert(at *TextIter, text string) {
	cstr(text, func(t *C.char) { C.gtk_text_buffer_insert((*C.GtkTextBuffer)(b.p), &at.it, t, -1) })
}

// --- buttons and such ---------------------------------------------------

type Button struct{ Widget }

func NewButtonWithLabel(label string) *Button {
	var p *C.GtkWidget
	cstr(label, func(l *C.char) { p = C.gtk_button_new_with_label(l) })
	return &Button{widget(p)}
}
func (b *Button) ConnectClicked(f func()) { b.connect("clicked", 2, f) }
func (b *Button) SetLabel(l string) {
	cstr(l, func(s *C.char) { C.gtk_button_set_label((*C.GtkButton)(b.p), s) })
}
func (b *Button) Label() string { return C.GoString(C.gtk_button_get_label((*C.GtkButton)(b.p))) }

type CheckButton struct{ Widget }

func NewCheckButton() *CheckButton           { return &CheckButton{widget(C.gtk_check_button_new())} }
func (c *CheckButton) cb() *C.GtkCheckButton { return (*C.GtkCheckButton)(c.p) }
func (c *CheckButton) SetGroup(g *CheckButton) {
	C.gtk_check_button_set_group(c.cb(), g.cb())
}
func (c *CheckButton) SetActive(v bool)        { C.gtk_check_button_set_active(c.cb(), gbool(v)) }
func (c *CheckButton) Active() bool            { return C.gtk_check_button_get_active(c.cb()) != 0 }
func (c *CheckButton) ConnectToggled(f func()) { c.connect("toggled", 2, f) }

type Switch struct{ Widget }

func NewSwitch() *Switch           { return &Switch{widget(C.gtk_switch_new())} }
func (s *Switch) SetActive(v bool) { C.gtk_switch_set_active((*C.GtkSwitch)(s.p), gbool(v)) }
func (s *Switch) Active() bool     { return C.gtk_switch_get_active((*C.GtkSwitch)(s.p)) != 0 }

type MenuButton struct{ Widget }

func NewMenuButton() *MenuButton { return &MenuButton{widget(C.gtk_menu_button_new())} }
func (m *MenuButton) SetIconName(n string) {
	cstr(n, func(s *C.char) { C.gtk_menu_button_set_icon_name((*C.GtkMenuButton)(m.p), s) })
}
func (m *MenuButton) SetMenuModel(menu *Menu) {
	C.gtk_menu_button_set_menu_model((*C.GtkMenuButton)(m.p), (*C.GMenuModel)(menu.p))
}

type Image struct{ Widget }

func NewImageFromIconName(name string) *Image {
	var p *C.GtkWidget
	cstr(name, func(n *C.char) { p = C.gtk_image_new_from_icon_name(n) })
	return &Image{widget(p)}
}
func (i *Image) SetPixelSize(s int) { C.gtk_image_set_pixel_size((*C.GtkImage)(i.p), C.int(s)) }

type ProgressBar struct{ Widget }

func NewProgressBar() *ProgressBar           { return &ProgressBar{widget(C.gtk_progress_bar_new())} }
func (b *ProgressBar) pb() *C.GtkProgressBar { return (*C.GtkProgressBar)(b.p) }
func (b *ProgressBar) SetFraction(f float64) {
	C.gtk_progress_bar_set_fraction(b.pb(), C.double(f))
}
func (b *ProgressBar) SetText(t string) {
	cstr(t, func(s *C.char) { C.gtk_progress_bar_set_text(b.pb(), s) })
}
func (b *ProgressBar) SetShowText(v bool) { C.gtk_progress_bar_set_show_text(b.pb(), gbool(v)) }

// --- windows, the application, actions ----------------------------------

type Window struct{ Widget }

func (w *Window) win() *C.GtkWindow { return (*C.GtkWindow)(w.p) }
func (w *Window) SetTitle(t string) {
	cstr(t, func(s *C.char) { C.gtk_window_set_title(w.win(), s) })
}
func (w *Window) SetDefaultSize(x, y int) {
	C.gtk_window_set_default_size(w.win(), C.int(x), C.int(y))
}
func (w *Window) Present() { C.gtk_window_present(w.win()) }
func (w *Window) Close()   { C.gtk_window_close(w.win()) }

// ConnectCloseRequest: f returns true to keep the window open.
func (w *Window) ConnectCloseRequest(f func() bool) {
	cstr("close-request", func(s *C.char) {
		C.connectBool(w.ptr(), s, C.guintptr(cgo.NewHandle(f)))
	})
}

// AddAction adds an action as "win.<name>".
func (w *Window) AddAction(a *SimpleAction) {
	C.g_action_map_add_action((*C.GActionMap)(w.p), (*C.GAction)(a.p))
}

// Application is the window's application.
func (w *Window) Application() *Application {
	return &Application{Object{unsafe.Pointer(C.gtk_window_get_application(w.win()))}}
}

// LaunchURI opens uri in the user's browser (through the portal in a
// Flatpak or snap).
func LaunchURI(parent *Window, uri string) {
	cstr(uri, func(s *C.char) {
		l := C.gtk_uri_launcher_new(s)
		C.gtk_uri_launcher_launch(l, parent.win(), nil, nil, nil)
		C.g_object_unref(C.gpointer(l)) // the launch holds its own reference
	})
}

// WindowSetDefaultIconName sets the icon of windows without their own.
func WindowSetDefaultIconName(name string) {
	cstr(name, func(s *C.char) { C.gtk_window_set_default_icon_name(s) })
}

// Application is an AdwApplication (also its GtkApplication and
// GApplication).
type Application struct{ Object }

// ApplicationFlags is GApplicationFlags.
type ApplicationFlags int

const ApplicationFlagsNone ApplicationFlags = C.G_APPLICATION_DEFAULT_FLAGS

func NewApplication(id string, flags ApplicationFlags) *Application {
	var p *C.AdwApplication
	cstr(id, func(s *C.char) { p = C.adw_application_new(s, C.GApplicationFlags(flags)) })
	return &Application{Object{unsafe.Pointer(p)}}
}
func (a *Application) ConnectActivate(f func()) { a.connect("activate", 2, f) }
func (a *Application) ConnectShutdown(f func()) { a.connect("shutdown", 2, f) }
func (a *Application) Quit()                    { C.g_application_quit((*C.GApplication)(a.p)) }

// ActiveWindow is the application's focused window, or nil.
func (a *Application) ActiveWindow() *Window {
	p := C.gtk_application_get_active_window((*C.GtkApplication)(a.p))
	if p == nil {
		return nil
	}
	return &Window{Widget{Object{unsafe.Pointer(p)}}}
}

// Run runs the main loop with args (argv[0] first).
func (a *Application) Run(args []string) int {
	argv := make([]*C.char, len(args)+1)
	for i, s := range args {
		argv[i] = C.CString(s)
		defer C.free(unsafe.Pointer(argv[i]))
	}
	return int(C.g_application_run((*C.GApplication)(a.p), C.int(len(args)), &argv[0]))
}

type SimpleAction struct{ Object }

// NewSimpleAction makes a parameterless action (the type is always nil
// here).
func NewSimpleAction(name string, _ *Variant) *SimpleAction {
	var p *C.GSimpleAction
	cstr(name, func(s *C.char) { p = C.g_simple_action_new(s, nil) })
	return &SimpleAction{Object{unsafe.Pointer(p)}}
}
func (a *SimpleAction) ConnectActivate(f func(*Variant)) { a.connect("activate", 3, f) }

// Menu is a GMenu.
type Menu struct{ Object }

func NewMenu() *Menu { return &Menu{Object{unsafe.Pointer(C.g_menu_new())}} }
func (m *Menu) Append(label, action string) {
	cstr(label, func(l *C.char) {
		cstr(action, func(a *C.char) { C.g_menu_append((*C.GMenu)(m.p), l, a) })
	})
}

// --- icons ----------------------------------------------------------------

type Display struct{ Object }

func DisplayGetDefault() *Display {
	return &Display{Object{unsafe.Pointer(C.gdk_display_get_default())}}
}

type IconTheme struct{ Object }

func IconThemeGetForDisplay(d *Display) *IconTheme {
	return &IconTheme{Object{unsafe.Pointer(C.gtk_icon_theme_get_for_display((*C.GdkDisplay)(d.p)))}}
}
func (t *IconTheme) AddSearchPath(path string) {
	cstr(path, func(s *C.char) { C.gtk_icon_theme_add_search_path((*C.GtkIconTheme)(t.p), s) })
}
func (t *IconTheme) HasIcon(name string) bool {
	var r C.gboolean
	cstr(name, func(s *C.char) { r = C.gtk_icon_theme_has_icon((*C.GtkIconTheme)(t.p), s) })
	return r != 0
}

// License is GtkLicense.
type License int

const LicenseGPL30_Only License = C.GTK_LICENSE_GPL_3_0_ONLY

// --- pictures -------------------------------------------------------------

// Picture shows an image (gtk_picture).
type Picture struct{ Widget }

func NewPicture() *Picture             { return &Picture{widget(C.gtk_picture_new())} }
func (p *Picture) pic() *C.GtkPicture  { return (*C.GtkPicture)(p.p) }
func (p *Picture) SetCanShrink(v bool) { C.gtk_picture_set_can_shrink(p.pic(), gbool(v)) }

// SetRGBA shows width x height pixels of red, green, blue and alpha bytes,
// rows `stride` bytes apart (an image.RGBA's Pix); the bytes are copied.
func (p *Picture) SetRGBA(width, height, stride int, pix []byte) {
	if len(pix) == 0 {
		return
	}
	C.pictureSetRGBA(p.pic(), C.int(width), C.int(height), (*C.guchar)(unsafe.Pointer(&pix[0])),
		C.gsize(len(pix)), C.gsize(stride))
}

// --- drawing ----------------------------------------------------------------

// DrawingArea is a widget its draw function paints (gtk_drawing_area).
type DrawingArea struct{ Widget }

func NewDrawingArea() *DrawingArea { return &DrawingArea{widget(C.gtk_drawing_area_new())} }

//export goDraw
func goDraw(h C.guintptr, cr *C.cairo_t, w, ht C.int) {
	cgo.Handle(h).Value().(func(*Cairo, int, int))(&Cairo{cr}, int(w), int(ht))
}

// SetDrawFunc sets what paints the area, given its size.
func (a *DrawingArea) SetDrawFunc(f func(cr *Cairo, width, height int)) {
	C.setDrawFunc(a.w(), C.guintptr(cgo.NewHandle(f)))
}

// QueueDraw asks for the widget to be painted again.
func (w *Widget) QueueDraw() { C.gtk_widget_queue_draw(w.w()) }

// ScaleFactor is the display's device pixels for each of the widget's.
func (w *Widget) ScaleFactor() int { return int(C.gtk_widget_get_scale_factor(w.w())) }

//export goDrag
func goDrag(h C.guintptr, phase C.int, x, y C.double) {
	cgo.Handle(h).Value().(func(int, float64, float64))(int(phase), float64(x), float64(y))
}

// Drag phases (OnDrag).
const (
	DragBegin  = 0 // x, y: where it starts
	DragUpdate = 1 // x, y: the offset from there
	DragEnd    = 2 // x, y: the last offset
)

// OnDrag runs f as the primary button presses, drags and lets go on the
// widget (a click is a drag that does not move).
func (w *Widget) OnDrag(f func(phase int, x, y float64)) {
	C.addDrag(w.w(), C.guintptr(cgo.NewHandle(f)))
}

// Dark reports whether the application's style is dark now.
func Dark() bool { return C.styleDark() != 0 }

// Cairo is a cairo context, valid inside a draw function.
type Cairo struct{ cr *C.cairo_t }

// DeviceScale is the device pixels for each unit drawn: the display's scale
// as cairo renders it, fractional where the display's is.
func (c *Cairo) DeviceScale() float64 { return float64(C.deviceScale(c.cr)) }

func (c *Cairo) Save()                  { C.cairo_save(c.cr) }
func (c *Cairo) Restore()               { C.cairo_restore(c.cr) }
func (c *Cairo) NewPath()               { C.cairo_new_path(c.cr) }
func (c *Cairo) ClosePath()             { C.cairo_close_path(c.cr) }
func (c *Cairo) MoveTo(x, y float64)    { C.cairo_move_to(c.cr, C.double(x), C.double(y)) }
func (c *Cairo) LineTo(x, y float64)    { C.cairo_line_to(c.cr, C.double(x), C.double(y)) }
func (c *Cairo) Fill()                  { C.cairo_fill(c.cr) }
func (c *Cairo) FillPreserve()          { C.cairo_fill_preserve(c.cr) }
func (c *Cairo) Stroke()                { C.cairo_stroke(c.cr) }
func (c *Cairo) SetLineWidth(w float64) { C.cairo_set_line_width(c.cr, C.double(w)) }
func (c *Cairo) SetSourceRGB(r, g, b float64) {
	C.cairo_set_source_rgb(c.cr, C.double(r), C.double(g), C.double(b))
}
func (c *Cairo) SetSourceRGBA(r, g, b, a float64) {
	C.cairo_set_source_rgba(c.cr, C.double(r), C.double(g), C.double(b), C.double(a))
}

// Arc adds a circle's arc centred at (x, y), angles in radians clockwise.
func (c *Cairo) Arc(x, y, r, from, to float64) {
	C.cairo_arc(c.cr, C.double(x), C.double(y), C.double(r), C.double(from), C.double(to))
}

// RoundedRect adds a rectangle with corners of radius r.
func (c *Cairo) RoundedRect(x, y, w, h, r float64) {
	const half = 3.141592653589793 / 2
	c.NewPath()
	c.Arc(x+w-r, y+r, r, -half, 0)
	c.Arc(x+w-r, y+h-r, r, 0, half)
	c.Arc(x+r, y+h-r, r, half, 2*half)
	c.Arc(x+r, y+r, r, 2*half, 3*half)
	c.ClosePath()
}

// SetLinearGradient sets a vertical gradient from y0 (r0, g0, b0) to y1.
func (c *Cairo) SetLinearGradient(y0, y1 float64, r0, g0, b0, r1, g1, b1 float64) {
	p := C.cairo_pattern_create_linear(0, C.double(y0), 0, C.double(y1))
	C.cairo_pattern_add_color_stop_rgb(p, 0, C.double(r0), C.double(g0), C.double(b0))
	C.cairo_pattern_add_color_stop_rgb(p, 1, C.double(r1), C.double(g1), C.double(b1))
	C.cairo_set_source(c.cr, p)
	C.cairo_pattern_destroy(p)
}

// TextCentred shows text in a bold sans font of size px centred at (x, y).
func (c *Cairo) TextCentred(text string, x, y, px float64) {
	family := C.CString("Sans")
	defer C.free(unsafe.Pointer(family))
	C.cairo_select_font_face(c.cr, family, C.CAIRO_FONT_SLANT_NORMAL, C.CAIRO_FONT_WEIGHT_BOLD)
	C.cairo_set_font_size(c.cr, C.double(px))
	cstr(text, func(t *C.char) { C.showTextCentred(c.cr, t, C.double(x), C.double(y)) })
}

// PaintPixels paints img into the rectangle, its pixels sharp: blocks of
// whole device pixels, smoothed only to fit a size between two whole
// multiples (paintImage).
func (c *Cairo) PaintPixels(img *Pixels, x, y, w, h float64) {
	if img != nil && img.s != nil {
		C.paintImage(c.cr, img.s, C.double(x), C.double(y), C.double(w), C.double(h))
	}
}

// Pixels is a picture kept for painting (a cairo image surface).
type Pixels struct {
	s    *C.cairo_surface_t
	W, H int
}

// NewPixels is a black w x h picture.
func NewPixels(w, h int) *Pixels {
	return &Pixels{s: C.cairo_image_surface_create(C.CAIRO_FORMAT_RGB24, C.int(w), C.int(h)), W: w, H: h}
}

// SetRGBA copies red, green, blue, alpha bytes (rows stride apart, the
// image's size) into the image.
func (i *Pixels) SetRGBA(pix []byte, stride int) {
	if len(pix) < stride*(i.H-1)+4*i.W {
		return
	}
	C.imageSetRGBA(i.s, (*C.guchar)(unsafe.Pointer(&pix[0])), C.int(i.W), C.int(i.H), C.int(stride))
}

// Destroy frees the image.
func (i *Pixels) Destroy() {
	if i != nil && i.s != nil {
		C.cairo_surface_destroy(i.s)
		i.s = nil
	}
}
