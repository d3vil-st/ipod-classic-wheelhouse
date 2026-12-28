// SPDX-License-Identifier: GPL-3.0-or-later

//go:build gtk

// Package gtk is wheelhouse's GTK4 + libadwaita front end (Linux). It is a
// wizard over internal/flow: welcome (connection status, USB access) ->
// read the iPod's model -> choose a profile -> confirm -> progress -> done.
// The flow runs on its own goroutine and reports through flow.UI; every
// widget update is handed to the GTK main loop with ui.IdleAdd.
package gtk

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/bundle"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/diskfmt"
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
	// install: guid is the FireWire GUID of the iPod read on the start
	// page (flow.Options.IPodGUID), "" when its model wasn't read.
	install func(ui flow.UI, fw, profile, guid string) error
	restore func(flow.UI) error
	// partition: the music partition check on its own (flow.CheckPartition)
	partition func(flow.UI) error
	// update: custom firmware without DFU or the bootloader patch (flow.Update)
	update func(ui flow.UI, fw, profile string, freebooted bool) error
	// abort asks the running flow to stop where it writes nothing
	// (flow.Abort); flow.ErrWriting while it writes.
	abort func() error
	// The iPod with video (5.5G, firmware 1.3), nil where not offered:
	// video says one is attached; videoInfo reads its SysInfo (through
	// UDisks2: the password, once); videoInstall and videoRestore run its
	// flows (dryRun: check and plan, write nothing).
	video        func() bool
	videoInfo    func() (device.DeviceInfo, error)
	videoInstall func(ui flow.UI, profile string, dryRun bool) error
	videoRestore func(ui flow.UI, dryRun bool) error
}

// isVideo: is the iPod connected an iPod with video?
func (w *window) isVideo() bool { return w.be.video != nil && w.be.video() }

// Run starts the GUI and returns the process exit code.
// WHEELHOUSE_GUI_DEMO=1 runs it against a simulated iPod (demo.go); =auto
// also clicks through the install, =shots does too without the demo banner,
// saying when each page is ready to capture (the homepage's screenshots),
// =uninstall opens the uninstall page, =about the About dialog.
func Run() int {
	session := &rootSession{}
	be, demo := realBackend(session), os.Getenv("WHEELHOUSE_GUI_DEMO")
	if demo != "" {
		be = demoBackend
	} else {
		// The iPod with video's disk, through the system's disk service.
		device.UseUDisksForVideo()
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
		w := newWindow(app, be, demo != "", demo == "shots")
		w.win.Present()
		switch demo {
		case "auto":
			w.autoplay()
		case "shots":
			w.autoplayShots()
		case "uninstall": // for previews: the uninstall page (removes nothing in demo mode)
			w.nav.Push(w.uninstallPage())
		case "about": // for previews: the About dialog
			w.about()
		case "screen": // for previews: the iPod Screen window, on the demo's pretend iPod
			w.openScreen()
		}
	})
	return app.Run(os.Args[:1])
}

// alreadyRunningWindow says another wheelhouse is using the iPod (the
// command line, or another installation of wheelhouse).
func alreadyRunningWindow(app *ui.Application) *ui.ApplicationWindow {
	win := ui.NewApplicationWindow(app)
	win.SetTitle("WheelHouse")
	win.SetDefaultSize(480, 420)
	status := ui.NewStatusPage()
	status.SetIconName("dialog-warning-symbolic")
	status.SetTitle("WheelHouse is already running")
	status.SetDescription("Another WheelHouse is using the iPod: on the command line, or another " +
		"installation of it (a Flatpak, a snap). Only one may use the iPod at a time. Close it, " +
		"then open WheelHouse again.")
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
	shots   bool // demo for screenshots: no demo banner (WHEELHOUSE_GUI_DEMO=shots)
	win     *ui.ApplicationWindow
	nav     *ui.NavigationView
	toasts  *ui.ToastOverlay
	running bool // a flow is writing to the iPod: no closing, no going back
	// flows counts the flows that have ended: the start page reads the
	// iPod again after one (it was restarted, changed, maybe swapped),
	// as it doesn't watch the bus while a flow runs.
	flows int
	// screenAction opens the iPod Screen: off while it can't be.
	screenAction *ui.SimpleAction
	// screen is the iPod Screen window while it is open (screen.go).
	screen *ui.ApplicationWindow
	// confirming is the last confirm's dialog, confirmed what its yes does
	// (the demo's autoplay).
	confirming *ui.AlertDialog
	confirmed  func()
}

