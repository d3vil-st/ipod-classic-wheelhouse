// SPDX-License-Identifier: GPL-3.0-or-later

//go:build gtk

package gtk

import (
	"slices"
	"strings"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/bundle"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/flow"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/gui/gtk/ui"
)

// featureChooser lets the user combine the features of firmware fw, in the
// groups and with the short texts all front ends have (bundle.OfferGroups):
// a menu for Bluetooth, a switch for each other feature, and the rarely
// needed choices under Advanced. Every valid combination installs. It starts
// on what the iPod runs, else on the default (Manifest.DefaultFor).
//
// info is the iPod read in disk mode (nil in DFU): then an update, which
// keeps the iPod's bootloader patch and skips DFU, is offered too, and
// chosen up front for an iPod that runs custom firmware. The button to go on
// goes into foot, the bar under the page.
func (w *window) featureChooser(fw string, info *device.DeviceInfo, foot *ui.Box) ui.Widgetter {
	m := bundle.Features()
	box := ui.NewBox(ui.OrientationVertical, 24)
	for c := foot.FirstChild(); c != nil; c = foot.FirstChild() {
		foot.Remove(c)
	}
	features := bundle.InstallFeatures(fw)
	offered := bundle.InstallVariants(fw) // the demo module, where this build has it
	if len(features) == 0 || len(bundle.EmbeddedProfiles(fw)) == 0 {
		box.Append(label("This build of WheelHouse has nothing to install on firmware " + fw + "."))
		return box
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

	next := button("Install…", "pill", "suggested-action")
	next.SetMarginTop(10)
	next.SetMarginBottom(14)
	note := label("", "dim-label")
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
	refresh := func() {
		names, variants := selection()
		err := bundle.CheckInstall(fw, names, variants)
		text := ""
		switch {
		case err != nil:
			text = err.Error()
		case !bundle.Embedded(fw, bundle.Name(names, variants)):
			err = bundle.ErrNoEmbeddedRecipe
			text = "This build of WheelHouse has no recipe for this combination."
		case len(names) == 0:
			text = "Nothing chosen: only to check that the iPod starts custom firmware."
		}
		note.SetText(text)
		note.SetVisible(text != "")
		next.SetSensitive(err == nil)
	}
	toggle := func(o bundle.Offer, on bool, set func(bool)) *ui.SwitchRow {
		row := ui.NewSwitchRow()
		row.SetUseMarkup(false)
		row.SetTitle(o.Title)
		row.SetSubtitle(o.Line)
		row.SetActive(on)
		row.NotifyProperty("active", func() {
			set(row.Active())
			refresh()
		})
		return row
	}
	feature := func(o bundle.Offer) *ui.SwitchRow {
		return toggle(o, chosen[o.Name], func(on bool) { chosen[o.Name] = on })
	}

	advanced := ui.NewExpanderRow()
	advanced.SetTitle("Advanced")
	advanced.SetSubtitle("Update only, accessories, demo Bluetooth module")
	// Update or full install. Chosen up front only on the iPod's own word
	// (it runs custom firmware, which only the patched bootloader starts):
	// this installation's record alone may be stale (a restore by another
	// tool, or by another installation of wheelhouse, leaves it behind).
	update, running := false, false
	if info != nil && fw != device.VideoFirmware { // the 5.5G has no bootloader patch to keep
		b, known := flow.KnownBootloader(*info)
		running = known && b.How == "running"
		update = running
		line := "Only if it already has the patched bootloader; else it won't start"
		switch {
		case running:
			line = "It has the patched bootloader: only the firmware is written"
		case known:
			line = flow.BootloaderNote(b)
		}
		advanced.AddRow(toggle(bundle.Offer{Title: "Update only", Line: line}, update, func(on bool) { update = on }))
		if running {
			next.SetLabel("Update…")
		}
	}

	for _, g := range bundle.OfferGroups(fw) {
		if g.Advanced {
			for _, o := range g.Features {
				advanced.AddRow(feature(o))
			}
			continue
		}
		group := ui.NewPreferencesGroup()
		if !g.Choice {
			group.SetTitle(g.Title)
			for _, o := range g.Features {
				group.Add(feature(o))
			}
			box.Append(group)
			continue
		}
		items, at := []string{"Off"}, 0
		for i, o := range g.Features {
			items = append(items, o.Title)
			if chosen[o.Name] {
				at = i + 1
			}
		}
		row := ui.NewComboRow(items)
		row.SetUseMarkup(false)
		row.SetTitle(g.Title)
		row.SetSubtitle(g.Line)
		row.SetSelected(at)
		row.NotifyProperty("selected", func() {
			for i, o := range g.Features {
				chosen[o.Name] = row.Selected() == i+1
			}
			refresh()
		})
		group.Add(row)
		box.Append(group)
	}
	if _, ok := offered["demo"]; ok {
		advanced.AddRow(toggle(bundle.DemoOffer, demo, func(on bool) { demo = on }))
	}
	rest := ui.NewPreferencesGroup()
	rest.Add(advanced)
	box.Append(rest)
	box.Append(note)
	foot.Append(next)
	refresh()

	next.ConnectClicked(func() {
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
	})
	return box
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
