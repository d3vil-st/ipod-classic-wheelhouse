// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package win32

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/bundle"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/diskfmt"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/flow"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/platform"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/update"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/version"
)

// The pages, as the GTK app has them (internal/gui/gtk): welcome, read
// the iPod and choose the features, confirm, the flow's progress with its
// outcome under the steps, and uninstall.

const pollTimer = 1

// --- welcome ------------------------------------------------------------

func (w *window) welcomePage() *page {
	p := w.newPage("WheelHouse")
	d := newDetails(p)
	gear := p.add(kGlyph, "Menu", fIcon, cText)
	gear.value = glyphMenu
	gear.onClick = func() {
		switch w.popup(gear, []string{"About WheelHouse", "Remove WheelHouse's files…"}, -1) {
		case 0:
			w.about()
		case 1:
			w.push(w.uninstallPage())
		}
	}
	p.row(8, d.head, gear).width(0, -1)

	// A newer release, if GitHub has one (checked once, quietly).
	newer := p.card(kTool, "", "", "Download", nil)
	newerRow := p.row(16, newer).hide()
	go func() {
		r, ok := update.Check(context.Background(), version.String())
		if !ok {
			return
		}
		w.post(func() {
			newer.set("WheelHouse " + r.Version + " is available")
			newer.onClick = func() { openURL(r.URL) }
			newerRow.hidden = false
			p.relayout()
		})
	}()

	d.warningRow = p.row(16, d.warning).hide()
	const installText = "Install custom firmware…"
	install := p.button(installText, true, func() { w.push(w.detectPage()) })
	installRow := p.row(16, install).width(-1)
	showScreen := p.button("Open the iPod Screen", true, w.openScreen)
	showScreenRow := p.row(16, showScreen).width(-1).hide()

	p.row(26, p.label("Tools", fBold, cText))
	const screenLine, partitionLine = "See and control the iPod on this computer", "Check it, or format it"
	screen := p.card(kTool, "iPod Screen", screenLine, "Open", w.openScreen)
	screenRow := p.row(8, screen)
	partition := p.card(kTool, "Music partition", partitionLine, "Check…", w.confirmPartition)
	p.row(3, partition)
	restore := p.card(kTool, "Apple's firmware", "Put the original firmware back", "Restore…", func() {
		if w.isVideo() {
			w.confirmVideoRestore()
			return
		}
		w.confirmRestore()
	})
	p.row(3, restore)
	d.addRows()

	// SysInfo is read once per connection, off the window's thread,
	// through the system's SCSI layer (the iPod stays mounted).
	var polling, reading, haveInfo bool
	seen := w.flows // the flows ended when the details were read
	refresh := func() {
		if polling || w.running || !w.isTop(p) {
			return
		}
		if seen != w.flows { // a flow ended: what was read may be stale
			seen, haveInfo = w.flows, false
			d.hide()
		}
		polling = true
		go func() {
			diskMode, dfu := w.be.present()
			video := !diskMode && !dfu && w.isVideo()
			several := w.be.several()
			note := flow.ScreenNote(video)
			usbMode := ""
			if !diskMode && !dfu && !video && !w.demo {
				usbMode = device.USBDeviceMode()
			}
			w.post(func() {
				polling = false
				// One iPod at a time: with several, no iPod's details, and
				// no action until only one is left.
				ready := several == "" && (dfu || diskMode || video)
				install.enable(ready)
				restore.enable(ready)
				partition.enable(ready && diskMode)
				partition.setLine(cmp.Or(flow.PartitionNote(video), partitionLine))
				screen.enable(note == "")
				screen.setLine(cmp.Or(note, screenLine))
				sharing := several == "" && usbMode == "screen"
				if showScreenRow.hidden == sharing { // then the one thing to do: not a tool too
					showScreenRow.hidden, installRow.hidden, screenRow.hidden = !sharing, sharing, sharing
					p.relayout()
				}
				const back = "To install, set Settings › USB Mode › Disk on the iPod and connect it again."
				switch {
				case several != "":
					d.say("More than one iPod", several)
				case dfu:
					d.say("iPod in DFU mode", "Its model can't be read there: you choose the firmware.")
				case diskMode && !haveInfo:
					d.say("iPod connected", "")
				case diskMode:
				case video:
					if !haveInfo {
						d.say("iPod with video", "Connected")
					}
				case sharing:
					d.say("iPod in Screen Sharing", back)
				case usbMode == "audio":
					d.say("iPod as a USB sound card", back)
				default:
					d.say("No iPod connected", "Connect it to this computer.")
				}
				if (!diskMode && !video) || dfu || several != "" {
					haveInfo = false
					d.hide()
					return
				}
				if haveInfo || reading {
					return
				}
				reading = true
				at := w.flows
				go func() {
					read := w.be.info
					if video {
						read = w.be.videoInfo
					}
					info, err := read()
					w.post(func() {
						reading = false
						if at != w.flows {
							return // read before a flow changed the iPod: next tick
						}
						switch {
						case err == nil:
							haveInfo = true
							d.show(info)
							install.set(installText)
							if info.BluewheelProfile != "" {
								install.set("Update or change features…")
							}
						case errors.Is(err, os.ErrPermission):
							haveInfo = true
							d.denied()
						}
						// Else: not attached to the system yet (the disk
						// appears a moment after USB): next tick.
					})
				}()
			})
		}()
	}
	refresh()
	w.every(pollTimer, 1000, refresh)
	return p
}