func newWindow(app *ui.Application, be backend, demo, shots bool) *window {
	w := &window{be: be, demo: demo, shots: shots, icon: installIcon(),
		win: ui.NewApplicationWindow(app)}
	w.win.SetTitle("WheelHouse")
	w.win.SetDefaultSize(560, 640) // fits a laptop screen; longer pages scroll
	w.nav = ui.NewNavigationView()
	w.toasts = ui.NewToastOverlay()
	w.toasts.SetChild(w.nav)
	w.win.SetContent(w.toasts)
	w.win.ConnectCloseRequest(func() bool {
		if w.running {
			w.toast("WheelHouse is writing to the iPod; wait until it is done")
			return true // keep the window open
		}
		return false
	})
	uninstall := ui.NewSimpleAction("uninstall", nil)
	uninstall.ConnectActivate(func(*ui.Variant) {
		if w.running {
			w.toast("WheelHouse is writing to the iPod; wait until it is done")
			return
		}
		w.nav.Push(w.uninstallPage())
	})
	w.win.AddAction(uninstall)
	about := ui.NewSimpleAction("about", nil)
	about.ConnectActivate(func(*ui.Variant) { w.about() })
	w.win.AddAction(about)
	partition := ui.NewSimpleAction("partition", nil)
	partition.ConnectActivate(func(*ui.Variant) {
		if w.running {
			w.toast("WheelHouse is writing to the iPod; wait until it is done")
			return
		}
		w.confirmPartition()
	})
	w.win.AddAction(partition)
	screen := ui.NewSimpleAction("screen", nil)
	screen.ConnectActivate(func(*ui.Variant) { w.openScreen() })
	w.win.AddAction(screen)
	w.screenAction = screen
	w.nav.Add(w.welcomePage())
	return w
}

