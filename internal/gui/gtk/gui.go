// SPDX-License-Identifier: GPL-3.0-only

//go:build gtk

// Package gtk is wheelhouse's GTK4 + libadwaita front end (Linux). It is a
// wizard over internal/flow: welcome (connection status, USB access) ->
// read the iPod's model -> choose a profile -> confirm -> progress -> done.
// The flow runs on its own goroutine and reports through flow.UI; every
// widget update is handed to the GTK main loop with ui.IdleAdd.
package gtk

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/bundle"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/flow"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/gui/gtk/ui"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/platform"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/update"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/version"
)

// AppID is the application ID (desktop file, D-Bus name).
const AppID = "io.github.d3vil_st.wheelhouse"

// backend is what the GUI drives: the real flow (access.go's realBackend),
// or demo.go's simulation.
type backend struct {
	session *rootSession // the privileged helper; nil in demo mode
	present func() (diskMode, dfu bool)
	// several is the refusal while more than one iPod is connected
	// (flow.Attached), "" otherwise.
	several func() string
	info    func() (device.DeviceInfo, error) // SysInfo, without disturbing the iPod
	detect  func(flow.UI) (device.DeviceInfo, error)
	install func(ui flow.UI, fw, profile string) error
	restore func(flow.UI) error
	// update: custom firmware without DFU or the bootloader patch (flow.Update)
	update func(ui flow.UI, fw, profile string, freebooted bool) error
	// abort asks the running flow to stop where it writes nothing
	// (flow.Abort); flow.ErrWriting while it writes.
	abort func() error
}

// Run starts the GUI and returns the process exit code.
// WHEELHOUSE_GUI_DEMO=1 runs it against a simulated iPod (demo.go); =auto
// also clicks through the install, =uninstall opens the uninstall page,
// =about the About dialog.
func Run() int {
	session := &rootSession{}
	be, demo := realBackend(session), os.Getenv("WHEELHOUSE_GUI_DEMO")
	if demo != "" {
		be = demoBackend
	}
	app := ui.NewApplication(AppID, ui.ApplicationFlagsNone)
	// The helper exits with the GUI (it finishes a request in progress).
	app.ConnectShutdown(session.close)
	app.ConnectActivate(func() {
		// One window: opening wheelhouse again (the app is unique on the
		// session bus, so that lands here) brings it to the front.
		if win := app.ActiveWindow(); win != nil {
			win.Present()
			return
		}
		if demo == "" {
			if err := platform.HoldInstanceLock(); err != nil {
				alreadyRunningWindow(app).Present()
				return
			}
		}
		w := newWindow(app, be, demo != "")
		w.win.Present()
		switch demo {
		case "auto":
			w.autoplay()
		case "uninstall": // for previews: the uninstall page (removes nothing in demo mode)
			w.nav.Push(w.uninstallPage())
		case "about": // for previews: the About dialog
			w.about()
		}
	})
	return app.Run(os.Args[:1])
}

// alreadyRunningWindow says another wheelhouse is using the iPod (the
// command line, or another installation of wheelhouse).
func alreadyRunningWindow(app *ui.Application) *ui.ApplicationWindow {
	win := ui.NewApplicationWindow(app)
	win.SetTitle("wheelhouse")
	win.SetDefaultSize(480, 420)
	status := ui.NewStatusPage()
	status.SetIconName("dialog-warning-symbolic")
	status.SetTitle("wheelhouse is already running")
	status.SetDescription("Another wheelhouse is using the iPod: on the command line, or another " +
		"installation of it (a Flatpak, a snap). Only one may use the iPod at a time. Close it, " +
		"then open wheelhouse again.")
	quit := button("Close", "pill")
	quit.ConnectClicked(func() { app.Quit() })
	status.SetChild(quit)
	view := ui.NewToolbarView()
	view.AddTopBar(ui.NewHeaderBar())
	view.SetContent(status)
	win.SetContent(view)
	return win
}

type window struct {
	icon    string // app icon name (installIcon)
	be      backend
	demo    bool
	win     *ui.ApplicationWindow
	nav     *ui.NavigationView
	toasts  *ui.ToastOverlay
	running bool // a flow is writing to the iPod: no closing, no going back
}

func newWindow(app *ui.Application, be backend, demo bool) *window {
	w := &window{be: be, demo: demo, icon: installIcon(),
		win: ui.NewApplicationWindow(app)}
	w.win.SetTitle("wheelhouse")
	w.win.SetDefaultSize(560, 640) // fits a laptop screen; longer pages scroll
	w.nav = ui.NewNavigationView()
	w.toasts = ui.NewToastOverlay()
	w.toasts.SetChild(w.nav)
	w.win.SetContent(w.toasts)
	w.win.ConnectCloseRequest(func() bool {
		if w.running {
			w.toast("wheelhouse is writing to the iPod; wait until it is done")
			return true // keep the window open
		}
		return false
	})
	uninstall := ui.NewSimpleAction("uninstall", nil)
	uninstall.ConnectActivate(func(*ui.Variant) {
		if w.running {
			w.toast("wheelhouse is writing to the iPod; wait until it is done")
			return
		}
		w.nav.Push(w.uninstallPage())
	})
	w.win.AddAction(uninstall)
	about := ui.NewSimpleAction("about", nil)
	about.ConnectActivate(func(*ui.Variant) { w.about() })
	w.win.AddAction(about)
	w.nav.Add(w.welcomePage())
	return w
}