func aboutText() string {
	recipes, n := bundle.RecipesVersion()
	if n == 0 {
		return device.Tagline + ".\n\nThis build embeds no recipes."
	}
	return fmt.Sprintf(device.Tagline+".\n\n%s.\nBuilt with bluewheel %s.", strings.Join(bundle.RecipesSummary(), ".\n"), recipes)
}

// about says which WheelHouse this is.
func (w *window) about() {
	w.ask("WheelHouse "+version.String(), aboutText(),
		choice{text: "Close"},
		choice{text: "Project page", main: true, do: func() { openURL("https://github.com/d3vil-st/ipod-classic-wheelhouse") }})
}

// details shows the iPod in people's words (flow.Summarize, as the other
// front ends): its picture, model, firmware and state at the top (head), a
// problem in a notice, and the rest in a row that opens.
type details struct {
	p                        *page
	head                     *control
	title, sub, status, note string
	warning                  *control
	warningRow               *row
	expander                 *control
	expanderRow              *row
	more                     []*row
	values                   []*control // in flow.DetailLabels' order
	visible                  bool
}

// heading is a painted control: the iPod's picture and texts beside it. text
// gives them, with their fonts and colours.
type headingLine struct {
	text  string
	font  fontRole
	color uint32
	dot   bool // a dot before it, in success's colour
}

func (p *page) ipodHeading(height int, lines func() []headingLine) *control {
	w := p.w
	c := p.add(kPaint, "", fBody, cText)
	gap := 18
	pictureWidth := func() int { return ipodPicture(w.s(height), c.bg()).Rect.Dx() + w.s(gap) }
	texts := func(hdc uintptr, width int) int {
		h := 0
		for _, l := range lines() {
			if l.dot {
				width -= w.s(16)
			}
			h += w.textHeight(hdc, l.font, l.text, width) + w.s(2)
		}
		return h
	}
	c.measure = func(hdc uintptr, width int) int {
		return max(w.s(height), texts(hdc, width-pictureWidth()))
	}
	c.paint = func(hdc uintptr, r rect) {
		img := ipodPicture(w.s(height), c.bg())
		drawImage(hdc, img, 0, (int(r.Bottom)-w.s(height))/2)
		x := img.Rect.Dx() + w.s(gap)
		width := int(r.Right) - x
		y := (int(r.Bottom) - texts(hdc, width)) / 2
		for _, l := range lines() {
			left := x
			h := w.textHeight(hdc, l.font, l.text, width)
			if l.dot {
				g := newGfx(hdc)
				g.circle(float64(x+w.s(4)), float64(y)+float64(w.textHeight(hdc, l.font, "A", width))/2+1, 4*float64(w.dpi)/96, theme.good, 1)
				g.close()
				left += w.s(16)
				h = w.textHeight(hdc, l.font, l.text, width-w.s(16))
			}
			w.put(hdc, l.font, l.color, l.text, rect{int32(left), int32(y), r.Right, r.Bottom}, wrapped)
			y += h + w.s(2)
		}
	}
	return c
}

func newDetails(p *page) *details {
	d := &details{p: p, title: "Looking for the iPod…"}
	d.head = p.ipodHeading(104, func() []headingLine {
		out := []headingLine{{text: d.title, font: fHeading, color: theme.text}}
		if d.sub != "" {
			out = append(out, headingLine{text: d.sub, font: fBody, color: theme.dim})
		}
		if d.status != "" {
			out = append(out, headingLine{text: d.status, font: fBody, color: theme.text, dot: true})
		}
		if d.note != "" {
			out = append(out, headingLine{text: d.note, font: fCaption, color: theme.dim})
		}
		return out
	})
	d.warning = p.banner("", "", cError)
	return d
}

// addRows adds the row that opens and what is under it.
func (d *details) addRows() {
	p := d.p
	d.expander = p.card(kExpander, "About this iPod", "", "", func() {
		d.expander.open = !d.expander.open
		d.update()
	})
	d.expanderRow = p.row(16, d.expander).hide()
	for i, name := range flow.DetailLabels {
		n := p.label(name, fBody, cText)
		var v *control
		if flow.DetailCopyable[i] {
			v = p.add(kField, "", fBody, cDim)
		} else {
			v = p.label("", fBody, cDim)
		}
		d.more = append(d.more, p.row(8, n, v).width(170, 0).indented(17).hide())
		d.values = append(d.values, v)
	}
}

// texts takes over what the head says.
func (d *details) texts(title, sub, status, note string) {
	if d.title == title && d.sub == sub && d.status == status && d.note == note {
		return
	}
	d.title, d.sub, d.status, d.note = title, sub, status, note
	d.head.text = strings.Join([]string{title, sub, status, note}, ". ")
	setText(d.head.hwnd, d.head.text)
	d.head.changed()
}

// say shows a title and a line in place of an iPod's own.
func (d *details) say(title, sub string) {
	d.texts(title, sub, "", "")
	d.warningRow.hidden = true
}

func (d *details) hide() {
	if d.visible {
		d.visible = false
		d.update()
	}
}

