// SPDX-License-Identifier: GPL-3.0-or-later

//go:build gtk

package ui

/*
#cgo pkg-config: gtk4 libadwaita-1
#include <stdlib.h>
#include <adwaita.h>
*/
import "C"

import "unsafe"

// libadwaita's widgets.

type ApplicationWindow struct{ Window }

func NewApplicationWindow(app *Application) *ApplicationWindow {
	p := C.adw_application_window_new((*C.GtkApplication)(app.p))
	return &ApplicationWindow{Window{widget(p)}}
}
func (w *ApplicationWindow) SetContent(c Widgetter) {
	C.adw_application_window_set_content((*C.AdwApplicationWindow)(w.p), wid(c))
}

// --- navigation ---------------------------------------------------------

type NavigationView struct{ Widget }

func NewNavigationView() *NavigationView {
	return &NavigationView{widget(C.adw_navigation_view_new())}
}
func (v *NavigationView) nv() *C.AdwNavigationView { return (*C.AdwNavigationView)(v.p) }
func (v *NavigationView) Add(p *NavigationPage)    { C.adw_navigation_view_add(v.nv(), p.np()) }
func (v *NavigationView) Push(p *NavigationPage)   { C.adw_navigation_view_push(v.nv(), p.np()) }
func (v *NavigationView) Pop() bool                { return C.adw_navigation_view_pop(v.nv()) != 0 }
func (v *NavigationView) PopToTag(tag string) bool {
	var r C.gboolean
	cstr(tag, func(t *C.char) { r = C.adw_navigation_view_pop_to_tag(v.nv(), t) })
	return r != 0
}

// VisiblePage is the page on top, or nil.
func (v *NavigationView) VisiblePage() *NavigationPage {
	p := C.adw_navigation_view_get_visible_page(v.nv())
	if p == nil {
		return nil
	}
	return &NavigationPage{Widget{Object{unsafe.Pointer(p)}}}
}

type NavigationPage struct{ Widget }

func NewNavigationPage(child Widgetter, title string) *NavigationPage {
	var p *C.AdwNavigationPage
	cstr(title, func(t *C.char) { p = C.adw_navigation_page_new(wid(child), t) })
	return &NavigationPage{Widget{Object{unsafe.Pointer(p)}}}
}
func (p *NavigationPage) np() *C.AdwNavigationPage { return (*C.AdwNavigationPage)(p.p) }
func (p *NavigationPage) SetTitle(t string) {
	cstr(t, func(s *C.char) { C.adw_navigation_page_set_title(p.np(), s) })
}
func (p *NavigationPage) SetTag(t string) {
	cstr(t, func(s *C.char) { C.adw_navigation_page_set_tag(p.np(), s) })
}
func (p *NavigationPage) SetCanPop(v bool) { C.adw_navigation_page_set_can_pop(p.np(), gbool(v)) }
func (p *NavigationPage) Child() *Widget   { return orNil(C.adw_navigation_page_get_child(p.np())) }

// --- page frames --------------------------------------------------------

type ToolbarView struct{ Widget }

func NewToolbarView() *ToolbarView            { return &ToolbarView{widget(C.adw_toolbar_view_new())} }
func (t *ToolbarView) tv() *C.AdwToolbarView  { return (*C.AdwToolbarView)(t.p) }
func (t *ToolbarView) AddTopBar(w Widgetter)  { C.adw_toolbar_view_add_top_bar(t.tv(), wid(w)) }
func (t *ToolbarView) SetContent(w Widgetter) { C.adw_toolbar_view_set_content(t.tv(), wid(w)) }

type HeaderBar struct{ Widget }

// AddBottomBar puts w under the content, which scrolls above it.
func (t *ToolbarView) AddBottomBar(w Widgetter) {
	C.adw_toolbar_view_add_bottom_bar((*C.AdwToolbarView)(t.p), wid(w))
}

func NewHeaderBar() *HeaderBar { return &HeaderBar{widget(C.adw_header_bar_new())} }
func (h *HeaderBar) PackEnd(w Widgetter) {
	C.adw_header_bar_pack_end((*C.AdwHeaderBar)(h.p), wid(w))
}