// about shows wheelhouse's version, and the bluewheel version its recipes
// were built at.
func (w *window) about() {
	d := ui.NewAboutDialog()
	d.SetApplicationName("WheelHouse")
	d.SetApplicationIcon(AppID)
	d.SetVersion(version.String())
	recipes, n := bundle.RecipesVersion()
	comments := device.Tagline + "."
	if n > 0 {
		comments += "\n\n" + strings.Join(bundle.RecipesSummary(), ".\n") +
			".\nBuilt with bluewheel " + recipes + "."
	} else {
		comments += "\n\nThis build embeds no recipes."
	}
	d.SetComments(comments)
	d.SetWebsite("https://github.com/d3vil-st/ipod-classic-wheelhouse")
	d.SetIssueURL("https://github.com/d3vil-st/ipod-classic-wheelhouse/issues")
	d.SetLicenseType(ui.LicenseGPL30)
	d.SetDebugInfo(fmt.Sprintf("WheelHouse %s\nrecipes: %d, bluewheel %s\n%s\nsandbox: %s\n",
		version.String(), n, recipes, strings.Join(bundle.RecipesSummary(), "\n"), platform.Sandbox()))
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
	if w.demo && !w.shots {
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
	return w.pageWith(title, content, nil)
}

// pageWith is page with a bar under it that doesn't scroll.
func (w *window) pageWith(title string, content, foot ui.Widgetter) *ui.NavigationPage {
	clamp := ui.NewClamp()
	clamp.SetMaximumSize(520)
	clamp.SetChild(content)
	scroll := ui.NewScrolledWindow()
	scroll.SetPolicy(ui.PolicyNever, ui.PolicyAutomatic)
	scroll.SetChild(clamp)
	scroll.SetVExpand(true)
	view := w.chrome(scroll)
	if foot != nil {
		view.AddBottomBar(foot)
	}
	return ui.NewNavigationPage(view, title)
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
	// The iPod and its state first, one main button, then the tools as rows.
	box := vbox(24)
	details := newIPodDetails(w.icon)
	box.Append(details.head)

	install := button("Install custom firmware…", "pill", "suggested-action")
	install.SetHAlign(ui.AlignStart)
	showScreen := button("Open the iPod Screen", "pill", "suggested-action")
	showScreen.SetHAlign(ui.AlignStart)
	showScreen.ConnectClicked(w.openScreen)
	box.Append(install)
	box.Append(showScreen)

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

	detailsGrant := ui.NewButtonWithLabel("Show…")
	detailsGrant.SetVAlign(ui.AlignCenter)
	details.needAccess.AddSuffix(detailsGrant)

	tools := ui.NewPreferencesGroup()
	tools.SetTitle("Tools")
	tool := func(title, line, action string, run func()) (*ui.ActionRow, *ui.Button) {
		row, b := newRow(title, line), ui.NewButtonWithLabel(action)
		b.SetVAlign(ui.AlignCenter)
		b.ConnectClicked(run)
		row.AddSuffix(b)
		row.SetActivatableWidget(b)
		tools.Add(row)
		return row, b
	}
	const screenLine, partitionLine = "See and control the iPod on this computer", "Check it, or format it"
	screenRow, screenButton := tool("iPod Screen", screenLine, "Open", w.openScreen)
	partitionRow, partition := tool("Music partition", partitionLine, "Check…", w.confirmPartition)
	_, restore := tool("Apple's firmware", "Put the original firmware back", "Restore…", func() {
		if w.isVideo() {
			w.confirmVideoRestore()
			return
		}
		w.confirmRestore()
	})
	box.Append(tools)
	box.Append(details.group)

	// SysInfo is read once per connection, off the main loop, through the
	// system's SCSI layer (the desktop keeps the iPod mounted).
	var reading, haveInfo bool
	seen := w.flows // the flows ended when the details were read
	readInfo := func() {
		reading = true
		at := w.flows
		go func() {
			info, err := w.be.info()
			ui.IdleAdd(func() {
				reading = false
				if at != w.flows {
					return // read before a flow changed the iPod: again on the next tick
				}
				switch {
				case err == nil:
					haveInfo = true
					details.show(info)
					install.SetLabel("Install custom firmware…")
					if info.BluewheelProfile != "" {
						install.SetLabel("Update or change features…")
					}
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
		if seen != w.flows { // a flow ended: what was read may be stale
			seen, haveInfo = w.flows, false
			details.hide()
		}
		diskMode, dfu := w.be.present()
		video := !diskMode && !dfu && w.isVideo()
		// One iPod at a time: with several, no iPod's details, and no
		// action until only one is left.
		several := w.be.several()
		mode := ""
		if !w.demo && several == "" && !dfu && !diskMode && !video {
			mode = device.USBDeviceMode() // a plugin's USB device
		}
		ready := several == "" && (dfu || diskMode || video)
		install.SetSensitive(ready)
		restore.SetSensitive(ready)
		partition.SetSensitive(ready && diskMode)
		partitionRow.SetSubtitle(cmp.Or(flow.PartitionNote(video), partitionLine))
		note := flow.ScreenNote(video)
		screenRow.SetSubtitle(cmp.Or(note, screenLine))
		screenButton.SetSensitive(note == "")
		w.screenAction.SetEnabled(note == "")
		showScreen.SetVisible(mode == "screen") // then the one thing to do: not a tool too
		screenRow.SetVisible(mode != "screen")
		install.SetVisible(mode != "screen")
		switch {
		case several != "":
			details.say("More than one iPod", several)
		case dfu:
			details.say("iPod in DFU mode", "Its model can't be read there: you choose the firmware.")
		case diskMode && !haveInfo:
			details.say("iPod connected", "")
		case diskMode:
		case video:
			if !haveInfo {
				details.say("iPod with video", "Connected")
			}
		case mode == "screen":
			details.say("iPod in Screen Sharing", "To install, set Settings › USB Mode › Disk on the iPod and connect it again.")
		case mode == "audio":
			details.say("iPod as a USB sound card", "To install, set Settings › USB Mode › Disk on the iPod and connect it again.")
		default:
			details.say("No iPod connected", "Connect it to this computer.")
		}
		switch {
		case video && several == "":
			// Its details come through the disk service, which asks for
			// the password: only when the user asks (Show…).
			if !haveInfo {
				details.showNeedAccess()
			}
		case diskMode && !dfu && several == "":
			if !haveInfo && !reading {
				readInfo()
			}
		default:
			haveInfo = false
			details.hide()
		}
		reach := accessDirect
		if !w.demo {
			reach = currentAccess()
		}
		sessionOpen := w.be.session != nil && w.be.session.current() != nil
		access.SetVisible(reach != accessDirect && !video)
		group.SetVisible(reach != accessDirect && !video)
		grant.SetVisible(reach == accessManual)
		always.SetVisible(reach == accessAsk && platform.Sandbox() == "")
		switch {
		case reach == accessManual:
			access.SetSubtitle(platform.CheckUSBAccess().Reason)
		case sessionOpen:
			access.SetSubtitle("allowed until you close WheelHouse")
		default:
			access.SetSubtitle("WheelHouse asks for the administrator password when it needs the iPod")
		}
		// The details come through the iPod's SCSI node, which can be
		// closed to this user even where its USB device is open.
		if video {
			details.needAccess.SetSubtitle("reading them asks for the administrator password (the iPod stays mounted)")
			detailsGrant.SetLabel("Show…")
		} else if !w.demo && canAskForPassword() {
			details.needAccess.SetSubtitle("reading them asks for the administrator password (the iPod stays mounted)")
			detailsGrant.SetLabel("Show…")
		} else {
			details.needAccess.SetSubtitle("this system doesn't let WheelHouse read them yet")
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
		if w.isVideo() {
			detailsGrant.SetSensitive(false)
			go func() {
				info, err := w.be.videoInfo()
				ui.IdleAdd(func() {
					detailsGrant.SetSensitive(true)
					if err != nil {
						w.alert("Couldn't read the iPod's details", upperFirst(err.Error())+".")
						return
					}
					haveInfo = true
					details.show(info)
				})
			}()
			return
		}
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
	menu := ui.NewMenu()
	menu.Append("About WheelHouse", "win.about")
	menu.Append("Uninstall WheelHouse…", "win.uninstall")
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
			newer.SetTitle("WheelHouse " + r.Version + " is available")
			newer.ConnectButtonClicked(func() { ui.LaunchURI(&w.win.Window, r.URL) })
			newer.SetRevealed(true)
		})
	}()
	p := ui.NewNavigationPage(view, "WheelHouse")
	p.SetTag("welcome")
	return p
}

// accessStepsPage shows the host commands that give the user access to the
// iPod, for when wheelhouse can't install its udev rule itself (Flatpak,
// snap, or no pkexec).
func (w *window) accessStepsPage() *ui.NavigationPage {
	box := vbox(18)
	box.Append(label("Give WheelHouse access to the iPod", "title-2"))
	why := "This system has no pkexec, so WheelHouse can't ask for the administrator password. " +
		"Run WheelHouse with sudo, or let your user reach the iPod with this udev rule. " +
		"Run these commands once in a terminal, then reconnect the iPod:"
	if platform.CheckUSBAccess().OK {
		why = "Installing and restoring work as they are. Only the device details on the start page " +
			"need more: they are read through the iPod's disk device, which is open to root only. " +
			"To show them, run these commands once in a terminal, then reconnect the iPod:"
	}
	undo := "Uninstall in WheelHouse's menu removes the rule again."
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
		undo = "Or, changing nothing on the system, run WheelHouse as root without its window:\n\n" +
			"sudo flatpak run --command=wheelhouse " + AppID + " install\n\n" +
			"To remove the rule later:\n\n" + platform.RemoveAccessSteps()
	case "snap":
		why = "WheelHouse's snap reaches the iPod through its own service, which needs these interfaces. " +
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

// ipodDetails is the start page's iPod: its picture, model, firmware and
// state at the top (head), filled from the iPod's SysInfo in people's words
// (flow.Summarize, as the other front ends), and the rest in a row that opens
// (group).
type ipodDetails struct {
	head                       *ui.Box
	title, sub, status, remark *ui.Label
	group                      *ui.PreferencesGroup
	more                       *ui.ExpanderRow
	values                     []*ui.Label // in flow.DetailLabels' order
	needAccess                 *ui.ActionRow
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

func newIPodDetails(icon string) *ipodDetails {
	d := &ipodDetails{group: ui.NewPreferencesGroup()}
	d.head = ui.NewBox(ui.OrientationHorizontal, 18)
	picture := ui.NewImageFromIconName(icon)
	picture.SetPixelSize(96)
	d.head.Append(picture)
	texts := ui.NewBox(ui.OrientationVertical, 3)
	texts.SetVAlign(ui.AlignCenter)
	texts.SetHExpand(true)
	d.title, d.sub = label("", "title-2"), label("", "dim-label")
	d.status, d.remark = label(""), label("", "dim-label", "caption")
	for _, l := range []*ui.Label{d.title, d.sub, d.status, d.remark} {
		texts.Append(l)
	}
	d.head.Append(texts)

	d.more = ui.NewExpanderRow()
	d.more.SetUseMarkup(false)
	d.more.SetTitle("About this iPod")
	for i, title := range flow.DetailLabels {
		row, value := valueRow(title, flow.DetailCopyable[i])
		d.more.AddRow(row)
		d.values = append(d.values, value)
	}
	d.group.Add(d.more)

	d.needAccess = newRow("Device details",
		"WheelHouse needs a one-time permission to read them (the iPod stays mounted)")
	d.group.Add(d.needAccess)
	d.hide()
	return d
}

// say shows a title and a line in place of an iPod's own.
func (d *ipodDetails) say(title, sub string) {
	d.title.SetText(title)
	d.sub.SetText(sub)
	d.sub.SetVisible(sub != "")
	d.status.SetVisible(false)
	d.remark.SetVisible(false)
}

// hide: no iPod's details to show.
func (d *ipodDetails) hide() {
	d.group.SetVisible(false)
	d.more.SetVisible(false)
	d.needAccess.SetVisible(false)
}

func (d *ipodDetails) showNeedAccess() {
	d.hide()
	d.group.SetVisible(true)
	d.needAccess.SetVisible(true)
}

func (d *ipodDetails) show(info device.DeviceInfo) {
	s := flow.Summarize(info)
	d.say(s.Title, s.Subtitle)
	d.status.SetText(s.Status)
	d.status.SetVisible(s.Status != "")
	d.remark.SetText(s.StatusNote)
	d.remark.SetVisible(s.StatusNote != "")
	for _, c := range []string{"error", "success"} {
		d.status.RemoveCSSClass(c)
	}
	if s.Warning {
		d.status.AddCSSClass("error")
	} else {
		d.status.AddCSSClass("success")
	}
	for i, v := range s.Details {
		d.values[i].SetText(v)
	}
	d.hide()
	d.group.SetVisible(true)
	d.more.SetVisible(true)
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
	hint := label("Connect the iPod normally (not in DFU mode). It can stay mounted: WheelHouse " +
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
	foot := ui.NewBox(ui.OrientationHorizontal, 0) // the chooser's button
	foot.SetHAlign(ui.AlignCenter)
	p := w.pageWith("Install", box, foot)

	show := func(fw string, model string, info *device.DeviceInfo) {
		spinner.SetVisible(false)
		status.SetVisible(false)
		heading.SetVisible(false)
		hint.SetText(model)
		p.SetTitle("Choose features")
		choices.Append(w.featureChooser(fw, info, foot))
	}
	if w.isVideo() {
		go func() {
			ui.IdleAdd(func() { status.SetText("Reading the iPod (this asks for the administrator password)…") })
			info, err := w.be.videoInfo()
			ui.IdleAdd(func() {
				if err != nil {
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
					return
				}
				show(device.VideoFirmware, fmt.Sprintf("%s, firmware %s.", info.Model, device.VideoFirmware), &info)
			})
		}()
		return p
	}
	go func() {
		if _, dfu := w.be.present(); dfu {
			ui.IdleAdd(func() {
				spinner.SetVisible(false)
				status.SetVisible(false)
				heading.SetText("Choose the firmware")
				hint.SetText("The iPod is in DFU mode, where its model can't be read. " +
					"Choose the firmware it runs (WheelHouse checks the model again before " +
					"flashing anything firmware-specific):")
				choices.Append(w.firmwareChooser(foot))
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
				hint.SetText("WheelHouse can't reach the iPod from here.")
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
				heading.SetText("WheelHouse can't install on this iPod")
				hint.SetText(info.Model + ": " + perr.Error())
			default:
				show(fw, fmt.Sprintf("%s, firmware %s.", info.Model, fw), &info)
			}
		})
	}()
	return p
}

// firmwareChooser asks for the firmware when the model can't be read.
func (w *window) firmwareChooser(foot *ui.Box) ui.Widgetter {
	box := ui.NewBox(ui.OrientationVertical, 18)
	group := ui.NewPreferencesGroup()
	group.SetTitle("Firmware")
	var first *ui.CheckButton
	chosen := ""
	names := map[string]string{
		"2.0.4": "iPod classic, late 2009 (the thin 160 GB model)",
		"2.0.5": "iPod classic, late 2009, a later one that came with 2.0.5",
		"2.0.1": "iPod classic, 2008 (120 GB)",
		"1.1.2": "iPod classic, 2007 (80 or 160 GB)",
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
				profiles.Append(w.featureChooser(fw, nil, foot))
			}
		})
		group.Add(row)
	}
	box.Append(group)
	box.Append(profiles)
	return box
}

// --- confirm -------------------------------------------------------------

// confirm asks in a dialog before a flow starts.
func (w *window) confirm(heading, body, action string, start func()) {
	d := ui.NewAlertDialog(heading, body)
	d.SetBodyUseMarkup(false)
	d.AddResponse("cancel", "Cancel")
	d.AddResponse("go", action)
	d.SetResponseSuggested("go")
	d.SetDefaultResponse("cancel")
	d.SetCloseResponse("cancel")
	d.ConnectResponse(func(id string) {
		if id == "go" {
			start()
		}
	})
	d.Present(w.win)
	w.confirming, w.confirmed = d, start
}

func (w *window) confirmInstall(fw, profile, summary, guid string) {
	w.confirm("Install custom firmware?",
		"With "+summary+".\n\n"+
			"WheelHouse patches the iPod's bootloader and flashes custom firmware "+fw+
			". Keep the iPod connected until it is done; WheelHouse will ask you to hold two of its "+
			"buttons. Your music stays, and you can put Apple's firmware back at any time.",
		"Install", func() {
			w.runFlow("Installing", flow.Stages["install"], func(ui flow.UI) error {
				return w.be.install(ui, fw, profile, guid)
			})
		})
}

func (w *window) confirmUpdate(fw, profile, summary string, freebooted bool) {
	w.confirm("Update the custom firmware?",
		"With "+summary+".\n\n"+
			"WheelHouse flashes custom firmware "+fw+" over the one on the iPod, keeping its "+
			"bootloader patch: no bootloader install, and DFU mode only if Apple's firmware isn't "+
			"decrypted on this computer yet. Keep the iPod connected until it is done.",
		"Update", func() {
			w.runFlow("Updating", flow.Stages["update"], func(ui flow.UI) error {
				return w.be.update(ui, fw, profile, freebooted)
			})
		})
}

func (w *window) confirmRestore() {
	w.confirm("Restore Apple's firmware?",
		"WheelHouse downloads Apple's firmware for this iPod, checks it, and flashes it. "+
			"Only the firmware is written: the music and other files on the iPod stay, "+
			"unless its firmware partition is too small for Apple's firmware (a new or wiped "+
			"disk). Then the partition has to be re-created, which erases the music partition: "+
			"WheelHouse asks first if there are files to lose, and formats it afterwards. "+
			"Connect the iPod normally; one that only shows a blank screen (DFU mode) can be "+
			"connected as it is, and is restored from DFU through Apple's recovery mode, as "+
			"iTunes does. Keep it connected until it is done.",
		"Restore", func() {
			w.runFlow("Restoring", flow.Stages["restore"], w.be.restore)
		})
}

// confirmPartition starts the music partition check (the menu's
// "Music Partition…"). It writes nothing by itself: every fix it offers is
// a question of its own.
func (w *window) confirmPartition() {
	w.confirm("Check the music partition?",
		"WheelHouse reads the iPod's music partition and compares it with the disk the iPod's "+
			"firmware shows. On a 2007 or 2008 iPod with a disk above 128 GB the two can differ: firmware "+
			"with the large-disk fix sees the whole disk, Apple's firmware and custom firmware "+
			"without the fix see 128 GB. If they don't match, WheelHouse offers to fix the "+
			"partition table (nothing is lost) or to format the music partition to fit the disk. "+
			"If they match, it offers to erase and format it anyway. Formatting ERASES the music "+
			"partition. Nothing is written unless you say yes to it. Connect the iPod with its "+
			"firmware running (an iPod classic).",
		"Check", func() {
			w.runFlow("Checking", flow.Stages["partition"], w.be.partition)
		})
}

// The iPod with video: a check first (the flow's dry run: Apple's firmware,
// the build, the plan against the iPod's firmware partition, nothing
// written), then the write from its outcome.

// videoNote is what the confirm pages say about the iPod with video's write.
const videoNote = "Your music stays: WheelHouse unmounts the iPod's disk for the write, " +
	"backs up its firmware partition, writes only the firmware and reads every sector back, " +
	"then ejects the iPod so it restarts. Reading and writing the iPod's disk asks for the " +
	"administrator password."

func videoSteps(n int) []string { return flow.VideoInstallSteps[:n] }

func (w *window) confirmVideoInstall(profile, summary string) {
	w.confirm("Install custom firmware?",
		"With "+summary+".\n\n"+
			"WheelHouse first checks everything and shows what it would write, writing nothing: "+
			"it gets Apple's firmware "+device.VideoFirmware+", builds the custom firmware from it "+
			"and plans the write on the iPod. Then you choose to install.\n\n"+videoNote,
		"Check", func() {
			w.runFlowEnd("Checking", videoSteps(4), func(ui flow.UI) error {
				return w.be.videoInstall(ui, profile, true)
			}, flowEnd{
				title:  "Ready",
				text:   "Ready to install. Details shows what will be written.",
				action: "Install",
				next: func() {
					w.runFlow("Installing", videoSteps(len(flow.VideoInstallSteps)), func(ui flow.UI) error {
						return w.be.videoInstall(ui, profile, false)
					})
				},
			})
		})
}

func (w *window) confirmVideoRestore() {
	steps := []string{"Find the iPod with video", "Get Apple's firmware " + device.VideoFirmware,
		"Check what to write", "Back up and write"}
	w.confirm("Restore Apple's firmware?",
		"WheelHouse puts Apple's firmware "+device.VideoFirmware+" back into the iPod's firmware "+
			"partition. It first checks everything and shows what it would write, writing nothing; "+
			"then you choose to restore.\n\n"+videoNote,
		"Check", func() {
			w.runFlowEnd("Checking", steps[:3], func(ui flow.UI) error {
				return w.be.videoRestore(ui, true)
			}, flowEnd{
				title:  "Ready",
				text:   "Ready to restore. Details shows what will be written.",
				action: "Restore",
				next: func() {
					w.runFlow("Restoring", steps, func(ui flow.UI) error { return w.be.videoRestore(ui, false) })
				},
			})
		})
}

// --- progress ------------------------------------------------------------

// progressPage shows a flow as it runs; it implements flow.UI. The rows are
// the flow's stages (flow.Stages; the iPod with video's, its steps); the step
// that runs is the heading, all it says is under Details.
type progressPage struct {
	w        *window
	stages   []string
	heading  *ui.Label
	hint     *ui.Label
	note     string // the last thing the flow said
	writing  bool   // it can't be stopped now
	again    func() // runs the same flow again (Try again)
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
	end      flowEnd
}

// flowEnd is what a flow's page shows when it succeeds, other than Done.
type flowEnd struct {
	title  string // the page's title ("" for Done)
	text   string // the outcome ("" for the default)
	action string // a button to go on with, running next
	next   func()
}

func (w *window) runFlow(title string, stages []string, run func(flow.UI) error) {
	w.runFlowEnd(title, stages, run, flowEnd{})
}

func (w *window) runFlowEnd(title string, stages []string, run func(flow.UI) error, end flowEnd) {
	p := &progressPage{w: w, current: -1, stages: stages, end: end}
	p.again = func() {
		w.nav.Pop()
		w.runFlowEnd(title, stages, run, end)
	}
	box := vbox(18)
	head := ui.NewBox(ui.OrientationHorizontal, 18)
	picture := ui.NewImageFromIconName(w.icon)
	picture.SetPixelSize(72)
	head.Append(picture)
	texts := ui.NewBox(ui.OrientationVertical, 3)
	texts.SetVAlign(ui.AlignCenter)
	texts.SetHExpand(true)
	p.heading, p.hint = label("Starting…", "title-2"), label(keepConnected, "dim-label")
	texts.Append(p.heading)
	texts.Append(p.hint)
	head.Append(texts)
	box.Append(head)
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
	p.bar = ui.NewProgressBar()
	p.bar.SetShowText(true)
	p.bar.SetVisible(false)
	box.Append(p.bar)
	p.steps = ui.NewPreferencesGroup()
	box.Append(p.steps)
	for i, s := range stages {
		p.addRow(i, s)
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
		i := slices.Index(p.stages, flow.StageOf(title))
		if i < 0 {
			i = slices.Index(p.stages, title)
		}
		i = max(i, p.current, 0) // a step of no stage here is the current one's
		if p.current != i {
			for done := range i {
				p.icons[done].SetVisibleChildName("done")
			}
			p.current = i
			p.icons[i].SetVisibleChildName("running")
		}
		p.heading.SetText(title)
		p.instruct.SetVisible(false)
		p.bar.SetVisible(false)
		p.log("== " + title)
	})
}

// Log implements flow.LogUI: the log pane only.
func (p *progressPage) Log(text string) {
	ui.IdleAdd(func() { p.log(text) })
}

// Info implements flow.UI.
func (p *progressPage) Info(text string) {
	ui.IdleAdd(func() {
		p.log(text)
		p.note, _, _ = strings.Cut(text, "\n")
		p.showHint()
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

// keepConnected is the line under the heading while there is nothing to say.
const keepConnected = "Keep the iPod connected."

func (p *progressPage) showHint() {
	switch {
	case p.writing:
		p.hint.SetText(keepConnected + " This step can't be stopped.")
	case p.note != "":
		p.hint.SetText(p.note)
	default:
		p.hint.SetText(keepConnected)
	}
}

// Abortable implements flow.AbortableUI: Stop is live while nothing is
// being written to the iPod.
func (p *progressPage) Abortable(ok bool) {
	ui.IdleAdd(func() {
		p.stop.SetSensitive(ok)
		p.writing = !ok
		p.showHint()
		if ok {
			p.stop.SetTooltipText("Stop here: possible while nothing is being written to the iPod")
		} else {
			p.stop.SetTooltipText("Writing to the iPod: it can't stop now")
		}
	})
}

// ConfirmErase implements flow.ErasePrompter: a dialog over the progress
// page, whose default (and Escape) is not to erase (or, for a blank disk,
// not to format); the flow waits for it with nothing written. Each
// filesystem offered is a button of its own.
func (p *progressPage) ConfirmErase(req flow.EraseRequest) (bool, diskfmt.FS) {
	answer := make(chan string, 1)
	ui.IdleAdd(func() {
		p.log("? " + req.Text)
		format := req.Kind == flow.AskFormat // a blank disk: nothing is lost
		fix := req.Kind == flow.AskFixTable  // a partition table: nothing is lost
		heading, keep := "Erase the iPod's music?", "Don't erase"
		switch {
		case format:
			heading, keep = "Format the iPod's disk?", "Don't format"
		case fix:
			heading, keep = "Fix the iPod's partition table?", "Leave it"
		}
		d := ui.NewAlertDialog(heading, req.Text)
		d.SetBodyUseMarkup(false)
		d.AddResponse("keep", keep)
		for _, c := range req.Choices {
			text := "Erase, format as " + c.String()
			switch {
			case fix:
				text = "Fix it"
			case format:
				text = "Format as " + c.String()
			case len(req.Choices) == 1:
				text = "Erase and continue"
			}
			d.AddResponse(string(c), text)
			if !format && !fix {
				d.SetResponseDestructive(string(c))
			}
		}
		d.SetDefaultResponse("keep")
		d.SetCloseResponse("keep")
		d.ConnectResponse(func(id string) {
			select {
			case answer <- id:
			default:
			}
		})
		d.Present(p.w.win)
	})
	id := <-answer
	if id == "keep" {
		return false, ""
	}
	return true, diskfmt.FS(id)
}

// Detected implements flow.UI.
func (p *progressPage) Detected(info device.DeviceInfo) {
	p.Info(flow.DescribeIPod(info))
}

func (p *progressPage) finish(err error) {
	p.w.running = false
	p.w.flows++
	p.page.SetCanPop(true)
	p.instruct.SetVisible(false)
	p.bar.SetVisible(false)
	p.stop.SetVisible(false)
	p.hint.SetVisible(false)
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
	// Reveal the outcome and what to do next under the steps: Restore only
	// once something was written to the iPod; before that it is as it was,
	// and the same flow can simply run again.
	title, text, class := "Done", "You can disconnect the iPod once it shows its menu.", "success"
	written := flow.Written(err)
	tryAgain := func() {
		again := button("Try again", "pill", "suggested-action")
		again.ConnectClicked(p.again)
		p.actions.Append(again)
	}
	if err == nil && p.end.text != "" {
		text = p.end.text
	}
	if err == nil && p.end.title != "" {
		title = p.end.title
	}
	if err == nil && p.end.action != "" {
		next := button(p.end.action, "pill", "destructive-action")
		next.ConnectClicked(func() {
			p.w.nav.Pop()
			p.end.next()
		})
		p.actions.Append(next)
	}
	switch {
	case aborted:
		p.log(err.Error())
		state := strings.TrimPrefix(err.Error(), flow.ErrAborted.Error()+": ")
		title, text, class = "Stopped", upperFirst(state)+".", "warning"
		if !written {
			tryAgain()
		}
	case err != nil:
		p.log("error: " + err.Error())
		title, text, class = "Failed", err.Error()+"\n\n"+flow.OutcomeNote(err), "error"
		if written {
			restore := button("Restore Apple's firmware…", "pill", "suggested-action")
			restore.ConnectClicked(func() { p.w.confirmRestore() })
			p.actions.Append(restore)
		} else {
			tryAgain()
		}
	}
	p.heading.SetText(title)
	p.outcome.SetText(text)
	p.outcome.AddCSSClass(class)
	p.outcome.SetVisible(true)
	start := button("Back to start", "pill")
	if err == nil && p.end.action == "" {
		start.AddCSSClass("suggested-action")
	}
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
