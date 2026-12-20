// SPDX-License-Identifier: GPL-3.0-or-later

//go:build gtk

package gtk

import (
	"slices"
	"strings"
	"time"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/bundle"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/flow"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/gui/gtk/ui"
)

// featureChooser lets the user combine the features of firmware fw
// (bluewheel's manifest): one choice per group (Bluetooth: off, audio, or
// audio with the phone companion), a switch for each other feature, and
// the demo module where Bluetooth is on. Every valid combination is an
// embedded recipe; it starts on the default (Manifest.DefaultFor: the
// "default" preset on the Classic, "full" on 1.3).
//
// info is the iPod read in disk mode (nil in DFU): then an update, which
// keeps the iPod's bootloader patch and skips DFU, is offered too, and
// chosen up front for an iPod that runs custom firmware.
//
// Where this build embeds the plugins' base for fw, the features can go on
// as plugins instead (a preview): one base firmware with a file per
// feature, which Settings › Plugins switches on the iPod. The waveform
// seek bar comes only that way (bundle.PluginOnly), and a feature that is
// no plugin (the resampler lock: Bluetooth's plugins carry it) and the
// demo module are not offered then.
func (w *window) featureChooser(fw string, info *device.DeviceInfo) ui.Widgetter {
	m := bundle.Features()
	box := ui.NewBox(ui.OrientationVertical, 18)
	features := m.Choosable(fw)
	if len(features) == 0 || len(bundle.EmbeddedProfiles(fw)) == 0 {
		box.Append(label("This build of WheelHouse has nothing to install on firmware " + fw + "."))
		return box
	}
	var plugins *bundle.Plugins
	if fw != device.VideoFirmware {
		plugins = bundle.EmbeddedPlugins(fw, bundle.BaseProfile)
	}
	asPlugins := plugins != nil && info != nil && info.BluewheelPlugins
	pluginOnly := func(f string) bool { return slices.Contains(bundle.PluginOnly, f) }
	if plugins != nil {
		for _, name := range bundle.PluginOnly {
			if f, ok := m.Feature(name); ok && slices.Contains(f.Firmwares, fw) {
				features = append(features, f)
			}
		}
	}
	// offered: whether feature f is a choice in the current mode.
	offered := func(f string) bool {
		if !asPlugins {
			return !pluginOnly(f)
		}
		_, ok := plugins.Plugin(f)
		return ok || f == "lba48" // built into base+lba48
	}

	// Update or full install. Chosen up front only on the iPod's own word
	// (it runs custom firmware, which only the patched bootloader starts):
	// this installation's record alone may be stale (a restore by another
	// tool, or by another installation of wheelhouse, leaves it behind).
	update := false
	running := false
	var updateRow *ui.SwitchRow
	if info != nil && fw != device.VideoFirmware { // the 5.5G has no bootloader patch to keep
		b, known := flow.KnownBootloader(*info)
		if !known && w.demo {
			b, known = flow.Bootloader{Patched: true, How: "install", Since: time.Now()}, true
		}
		running = known && b.How == "running"
		group := ui.NewPreferencesGroup()
		group.SetTitle("How")
		updateRow = ui.NewSwitchRow()
		updateRow.SetUseMarkup(false)
		updateRow.SetTitle("Just update the firmware")
		switch {
		case running:
			updateRow.SetSubtitle("This iPod has the patched bootloader (it runs custom firmware, which " +
				"only starts on the patched bootloader). Skips the bootloader install and, with Apple's " +
				"firmware already decrypted on this computer, DFU mode.")
			updateRow.SetActive(true)
			update = true
		case known:
			updateRow.SetSubtitle(flow.BootloaderNote(b))
		default:
			updateRow.SetSubtitle("Only if this iPod already has the patched bootloader (from bluewheel, " +
				"or WheelHouse on another computer). On one that doesn't, custom firmware won't start " +
				"until a full install or a restore.")
		}
		updateRow.NotifyProperty("active", func() { update = updateRow.Active() })
		group.Add(updateRow)
		box.Append(group)
	}

	var refresh func()
	if plugins != nil {
		group := ui.NewPreferencesGroup()
		group.SetTitle("Firmware")
		row := ui.NewSwitchRow()
		row.SetUseMarkup(false)
		row.SetTitle("Features as plugins (preview)")
		row.SetSubtitle("One base firmware, and a file for each feature, which Settings › Plugins on " +
			"the iPod switches on and off. Adds the waveform seek bar. Not yet tried on every iPod: " +
			"for testers.")
		row.SetActive(asPlugins)
		row.NotifyProperty("active", func() {
			asPlugins = row.Active()
			refresh()
		})
		group.Add(row)
		box.Append(group)
	}

	// Start from what the iPod runs (it names its build), else everything.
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

	switches := map[string]*ui.SwitchRow{}

	// Groups: radio rows, "Off" first.
	groupNames := make([]string, 0, len(m.Groups))
	for g := range m.Groups {
		groupNames = append(groupNames, g)
	}
	slices.Sort(groupNames)
	for _, g := range groupNames {
		group := ui.NewPreferencesGroup()
		group.SetTitle(strings.ToUpper(g[:1]) + g[1:])
		var first *ui.CheckButton
		addChoice := func(feature, title, subtitle string) {
			row := newRow(title, subtitle)
			check := ui.NewCheckButton()
			if first == nil {
				first = check
			} else {
				check.SetGroup(first)
			}
			row.AddPrefix(check)
			row.SetActivatableWidget(check)
			on := feature == ""
			for _, f := range m.Groups[g] {
				if chosen[f] {
					on = f == feature
				}
			}
			check.SetActive(on)
			check.ConnectToggled(func() {
				if !check.Active() {
					return
				}
				for _, f := range m.Groups[g] {
					chosen[f] = f == feature
				}
				refresh()
			})
			group.Add(row)
		}
		addChoice("", "Off", "")
		for _, f := range features {
			if inGroup[f.Name] == g {
				addChoice(f.Name, f.Title, f.Description)
			}
		}
		// Variants that need this group (the demo module).
		for v, spec := range m.Variants {
			if !slices.ContainsFunc(spec.NeedsAny, func(f string) bool { return inGroup[f] == g }) {
				continue
			}
			row := ui.NewSwitchRow()
			row.SetUseMarkup(false)
			row.SetTitle(variantTitle(v))
			row.SetSubtitle(spec.Description)
			row.NotifyProperty("active", func() {
				demo = row.Active()
				refresh()
			})
			switches["+"+v] = row
			group.Add(row)
		}
		box.Append(group)
	}

	// Everything else: a switch each.
	others := ui.NewPreferencesGroup()
	others.SetTitle("Features")
	for _, f := range features {
		if inGroup[f.Name] != "" {
			continue
		}
		f := f
		row := ui.NewSwitchRow()
		row.SetUseMarkup(false)
		row.SetTitle(f.Title)
		row.SetSubtitle(f.Description)
		row.SetActive(chosen[f.Name])
		row.NotifyProperty("active", func() {
			if row.Sensitive() {
				chosen[f.Name] = row.Active()
			}
			refresh()
		})
		switches[f.Name] = row
		others.Add(row)
	}
	box.Append(others)

	note := label("", "dim-label")
	box.Append(note)
	next := button("Continue", "pill", "suggested-action")
	box.Append(next)

	excluded := func(f string) bool {
		return slices.ContainsFunc(m.Excludes[f], func(o string) bool { return chosen[o] })
	}
	selection := func() (names []string, variants []string) {
		for _, f := range features {
			if chosen[f.Name] && !excluded(f.Name) && offered(f.Name) {
				names = append(names, f.Name)
			}
		}
		if demo && !asPlugins {
			variants = append(variants, "demo")
		}
		return names, variants
	}

	// profileOf names a selection as the install's profile: a feature set
	// (bundle.Name), or a base install's ("base+bt+clicker").
	profileOf := func(names, variants []string) string {
		if asPlugins {
			return strings.Join(append([]string{bundle.BaseProfile}, names...), "+")
		}
		return bundle.Name(names, variants)
	}

	refresh = func() {
		for name, row := range switches {
			if !strings.HasPrefix(name, "+") {
				row.SetVisible(offered(name))
			}
		}
		// A feature another chosen one excludes is off and explained.
		for f, others := range m.Excludes {
			row, ok := switches[f]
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
				// Shown on, as it is: the other feature carries it. The
				// user's own choice (chosen[f]) comes back with it off.
				row.SetSensitive(false)
				row.SetActive(true)
				row.SetSubtitle("Included with " + byTitle + ". " + desc)
			} else {
				row.SetSensitive(true)
				row.SetActive(chosen[f])
				row.SetSubtitle(desc)
			}
		}
		// Variants show where what they need is chosen.
		for v, spec := range m.Variants {
			row, ok := switches["+"+v]
			if !ok {
				continue
			}
			need := slices.ContainsFunc(spec.NeedsAny, func(f string) bool { return chosen[f] }) && !asPlugins
			row.SetVisible(need)
			if !need && v == "demo" {
				demo = false
			}
		}
		names, variants := selection()
		profile := profileOf(names, variants)
		var err error
		if asPlugins {
			err = bundle.CheckBase(fw, profile)
		} else {
			err = m.Check(fw, names, variants)
		}
		switch {
		case err != nil:
			note.SetText(err.Error())
		case asPlugins && len(names) == 0:
			note.SetText("Nothing chosen: the base firmware and its Plugins menu alone.")
		case !bundle.Embedded(fw, profile):
			err = bundle.ErrNoEmbeddedRecipe
			note.SetText("This build of WheelHouse has no recipe for this combination.")
		case len(names) == 0:
			note.SetText("Nothing chosen: the custom-firmware framework alone, to check the iPod " +
				"starts custom firmware.")
		default:
			note.SetText("")
		}
		note.SetVisible(note.Text() != "")
		next.SetSensitive(err == nil)
	}
	refresh()

	next.ConnectClicked(func() {
		names, variants := selection()
		name, what := profileOf(names, variants), summary(m, names, variants)
		if asPlugins {
			what += ", as plugins"
		}
		if fw == device.VideoFirmware {
			w.nav.Push(w.confirmVideoInstallPage(name, what))
			return
		}
		if update {
			// Not recorded here: the user's switch is their word for it.
			w.nav.Push(w.confirmUpdatePage(fw, name, what, !running))
			return
		}
		guid := "" // the iPod as read here: the install doesn't read it again
		if info != nil {
			guid = info.FireWireGUID
		}
		w.nav.Push(w.confirmInstallPage(fw, name, what, guid))
	})
	return box
}

// summary names a selection for people: "Bluetooth audio, Additional formats".
func summary(m *bundle.Manifest, names, variants []string) string {
	var parts []string
	for _, f := range m.Features {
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