type Banner struct{ Widget }

func NewBanner(title string) *Banner {
	var p *C.GtkWidget
	cstr(title, func(t *C.char) { p = C.adw_banner_new(t) })
	return &Banner{widget(p)}
}
func (b *Banner) SetUseMarkup(v bool) { C.adw_banner_set_use_markup((*C.AdwBanner)(b.p), gbool(v)) }
func (b *Banner) SetRevealed(v bool)  { C.adw_banner_set_revealed((*C.AdwBanner)(b.p), gbool(v)) }
func (b *Banner) SetTitle(t string) {
	cstr(t, func(c *C.char) { C.adw_banner_set_title((*C.AdwBanner)(b.p), c) })
}
func (b *Banner) SetButtonLabel(l string) {
	cstr(l, func(c *C.char) { C.adw_banner_set_button_label((*C.AdwBanner)(b.p), c) })
}
func (b *Banner) ConnectButtonClicked(f func()) { b.connect("button-clicked", 2, f) }

type Clamp struct{ Widget }

func NewClamp() *Clamp { return &Clamp{widget(C.adw_clamp_new())} }
func (c *Clamp) SetMaximumSize(s int) {
	C.adw_clamp_set_maximum_size((*C.AdwClamp)(c.p), C.int(s))
}
func (c *Clamp) SetChild(w Widgetter) { C.adw_clamp_set_child((*C.AdwClamp)(c.p), wid(w)) }

type ToastOverlay struct{ Widget }

func NewToastOverlay() *ToastOverlay { return &ToastOverlay{widget(C.adw_toast_overlay_new())} }
func (o *ToastOverlay) SetChild(w Widgetter) {
	C.adw_toast_overlay_set_child((*C.AdwToastOverlay)(o.p), wid(w))
}
func (o *ToastOverlay) AddToast(t *Toast) {
	C.adw_toast_overlay_add_toast((*C.AdwToastOverlay)(o.p), (*C.AdwToast)(t.p))
}

// Toast is plain text (no markup).
type Toast struct{ Object }

func NewToast(title string) *Toast {
	var p *C.AdwToast
	cstr(title, func(t *C.char) { p = C.adw_toast_new(t) })
	C.adw_toast_set_use_markup(p, 0)
	return &Toast{Object{unsafe.Pointer(p)}}
}

type StatusPage struct{ Widget }

func NewStatusPage() *StatusPage           { return &StatusPage{widget(C.adw_status_page_new())} }
func (s *StatusPage) sp() *C.AdwStatusPage { return (*C.AdwStatusPage)(s.p) }
func (s *StatusPage) SetIconName(n string) {
	cstr(n, func(c *C.char) { C.adw_status_page_set_icon_name(s.sp(), c) })
}
func (s *StatusPage) SetTitle(t string) {
	cstr(t, func(c *C.char) { C.adw_status_page_set_title(s.sp(), c) })
}

// SetDescription takes markup (MarkupEscapeText for plain text).
func (s *StatusPage) SetDescription(d string) {
	cstr(d, func(c *C.char) { C.adw_status_page_set_description(s.sp(), c) })
}
func (s *StatusPage) SetChild(w Widgetter) { C.adw_status_page_set_child(s.sp(), wid(w)) }

type Spinner struct{ Widget }

func NewSpinner() *Spinner { return &Spinner{widget(C.adw_spinner_new())} }

// --- rows -----------------------------------------------------------------

type PreferencesGroup struct{ Widget }

func NewPreferencesGroup() *PreferencesGroup {
	return &PreferencesGroup{widget(C.adw_preferences_group_new())}
}
func (g *PreferencesGroup) pg() *C.AdwPreferencesGroup { return (*C.AdwPreferencesGroup)(g.p) }
func (g *PreferencesGroup) SetTitle(t string) {
	cstr(t, func(c *C.char) { C.adw_preferences_group_set_title(g.pg(), c) })
}
func (g *PreferencesGroup) SetDescription(d string) {
	cstr(d, func(c *C.char) { C.adw_preferences_group_set_description(g.pg(), c) })
}
func (g *PreferencesGroup) Add(w Widgetter) { C.adw_preferences_group_add(g.pg(), wid(w)) }