func (d *details) update() {
	d.expanderRow.hidden = !d.visible
	for _, r := range d.more {
		r.hidden = !d.visible || !d.expander.open
	}
	call(procInvalidateRect, d.expander.hwnd, 0, 1)
	d.p.relayout()
}

// denied: Windows let wheelhouse see the iPod but not read it.
func (d *details) denied() {
	d.say("iPod connected", "Its details can't be read: WheelHouse needs administrator rights.")
	d.hide()
}

func (d *details) show(info device.DeviceInfo) {
	s := flow.Summarize(info)
	d.visible = true
	if s.Warning {
		d.texts(s.Title, s.Subtitle, "", "")
		d.warning.setBanner(s.Status, s.StatusNote, cError)
	} else {
		d.texts(s.Title, s.Subtitle, s.Status, s.StatusNote)
	}
	d.warningRow.hidden = !s.Warning
	for i, v := range s.Details {
		d.values[i].set(v)
	}
	d.update()
}

// --- read the iPod, choose ----------------------------------------------

func (w *window) detectPage() *page {
	p := w.newPage("Choose features")
	// The heading says what the page is for at each stage: connecting, then
	// choosing (or why it can't).
	heading := p.label("Connect the iPod", fBold, cText)
	headingRow := p.row(8, heading)
	hint := p.text(6, "Connect the iPod normally (not in DFU mode). It can stay mounted: WheelHouse "+
		"never touches your music; it writes only to the iPod's firmware partition.")
	status := p.dim(14, "Looking for the iPod…")
	alive := true
	p.onClose = func() { alive = false }

	go func() {
		if w.isVideo() {
			info, err := w.be.videoInfo()
			w.post(func() {
				if !alive {
					return
				}
				status.set("")
				if err != nil {
					heading.set("Couldn't read the iPod")
					hint.set(upperFirst(err.Error()) + ".")
					again := p.button("Try again", false, func() {
						w.pop()
						w.push(w.detectPage())
					})
					p.row(14, again).width(-1)
				} else {
					headingRow.hidden = true
					hint.set(fmt.Sprintf("%s, firmware %s.", info.Model, device.VideoFirmware))
					w.featureChooser(p, device.VideoFirmware, &info)
				}
				p.relayout()
			})
			return
		}
		if _, dfu := w.be.present(); dfu {
			w.post(func() {
				if !alive {
					return
				}
				status.set("")
				heading.set("Choose the firmware")
				hint.set("The iPod is in DFU mode, where its model can't be read. Choose the firmware it " +
					"runs (WheelHouse checks the model again before flashing anything firmware-specific):")
				w.firmwareChooser(p)
			})
			return
		}
		info, err := w.be.detect(statusUI{w: w, set: func(s string) {
			if alive {
				status.set(s)
			}
		}})
		var fw string
		var perr error
		if err == nil {
			fw, _, perr = flow.ProfilesFor(info)
		}
		w.post(func() {
			if !alive {
				return
			}
			status.set("")
			switch {
			case err != nil:
				heading.set("Couldn't read the iPod")
				hint.set(upperFirst(err.Error()) + ".")
				again := p.button("Try again", false, func() {
					w.pop()
					w.push(w.detectPage())
				})
				p.row(14, again).width(-1)
			case perr != nil:
				heading.set("WheelHouse can't install on this iPod")
				hint.set(info.Model + ": " + perr.Error())
			default:
				headingRow.hidden = true
				hint.set(fmt.Sprintf("%s, firmware %s.", info.Model, fw))
				w.featureChooser(p, fw, &info)
			}
			p.relayout()
		})
	}()
	return p
}

// firmwareChooser asks for the firmware when the model can't be read.
func (w *window) firmwareChooser(p *page) {
	names := map[string]string{
		"2.0.4": "iPod classic, late 2009 (the thin 160 GB model)",
		"2.0.5": "iPod classic, late 2009, a later one that came with 2.0.5",
		"2.0.1": "iPod classic, 2008 (120 GB)",
		"1.1.2": "iPod classic, 2007 (80 or 160 GB)",
	}
	var radios []*control
	from := 0
	chosen := ""
	for _, fw := range device.SupportedFirmwares {
		fw := fw
		r := p.card(kRadio, names[fw], "Firmware "+fw, "", nil)
		radios = append(radios, r)
		r.onClick = func() {
			for _, o := range radios {
				o.check(o == r)
			}
			if chosen == fw {
				return
			}
			chosen = fw
			p.truncate(from)
			w.featureChooser(p, fw, nil)
			p.relayout()
		}
		p.row(3, r)
	}
	from = len(p.rows)
	p.relayout()
}

// truncate removes the rows from n on (a feature chooser for another
// firmware).
func (p *page) truncate(n int) {
	if n >= len(p.rows) {
		return
	}
	for _, r := range p.rows[n:] {
		for _, c := range r.ctls {
			delete(controls, c.id)
			delete(byHwnd, c.hwnd)
			delete(banners, c)
			call(procDestroyWindow, c.hwnd)
			p.ctls = slices.DeleteFunc(p.ctls, func(o *control) bool { return o == c })
		}
	}
	p.rows = p.rows[:n]
}

