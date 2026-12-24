// SPDX-License-Identifier: GPL-3.0-or-later

// WhCanvas and its drawing (canvas.c): declarations for ui.go's preamble.

#include <adwaita.h>

GtkWidget *wh_canvas_new(guintptr handle);
double wh_widget_surface_scale(GtkWidget *w);
void wh_fill_rounded(GtkSnapshot *s, double x, double y, double w, double h, double r, const GdkRGBA *c);
void wh_fill_rounded_gradient(GtkSnapshot *s, double x, double y, double w, double h, double r,
                              const GdkRGBA *top, const GdkRGBA *bottom);
void wh_border_rounded(GtkSnapshot *s, double x, double y, double w, double h, double r, double width,
                       const GdkRGBA *c);
void wh_fill_polygon(GtkSnapshot *s, const double *xy, int n, const GdkRGBA *c);
void wh_fill_wedge(GtkSnapshot *s, double cx, double cy, double r, double from, double to, const GdkRGBA *c);
void wh_text_centred(GtkSnapshot *s, GtkWidget *w, const char *text, double cx, double cy, double px,
                     const GdkRGBA *c);
void wh_texture(GtkSnapshot *s, GdkTexture *t, double x, double y, double w, double h, gboolean nearest);
GdkTexture *wh_texture_new_rgba(int w, int h, const guchar *pix, gsize len, gsize stride);
void wh_text_block(GtkSnapshot *s, GtkWidget *w, const char *text, double cx, double cy, double width, double px,
                   gboolean heading, const GdkRGBA *c);