// about shows wheelhouse's version, and the bluewheel version its recipes
// were built at.
func (w *window) about() {
	d := ui.NewAboutDialog()
	d.SetApplicationName("wheelhouse")
	d.SetApplicationIcon(AppID)
	d.SetVersion(version.String())
	recipes, n := bundle.RecipesVersion()
	comments := "Custom firmware for the iPod Classic."
	if n > 0 {
		comments += fmt.Sprintf("\n\n%d recipes, built with bluewheel %s.", n, recipes)
	} else {
		comments += "\n\nThis build embeds no recipes."
	}
	d.SetComments(comments)
	d.SetWebsite("https://github.com/d3vil-st/ipod-classic-wheelhouse")
	d.SetIssueURL("https://github.com/d3vil-st/ipod-classic-wheelhouse/issues")
	d.SetLicenseType(ui.LicenseGPL30_Only)
	d.SetDebugInfo(fmt.Sprintf("wheelhouse %s\nrecipes: %d, bluewheel %s\nsandbox: %s\n",
		version.String(), n, recipes, platform.Sandbox()))
	d.Present(w.win)
}

// toast is for short confirmations; alert, for errors, which don't fit one.
func (w *window) toast(text string) { w.toasts.AddToast(ui.NewToast(text)) }

func (w *window) alert(heading, body string) {
	d := ui.NewAlertDialog(heading, body)
	d.SetBodyUseMarkup(false)
	d.AddResponse("close", "Close")
	d.SetDefaultResponse("close")
	d.SetCloseResponse("close")
	d.Present(w.win)
}

// chrome is a page's frame: its header bar and, in demo mode, a banner
// below it (where libadwaita puts banners), around content.
func (w *window) chrome(content ui.Widgetter) *ui.ToolbarView {
	return w.chromeWith(content, nil)
}

// chromeWith is chrome with a widget at the end of the header bar.
func (w *window) chromeWith(content, end ui.Widgetter) *ui.ToolbarView {
	view := ui.NewToolbarView()
	header := ui.NewHeaderBar()
	if end != nil {
		header.PackEnd(end)
	}
	view.AddTopBar(header)
	if w.demo {
		b := ui.NewBanner("Demo mode — nothing is written to an iPod")
		b.SetUseMarkup(false)
		b.SetRevealed(true)
		view.AddTopBar(b)
	}
	view.SetContent(content)
	return view
}

// page wraps content in the page frame and a width clamp, scrolling.
func (w *window) page(title string, content ui.Widgetter) *ui.NavigationPage {
	clamp := ui.NewClamp()
	clamp.SetMaximumSize(520)
	clamp.SetChild(content)
	scroll := ui.NewScrolledWindow()
	scroll.SetPolicy(ui.PolicyNever, ui.PolicyAutomatic)
	scroll.SetChild(clamp)
	scroll.SetVExpand(true)
	return ui.NewNavigationPage(w.chrome(scroll), title)
}

func vbox(spacing int) *ui.Box {
	b := ui.NewBox(ui.OrientationVertical, spacing)
	b.SetMarginTop(24)
	b.SetMarginBottom(24)
	b.SetMarginStart(12)
	b.SetMarginEnd(12)
	return b
}

func label(text string, classes ...string) *ui.Label {
	l := ui.NewLabel(text)
	l.SetWrap(true)
	l.SetXAlign(0)
	for _, c := range classes {
		l.AddCSSClass(c)
	}
	return l
}

// newRow is an action row showing title/subtitle as plain text (rows
// default to Pango markup, where "Date & Time" fails to render).
func newRow(title, subtitle string) *ui.ActionRow {
	r := ui.NewActionRow()
	r.SetUseMarkup(false)
	r.SetTitle(title)
	if subtitle != "" {
		r.SetSubtitle(subtitle)
	}
	return r
}

// esc makes text safe for widgets that take markup (status page descriptions).
func esc(text string) string { return ui.MarkupEscapeText(text) }

func button(text string, classes ...string) *ui.Button {
	b := ui.NewButtonWithLabel(text)
	b.SetHAlign(ui.AlignCenter)
	for _, c := range classes {
		b.AddCSSClass(c)
	}
	return b
}

// --- welcome -------------------------------------------------------------

