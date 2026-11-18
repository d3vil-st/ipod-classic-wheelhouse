// SPDX-License-Identifier: GPL-3.0-or-later

//go:build gtk

package gtk

import (
	"fmt"
	"os"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/gui/gtk/ui"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/platform"
)

// uninstallPage lists what wheelhouse put on this computer and removes it
// (platform.Leftovers; the program itself, if it is a standalone binary).
// For a Flatpak or snap it shows the command that removes the package.
func (w *window) uninstallPage() *ui.NavigationPage {
	box := vbox(18)
	box.Append(label("Uninstall WheelHouse", "title-2"))

	if pkg := platform.PackageRemoval(); pkg != "" {
		box.Append(label(fmt.Sprintf("WheelHouse is installed as a %s. Removing it also removes "+
			"its cache. Run this in a terminal:", platform.PackageName())))
		box.Append(codeCard(pkg))
		copyBtn := button("Copy commands", "pill")
		copyBtn.ConnectClicked(func() {
			w.win.Clipboard().SetText(pkg)
			w.toast("Copied")
		})
		box.Append(copyBtn)
		return w.page("Uninstall", box)
	}

	items := platform.Leftovers()
	program, programOK := platform.Program()
	group := ui.NewPreferencesGroup()
	group.SetTitle("This removes")
	for _, it := range items {
		sub := it.Path
		if it.Bytes >= 1<<20 {
			sub += fmt.Sprintf(" — %.0f MB", float64(it.Bytes)/(1<<20))
		}
		if it.Root {
			sub += " — asks for the administrator password"
		}
		row := newRow(it.What, sub)
		row.SetSubtitleSelectable(true)
		group.Add(row)
	}
	deleteProgram := ui.NewSwitch()
	if programOK {
		row := newRow("The program itself", program)
		row.SetSubtitleSelectable(true)
		deleteProgram.SetActive(true)
		deleteProgram.SetVAlign(ui.AlignCenter)
		row.AddSuffix(deleteProgram)
		row.SetActivatableWidget(deleteProgram)
		group.Add(row)
	}
	if len(items) == 0 && !programOK {
		box.Append(label("WheelHouse left nothing on this computer."))
		return w.page("Uninstall", box)
	}
	box.Append(group)
	box.Append(label("Your iPod is not touched: to put Apple's firmware back, use Restore first.", "dim-label"))

	remove := button("Uninstall", "pill", "destructive-action")
	box.Append(remove)
	remove.ConnectClicked(func() {
		remove.SetSensitive(false)
		withProgram := programOK && deleteProgram.Active()
		go func() {
			var err error
			if !w.demo {
				if w.be.session != nil {
					w.be.session.close() // the helper writes to the cache
				}
				err = platform.RemoveLeftovers(items)
				if err == nil && withProgram {
					err = os.Remove(program)
				}
			}
			ui.IdleAdd(func() {
				if err != nil {
					remove.SetSensitive(true)
					w.alert("Couldn't remove everything", err.Error())
					return
				}
				w.nav.Push(w.uninstalledPage(withProgram))
			})
		}()
	})
	return w.page("Uninstall", box)
}

func (w *window) uninstalledPage(programGone bool) *ui.NavigationPage {
	status := ui.NewStatusPage()
	status.SetIconName("object-select-symbolic")
	status.SetTitle("WheelHouse is uninstalled")
	desc := "Its files are gone from this computer."
	if !programGone {
		desc += " The program is still there: delete it when you no longer need it."
	}
	if w.demo {
		desc = "Demo mode: nothing was removed."
	}
	status.SetDescription(esc(desc))
	quit := button("Quit", "pill", "suggested-action")
	quit.ConnectClicked(func() { w.win.Application().Quit() })
	status.SetChild(quit)
	p := ui.NewNavigationPage(w.chrome(status), "Uninstalled")
	p.SetCanPop(false)
	return p
}

// codeCard shows commands to copy.
func codeCard(text string) *ui.Label {
	code := ui.NewLabel(text)
	code.SetSelectable(true)
	code.SetXAlign(0)
	code.SetWrap(true)
	code.SetWrapMode(ui.WrapChar)
	code.AddCSSClass("monospace")
	code.AddCSSClass("card")
	code.SetMarginTop(6)
	return code
}