// featureChooser lets the user combine the features of firmware fw, in the
// groups and with the short texts all front ends have (bundle.OfferGroups):
// a menu for Bluetooth, a switch for each other feature, and the rarely
// needed choices under Advanced. Every valid combination installs. It starts
// on what the iPod runs, else on the default (Manifest.DefaultFor).
//
// info is the iPod read in disk mode (nil in DFU): then an update, which
// keeps the iPod's bootloader patch and skips DFU, is offered too, and
// chosen up front for an iPod that runs custom firmware.
func (w *window) featureChooser(p *page, fw string, info *device.DeviceInfo) {
	m := bundle.Features()
	features := bundle.InstallFeatures(fw)
	offered := bundle.InstallVariants(fw) // the demo module, where this build has it
	if len(features) == 0 || len(bundle.EmbeddedProfiles(fw)) == 0 {
		p.text(18, "This build of WheelHouse has nothing to install on firmware "+fw+".")
		return
	}
	chosen := map[string]bool{}
	demo := false
	if info != nil && info.BluewheelProfile != "" {
		names, variants := m.Split(info.BluewheelProfile)
		for _, f := range names {
			chosen[f] = true
		}
		demo = slices.Contains(variants, "demo")
	} else {
		for _, f := range m.Preset(m.DefaultFor(fw), fw) {
			chosen[f] = true
		}
	}

	// Update or full install. Chosen up front only on the iPod's own word
	// (it runs custom firmware, which only the patched bootloader starts):
	// this installation's record alone may be stale (a restore by another
	// tool, or by another installation of wheelhouse, leaves it behind).
	update, running, canUpdate := false, false, false
	updateLine := "Only if it already has the patched bootloader; else it won't start"
	if info != nil && fw != device.VideoFirmware { // the 5.5G has no bootloader patch to keep
		canUpdate = true
		b, known := flow.KnownBootloader(*info)
		running = known && b.How == "running"
		update = running
		switch {
		case running:
			updateLine = "It has the patched bootloader: only the firmware is written"
		case known:
			updateLine = flow.BootloaderNote(b)
		}
	}

	var refresh func()
	selection := func() (names []string, variants []string) {
		for _, f := range features {
			if chosen[f.Name] && !slices.ContainsFunc(m.Excludes[f.Name], func(o string) bool { return chosen[o] }) {
				names = append(names, f.Name)
			}
		}
		if v, ok := offered["demo"]; ok && demo &&
			slices.ContainsFunc(v.NeedsAny, func(f string) bool { return chosen[f] }) {
			variants = append(variants, "demo")
		}
		return names, variants
	}
	toggle := func(gap int, o bundle.Offer, on bool, set func(bool)) *row {
		var c *control
		c = p.card(kSwitch, o.Title, o.Line, "", func() {
			set(c.checked())
			refresh()
		})
		c.check(on)
		return p.row(gap, c)
	}
	feature := func(gap int, o bundle.Offer) *row {
		return toggle(gap, o, chosen[o.Name], func(on bool) { chosen[o.Name] = on })
	}

	var advanced []*row
	for _, g := range bundle.OfferGroups(fw) {
		switch {
		case g.Advanced: // below, after the others
		case g.Choice:
			items, at := []string{"Off"}, 0
			for i, o := range g.Features {
				items = append(items, o.Title)
				if chosen[o.Name] {
					at = i + 1
				}
			}
			var c *control
			c = p.card(kMenu, g.Title, g.Line, items[at], func() {
				if i := w.popup(c, items, at); i >= 0 {
					at = i
					c.setValue(items[at])
					for i, o := range g.Features {
						chosen[o.Name] = at == i+1
					}
					refresh()
				}
			})
			p.row(12, c)
		default:
			p.row(20, p.label(g.Title, fBold, cText))
			for i, o := range g.Features {
				gap := 3
				if i == 0 {
					gap = 8
				}
				feature(gap, o)
			}
		}
	}
	var more *control
	more = p.card(kExpander, "Advanced", flow.AdvancedLine(fw), "", func() {
		more.open = !more.open
		for _, r := range advanced {
			r.hidden = !more.open
		}
		call(procInvalidateRect, more.hwnd, 0, 1)
		p.relayout()
	})
	p.row(20, more)
	if canUpdate {
		advanced = append(advanced, toggle(3, bundle.Offer{Title: "Update only", Line: updateLine}, update, func(on bool) { update = on }))
	}
	for _, g := range bundle.OfferGroups(fw) {
		if g.Advanced {
			for _, o := range g.Features {
				advanced = append(advanced, feature(3, o))
			}
		}
	}
	if _, ok := offered["demo"]; ok {
		advanced = append(advanced, toggle(3, bundle.DemoOffer, demo, func(on bool) { demo = on }))
	}
	for _, r := range advanced {
		r.hidden = true
	}
	note := p.label("", fCaption, cDim)
	p.row(12, note)

	var next *control
	p.buttons(func(f *page) []*control {
		cancel := f.button("Cancel", false, w.pop)
		text := "Install…"
		if running {
			text = "Update…"
		}
		next = f.button(text, true, nil)
		return []*control{cancel, next}
	})
	refresh = func() {
		names, variants := selection()
		err := bundle.CheckInstall(fw, names, variants)
		switch {
		case err != nil:
			note.set(err.Error())
		case !bundle.Embedded(fw, bundle.Name(names, variants)):
			err = bundle.ErrNoEmbeddedRecipe
			note.set("This build of WheelHouse has no recipe for this combination.")
		case len(names) == 0:
			note.set("Nothing chosen: only to check that the iPod starts custom firmware.")
		default:
			note.set("")
		}
		next.enable(err == nil)
	}
	refresh()

	next.onClick = func() {
		names, variants := selection()
		name, what := bundle.Name(names, variants), summary(fw, names, variants)
		if fw == device.VideoFirmware {
			w.confirmVideoInstall(name, what)
			return
		}
		if update {
			// Not recorded here: the user's switch is their word for it.
			w.confirmUpdate(fw, name, what, !running)
			return
		}
		guid := "" // the iPod as read here: the install doesn't read it again
		if info != nil {
			guid = info.FireWireGUID
		}
		w.confirmInstall(fw, name, what, guid)
	}
}