func (w *window) welcomePage() *ui.NavigationPage {
	// Compact, to fit a laptop screen: a small header, the connection as
	// the iPod group's subtitle, the details that matter on top and the rest
	// under More details, the two actions side by side.
	box := vbox(18)
	header := ui.NewBox(ui.OrientationHorizontal, 14)
	icon := ui.NewImageFromIconName(w.icon)
	icon.SetPixelSize(56)
	header.Append(icon)
	titles := ui.NewBox(ui.OrientationVertical, 2)
	titles.SetVAlign(ui.AlignCenter)
	titles.Append(label("wheelhouse", "title-1"))
	titles.Append(label("Custom firmware for the iPod Classic", "dim-label"))
	header.Append(titles)
	box.Append(header)

	group := ui.NewPreferencesGroup()
	access := newRow("USB access", "")
	grant := ui.NewButtonWithLabel("Grant access…")
	grant.SetVAlign(ui.AlignCenter)
	access.AddSuffix(grant)
	group.Add(access)
	// Optional, standalone binary only: a udev rule, so wheelhouse stops
	// asking for the password (undone by Uninstall).
	always := ui.NewButtonWithLabel("Always allow…")
	always.SetVAlign(ui.AlignCenter)
	always.SetTooltipText("Install a udev rule that lets your user reach the iPod without the password")
	access.AddSuffix(always)
	box.Append(group)

	details := newIPodDetails()
	box.Append(details.group)
	detailsGrant := ui.NewButtonWithLabel("Show…")
	detailsGrant.SetVAlign(ui.AlignCenter)
	details.needAccess.AddSuffix(detailsGrant)

	install := button("Install custom firmware", "pill", "suggested-action")
	restore := button("Restore stock firmware", "pill")
	actions := ui.NewBox(ui.OrientationHorizontal, 12)
	actions.SetHAlign(ui.AlignCenter)
	actions.SetHomogeneous(true)
	actions.Append(install)
	actions.Append(restore)
	box.Append(actions)

	// SysInfo is read once per connection, off the main loop, through the
	// system's SCSI layer (the desktop keeps the iPod mounted).
	var reading, haveInfo bool
	readInfo := func() {
		reading = true
		go func() {
			info, err := w.be.info()
			ui.IdleAdd(func() {
				reading = false
				switch {
				case err == nil:
					haveInfo = true
					details.show(info)
				case errors.Is(err, os.ErrPermission):
					haveInfo = true // until access is granted
					details.showNeedAccess()
				default:
					// Not attached to the system yet (the disk appears a
					// moment after USB): try again on the next tick.
				}
			})
		}()
	}

	refresh := func() {
		diskMode, dfu := w.be.present()
		// One iPod at a time: with several, no iPod's details, and no
		// action until only one is left.
		several := w.be.several()
		install.SetSensitive(several == "")
		restore.SetSensitive(several == "")
		switch {
		case several != "":
			details.group.SetDescription(several)
		case dfu:
			details.group.SetDescription("connected, in DFU mode")
		case diskMode:
			details.group.SetDescription("connected")
		default:
			details.group.SetDescription("not connected — plug the iPod into this computer")
		}
		if diskMode && !dfu && several == "" {
			if !haveInfo && !reading {
				readInfo()
			}
		} else {
			haveInfo = false
			details.hide()
		}
		mode := accessDirect
		if !w.demo {
			mode = currentAccess()
		}
		sessionOpen := w.be.session != nil && w.be.session.current() != nil
		access.SetVisible(mode != accessDirect)
		group.SetVisible(mode != accessDirect)
		grant.SetVisible(mode == accessManual)
		always.SetVisible(mode == accessAsk && platform.Sandbox() == "")
		switch {
		case mode == accessManual:
			access.SetSubtitle(platform.CheckUSBAccess().Reason)
		case sessionOpen:
			access.SetSubtitle("allowed until you close wheelhouse")
		default:
			access.SetSubtitle("wheelhouse asks for the administrator password when it needs the iPod")
		}
		// The details come through the iPod's SCSI node, which can be
		// closed to this user even where its USB device is open.
		if !w.demo && canAskForPassword() {
			details.needAccess.SetSubtitle("reading them asks for the administrator password (the iPod stays mounted)")
			detailsGrant.SetLabel("Show…")
		} else {
			details.needAccess.SetSubtitle("this system doesn't let wheelhouse read them yet")
			detailsGrant.SetLabel("How to allow…")
		}
	}
	refresh()
	ui.TimeoutSecondsAdd(1, func() bool {
		if !w.running { // the flow owns the USB connection meanwhile
			refresh()
		}
		return true
	})

	// Always allow: the optional udev rule (asks for the password once).
	always.ConnectClicked(func() {
		always.SetSensitive(false)
		go func() {
			err := platform.InstallUSBRuleWithPrompt()
			ui.IdleAdd(func() {
				always.SetSensitive(true)
				if err != nil {
					w.alert("Couldn't install the udev rule", err.Error())
				} else {
					w.toast("Always allowed (Uninstall removes the rule)")
					haveInfo = false // read the details again
				}
				refresh()
			})
		}()
	})
	// Grant access: nothing wheelhouse can do from here (a Flatpak, or no
	// pkexec): the commands to run on the host.
	grant.ConnectClicked(func() { w.nav.Push(w.accessStepsPage()) })
	// Show (the iPod's details): open the session, which asks for the
	// password once.
	detailsGrant.ConnectClicked(func() {
		if w.be.session == nil || !canAskForPassword() {
			w.nav.Push(w.accessStepsPage())
			return
		}
		detailsGrant.SetSensitive(false)
		go func() {
			_, err := w.be.session.get()
			ui.IdleAdd(func() {
				detailsGrant.SetSensitive(true)
				switch {
				case errors.Is(err, errNeedsManualAccess):
					w.nav.Push(w.accessStepsPage())
				case err != nil:
					w.alert("Couldn't read the iPod's details", err.Error())
				default:
					haveInfo = false
					readInfo()
				}
				refresh()
			})
		}()
	})
	install.ConnectClicked(func() { w.nav.Push(w.detectPage()) })
	restore.ConnectClicked(func() { w.nav.Push(w.confirmRestorePage()) })

	menu := ui.NewMenu()
	menu.Append("About wheelhouse", "win.about")
	menu.Append("Uninstall wheelhouse…", "win.uninstall")
	menuButton := ui.NewMenuButton()
	menuButton.SetIconName("open-menu-symbolic")
	menuButton.SetTooltipText("Main menu")
	menuButton.SetMenuModel(menu)
	clamp := ui.NewClamp()
	clamp.SetMaximumSize(520)
	clamp.SetChild(box)
	scroll := ui.NewScrolledWindow()
	scroll.SetPolicy(ui.PolicyNever, ui.PolicyAutomatic)
	scroll.SetChild(clamp)
	scroll.SetVExpand(true)
	view := w.chromeWith(scroll, menuButton)
	// A newer release, if GitHub has one (checked once, quietly).
	newer := ui.NewBanner("")
	newer.SetUseMarkup(false)
	newer.SetButtonLabel("Download")
	view.AddTopBar(newer)
	go func() {
		r, ok := update.Check(context.Background(), version.String())
		if !ok {
			return
		}
		ui.IdleAdd(func() {
			newer.SetTitle("wheelhouse " + r.Version + " is available")
			newer.ConnectButtonClicked(func() { ui.LaunchURI(&w.win.Window, r.URL) })
			newer.SetRevealed(true)
		})
	}()
	p := ui.NewNavigationPage(view, "wheelhouse")
	p.SetTag("welcome")
	return p
}

