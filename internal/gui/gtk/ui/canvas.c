// SPDX-License-Identifier: GPL-3.0-or-later

//go:build gtk

// WhCanvas: a widget Go draws with GTK's snapshot API (render nodes), which
// the renderer draws at the display's own scale, fractional ones too, where
// a drawing area's cairo is drawn at the scale rounded down and then
// stretched (at 125 % every fourth pixel twice: a ladder on edges and text).
// It lives in a C file of its own: G_DEFINE_TYPE defines functions, which a
// cgo preamble with //export may not.

#include "canvas.h"

#include <math.h>
#include <string.h>

typedef struct {
	GtkWidget parent;
	guintptr handle;
} WhCanvas;
typedef struct {
	GtkWidgetClass parent_class;
} WhCanvasClass;

G_DEFINE_TYPE(WhCanvas, wh_canvas, GTK_TYPE_WIDGET)

extern void goSnapshot(guintptr, GtkSnapshot *, int, int);

static void wh_canvas_snapshot(GtkWidget *w, GtkSnapshot *s) {
	WhCanvas *c = (WhCanvas *)w;
	if (c->handle)
		goSnapshot(c->handle, s, gtk_widget_get_width(w), gtk_widget_get_height(w));
}
static void wh_canvas_class_init(WhCanvasClass *k) { GTK_WIDGET_CLASS(k)->snapshot = wh_canvas_snapshot; }
static void wh_canvas_init(WhCanvas *c) { gtk_widget_set_focusable(GTK_WIDGET(c), FALSE); }

GtkWidget *wh_canvas_new(guintptr handle) {
	WhCanvas *c = g_object_new(wh_canvas_get_type(), NULL);
	c->handle = handle;
	return GTK_WIDGET(c);
}

double wh_widget_surface_scale(GtkWidget *w) {
	GtkNative *n = gtk_widget_get_native(w);
	GdkSurface *s = n ? gtk_native_get_surface(n) : NULL;
	return s ? gdk_surface_get_scale(s) : 1.0;
}

static GskRoundedRect rounded(double x, double y, double w, double h, double r) {
	GskRoundedRect rr;
	gsk_rounded_rect_init_from_rect(&rr, &GRAPHENE_RECT_INIT(x, y, w, h), r);
	return rr;
}

void wh_fill_rounded(GtkSnapshot *s, double x, double y, double w, double h, double r, const GdkRGBA *c) {
	GskRoundedRect rr = rounded(x, y, w, h, r);
	gtk_snapshot_push_rounded_clip(s, &rr);
	gtk_snapshot_append_color(s, c, &GRAPHENE_RECT_INIT(x, y, w, h));
	gtk_snapshot_pop(s);
}

void wh_fill_rounded_gradient(GtkSnapshot *s, double x, double y, double w, double h, double r,
                              const GdkRGBA *top, const GdkRGBA *bottom) {
	GskRoundedRect rr = rounded(x, y, w, h, r);
	GskColorStop stops[2] = {{0, *top}, {1, *bottom}};
	gtk_snapshot_push_rounded_clip(s, &rr);
	gtk_snapshot_append_linear_gradient(s, &GRAPHENE_RECT_INIT(x, y, w, h), &GRAPHENE_POINT_INIT(x, y),
	                                    &GRAPHENE_POINT_INIT(x, y + h), stops, 2);
	gtk_snapshot_pop(s);
}

void wh_border_rounded(GtkSnapshot *s, double x, double y, double w, double h, double r, double width,
                       const GdkRGBA *c) {
	GskRoundedRect rr = rounded(x, y, w, h, r);
	float widths[4] = {width, width, width, width};
	GdkRGBA colors[4] = {*c, *c, *c, *c};
	gtk_snapshot_append_border(s, &rr, widths, colors);
}

// A polygon of n points (x, y pairs), filled.
void wh_fill_polygon(GtkSnapshot *s, const double *xy, int n, const GdkRGBA *c) {
	GskPathBuilder *b = gsk_path_builder_new();
	for (int i = 0; i < n; i++) {
		if (i == 0)
			gsk_path_builder_move_to(b, xy[0], xy[1]);
		else
			gsk_path_builder_line_to(b, xy[2 * i], xy[2 * i + 1]);
	}
	gsk_path_builder_close(b);
	GskPath *p = gsk_path_builder_free_to_path(b);
	gtk_snapshot_append_fill(s, p, GSK_FILL_RULE_WINDING, c);
	gsk_path_unref(p);
}