// summary names a selection for people: "Bluetooth audio, Clicker".
func summary(fw string, names, variants []string) string {
	var parts []string
	for _, g := range bundle.OfferGroups(fw) {
		for _, o := range g.Features {
			if slices.Contains(names, o.Name) {
				parts = append(parts, bundle.OfferTitle(o.Name))
			}
		}
	}
	if len(parts) == 0 {
		parts = append(parts, "no features, only to check that the iPod starts custom firmware")
	}
	for _, v := range variants {
		parts = append(parts, bundle.OfferTitle(v))
	}
	return strings.Join(parts, ", ")
}

// statusUI shows a short helper flow's (model detection's) latest report
// in one line, so a wait (the iPod settling on USB) is explained.
type statusUI struct {
	w   *window
	set func(string)
}

func (u statusUI) show(text string) {
	line := strings.SplitN(text, "\n", 2)[0]
	u.w.post(func() { u.set(line) })
}

func (u statusUI) Step(_, _ int, title string)     { u.show(title) }
func (u statusUI) Info(text string)                { u.show(text) }
func (u statusUI) Instruct(text string)            { u.show(text) }
func (u statusUI) Progress(string, float64)        {}
func (u statusUI) Detected(info device.DeviceInfo) { u.show("Found " + info.Model) }

// --- confirm ------------------------------------------------------------

// confirm asks in a dialog before a flow starts.
func (w *window) confirm(heading, body, action string, start func()) {
	w.ask(heading, body, choice{text: "Cancel"}, choice{text: action, main: true, do: start})
}

func (w *window) confirmInstall(fw, profile, summary, guid string) {
	w.confirm("Install custom firmware?",
		"With "+summary+".\n\nWheelHouse patches the iPod's bootloader and flashes custom firmware "+fw+
			". Keep the iPod connected until it is done; WheelHouse will ask you to hold two of its "+
			"buttons. Your music stays, and you can put Apple's firmware back at any time.",
		"Install", func() {
			w.runFlow("Installing", flow.Stages["install"], func(ui flow.UI) error { return w.be.install(ui, fw, profile, guid) })
		})
}

func (w *window) confirmUpdate(fw, profile, summary string, freebooted bool) {
	w.confirm("Update the custom firmware?",
		"With "+summary+".\n\nWheelHouse flashes custom firmware "+fw+" over the one on the iPod, keeping its "+
			"bootloader patch: no bootloader install, and DFU mode only if Apple's firmware isn't "+
			"decrypted on this computer yet. Keep the iPod connected until it is done.",
		"Update", func() {
			w.runFlow("Updating", flow.Stages["update"], func(ui flow.UI) error {
				return w.be.update(ui, fw, profile, freebooted)
			})
		})
}

// confirmPartition starts the music partition check. It writes nothing
// by itself: every fix it offers is a question of its own.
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
		"Check", func() { w.runFlow("Checking", flow.Stages["partition"], w.be.partition) })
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
			"iTunes does (through Apple's driver, which iTunes installs). "+
			"Keep it connected until it is done.",
		"Restore", func() { w.runFlow("Restoring", flow.Stages["restore"], w.be.restore) })
}

// isVideo: is the iPod connected an iPod with video?
func (w *window) isVideo() bool { return w.be.video != nil && w.be.video() }

// The iPod with video: a check first (the flow's dry run: Apple's firmware,
// the build, the plan against the iPod's firmware partition, nothing
// written), then the write from its outcome.

const videoNote = "Your music stays: WheelHouse backs up the iPod's firmware partition, writes " +
	"only the firmware and reads every sector back, then ejects the iPod so it restarts."

func videoSteps(n int) []string { return flow.VideoInstallSteps[:n] }

func (w *window) confirmVideoInstall(profile, summary string) {
	w.confirm("Install custom firmware?",
		"With "+summary+".\n\nWheelHouse first checks everything and shows what it would write, writing "+
			"nothing: it gets Apple's firmware "+device.VideoFirmware+", builds the custom firmware from it "+
			"and plans the write on the iPod. Then you choose to install.\n\n"+videoNote,
		"Check", func() {
			w.runFlowEnd("Checking", videoSteps(4), func(ui flow.UI) error {
				return w.be.videoInstall(ui, profile, true)
			}, flowEnd{title: "Ready", text: "Ready to install. Details shows what will be written.",
				action: "Install", next: func() {
					w.runFlow("Installing", videoSteps(len(flow.VideoInstallSteps)), func(ui flow.UI) error {
						return w.be.videoInstall(ui, profile, false)
					})
				}})
		})
}