// accessStepsPage shows the host commands that give the user access to the
// iPod, for when wheelhouse can't install its udev rule itself (Flatpak,
// snap, or no pkexec).
func (w *window) accessStepsPage() *ui.NavigationPage {
	box := vbox(18)
	box.Append(label("Give wheelhouse access to the iPod", "title-2"))
	why := "This system has no pkexec, so wheelhouse can't ask for the administrator password. " +
		"Run wheelhouse with sudo, or let your user reach the iPod with this udev rule. " +
		"Run these commands once in a terminal, then reconnect the iPod:"
	if platform.CheckUSBAccess().OK {
		why = "Installing and restoring work as they are. Only the device details on the start page " +
			"need more: they are read through the iPod's disk device, which is open to root only. " +
			"To show them, run these commands once in a terminal, then reconnect the iPod:"
	}
	undo := "Uninstall in wheelhouse's menu removes the rule again."
	switch platform.Sandbox() {
	case "flatpak":
		why = "A Flatpak can't ask for the administrator password, and the iPod is only open to root " +
			"on this system. Either let your user reach the iPod with this udev rule (run the commands once " +
			"in a terminal, then reconnect the iPod):"
		if platform.CheckUSBAccess().OK {
			why = "Installing and restoring work as they are: this system already lets your user reach " +
				"the iPod over USB. Only the device details on the start page need more: they are read " +
				"through the iPod's disk device, which is open to root only, and a Flatpak can't ask for " +
				"the administrator password. To show them, run these commands once in a terminal, " +
				"then reconnect the iPod:"
		}
		undo = "Or, changing nothing on the system, run wheelhouse as root without its window:\n\n" +
			"sudo flatpak run --command=wheelhouse " + AppID + " install\n\n" +
			"To remove the rule later:\n\n" + platform.RemoveAccessSteps()
	case "snap":
		why = "wheelhouse's snap reaches the iPod through its own service, which needs these interfaces. " +
			"Connect them once in a terminal:"
		undo = "Removing the snap removes them with it."
	}
	box.Append(label(why))
	steps := platform.ManualAccessSteps()
	box.Append(codeCard(steps))
	copyBtn := button("Copy commands", "pill")
	copyBtn.ConnectClicked(func() {
		w.win.Clipboard().SetText(steps)
		w.toast("Copied")
	})
	box.Append(copyBtn)
	note := label(undo)
	note.SetSelectable(true)
	note.AddCSSClass("dim-label")
	box.Append(note)
	return w.page("USB access", box)
}

// ipodDetails is the welcome page's "This iPod" group, filled from the
// iPod's SysInfo: its model and firmware, the custom firmware it runs, and
// the rest under More details. The group is always shown; its subtitle is
// the connection.
type ipodDetails struct {
	group                                *ui.PreferencesGroup
	modelRow                             *ui.ActionRow
	model, serial, capacity, disk        *ui.Label
	more                                 *ui.ExpanderRow
	guid, language, ram, build           *ui.Label
	corrupt, support, needAccess, custom *ui.ActionRow
}

// valueRow is a row showing a value on its right; selectable values can
// be copied (serial numbers).
func valueRow(title string, selectable bool) (*ui.ActionRow, *ui.Label) {
	row := newRow(title, "")
	value := ui.NewLabel("")
	value.AddCSSClass("dim-label")
	value.SetSelectable(selectable)
	value.SetXAlign(1) // one line: a wrapping suffix shrinks to its minimum width
	row.AddSuffix(value)
	return row, value
}