// A slice of the circle (cx, cy, r) between two angles (radians, clockwise).
void wh_fill_wedge(GtkSnapshot *s, double cx, double cy, double r, double from, double to, const GdkRGBA *c) {
	GskPathBuilder *b = gsk_path_builder_new();
	gsk_path_builder_move_to(b, cx, cy);
	gsk_path_builder_line_to(b, cx + r * cos(from), cy + r * sin(from));
	gsk_path_builder_svg_arc_to(b, r, r, 0, (to - from) > G_PI, TRUE, cx + r * cos(to), cy + r * sin(to));
	gsk_path_builder_close(b);
	GskPath *p = gsk_path_builder_free_to_path(b);
	gtk_snapshot_append_fill(s, p, GSK_FILL_RULE_WINDING, c);
	gsk_path_unref(p);
}

// Bold sans text of px pixels, centred at (cx, cy).
void wh_text_centred(GtkSnapshot *s, GtkWidget *w, const char *text, double cx, double cy, double px,
                     const GdkRGBA *c) {
	PangoLayout *l = gtk_widget_create_pango_layout(w, text);
	PangoFontDescription *f = pango_font_description_from_string("Sans Bold");
	pango_font_description_set_absolute_size(f, px * PANGO_SCALE);
	pango_layout_set_font_description(l, f);
	pango_font_description_free(f);
	PangoRectangle ink;
	pango_layout_get_pixel_extents(l, &ink, NULL);
	gtk_snapshot_save(s);
	gtk_snapshot_translate(s, &GRAPHENE_POINT_INIT(cx - ink.x - ink.width / 2.0, cy - ink.y - ink.height / 2.0));
	gtk_snapshot_append_layout(s, l, c);
	gtk_snapshot_restore(s);
	g_object_unref(l);
}

// A texture into the rectangle, filtered by `nearest` or linearly.
void wh_texture(GtkSnapshot *s, GdkTexture *t, double x, double y, double w, double h, gboolean nearest) {
	gtk_snapshot_append_scaled_texture(s, t, nearest ? GSK_SCALING_FILTER_NEAREST : GSK_SCALING_FILTER_LINEAR,
	                                   &GRAPHENE_RECT_INIT(x, y, w, h));
}

GdkTexture *wh_texture_new_rgba(int w, int h, const guchar *pix, gsize len, gsize stride) {
	GBytes *b = g_bytes_new(pix, len);
	GdkTexture *t = gdk_memory_texture_new(w, h, GDK_MEMORY_R8G8B8A8, b, stride);
	g_bytes_unref(b);
	return t;
}

// Text of px pixels wrapped to `width`, each line centred, the block centred
// at (cx, cy); a bold first line when `heading`.
void wh_text_block(GtkSnapshot *s, GtkWidget *w, const char *text, double cx, double cy, double width, double px,
                   gboolean heading, const GdkRGBA *c) {
	PangoLayout *l = gtk_widget_create_pango_layout(w, NULL);
	if (heading) {
		const char *nl = strchr(text, '\n');
		char *first = g_markup_escape_text(text, nl ? (gssize)(nl - text) : -1);
		char *rest = nl ? g_markup_escape_text(nl, -1) : g_strdup("");
		char *markup = g_strdup_printf("<b>%s</b>%s", first, rest);
		pango_layout_set_markup(l, markup, -1);
		g_free(markup);
		g_free(rest);
		g_free(first);
	} else {
		pango_layout_set_text(l, text, -1);
	}
	PangoFontDescription *f = pango_font_description_from_string("Sans");
	pango_font_description_set_absolute_size(f, px * PANGO_SCALE);
	pango_layout_set_font_description(l, f);
	pango_font_description_free(f);
	pango_layout_set_width(l, (int)(width * PANGO_SCALE));
	pango_layout_set_wrap(l, PANGO_WRAP_WORD_CHAR);
	pango_layout_set_alignment(l, PANGO_ALIGN_CENTER);
	int lw, lh;
	pango_layout_get_pixel_size(l, &lw, &lh);
	gtk_snapshot_save(s);
	gtk_snapshot_translate(s, &GRAPHENE_POINT_INIT(cx - width / 2, cy - lh / 2.0));
	gtk_snapshot_append_layout(s, l, c);
	gtk_snapshot_restore(s);
	g_object_unref(l);
}