func (w *window) confirmVideoRestore() {
	steps := []string{"Find the iPod with video", "Get Apple's firmware " + device.VideoFirmware,
		"Check what to write", "Back up and write"}
	w.confirm("Restore Apple's firmware?",
		"WheelHouse puts Apple's firmware "+device.VideoFirmware+" back into the iPod's firmware partition. "+
			"It first checks everything and shows what it would write, writing nothing; then you choose "+
			"to restore.\n\n"+videoNote,
		"Check", func() {
			w.runFlowEnd("Checking", steps[:3], func(ui flow.UI) error { return w.be.videoRestore(ui, true) },
				flowEnd{title: "Ready", text: "Ready to restore. Details shows what will be written.",
					action: "Restore", next: func() {
						w.runFlow("Restoring", steps, func(ui flow.UI) error { return w.be.videoRestore(ui, false) })
					}})
		})
}

// flowEnd is what a flow's page shows when it succeeds, other than Done.
type flowEnd struct {
	title  string // the page's title ("" for Done)
	text   string // the outcome ("" for the default)
	action string // a button to go on with, running next
	next   func()
}

// --- progress -----------------------------------------------------------

// progress shows a flow as it runs; it implements flow.UI (and
// flow.AbortableUI) from the flow's goroutine. The list is the flow's stages
// (flow.Stages; the iPod with video's, its steps); the step that runs is the
// heading, and all it says is under Details.
type progress struct {
	w           *window
	p           *page
	again       func() // runs the same flow again (Try again)
	stages      []string
	current     int
	state       string // the current stage's: running, done, failed, stopped
	turn        float64
	step        string // the heading
	note        string // the last thing the flow said
	writing     bool   // it can't be stopped now
	ended       bool
	last        string // then the hint
	head        *control
	list        *control
	instruct    *control
	instructRow *row
	bar         *control // painted: at is its part done
	at          float64
	barRow      *row
	barText     *control
	barTextRow  *row
	stop        *control
	outcome     *control
	outRow      *row
	log         *control
	end         flowEnd
}

const (
	keepConnected = "Keep the iPod connected."
	spinTimer     = 2
)

func (w *window) runFlow(title string, stages []string, run func(flow.UI) error) {
	w.runFlowEnd(title, stages, run, flowEnd{})
}

func (w *window) runFlowEnd(title string, stages []string, run func(flow.UI) error, end flowEnd) {
	p := w.newPage(title)
	pr := &progress{w: w, p: p, stages: stages, current: -1, step: "Starting…", end: end}
	pr.again = func() {
		w.pop()
		w.runFlowEnd(title, stages, run, end)
	}
	pr.head = p.ipodHeading(84, func() []headingLine {
		out := []headingLine{{text: pr.step, font: fHeading, color: theme.text}}
		if hint := pr.hint(); hint != "" {
			out = append(out, headingLine{text: hint, font: fBody, color: theme.dim})
		}
		return out
	})
	p.row(8, pr.head)
	pr.instruct = p.banner("Do this now", "", cAccent)
	pr.instructRow = p.row(16, pr.instruct).hide()
	pr.outcome = p.banner("", "", cSuccess)
	pr.outRow = p.row(16, pr.outcome).hide()
	pr.bar = p.add(kPaint, "", fBody, cText)
	pr.bar.measure = func(uintptr, int) int { return w.s(4) }
	pr.bar.paint = func(hdc uintptr, r rect) {
		width, height := float64(r.Right), float64(r.Bottom)
		g := newGfx(hdc)
		g.round(0, height/4, width, height/2, height/4, theme.track)
		if done := width * pr.at; done >= height {
			g.round(0, 0, done, height, height/2, theme.accent)
		}
		g.close()
	}
	pr.barRow = p.row(20, pr.bar).hide()
	pr.barText = p.label("", fCaption, cDim)
	pr.barTextRow = p.row(6, pr.barText).hide()
	pr.list = p.add(kPaint, "", fBody, cText)
	pr.list.measure = func(uintptr, int) int { return w.s(34) * len(pr.stages) }
	pr.list.paint = pr.paintStages
	p.row(18, pr.list)
	var details *control
	pr.log = p.add(kLog, "", fMono, cText)
	details = p.card(kExpander, "Details", "", "", nil)
	p.row(16, details)
	logRow := p.row(3, pr.log).hide()
	details.onClick = func() {
		details.open = !details.open
		logRow.hidden = !details.open
		call(procInvalidateRect, details.hwnd, 0, 1)
		p.relayout()
	}
	p.buttons(func(f *page) []*control {
		pr.stop = f.button("Stop", false, func() {
			pr.stop.enable(false)
			if err := w.be.abort(); err != nil {
				pr.writing = true
				pr.refreshHead()
			}
		})
		pr.stop.enable(false) // the flow says when (Abortable)
		return []*control{pr.stop}
	})

	w.running = true
	w.push(p)
	w.every(spinTimer, 80, func() {
		if pr.state == "running" {
			pr.turn += 26
			call(procInvalidateRect, pr.list.hwnd, 0, 0)
		}
	})
	go func() {
		err := run(pr)
		w.post(func() { pr.finish(err) })
	}()
}