func newIPodDetails() *ipodDetails {
	d := &ipodDetails{group: ui.NewPreferencesGroup()}
	d.group.SetTitle("This iPod")
	d.modelRow, d.model = valueRow("Model", false)
	d.group.Add(d.modelRow)
	d.custom = newRow("Custom firmware", "")
	d.group.Add(d.custom)
	d.support = newRow("wheelhouse", "")
	d.group.Add(d.support)
	d.corrupt = newRow("Data partition", "the iPod reports it as corrupt — restore it before installing")
	d.corrupt.AddCSSClass("error")
	d.group.Add(d.corrupt)

	d.more = ui.NewExpanderRow()
	d.more.SetUseMarkup(false)
	d.more.SetTitle("More details")
	moreRow := func(title string, selectable bool) *ui.Label {
		row, value := valueRow(title, selectable)
		d.more.AddRow(row)
		return value
	}
	d.serial = moreRow("Serial number", true)
	d.capacity = moreRow("Capacity", false)
	d.disk = moreRow("Disk format", false)
	d.guid = moreRow("FireWire GUID", true)
	d.language = moreRow("Language", false)
	d.ram = moreRow("Memory", false)
	d.build = moreRow("Internal build", true)
	d.group.Add(d.more)

	d.needAccess = newRow("Device details",
		"wheelhouse needs a one-time permission to read them (the iPod stays mounted)")
	d.group.Add(d.needAccess)
	d.hide()
	return d
}

// hide: no iPod to describe (the group stays, with the connection).
func (d *ipodDetails) hide() {
	for _, r := range []ui.Widgetter{d.modelRow, d.custom, d.support, d.corrupt, d.more, d.needAccess} {
		ui.BaseWidget(r).SetVisible(false)
	}
}

func (d *ipodDetails) showNeedAccess() {
	d.hide()
	d.needAccess.SetVisible(true)
}

func (d *ipodDetails) show(info device.DeviceInfo) {
	orDash := func(s string) string {
		if s == "" {
			return "—"
		}
		return s
	}
	d.model.SetText(orDash(info.Model))
	d.modelRow.SetSubtitle("firmware " + orDash(info.VisibleBuildID))
	d.serial.SetText(orDash(info.SerialNumber))
	d.capacity.SetText(orDash(humanBytes(info.DiskBytes)))
	d.disk.SetText(orDash(info.DiskFormat()))
	d.guid.SetText(orDash(info.FireWireGUID))
	d.language.SetText(orDash(info.Language))
	if info.RAMMB > 0 {
		d.ram.SetText(fmt.Sprintf("%d MB", info.RAMMB))
	} else {
		d.ram.SetText("—")
	}
	d.build.SetText(orDash(info.BuildID))
	d.modelRow.SetVisible(true)
	d.more.SetVisible(true)
	d.corrupt.SetVisible(info.CorruptData)
	if fw, _, err := flow.ProfilesFor(info); err != nil {
		d.support.SetSubtitle(err.Error())
	} else {
		d.support.SetSubtitle(fmt.Sprintf("can install custom firmware %s on it, with %d features to choose from",
			fw, len(bundle.Features().Choosable(fw))))
	}
	d.support.SetVisible(true)
	d.custom.SetVisible(false)
	if bs := flow.CheckBuild(info, info.Firmware); bs.Profile != "" {
		names, _ := bundle.Features().Split(bs.Profile)
		var titles []string
		for _, f := range bundle.Features().Features {
			if slices.Contains(names, f.Name) && !slices.Contains(bundle.AlwaysOn, f.Name) {
				titles = append(titles, f.Title)
			}
		}
		if len(titles) == 0 {
			titles = []string{"the framework alone"}
		}
		sub := strings.Join(titles, ", ") + " (bluewheel " + bs.Version + ")"
		switch bs.Update {
		case "current":
			sub += " — up to date"
		case "available":
			sub += " — update available: bluewheel " + bs.Available
		case "ipod-newer":
			sub += " — newer than this wheelhouse's (" + bs.Available + ")"
		case "different":
			sub += " — this wheelhouse has another build (" + bs.Available + ")"
		}
		d.custom.SetSubtitle(sub)
		d.custom.SetVisible(true)
	}
	// What wheelhouse can do: said by the custom firmware row when there
	// is one (its update status), else here.
	d.support.SetVisible(!d.custom.Visible())
	d.needAccess.SetVisible(false)
}

// humanBytes shows a capacity the way iPods are sold (decimal GB).
func humanBytes(n int64) string {
	switch {
	case n <= 0:
		return ""
	case n >= 1e12:
		return fmt.Sprintf("%.1f TB", float64(n)/1e12)
	default:
		return fmt.Sprintf("%.0f GB", float64(n)/1e9)
	}
}

// --- detect + choose -----------------------------------------------------

