// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package win32

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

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
	header := p.add(kPaint, "", fBody, cText)
	header.measure = func(hdc uintptr, width int) int {
		return max(w.s(56), w.textHeight(hdc, fTitle, "WheelHouse", width)+
			w.textHeight(hdc, fBody, "Custom firmware", width)+w.s(2))
	}
	header.paint = func(hdc uintptr, r rect) {
		s := w.s
		if w.logo != 0 {
			call(procDrawIconEx, hdc, 0, uintptr((int(r.Bottom)-s(56))/2), w.logo, uintptr(s(56)), uintptr(s(56)), 0, 0, diNormal)
		}
		x := int32(s(56 + 14))
		th := w.textHeight(hdc, fTitle, "WheelHouse", int(r.Right))
		sh := w.textHeight(hdc, fBody, "Custom firmware", int(r.Right))
		y := (r.Bottom - int32(th+sh+s(2))) / 2
		call(procSetBkMode, hdc, transparent)
		call(procSetTextColor, hdc, uintptr(cText.rgb()))
		w.drawText(hdc, fTitle, "WheelHouse", rect{x, y, r.Right, r.Bottom})
		call(procSetTextColor, hdc, uintptr(cDim.rgb()))
		w.drawText(hdc, fBody, device.Tagline, rect{x, y + int32(th+s(2)), r.Right, r.Bottom})
	}
	p.row(8, header)

	// A newer release, if GitHub has one (checked once, quietly).
	newer := p.banner("Update available", "", cAccent)
	newerRow := p.row(14, newer).hide()
	download := p.add(kLink, "Download", fBody, cText)
	downloadRow := p.row(4, download).hide()
	go func() {
		r, ok := update.Check(context.Background(), version.String())
		if !ok {
			return
		}
		w.post(func() {
			newer.setBanner("Update available", "WheelHouse "+r.Version+" is available.", cAccent)
			download.set("Download WheelHouse " + r.Version)
			download.onClick = func() { openURL(r.URL) }
			newerRow.hidden, downloadRow.hidden = false, false
			p.relayout()
		})
	}()

	p.heading(20, "This iPod")
	connection := p.dim(2, "…")
	d := newDetails(p)

	install := p.button("Install custom firmware", true, func() { w.push(w.detectPage()) })
	restore := p.button("Restore stock firmware", false, func() {
		if w.isVideo() {
			w.push(w.confirmVideoRestorePage())
			return
		}
		w.push(w.confirmRestorePage())
	})
	p.row(20, install, restore)

	about := p.label(aboutText(), fCaption, cDim)
	p.row(18, about)
	uninstall := p.add(kLink, "Remove WheelHouse's files from this computer…", fCaption, cText)
	uninstall.onClick = func() {
		if !w.running {
			w.push(w.uninstallPage())
		}
	}
	p.row(4, uninstall)
	partition := p.add(kLink, "Check or format the iPod's music partition…", fCaption, cText)
	partition.onClick = func() {
		if !w.running {
			w.push(w.confirmPartitionPage())
		}
	}
	p.row(4, partition)
	screen := p.add(kLink, "iPod Screen…", fCaption, cText)
	screen.onClick = w.openScreen
	p.row(4, screen)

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
			usbMode := ""
			if !diskMode && !dfu && !video && !w.demo {
				usbMode = device.USBDeviceMode()
			}
			w.post(func() {
				polling = false
				// One iPod at a time: with several, no iPod's details, and
				// no action until only one is left.
				install.enable(several == "")
				restore.enable(several == "")
				switch {
				case several != "":
					connection.set(several)
				case dfu:
					connection.set("connected, in DFU mode")
				case diskMode:
					connection.set("connected")
				case video:
					connection.set("an iPod with video, connected")
				case usbMode == "screen":
					connection.set("connected in Screen Sharing: iPod Screen, below, shows it; to install, " +
						"set Settings › USB Mode › Disk on the iPod and connect it again")
				case usbMode == "audio":
					connection.set("connected as a USB DAC: to install, set Settings › USB Mode › Disk " +
						"on the iPod and connect it again")
				default:
					connection.set("not connected — plug the iPod into this computer")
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
	text := "WheelHouse " + version.String()
	if n == 0 {
		return text + " · no recipes embedded"
	}
	return fmt.Sprintf("%s · %s · bluewheel %s", text, strings.Join(bundle.RecipesSummary(), " · "), recipes)
}

// details shows the iPod in people's words (flow.Summarize, as the other
// front ends): its model and firmware, what wheelhouse can do with it,
// and the rest under More details.
type details struct {
	p                     *page
	title, subtitle       *control
	status, note          *control
	warning               *control // the status, when it is a problem to deal with first
	titleRows, statusRows []*row
	warningRow            *row
	moreLink              *row
	more                  []*row
	values                []*control // More details, in flow.DetailLabels' order
	open                  bool
	visible               bool
}

func newDetails(p *page) *details {
	d := &details{p: p}
	d.title = p.label("", fBody, cText)
	d.subtitle = p.label("", fCaption, cDim)
	d.titleRows = []*row{p.row(6, d.title).hide(), p.row(2, d.subtitle).hide()}
	d.status = p.label("", fBody, cText)
	d.note = p.label("", fCaption, cDim)
	d.statusRows = []*row{p.row(8, d.status).hide(), p.row(2, d.note).hide()}
	d.warning = p.banner("", "", cError)
	d.warningRow = p.row(8, d.warning).hide()
	link := p.add(kLink, "More details", fCaption, cText)
	link.onClick = func() {
		d.open = !d.open
		if d.open {
			link.set("Fewer details")
		} else {
			link.set("More details")
		}
		d.update()
	}
	d.moreLink = p.row(8, link).hide()
	for i, name := range flow.DetailLabels {
		n := p.label(name, fBody, cText)
		var v *control
		if flow.DetailCopyable[i] {
			v = p.add(kField, "", fBody, cDim)
		} else {
			v = p.label("", fBody, cDim)
		}
		d.more = append(d.more, p.row(6, n, v).width(150, 0).indented(16).hide())
		d.values = append(d.values, v)
	}
	return d
}

func (d *details) hide() {
	if !d.visible {
		return
	}
	d.visible = false
	d.update()
}

func (d *details) update() {
	for _, r := range append([]*row{d.moreLink}, d.titleRows...) {
		r.hidden = !d.visible
	}
	if !d.visible {
		d.warningRow.hidden = true
		for _, r := range d.statusRows {
			r.hidden = true
		}
	}
	for _, r := range d.more {
		r.hidden = !d.visible || !d.open
	}
	d.p.relayout()
}

// denied: Windows let wheelhouse see the iPod but not read it.
func (d *details) denied() {
	d.visible = true
	d.title.set("Device details")
	d.subtitle.set("They can't be read: WheelHouse needs administrator rights")
	for _, r := range d.titleRows {
		r.hidden = false
	}
	for _, r := range d.statusRows {
		r.hidden = true
	}
	d.warningRow.hidden, d.moreLink.hidden = true, true
	for _, r := range d.more {
		r.hidden = true
	}
	d.p.relayout()
}

func (d *details) show(info device.DeviceInfo) {
	s := flow.Summarize(info)
	d.visible = true
	d.title.set(s.Title)
	d.subtitle.set(s.Subtitle)
	if s.Warning {
		d.warning.setBanner(s.Status, s.StatusNote, cError)
	} else {
		d.status.set(s.Status)
		d.note.set(s.StatusNote)
	}
	d.warningRow.hidden = !s.Warning
	for _, r := range d.statusRows {
		r.hidden = s.Warning
	}
	for i, v := range s.Details {
		d.values[i].set(v)
	}
	d.update()
}

// --- read the iPod, choose ----------------------------------------------

func (w *window) detectPage() *page {
	p := w.newPage("Install")
	// The heading says what the page is for at each stage: connecting, then
	// choosing (or why it can't).
	heading := p.heading(8, "Connect the iPod")
	hint := p.text(10, "Connect the iPod normally (not in DFU mode). It can stay mounted: WheelHouse "+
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
					heading.set("Choose what to install")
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
				heading.set("Choose what to install")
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
		"1.1.2": "iPod classic, 2007 (80/160 GB); not the 2008 120 GB model",
	}
	p.heading(18, "Firmware")
	var radios []*control
	from := 0
	chosen := ""
	for _, fw := range device.SupportedFirmwares {
		fw := fw
		r := p.add(kRadio, fw+" — "+names[fw], fBody, cText)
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
		p.row(6, r)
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

// featureChooser offers the features of fw, as bluewheel's manifest
// combines them: one choice per group (Bluetooth: off, audio, or audio
// with the phone companion), a switch for each other feature, and the
// demo module where Bluetooth is on and this build has it. Every valid
// combination installs: on the Classic as plugins of one base firmware
// (bundle.UsesPlugins), on 1.3 as an embedded feature set. It starts on
// what the iPod runs, else on everything.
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

	// Chosen up front only on the iPod's own word (it runs custom
	// firmware, which only the patched bootloader starts): this
	// installation's record alone may be stale (a restore by another tool,
	// or by another installation of wheelhouse, leaves it behind).
	update, running := false, false
	if info != nil && fw != device.VideoFirmware { // the 5.5G has no bootloader patch to keep
		b, known := flow.KnownBootloader(*info)
		if !known && w.demo && os.Getenv("WHEELHOUSE_GUI_DEMO") != "shots" { // (the screenshots show a first install)
			b, known = flow.Bootloader{Patched: true, How: "install", Since: time.Now()}, true
		}
		running = known && b.How == "running"
		p.heading(18, "How")
		sw := p.add(kCheck, "Just update the firmware", fBody, cText)
		p.row(8, sw)
		desc := "Only if this iPod already has the patched bootloader (from bluewheel, or WheelHouse on " +
			"another computer). On one that doesn't, custom firmware won't start until a full install " +
			"or a restore."
		switch {
		case running:
			desc = "This iPod has the patched bootloader (it runs custom firmware, which only starts on " +
				"the patched bootloader). Skips the bootloader install and, with Apple's firmware already " +
				"decrypted on this computer, DFU mode."
			sw.check(true)
			update = true
		case known:
			desc = flow.BootloaderNote(b)
		}
		p.row(2, p.label(desc, fCaption, cDim)).indented(caption)
		sw.onClick = func() { update = sw.checked() }
	}

	// Start from what the iPod runs (it names its build), else the default.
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
	inGroup := map[string]string{}
	for g, members := range m.Groups {
		for _, f := range members {
			inGroup[f] = g
		}
	}

	var refresh func()
	type toggle struct {
		check *control
		desc  *control
		rows  []*row
	}
	switches := map[string]*toggle{}

	// Groups: a choice each, "Off" first, and the variants they allow.
	groupNames := make([]string, 0, len(m.Groups))
	for g := range m.Groups {
		groupNames = append(groupNames, g)
	}
	slices.Sort(groupNames)
	for _, g := range groupNames {
		var members []bundle.Feature
		for _, f := range features {
			if inGroup[f.Name] == g {
				members = append(members, f)
			}
		}
		if len(members) == 0 {
			continue
		}
		p.heading(20, strings.ToUpper(g[:1])+g[1:])
		var radios []*control
		addChoice := func(feature, title, desc string) {
			r := p.add(kRadio, title, fBody, cText)
			radios = append(radios, r)
			on := feature == ""
			for _, f := range m.Groups[g] {
				if chosen[f] {
					on = f == feature
				}
			}
			r.check(on)
			r.onClick = func() {
				for _, o := range radios {
					o.check(o == r)
				}
				for _, f := range m.Groups[g] {
					chosen[f] = f == feature
				}
				refresh()
			}
			p.row(8, r)
			if desc != "" {
				p.row(0, p.label(desc, fCaption, cDim)).indented(caption)
			}
		}
		addChoice("", "Off", "")
		for _, f := range members {
			addChoice(f.Name, f.Title, f.Description)
		}
		// Variants that need this group (the demo module).
		for v, spec := range offered {
			if !slices.ContainsFunc(spec.NeedsAny, func(f string) bool { return inGroup[f] == g }) {
				continue
			}
			sw := p.add(kCheck, variantTitle(v), fBody, cText)
			sw.check(demo)
			desc := p.label(spec.Description, fCaption, cDim)
			t := &toggle{check: sw, desc: desc, rows: []*row{p.row(10, sw), p.row(0, desc).indented(caption)}}
			sw.onClick = func() {
				demo = sw.checked()
				refresh()
			}
			switches["+"+v] = t
		}
	}

	// Everything else: a switch each.
	p.heading(20, "Features")
	for _, f := range features {
		if inGroup[f.Name] != "" {
			continue
		}
		f := f
		sw := p.add(kCheck, f.Title, fBody, cText)
		sw.check(chosen[f.Name])
		desc := p.label(f.Description, fCaption, cDim)
		t := &toggle{check: sw, desc: desc, rows: []*row{p.row(8, sw), p.row(0, desc).indented(caption)}}
		sw.onClick = func() {
			chosen[f.Name] = sw.checked()
			refresh()
		}
		switches[f.Name] = t
	}

	note := p.label("", fCaption, cDim)
	p.row(16, note)
	var next *control
	next = p.button("Continue", true, nil)
	p.row(12, next).width(-1)

	excluded := func(f string) bool {
		return slices.ContainsFunc(m.Excludes[f], func(o string) bool { return chosen[o] })
	}
	selection := func() (names []string, variants []string) {
		for _, f := range features {
			if chosen[f.Name] && !excluded(f.Name) {
				names = append(names, f.Name)
			}
		}
		if demo {
			variants = append(variants, "demo")
		}
		return names, variants
	}

	refresh = func() {
		// A feature another chosen one includes shows on, disabled, and
		// says so; off again, it shows the user's own choice.
		for f, others := range m.Excludes {
			t, ok := switches[f]
			if !ok {
				continue
			}
			var by string
			for _, o := range others {
				if chosen[o] {
					by = o
				}
			}
			desc := ""
			if feat, ok := m.Feature(f); ok {
				desc = feat.Description
			}
			if by != "" {
				byTitle := by
				if feat, ok := m.Feature(by); ok {
					byTitle = feat.Title
				}
				t.check.enable(false)
				t.check.check(true)
				t.desc.set("Included with " + byTitle + ". " + desc)
			} else {
				t.check.enable(true)
				t.check.check(chosen[f])
				t.desc.set(desc)
			}
		}
		// Variants show where what they need is chosen.
		for v, spec := range offered {
			t, ok := switches["+"+v]
			if !ok {
				continue
			}
			need := slices.ContainsFunc(spec.NeedsAny, func(f string) bool { return chosen[f] })
			for _, r := range t.rows {
				r.hidden = !need
			}
			if !need && v == "demo" {
				demo = false
				t.check.check(false)
			}
		}
		names, variants := selection()
		err := bundle.CheckInstall(fw, names, variants)
		profile := bundle.Name(names, variants)
		switch {
		case err != nil:
			note.set(err.Error())
		case !bundle.Embedded(fw, profile):
			err = bundle.ErrNoEmbeddedRecipe
			note.set("This build of WheelHouse has no recipe for this combination.")
		case len(names) == 0:
			note.set("Nothing chosen: the custom-firmware framework alone, to check the iPod starts " +
				"custom firmware.")
		default:
			note.set("")
		}
		next.enable(err == nil)
		p.relayout()
	}
	refresh()

	next.onClick = func() {
		names, variants := selection()
		name, what := bundle.Name(names, variants), summary(fw, names, variants)
		if fw == device.VideoFirmware {
			w.push(w.confirmVideoInstallPage(name, what))
			return
		}
		if update {
			// Not recorded here: the user's switch is their word for it.
			w.push(w.confirmUpdatePage(fw, name, what, !running))
			return
		}
		guid := "" // the iPod as read here: the install doesn't read it again
		if info != nil {
			guid = info.FireWireGUID
		}
		w.push(w.confirmInstallPage(fw, name, what, guid))
	}
}

// caption is how far a check box's or radio button's description is
// indented: under its text, past the box.
const caption = 22

// summary names a selection for people: "Bluetooth audio, Additional formats".
func summary(fw string, names, variants []string) string {
	var parts []string
	for _, f := range bundle.InstallFeatures(fw) { // the manifest's order, the opt-in plugins last
		if slices.Contains(names, f.Name) {
			parts = append(parts, f.Title)
		}
	}
	if len(parts) == 0 {
		parts = append(parts, "the custom-firmware framework alone")
	}
	for _, v := range variants {
		parts = append(parts, strings.ToLower(variantTitle(v)))
	}
	return strings.Join(parts, ", ")
}

func variantTitle(v string) string {
	if v == "demo" {
		return "Demo Bluetooth module"
	}
	return v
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

func (w *window) confirmPage(title, heading, body, action string, start func()) *page {
	p := w.newPage(title)
	p.heading(8, heading)
	p.text(12, body)
	p.row(20, p.button(action, true, start)).width(-1)
	return p
}

func (w *window) confirmInstallPage(fw, profile, summary, guid string) *page {
	return w.confirmPage("Install", "Install custom firmware?",
		"With "+summary+".\n\nWheelHouse patches the iPod's bootloader and flashes custom firmware "+fw+
			". Keep the iPod connected until it is done; it will ask you to put it into DFU mode. "+
			"You can go back to Apple's firmware with Restore at any time.",
		"Install", func() {
			w.runFlow("Installing", flow.Steps, func(ui flow.UI) error { return w.be.install(ui, fw, profile, guid) })
		})
}

func (w *window) confirmUpdatePage(fw, profile, summary string, freebooted bool) *page {
	return w.confirmPage("Update", "Update the custom firmware?",
		"With "+summary+".\n\nWheelHouse flashes custom firmware "+fw+" over the one on the iPod, keeping its "+
			"bootloader patch: no bootloader install, and DFU mode only if Apple's firmware isn't "+
			"decrypted on this computer yet. Keep the iPod connected until it is done.",
		"Update", func() {
			w.runFlow("Updating", flow.UpdateSteps, func(ui flow.UI) error {
				return w.be.update(ui, fw, profile, freebooted)
			})
		})
}

// confirmPartitionPage starts the music partition check. It writes nothing
// by itself: every fix it offers is a question of its own.
func (w *window) confirmPartitionPage() *page {
	return w.confirmPage("Music Partition", "Check the music partition?",
		"WheelHouse reads the iPod's music partition and compares it with the disk the iPod's "+
			"firmware shows. On a 2007 iPod with a disk above 128 GB the two can differ: firmware "+
			"with the large-disk fix sees the whole disk, Apple's firmware and custom firmware "+
			"without the fix see 128 GB. If they don't match, WheelHouse offers to fix the "+
			"partition table (nothing is lost) or to format the music partition to fit the disk. "+
			"If they match, it offers to erase and format it anyway. Formatting ERASES the music "+
			"partition. Nothing is written unless you say yes to it. Connect the iPod with its "+
			"firmware running (an iPod classic).",
		"Check", func() { w.runFlow("Checking the music partition", flow.PartitionSteps, w.be.partition) })
}

func (w *window) confirmRestorePage() *page {
	return w.confirmPage("Restore", "Restore Apple's firmware?",
		"WheelHouse downloads Apple's firmware for this iPod, checks it, and flashes it. "+
			"Only the firmware is written: the music and other files on the iPod stay, "+
			"unless its firmware partition is too small for Apple's firmware (a new or wiped "+
			"disk). Then the partition has to be re-created, which erases the music partition: "+
			"WheelHouse asks first if there are files to lose, and formats it afterwards. "+
			"Connect the iPod normally; one that only shows a blank screen (DFU mode) can be "+
			"connected as it is, and is restored from DFU through Apple's recovery mode, as "+
			"iTunes does (through Apple's driver, which iTunes installs). "+
			"Keep it connected until it is done.",
		"Restore", func() { w.runFlow("Restoring", nil, w.be.restore) })
}

// isVideo: is the iPod connected an iPod with video?
func (w *window) isVideo() bool { return w.be.video != nil && w.be.video() }

// The iPod with video: a check first (the flow's dry run: Apple's firmware,
// the build, the plan against the iPod's firmware partition, nothing
// written), then the write from its outcome.

const videoNote = "Your music stays: WheelHouse backs up the iPod's firmware partition, writes " +
	"only the firmware and reads every sector back, then ejects the iPod so it restarts."

func videoSteps(n int) []flow.Step {
	var steps []flow.Step
	for _, s := range flow.VideoInstallSteps[:n] {
		steps = append(steps, flow.Step{Name: s})
	}
	return steps
}

func (w *window) confirmVideoInstallPage(profile, summary string) *page {
	return w.confirmPage("Install", "Install custom firmware?",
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

func (w *window) confirmVideoRestorePage() *page {
	steps := []flow.Step{{Name: "Find the iPod with video"}, {Name: "Get Apple's firmware " + device.VideoFirmware},
		{Name: "Check what to write"}, {Name: "Back up and write"}}
	return w.confirmPage("Restore", "Restore Apple's firmware?",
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
// flow.AbortableUI) from the flow's goroutine.
type progress struct {
	w        *window
	p        *page
	again    func() // runs the same flow again (Try again)
	instruct *control
	marks    []*control
	titles   []*control
	notes    []*row
	current  int
	stepsEnd int // the rows before the bar: new steps go here
	bar      *control
	barRow   *row
	barText  *control
	stop     *control
	stopNote *control
	stopRow  *row
	outcome  *control
	outRow   *row
	actions  *row
	log      *control
	end      flowEnd
}

func (w *window) runFlow(title string, steps []flow.Step, run func(flow.UI) error) {
	w.runFlowEnd(title, steps, run, flowEnd{})
}

func (w *window) runFlowEnd(title string, steps []flow.Step, run func(flow.UI) error, end flowEnd) {
	p := w.newPage(title)
	pr := &progress{w: w, p: p, current: -1, end: end}
	pr.again = func() {
		w.pop()
		w.runFlowEnd(title, steps, run, end)
	}
	pr.instruct = p.banner("Do this now", "", cAccent)
	p.row(8, pr.instruct).hide()
	for i, s := range steps {
		pr.addStep(i, s.Name)
	}
	pr.stepsEnd = len(p.rows)
	pr.bar = p.add(kProgress, "", fBody, cText)
	pr.barRow = p.row(16, pr.bar).hide()
	pr.barText = p.label("", fCaption, cDim)
	p.row(4, pr.barText)
	pr.outcome = p.banner("", "", cSuccess)
	pr.outRow = p.row(16, pr.outcome).hide()
	pr.actions = p.row(12).hide()
	pr.stop = p.button("Stop", false, func() {
		pr.stop.enable(false)
		if err := w.be.abort(); err != nil {
			pr.stop.enable(true)
			pr.stopNote.set("Writing to the iPod: it can't stop now")
		}
	})
	pr.stop.enable(false) // the flow says when (Abortable)
	pr.stopNote = p.label("", fCaption, cDim)
	pr.stopRow = p.row(16, pr.stop, pr.stopNote).width(-1, 0)
	details := p.add(kLink, "Details", fCaption, cText)
	p.row(16, details)
	pr.log = p.add(kLog, "", fMono, cText)
	logRow := p.row(6, pr.log).hide()
	details.onClick = func() {
		logRow.hidden = !logRow.hidden
		p.relayout()
	}

	w.running = true
	w.push(p)
	go func() {
		err := run(pr)
		w.post(func() { pr.finish(err) })
	}()
}

// addStep adds step i's row (a mark, the title, and a note under it).
func (pr *progress) addStep(i int, title string) {
	p := pr.p
	mark := p.label("○", fSymbol, cDim)
	t := p.label(title, fBody, cText)
	note := p.label("", fCaption, cDim)
	r := &row{ctls: []*control{mark, t}, widths: []int{22, 0}, gap: 8}
	nr := &row{ctls: []*control{note}, indent: 34, hidden: true}
	if pr.stepsEnd > 0 && pr.stepsEnd <= len(p.rows) { // a step the list didn't name: before the bar
		p.rows = slices.Insert(p.rows, pr.stepsEnd, r, nr)
		pr.stepsEnd += 2
	} else {
		p.rows = append(p.rows, r, nr)
	}
	for len(pr.marks) <= i {
		pr.marks, pr.titles, pr.notes = append(pr.marks, nil), append(pr.titles, nil), append(pr.notes, nil)
	}
	pr.marks[i], pr.titles[i], pr.notes[i] = mark, t, nr
}

func (pr *progress) mark(i int, state string) {
	if i < 0 || i >= len(pr.marks) || pr.marks[i] == nil {
		return
	}
	m := pr.marks[i]
	switch state {
	case "running":
		m.setColor(cAccent)
		m.set("▶")
	case "done":
		m.setColor(cSuccess)
		m.set("✓")
	case "failed":
		m.setColor(cError)
		m.set("✗")
	default:
		m.setColor(cDim)
		m.set("○")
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
		pr.mark(pr.current, "done")
		i := n - 1
		if i < 0 {
			i = len(pr.marks)
		}
		if i >= len(pr.marks) || pr.marks[i] == nil {
			pr.addStep(i, title)
		} else {
			pr.titles[i].set(title)
		}
		pr.current = i
		pr.mark(i, "running")
		pr.instructRow().hidden = true
		pr.barRow.hidden = true
		pr.barText.set("")
		pr.appendLog("== " + title)
		pr.p.relayout()
	})
}

func (pr *progress) instructRow() *row { return pr.p.rows[0] }

// Log implements flow.LogUI: the log only.
func (pr *progress) Log(text string) {
	pr.w.post(func() { pr.appendLog(text) })
}

// Info implements flow.UI.
func (pr *progress) Info(text string) {
	pr.w.post(func() {
		pr.appendLog(text)
		if pr.current >= 0 && pr.current < len(pr.notes) && pr.notes[pr.current] != nil {
			nr := pr.notes[pr.current]
			nr.ctls[0].set(strings.SplitN(text, "\n", 2)[0])
			nr.hidden = false
			pr.p.relayout()
		}
	})
}

// Instruct implements flow.UI.
func (pr *progress) Instruct(text string) {
	pr.w.post(func() {
		pr.appendLog("> " + text)
		pr.instruct.set(text)
		pr.instructRow().hidden = false
		pr.p.relayout()
		pr.p.scrollTo(0)
	})
}

// Progress implements flow.UI.
func (pr *progress) Progress(label string, fraction float64) {
	pr.w.post(func() {
		pr.instructRow().hidden = true
		if pr.barRow.hidden {
			pr.barRow.hidden = false
			pr.p.relayout()
		}
		sendMessage(pr.bar.hwnd, pbmSetPos, uintptr(fraction*1000), 0)
		pr.barText.set(fmt.Sprintf("%s %.1f%%", label, fraction*100))
	})
}

// Abortable implements flow.AbortableUI: Stop is live while nothing is
// being written to the iPod.
func (pr *progress) Abortable(ok bool) {
	pr.w.post(func() {
		pr.stop.enable(ok)
		if ok {
			pr.stopNote.set("Possible while nothing is being written to the iPod")
		} else {
			pr.stopNote.set("Writing to the iPod: it can't stop now")
		}
	})
}

// ConfirmErase implements flow.ErasePrompter: a question over the window,
// whose default is No; the flow waits for it with nothing written. Windows
// has one filesystem to offer (FAT32), so there is nothing to choose.
func (pr *progress) ConfirmErase(req flow.EraseRequest) (bool, diskfmt.FS) {
	answer := make(chan bool, 1)
	pr.w.post(func() {
		pr.appendLog("? " + req.Text)
		title, ask := "Erase the iPod's music?", "Erase the music partition and continue?"
		switch req.Kind {
		case flow.AskFormat: // a blank disk: nothing is lost
			title, ask = "Format the iPod's disk?", "Format it? (No: continue without.)"
		case flow.AskFixTable: // a partition table: nothing is lost
			title, ask = "Fix the iPod's partition table?", "Fix it? (No: leave it as it is.)"
		}
		answer <- messageBoxYesNo(pr.w.hwnd, title, req.Text+"\n\n"+ask)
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
	w.running = false
	w.flows++
	pr.instructRow().hidden = true
	pr.barRow.hidden = true
	pr.barText.set("")
	pr.stopRow.hidden = true
	aborted := errors.Is(err, flow.ErrAborted)
	switch {
	case aborted:
		pr.mark(pr.current, "pending")
	case err != nil:
		pr.mark(pr.current, "failed")
	default:
		pr.mark(pr.current, "done")
	}
	// The outcome and what to do next, under the steps: Restore only once
	// something was written to the iPod; before that it is as it was, and
	// the same flow can simply run again.
	title := "Done"
	written := flow.Written(err)
	again := false
	switch {
	case aborted:
		pr.appendLog(err.Error())
		state := strings.TrimPrefix(err.Error(), flow.ErrAborted.Error()+": ")
		pr.outcome.setBanner("Stopped", upperFirst(state)+".", cWarning)
		title = "Stopped"
		again = !written
	case err != nil:
		pr.appendLog("error: " + err.Error())
		pr.outcome.setBanner("Failed", err.Error()+"\n\n"+flow.OutcomeNote(err), cError)
		title = "Failed"
		if written {
			restore := p.button("Restore stock firmware", true, func() { w.push(w.confirmRestorePage()) })
			pr.actions.ctls = append(pr.actions.ctls, restore)
		} else {
			again = true
		}
	case pr.end.action != "":
		title = pr.end.title
		pr.outcome.setBanner(pr.end.title, pr.end.text, cSuccess)
		next := p.button(pr.end.action, true, func() {
			w.pop()
			pr.end.next()
		})
		pr.actions.ctls = append(pr.actions.ctls, next)
	default:
		pr.outcome.setBanner("Done", "You can disconnect the iPod once it shows its menu.", cSuccess)
	}
	if again {
		pr.actions.ctls = append(pr.actions.ctls, p.button("Try again", true, pr.again))
	}
	start := p.button("Back to start", err == nil || (aborted && !again), func() { w.popToRoot() })
	pr.actions.ctls = append(pr.actions.ctls, start)
	pr.outRow.hidden = false
	pr.actions.hidden = false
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
	p := w.newPage("Uninstall")
	p.heading(8, "Remove WheelHouse's files")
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
	var remove *control
	remove = p.button("Remove", true, func() {
		remove.enable(false)
		go func() {
			var err error
			if !w.demo {
				err = platform.RemoveLeftovers(items)
			}
			w.post(func() {
				if err != nil {
					remove.enable(true)
					messageBox(w.hwnd, "Couldn't remove everything", err.Error(), mbIconError)
					return
				}
				done := w.newPage("Removed")
				done.heading(8, "WheelHouse's files are gone")
				text := "Delete " + self + " when you no longer need it: nothing else of WheelHouse is left."
				if w.demo {
					text = "Demo mode: nothing was removed."
				}
				done.text(12, text)
				done.row(20, done.button("Quit", true, func() { call(procDestroyWindow, w.hwnd) })).width(-1)
				w.push(done)
			})
		}()
	})
	p.row(18, remove).width(-1)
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