func (pr *progress) hint() string {
	switch {
	case pr.ended:
		return pr.last
	case pr.writing:
		return keepConnected + " This step can't be stopped."
	case pr.note != "":
		return pr.note
	}
	return keepConnected
}

// refreshHead shows the heading's new texts.
func (pr *progress) refreshHead() {
	pr.head.text = pr.step + ". " + pr.hint()
	setText(pr.head.hwnd, pr.head.text)
	pr.head.changed()
}

// stage says how the current stage stands.
func (pr *progress) stage(i int, state string) {
	pr.current, pr.state = i, state
	said := ""
	if i >= 0 && i < len(pr.stages) {
		said = fmt.Sprintf("%s: %s, %d of %d", pr.stages[i], state, i+1, len(pr.stages))
	}
	setText(pr.list.hwnd, said)
	call(procInvalidateRect, pr.list.hwnd, 0, 0)
}

func (pr *progress) paintStages(hdc uintptr, r rect) {
	w := pr.w
	u := float64(w.dpi) / 96
	for i, name := range pr.stages {
		top := w.s(34) * i
		cx, cy := 10*u, float64(top)+17*u
		state := "pending"
		switch {
		case i < pr.current:
			state = "done"
		case i == pr.current:
			state = pr.state
		}
		g := newGfx(hdc)
		font, ink := fBody, theme.text
		switch state {
		case "done":
			g.circle(cx, cy, 9*u, theme.good, 1)
			g.line(1.7*u, theme.bg, cx-3.8*u, cy+.3*u, cx-1.1*u, cy+2.9*u, cx+4*u, cy-2.8*u)
		case "running":
			font = fBold
			g.arc(cx, cy, 8*u, pr.turn, 270, 2*u, theme.accent, 1)
		case "failed":
			g.circle(cx, cy, 9*u, theme.bad, 1)
			g.line(1.7*u, theme.bg, cx-3*u, cy-3*u, cx+3*u, cy+3*u)
			g.line(1.7*u, theme.bg, cx+3*u, cy-3*u, cx-3*u, cy+3*u)
		default:
			ink = theme.dim
			g.roundLine(cx-9*u, cy-9*u, 18*u, 18*u, 9*u, 1.4*u, theme.outline)
		}
		g.close()
		w.put(hdc, font, ink, name, rect{int32(32 * u), int32(top), r.Right, int32(top + w.s(34))}, oneLine)
	}
}

func (pr *progress) appendLog(text string) {
	diag("| %s", text)
	text = winText(text) + "\r\n"
	n := call(procGetWindowTextLengthW, pr.log.hwnd)
	sendMessage(pr.log.hwnd, emSetSel, n, n)
	sendMessage(pr.log.hwnd, emReplaceSel, 0, ptrString(text))
	sendMessage(pr.log.hwnd, emScrollCaret, 0, 0)
}

// Step implements flow.UI.
func (pr *progress) Step(n, total int, title string) {
	pr.w.post(func() {
		i := slices.Index(pr.stages, flow.StageOf(title))
		if i < 0 {
			i = slices.Index(pr.stages, title)
		}
		pr.stage(max(i, pr.current, 0), "running") // a step of no stage here is the current one's
		pr.step, pr.note = title, ""
		pr.instructRow.hidden = true
		pr.barRow.hidden, pr.barTextRow.hidden = true, true
		pr.appendLog("== " + title)
		pr.refreshHead()
	})
}

// Log implements flow.LogUI: the log only.
func (pr *progress) Log(text string) {
	pr.w.post(func() { pr.appendLog(text) })
}

// Info implements flow.UI.
func (pr *progress) Info(text string) {
	pr.w.post(func() {
		pr.appendLog(text)
		pr.note, _, _ = strings.Cut(text, "\n")
		pr.refreshHead()
	})
}

// Instruct implements flow.UI.
func (pr *progress) Instruct(text string) {
	pr.w.post(func() {
		pr.appendLog("> " + text)
		pr.instruct.setBanner("Do this now", text, cAccent)
		pr.instructRow.hidden = false
		pr.p.relayout()
		pr.p.scrollTo(0)
	})
}

// Progress implements flow.UI.
func (pr *progress) Progress(label string, fraction float64) {
	pr.w.post(func() {
		pr.instructRow.hidden = true
		if pr.barRow.hidden {
			pr.barRow.hidden, pr.barTextRow.hidden = false, false
			pr.p.relayout()
		}
		pr.at = fraction
		call(procInvalidateRect, pr.bar.hwnd, 0, 0)
		pr.barText.set(fmt.Sprintf("%s %.0f%%", label, fraction*100))
	})
}

// Abortable implements flow.AbortableUI: Stop is live while nothing is
// being written to the iPod.
func (pr *progress) Abortable(ok bool) {
	pr.w.post(func() {
		if pr.ended {
			return
		}
		pr.stop.enable(ok)
		pr.writing = !ok
		pr.refreshHead()
	})
}