// detectPage reads the iPod's model (disk mode) and offers its profiles; an
// iPod already in DFU gets a firmware choice instead.
func (w *window) detectPage() *ui.NavigationPage {
	box := vbox(18)
	// The heading says what the page is for at each stage: connecting, then
	// choosing (or why it can't).
	heading := label("Connect the iPod", "title-2")
	box.Append(heading)
	hint := label("Connect the iPod normally (not in DFU mode). It can stay mounted: wheelhouse " +
		"never touches your music; it writes only to the iPod's firmware partition.")
	box.Append(hint)
	spinner := ui.NewSpinner()
	spinner.SetSizeRequest(32, 32)
	spinner.SetHAlign(ui.AlignCenter)
	box.Append(spinner)
	status := label("Looking for the iPod…", "dim-label")
	status.SetHAlign(ui.AlignCenter)
	status.SetXAlign(0.5)
	box.Append(status)
	choices := ui.NewBox(ui.OrientationVertical, 18)
	box.Append(choices)
	p := w.page("Install", box)

	show := func(fw string, model string, info *device.DeviceInfo) {
		spinner.SetVisible(false)
		status.SetVisible(false)
		heading.SetText("Choose what to install")
		hint.SetText(model)
		choices.Append(w.featureChooser(fw, info))
	}
	go func() {
		if _, dfu := w.be.present(); dfu {
			ui.IdleAdd(func() {
				spinner.SetVisible(false)
				status.SetVisible(false)
				heading.SetText("Choose the firmware")
				hint.SetText("The iPod is in DFU mode, where its model can't be read. " +
					"Choose the firmware it runs (wheelhouse checks the model again before " +
					"flashing anything firmware-specific):")
				choices.Append(w.firmwareChooser())
			})
			return
		}
		info, err := w.be.detect(statusUI{set: status.SetText})
		var fw string
		var perr error
		if err == nil {
			fw, _, perr = flow.ProfilesFor(info)
		}
		ui.IdleAdd(func() {
			switch {
			case errors.Is(err, errNeedsManualAccess):
				spinner.SetVisible(false)
				status.SetVisible(false)
				heading.SetText("Couldn't read the iPod")
				hint.SetText("wheelhouse can't reach the iPod from here.")
				steps := button("Show how to allow it", "pill", "suggested-action")
				steps.ConnectClicked(func() { w.nav.Push(w.accessStepsPage()) })
				choices.Append(steps)
			case err != nil:
				spinner.SetVisible(false)
				status.SetVisible(false)
				heading.SetText("Couldn't read the iPod")
				hint.SetText(upperFirst(err.Error()) + ".")
				again := button("Try again", "pill")
				again.ConnectClicked(func() {
					w.nav.Pop()
					w.nav.Push(w.detectPage())
				})
				choices.Append(again)
			case perr != nil:
				spinner.SetVisible(false)
				status.SetVisible(false)
				heading.SetText("wheelhouse can't install on this iPod")
				hint.SetText(info.Model + ": " + perr.Error())
			default:
				show(fw, fmt.Sprintf("%s, firmware %s.", info.Model, fw), &info)
			}
		})
	}()
	return p
}

// firmwareChooser asks for the firmware when the model can't be read.
func (w *window) firmwareChooser() ui.Widgetter {
	box := ui.NewBox(ui.OrientationVertical, 18)
	group := ui.NewPreferencesGroup()
	group.SetTitle("Firmware")
	var first *ui.CheckButton
	chosen := ""
	names := map[string]string{
		"2.0.4": "iPod classic, late 2009 (the thin 160 GB model)",
		"1.1.2": "iPod classic, 2007 (80/160 GB) or 2008 (120 GB)",
	}
	profiles := ui.NewBox(ui.OrientationVertical, 0)
	for _, fw := range device.SupportedFirmwares {
		fw := fw
		row := newRow(fw, names[fw])
		check := ui.NewCheckButton()
		if first == nil {
			first = check
		} else {
			check.SetGroup(first)
		}
		row.AddPrefix(check)
		row.SetActivatableWidget(check)
		check.ConnectToggled(func() {
			if check.Active() && chosen != fw {
				chosen = fw
				for c := profiles.FirstChild(); c != nil; c = profiles.FirstChild() {
					profiles.Remove(c)
				}
				profiles.Append(w.featureChooser(fw, nil))
			}
		})
		group.Add(row)
	}
	box.Append(group)
	box.Append(profiles)
	return box
}

// --- confirm -------------------------------------------------------------

func (w *window) confirmPage(title, heading, body, action string, start func()) *ui.NavigationPage {
	status := ui.NewStatusPage()
	status.SetIconName("dialog-warning-symbolic")
	status.SetTitle(heading)
	status.SetDescription(esc(body))
	go_ := button(action, "pill", "destructive-action")
	go_.ConnectClicked(start)
	status.SetChild(go_)
	view := w.chrome(status)
	return ui.NewNavigationPage(view, title)
}

func (w *window) confirmInstallPage(fw, profile, summary string) *ui.NavigationPage {
	return w.confirmPage("Install", "Install custom firmware?",
		"With "+summary+".\n\n"+
			"wheelhouse patches the iPod's bootloader and flashes custom firmware "+fw+
			". Keep the iPod connected until it is done; it will ask you to put it into DFU mode. "+
			"You can go back to Apple's firmware with Restore at any time.",
		"Install", func() {
			w.runFlow("Installing", flow.Steps, func(ui flow.UI) error {
				return w.be.install(ui, fw, profile)
			})
		})
}