// PreferencesRow is what every row has: a title.
type PreferencesRow struct{ Widget }

func (r *PreferencesRow) pr() *C.AdwPreferencesRow { return (*C.AdwPreferencesRow)(r.p) }
func (r *PreferencesRow) SetTitle(t string) {
	cstr(t, func(c *C.char) { C.adw_preferences_row_set_title(r.pr(), c) })
}
func (r *PreferencesRow) SetUseMarkup(v bool) {
	C.adw_preferences_row_set_use_markup(r.pr(), gbool(v))
}

type ActionRow struct{ PreferencesRow }

func NewActionRow() *ActionRow {
	return &ActionRow{PreferencesRow{widget(C.adw_action_row_new())}}
}
func (r *ActionRow) ar() *C.AdwActionRow { return (*C.AdwActionRow)(r.p) }
func (r *ActionRow) SetSubtitle(t string) {
	cstr(t, func(c *C.char) { C.adw_action_row_set_subtitle(r.ar(), c) })
}
func (r *ActionRow) SetSubtitleSelectable(v bool) {
	C.adw_action_row_set_subtitle_selectable(r.ar(), gbool(v))
}
func (r *ActionRow) AddPrefix(w Widgetter) { C.adw_action_row_add_prefix(r.ar(), wid(w)) }
func (r *ActionRow) AddSuffix(w Widgetter) { C.adw_action_row_add_suffix(r.ar(), wid(w)) }
func (r *ActionRow) SetActivatableWidget(w Widgetter) {
	C.adw_action_row_set_activatable_widget(r.ar(), wid(w))
}

type SwitchRow struct{ ActionRow }

func NewSwitchRow() *SwitchRow {
	return &SwitchRow{ActionRow{PreferencesRow{widget(C.adw_switch_row_new())}}}
}
func (r *SwitchRow) Active() bool { return C.adw_switch_row_get_active((*C.AdwSwitchRow)(r.p)) != 0 }
func (r *SwitchRow) SetActive(v bool) {
	C.adw_switch_row_set_active((*C.AdwSwitchRow)(r.p), gbool(v))
}

// ComboRow is a row with a menu of texts.
type ComboRow struct{ ActionRow }

func NewComboRow(items []string) *ComboRow {
	list := C.gtk_string_list_new(nil)
	for _, i := range items {
		cstr(i, func(c *C.char) { C.gtk_string_list_append(list, c) })
	}
	r := &ComboRow{ActionRow{PreferencesRow{widget(C.adw_combo_row_new())}}}
	C.adw_combo_row_set_model((*C.AdwComboRow)(r.p), (*C.GListModel)(unsafe.Pointer(list)))
	C.g_object_unref(C.gpointer(unsafe.Pointer(list)))
	return r
}
func (r *ComboRow) Selected() int { return int(C.adw_combo_row_get_selected((*C.AdwComboRow)(r.p))) }
func (r *ComboRow) SetSelected(i int) {
	C.adw_combo_row_set_selected((*C.AdwComboRow)(r.p), C.guint(i))
}

type ExpanderRow struct{ PreferencesRow }

func NewExpanderRow() *ExpanderRow {
	return &ExpanderRow{PreferencesRow{widget(C.adw_expander_row_new())}}
}
func (r *ExpanderRow) SetSubtitle(t string) {
	cstr(t, func(c *C.char) { C.adw_expander_row_set_subtitle((*C.AdwExpanderRow)(r.p), c) })
}
func (r *ExpanderRow) AddRow(w Widgetter) {
	C.adw_expander_row_add_row((*C.AdwExpanderRow)(r.p), wid(w))
}

// --- dialogs --------------------------------------------------------------

// Dialog is an AdwDialog.
type Dialog struct{ Widget }