// ConfirmErase implements flow.ErasePrompter: a dialog whose Escape and
// first button are No; the flow waits for it with nothing written. Windows
// has one filesystem to offer (FAT32), so there is nothing to choose.
func (pr *progress) ConfirmErase(req flow.EraseRequest) (bool, diskfmt.FS) {
	answer := make(chan bool, 1)
	pr.w.post(func() {
		pr.appendLog("? " + req.Text)
		title, no, yes := "Erase the iPod's music?", "Don't erase", "Erase and continue"
		switch req.Kind {
		case flow.AskFormat: // a blank disk: nothing is lost
			title, no, yes = "Format the iPod's disk?", "Don't format", "Format"
		case flow.AskFixTable: // a partition table: nothing is lost
			title, no, yes = "Fix the iPod's partition table?", "Leave it", "Fix it"
		}
		pr.w.ask(title, req.Text, choice{text: no, do: func() { answer <- false }},
			choice{text: yes, main: req.Kind != flow.AskErase, do: func() { answer <- true }})
	})
	if !<-answer || len(req.Choices) == 0 {
		return false, ""
	}
	return true, req.Choices[0]
}

// Detected implements flow.UI.
func (pr *progress) Detected(info device.DeviceInfo) {
	diag("detected %s", info.String())
	pr.Info(flow.DescribeIPod(info))
}

func (pr *progress) finish(err error) {
	w, p := pr.w, pr.p
	diag("flow finished: %v", err)
	w.running, pr.ended = false, true
	w.flows++
	pr.instructRow.hidden = true
	pr.barRow.hidden, pr.barTextRow.hidden = true, true
	aborted := errors.Is(err, flow.ErrAborted)
	written := flow.Written(err)
	// The outcome and what to do next: Restore only once something was
	// written to the iPod; before that it is as it was, and the same flow
	// can simply run again.
	title, state := "Done", "done"
	type action struct {
		text string
		do   func()
	}
	var next *action
	again := func() *action { return &action{"Try again", pr.again} }
	switch {
	case aborted:
		pr.appendLog(err.Error())
		title, state = "Stopped", "stopped"
		pr.outcome.setBanner("Stopped", upperFirst(strings.TrimPrefix(err.Error(), flow.ErrAborted.Error()+": "))+".", cWarning)
		if !written {
			next = again()
		}
	case err != nil:
		pr.appendLog("error: " + err.Error())
		title, state = "Failed", "failed"
		pr.outcome.setBanner("Something went wrong", strings.TrimSpace(upperFirst(err.Error())+"\n\n"+flow.OutcomeNote(err)), cError)
		next = again()
		if written {
			next = &action{"Restore Apple's firmware…", w.confirmRestore}
		}
	case pr.end.action != "":
		title = pr.end.title
		pr.outcome.setBanner(pr.end.title, pr.end.text, cSuccess)
		next = &action{pr.end.action, func() {
			w.pop()
			pr.end.next()
		}}
	default: // the heading says it, no notice too
		pr.last = "You can disconnect the iPod once it shows its menu."
	}
	pr.stage(max(pr.current, 0), state)
	pr.step = title
	pr.refreshHead()
	pr.outRow.hidden = pr.last != ""
	p.buttons(func(f *page) []*control {
		out := []*control{f.button("Back to start", next == nil, w.popToRoot)}
		if next != nil {
			out = append(out, f.button(next.text, true, next.do))
		}
		return out
	})
	w.setTitle(p, title)
	w.updateBar()
	p.relayout()
}

func upperFirst(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	return strings.ToUpper(string(r[0])) + string(r[1:])
}

// --- uninstall ----------------------------------------------------------

func (w *window) uninstallPage() *page {
	p := w.newPage("Remove WheelHouse's files")
	items := platform.Leftovers()
	self := exeName()
	if len(items) == 0 {
		p.text(12, "WheelHouse left nothing on this computer. To remove it entirely, delete "+
			self+" (and WheelHouse's command line, if you have it).")
		return p
	}
	p.text(12, "This removes:")
	for _, it := range items {
		sub := it.Path
		if it.Bytes >= 1<<20 {
			sub += fmt.Sprintf(" — %.0f MB", float64(it.Bytes)/(1<<20))
		}
		p.row(10, p.label(it.What, fBody, cText)).indented(12)
		f := p.add(kField, sub, fCaption, cDim)
		p.row(2, f).indented(12)
	}
	p.dim(14, "Your iPod is not touched: to put Apple's firmware back, use Restore first. "+
		self+" itself is all there is to the program: delete it when you no longer need it.")
	p.buttons(func(f *page) []*control {
		var remove *control
		cancel := f.button("Cancel", false, w.pop)
		remove = f.button("Remove", true, func() {
			remove.enable(false)
			go func() {
				var err error
				if !w.demo {
					err = platform.RemoveLeftovers(items)
				}
				w.post(func() {
					if err != nil {
						remove.enable(true)
						w.ask("Couldn't remove everything", err.Error(), choice{text: "Close", main: true})
						return
					}
					text := "Delete " + self + " when you no longer need it: nothing else of WheelHouse is left."
					if w.demo {
						text = "Demo mode: nothing was removed."
					}
					w.ask("WheelHouse's files are gone", text, choice{text: "Stay", do: w.popToRoot},
						choice{text: "Quit", main: true, do: func() { call(procDestroyWindow, w.hwnd) }})
				})
			}()
		})
		return []*control{cancel, remove}
	})
	return p
}

// exeName is the file name the program runs as (the release names it
// wheelhouse-<version>-windows-x64-app.exe).
func exeName() string {
	if exe, err := os.Executable(); err == nil {
		return filepath.Base(exe)
	}
	return "wheelhouse.exe"
}