func (w *window) confirmUpdatePage(fw, profile, summary string, freebooted bool) *ui.NavigationPage {
	return w.confirmPage("Update", "Update the custom firmware?",
		"With "+summary+".\n\n"+
			"wheelhouse flashes custom firmware "+fw+" over the one on the iPod, keeping its "+
			"bootloader patch: no bootloader install, and DFU mode only if Apple's firmware isn't "+
			"decrypted on this computer yet. Keep the iPod connected until it is done.",
		"Update", func() {
			w.runFlow("Updating", flow.UpdateSteps, func(ui flow.UI) error {
				return w.be.update(ui, fw, profile, freebooted)
			})
		})
}

func (w *window) confirmRestorePage() *ui.NavigationPage {
	return w.confirmPage("Restore", "Restore Apple's firmware?",
		"wheelhouse downloads Apple's firmware for this iPod, checks it, and flashes it. "+
			"Connect the iPod normally (not in DFU mode) and keep it connected until it is done.",
		"Restore", func() {
			w.runFlow("Restoring", nil, w.be.restore)
		})
}

// --- progress ------------------------------------------------------------

// progressPage shows a flow as it runs; it implements flow.UI.
type progressPage struct {
	w        *window
	page     *ui.NavigationPage
	steps    *ui.PreferencesGroup
	rows     []*ui.ActionRow
	icons    []*ui.Stack
	current  int
	instruct *ui.Box // "do this with the iPod now" card
	instrLbl *ui.Label
	bar      *ui.ProgressBar
	logBuf   *ui.TextBuffer
	stop     *ui.Button // live where nothing is being written
	outcome  *ui.Label  // revealed under the steps when the flow ends
	actions  *ui.Box    // and the buttons after it
}

func (w *window) runFlow(title string, steps []flow.Step, run func(flow.UI) error) {
	p := &progressPage{w: w, current: -1}
	box := vbox(18)
	p.instruct = ui.NewBox(ui.OrientationHorizontal, 12)
	p.instruct.AddCSSClass("card")
	p.instruct.AddCSSClass("accent")
	icon := ui.NewImageFromIconName("dialog-information-symbolic")
	icon.SetPixelSize(32)
	icon.SetMarginStart(12)
	p.instruct.Append(icon)
	p.instrLbl = label("", "title-4")
	p.instrLbl.SetMarginTop(12)
	p.instrLbl.SetMarginBottom(12)
	p.instrLbl.SetMarginEnd(12)
	p.instrLbl.SetHExpand(true)
	p.instruct.Append(p.instrLbl)
	p.instruct.SetVisible(false)
	box.Append(p.instruct)
	p.steps = ui.NewPreferencesGroup()
	box.Append(p.steps)
	for i, s := range steps {
		p.addRow(i, s.Name)
	}
	// The outcome, under the steps, when the flow ends: no page of its own.
	p.outcome = label("", "title-4")
	p.outcome.SetVisible(false)
	box.Append(p.outcome)
	p.actions = ui.NewBox(ui.OrientationHorizontal, 12)
	p.actions.SetHAlign(ui.AlignCenter)
	p.actions.SetVisible(false)
	box.Append(p.actions)
	p.stop = button("Stop", "pill")
	p.stop.SetTooltipText("Stop here: possible while nothing is being written to the iPod")
	p.stop.ConnectClicked(func() {
		if w.be.abort == nil {
			return
		}
		p.stop.SetSensitive(false)
		if err := w.be.abort(); err != nil {
			p.stop.SetSensitive(true)
			w.toast("Writing to the iPod: it can't stop now")
		}
	})
	p.bar = ui.NewProgressBar()
	p.bar.SetShowText(true)
	p.bar.SetVisible(false)
	box.Append(p.bar)

	logView := ui.NewTextView()
	logView.SetEditable(false)
	logView.SetMonospace(true)
	logView.SetWrapMode(ui.WrapWordChar)
	p.logBuf = logView.Buffer()
	scroll := ui.NewScrolledWindow()
	scroll.SetMinContentHeight(160)
	scroll.SetChild(logView)
	details := ui.NewExpander("Details")
	details.SetChild(scroll)
	box.Append(details)
	box.Append(p.stop)

	p.page = w.page(title, box)
	p.page.SetCanPop(false)
	w.running = true
	w.nav.Push(p.page)

	go func() {
		err := run(p)
		ui.IdleAdd(func() { p.finish(err) })
	}()
}

func (p *progressPage) addRow(i int, title string) {
	row := newRow(title, "")
	icons := ui.NewStack()
	pending := ui.NewImageFromIconName("content-loading-symbolic")
	pending.SetOpacity(0.3)
	icons.AddNamed(pending, "pending")
	icons.AddNamed(ui.NewSpinner(), "running")
	icons.AddNamed(ui.NewImageFromIconName("object-select-symbolic"), "done")
	icons.AddNamed(ui.NewImageFromIconName("dialog-error-symbolic"), "failed")
	icons.SetVisibleChildName("pending")
	row.AddPrefix(icons)
	p.steps.Add(row)
	for len(p.rows) <= i {
		p.rows = append(p.rows, nil)
		p.icons = append(p.icons, nil)
	}
	p.rows[i], p.icons[i] = row, icons
}