func (d *Dialog) Present(parent Widgetter) { C.adw_dialog_present((*C.AdwDialog)(d.p), wid(parent)) }

type AboutDialog struct{ Dialog }

func NewAboutDialog() *AboutDialog {
	return &AboutDialog{Dialog{Widget{Object{unsafe.Pointer(C.adw_about_dialog_new())}}}}
}
func (d *AboutDialog) ad() *C.AdwAboutDialog { return (*C.AdwAboutDialog)(d.p) }
func (d *AboutDialog) SetApplicationName(v string) {
	cstr(v, func(c *C.char) { C.adw_about_dialog_set_application_name(d.ad(), c) })
}
func (d *AboutDialog) SetApplicationIcon(v string) {
	cstr(v, func(c *C.char) { C.adw_about_dialog_set_application_icon(d.ad(), c) })
}
func (d *AboutDialog) SetVersion(v string) {
	cstr(v, func(c *C.char) { C.adw_about_dialog_set_version(d.ad(), c) })
}
func (d *AboutDialog) SetComments(v string) {
	cstr(v, func(c *C.char) { C.adw_about_dialog_set_comments(d.ad(), c) })
}
func (d *AboutDialog) SetWebsite(v string) {
	cstr(v, func(c *C.char) { C.adw_about_dialog_set_website(d.ad(), c) })
}
func (d *AboutDialog) SetIssueURL(v string) {
	cstr(v, func(c *C.char) { C.adw_about_dialog_set_issue_url(d.ad(), c) })
}
func (d *AboutDialog) SetDebugInfo(v string) {
	cstr(v, func(c *C.char) { C.adw_about_dialog_set_debug_info(d.ad(), c) })
}
func (d *AboutDialog) SetLicenseType(l License) {
	C.adw_about_dialog_set_license_type(d.ad(), C.GtkLicense(l))
}

type AlertDialog struct{ Dialog }

func NewAlertDialog(heading, body string) *AlertDialog {
	var p *C.AdwDialog
	cstr(heading, func(h *C.char) {
		cstr(body, func(b *C.char) { p = C.adw_alert_dialog_new(h, b) })
	})
	return &AlertDialog{Dialog{Widget{Object{unsafe.Pointer(p)}}}}
}
func (d *AlertDialog) ad() *C.AdwAlertDialog { return (*C.AdwAlertDialog)(d.p) }
func (d *AlertDialog) SetBodyUseMarkup(v bool) {
	C.adw_alert_dialog_set_body_use_markup(d.ad(), gbool(v))
}
func (d *AlertDialog) AddResponse(id, label string) {
	cstr(id, func(i *C.char) {
		cstr(label, func(l *C.char) { C.adw_alert_dialog_add_response(d.ad(), i, l) })
	})
}
func (d *AlertDialog) SetDefaultResponse(id string) {
	cstr(id, func(i *C.char) { C.adw_alert_dialog_set_default_response(d.ad(), i) })
}
func (d *AlertDialog) SetCloseResponse(id string) {
	cstr(id, func(i *C.char) { C.adw_alert_dialog_set_close_response(d.ad(), i) })
}

// SetResponseDestructive styles a response's button as one that destroys
// something.
func (d *AlertDialog) SetResponseDestructive(id string) {
	cstr(id, func(i *C.char) {
		C.adw_alert_dialog_set_response_appearance(d.ad(), i, C.ADW_RESPONSE_DESTRUCTIVE)
	})
}

// SetResponseSuggested styles a response's button as the one to go on with.
func (d *AlertDialog) SetResponseSuggested(id string) {
	cstr(id, func(i *C.char) {
		C.adw_alert_dialog_set_response_appearance(d.ad(), i, C.ADW_RESPONSE_SUGGESTED)
	})
}

// ForceClose closes the dialog.
func (d *Dialog) ForceClose() { C.adw_dialog_force_close((*C.AdwDialog)(d.p)) }

// ConnectResponse runs f with the ID of the response chosen (the close
// response when the dialog is dismissed).
func (d *AlertDialog) ConnectResponse(f func(id string)) { d.connect("response", 3, f) }
