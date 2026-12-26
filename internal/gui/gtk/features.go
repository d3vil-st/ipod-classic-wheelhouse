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
// the demo module where Bluetooth is on and this build has it. Every
// valid combination installs: on the Classic as plugins of one base
// firmware (bundle.UsesPlugins), on 1.3 as an embedded feature set. It
// starts on the default (Manifest.DefaultFor: the "default" preset on the
// Classic, "full" on 1.3).
//
// info is the iPod read in disk mode (nil in DFU): then an update, which
// keeps the iPod's bootloader patch and skips DFU, is offered too, and
// chosen up front for an iPod that runs custom firmware.
func (w *window) featureChooser(fw string, info *device.DeviceInfo) ui.Widgetter {
	m := bundle.Features()
	box := ui.NewBox(ui.OrientationVertical, 18)
	features := bundle.InstallFeatures(fw)
	offered := bundle.InstallVariants(fw) // the demo module, where this build has it
	if len(features) == 0 || len(bundle.EmbeddedProfiles(fw)) == 0 {
		box.Append(label("This build of WheelHouse has nothing to install on firmware " + fw + "."))
		return box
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
		if !known && w.demo && !w.shots { // (the screenshots show a first install)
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
		for v, spec := range offered {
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
		for v, spec := range offered {
			row, ok := switches["+"+v]
			if !ok {
				continue
			}
			need := slices.ContainsFunc(spec.NeedsAny, func(f string) bool { return chosen[f] })
			row.SetVisible(need)
			if !need && v == "demo" {
				demo = false
			}
		}
		names, variants := selection()
		err := bundle.CheckInstall(fw, names, variants)
		profile := bundle.Name(names, variants)
		switch {
		case err != nil:
			note.SetText(err.Error())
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
		name, what := bundle.Name(names, variants), summary(fw, names, variants)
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