func (p *progressPage) log(text string) {
	end := p.logBuf.EndIter()
	p.logBuf.Insert(end, text+"\n")
}

// Step implements flow.UI.
func (p *progressPage) Step(n, total int, title string) {
	ui.IdleAdd(func() {
		if p.current >= 0 && p.current < len(p.icons) {
			p.icons[p.current].SetVisibleChildName("done")
		}
		i := n - 1
		if i < 0 {
			i = len(p.rows)
		}
		if i >= len(p.rows) || p.rows[i] == nil {
			p.addRow(i, title)
		}
		p.current = i
		p.icons[i].SetVisibleChildName("running")
		p.instruct.SetVisible(false)
		p.bar.SetVisible(false)
		p.log("== " + title)
	})
}

// Info implements flow.UI.
func (p *progressPage) Info(text string) {
	ui.IdleAdd(func() {
		p.log(text)
		if p.current >= 0 && p.current < len(p.rows) {
			lines := strings.Split(text, "\n")
			p.rows[p.current].SetSubtitle(lines[0])
		}
	})
}

// Instruct implements flow.UI.
func (p *progressPage) Instruct(text string) {
	ui.IdleAdd(func() {
		p.log("> " + text)
		p.instrLbl.SetText(text)
		p.instruct.SetVisible(true)
	})
}

// Progress implements flow.UI.
func (p *progressPage) Progress(label string, fraction float64) {
	ui.IdleAdd(func() {
		p.instruct.SetVisible(false)
		p.bar.SetVisible(true)
		p.bar.SetFraction(fraction)
		p.bar.SetText(fmt.Sprintf("%s %.1f%%", label, fraction*100))
	})
}

// Abortable implements flow.AbortableUI: Stop is live while nothing is
// being written to the iPod.
func (p *progressPage) Abortable(ok bool) {
	ui.IdleAdd(func() {
		p.stop.SetSensitive(ok)
		if ok {
			p.stop.SetTooltipText("Stop here: possible while nothing is being written to the iPod")
		} else {
			p.stop.SetTooltipText("Writing to the iPod: it can't stop now")
		}
	})
}

// Detected implements flow.UI.
func (p *progressPage) Detected(info device.DeviceInfo) {
	p.Info("iPod: " + info.String())
}

func (p *progressPage) finish(err error) {
	p.w.running = false
	p.page.SetCanPop(true)
	p.instruct.SetVisible(false)
	p.bar.SetVisible(false)
	p.stop.SetVisible(false)
	aborted := errors.Is(err, flow.ErrAborted)
	if p.current >= 0 && p.current < len(p.icons) {
		if aborted {
			p.icons[p.current].SetVisibleChildName("pending")
		} else if err != nil {
			p.icons[p.current].SetVisibleChildName("failed")
		} else {
			p.icons[p.current].SetVisibleChildName("done")
		}
	}
	// Reveal the outcome and what to do next under the steps.
	title, text, class := "Done", "Done. You can disconnect the iPod once it shows its menu.", "success"
	switch {
	case aborted:
		p.log(err.Error())
		state := strings.TrimPrefix(err.Error(), flow.ErrAborted.Error()+": ")
		title, text, class = "Stopped", "Stopped: "+state+".", "warning"
	case err != nil:
		p.log("error: " + err.Error())
		title, text, class = "Failed", err.Error()+"\n\nNothing more will be written to the iPod. "+
			"If it doesn't start, Restore puts Apple's firmware back.", "error"
		restore := button("Restore stock firmware", "pill", "suggested-action")
		restore.ConnectClicked(func() { p.w.nav.Push(p.w.confirmRestorePage()) })
		p.actions.Append(restore)
	}
	p.outcome.SetText(text)
	p.outcome.AddCSSClass(class)
	p.outcome.SetVisible(true)
	start := button("Back to start", "pill")
	start.ConnectClicked(func() { p.w.nav.PopToTag("welcome") })
	p.actions.Append(start)
	p.actions.SetVisible(true)
	p.page.SetTitle(title)
}

// statusUI shows a short helper flow's (model detection's) latest report
// in one line, so a wait (the iPod settling on USB) is explained.
type statusUI struct{ set func(string) }

func (u statusUI) show(text string) {
	line := strings.SplitN(text, "\n", 2)[0]
	ui.IdleAdd(func() { u.set(line) })
}

func (u statusUI) Step(_, _ int, title string)     { u.show(title) }
func (u statusUI) Info(text string)                { u.show(text) }
func (u statusUI) Instruct(text string)            { u.show(text) }
func (u statusUI) Progress(string, float64)        {}
func (u statusUI) Detected(info device.DeviceInfo) { u.show("Found " + info.Model) }

// upperFirst starts an error message as a sentence.
func upperFirst(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	return strings.ToUpper(string(r[:1])) + string(r[1:])
}
