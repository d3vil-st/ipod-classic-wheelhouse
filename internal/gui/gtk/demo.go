// SPDX-License-Identifier: GPL-3.0-or-later

//go:build gtk

package gtk

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/flow"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/gui/gtk/ui"
)

// demoBackend simulates an iPod classic 160 GB (2.0.4) and the flows'
// reports, for developing and previewing the GUI. It never opens USB.
// demoStop is the demo flows' stop request (backend.abort).
var demoStop atomic.Bool

// demoAbortable tells the UI whether the demo could stop now.
func demoAbortable(ui flow.UI, ok bool) {
	if a, is := ui.(flow.AbortableUI); is {
		a.Abortable(ok)
	}
}

// demoPause waits like the real flow would, stoppable.
func demoPause(d time.Duration) error {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if demoStop.Load() {
			return flow.WithOutcome(fmt.Errorf("%w: nothing was written to the iPod; it's as it was (demo)",
				flow.ErrAborted), false, "")
		}
	}
	return nil
}

var demoBackend = backend{
	abort:   func() error { demoStop.Store(true); return nil },
	present: func() (bool, bool) { return true, false },
	several: func() string { return "" },
	info: func() (device.DeviceInfo, error) {
		info := demoInfo()
		info.DiskBytes = 160_041_885_696
		return info, nil
	},
	detect: func(ui flow.UI) (device.DeviceInfo, error) {
		time.Sleep(1500 * time.Millisecond)
		info := demoInfo()
		ui.Detected(info)
		return info, nil
	},
	install: func(ui flow.UI, fw, profile, guid string) error {
		demoStop.Store(false)
		demoAbortable(ui, true)
		var stopped error
		pause := func(d time.Duration) {
			if stopped == nil {
				stopped = demoPause(d)
			}
		}
		for i, s := range flow.Steps {
			if stopped != nil {
				return stopped
			}
			demoAbortable(ui, i != 3 && i != 5 && i != 6) // the bootloader patch, flash, restart write
			ui.Step(i+1, len(flow.Steps), s.Name)
			switch i {
			case 0:
				if guid != "" {
					ui.Info("the model was read before the install began (firmware " + fw + ")")
					break
				}
				ui.Instruct("Keep the iPod connected as it is: its model is read first; don't press anything yet.")
				pause(2 * time.Second)
				ui.Info("iPod classic (late 2009), firmware " + fw)
			case 1:
				ui.Instruct("Now hold Menu+Select about 8 seconds, until the screen goes blank.")
				ui.Info("waiting for the iPod in DFU mode…")
				pause(3 * time.Second)
				ui.Info("iPod in DFU mode")
			case 2:
				ui.Info("Preparing Apple's firmware on the iPod: about 5 minutes, only this once.")
				for f := 0.0; f <= 1; f += 0.04 {
					ui.Progress("Decrypting", f)
					pause(120 * time.Millisecond)
				}
				ui.Info("Building the custom firmware… (" + profile + ")")
				pause(time.Second)
				ui.Info("Custom firmware built and checked.")
			case 4:
				ui.Instruct("The iPod restarts into its own firmware; reconnect the cable if it asks.")
				pause(2 * time.Second)
			case 5:
				for f := 0.0; f <= 1; f += 0.05 {
					ui.Progress("Flashing", f)
					pause(150 * time.Millisecond)
				}
			default:
				pause(800 * time.Millisecond)
			}
		}
		return stopped
	},
	update: func(ui flow.UI, fw, profile string, freebooted bool) error {
		demoStop.Store(false)
		demoAbortable(ui, true)
		var stopped error
		pause := func(d time.Duration) {
			if stopped == nil {
				stopped = demoPause(d)
			}
		}
		n := len(flow.UpdateSteps)
		ui.Step(1, n, flow.UpdateSteps[0].Name)
		ui.Info("bootloader patch: installed by wheelhouse (demo)")
		pause(time.Second)
		ui.Step(2, n, flow.UpdateSteps[1].Name+" "+fw)
		ui.Info("firmware loaded from the cache (no DFU needed)")
		pause(time.Second)
		if stopped != nil {
			return stopped
		}
		demoAbortable(ui, false) // flashing and the restart write
		ui.Step(3, n, flow.UpdateSteps[2].Name)
		for f := 0.0; f <= 1; f += 0.05 {
			ui.Progress("Flashing", f)
			pause(150 * time.Millisecond)
		}
		ui.Step(4, n, flow.UpdateSteps[3].Name)
		pause(time.Second)
		ui.Step(5, n, flow.UpdateSteps[4].Name)
		return nil
	},
	partition: func(ui flow.UI) error {
		ui.Step(1, 2, flow.PartitionSteps[0].Name)
		time.Sleep(time.Second)
		ui.Step(2, 2, flow.PartitionSteps[1].Name)
		ui.Info("The music partition matches the disk: FAT32, 160.0 GB of 160.0 GB.")
		if p, ok := ui.(flow.ErasePrompter); ok {
			ok, fs := p.ConfirmErase(flow.EraseRequest{Kind: flow.AskErase, Choices: flow.OfferedFilesystems(),
				Text: "Erasing it anyway means re-creating the partition table and formatting the music " +
					"partition, which ERASES EVERYTHING on it (demo: nothing is written)."})
			if ok {
				for f := 0.0; f <= 1; f += 0.1 {
					ui.Progress("Formatting the music partition", f)
					time.Sleep(100 * time.Millisecond)
				}
				ui.Info("The music partition is formatted to fit the disk: " + fs.String() + ", 160.0 GB, empty.")
				return nil
			}
		}
		ui.Info("The music partition is left as it is.")
		return nil
	},
	restore: func(ui flow.UI) error {
		ui.Step(1, 4, "Wait for the iPod in disk mode")
		time.Sleep(time.Second)
		ui.Step(2, 4, "Get Apple's firmware 2.0.4")
		time.Sleep(time.Second)
		ui.Step(3, 4, "Flash the stock firmware")
		for f := 0.0; f <= 1; f += 0.05 {
			ui.Progress("Flashing", f)
			time.Sleep(150 * time.Millisecond)
		}
		ui.Step(4, 4, "Restart")
		time.Sleep(time.Second)
		return nil
	},
}

// demoVideo: the demo's iPod is one with video (WHEELHOUSE_GUI_DEMO_IPOD=video),
// for its pages: the start page and the choice of features.
func demoVideo() bool { return os.Getenv("WHEELHOUSE_GUI_DEMO_IPOD") == "video" }

// demoVideoBackend is demoBackend with an iPod with video (5.5G, 80 GB)
// connected.
func demoVideoBackend() backend {
	be := demoBackend
	be.present = func() (bool, bool) { return false, false }
	be.video = func() bool { return true }
	be.videoInfo = func() (device.DeviceInfo, error) {
		info := device.ParseSysInfo([]byte(`<key>UpdaterFamilyID</key><integer>25</integer>
<key>FamilyID</key><integer>6</integer>
<key>SerialNumber</key><string>DEMO0000000</string>
<key>FireWireGUID</key><string>000A27000DEM0000</string>
<key>BuildID</key><string>6.3</string>
<key>VisibleBuildID</key><string>1.3</string>
<key>RAM</key><integer>64</integer>
<key>Language</key><string>en-US</string>
<key>VolumeFormat</key><string>FAT32</string>
<key>CorruptDataPartition</key><false/>`))
		info.DiskBytes = 80_026_361_856
		return info, nil
	}
	be.info = be.videoInfo
	be.videoInstall = func(ui flow.UI, profile string, dryRun bool) error { return errors.New("not in the demo") }
	be.videoRestore = func(ui flow.UI, dryRun bool) error { return errors.New("not in the demo") }
	return be
}

// demoInfo is what a 160 GB iPod classic reports (made-up serials).
func demoInfo() device.DeviceInfo {
	return device.ParseSysInfo([]byte(`<key>UpdaterFamilyID</key><integer>35</integer>
<key>FamilyID</key><integer>11</integer>
<key>SerialNumber</key><string>DEMO0000000</string>
<key>FireWireGUID</key><string>000A27000DEM0000</string>
<key>BuildID</key><string>9.0.4</string>
<key>VisibleBuildID</key><string>2.0.4</string>
<key>RAM</key><integer>64</integer>
<key>Language</key><string>en-US</string>
<key>VolumeFormat</key><string>HFSPLUS</string>
<key>CorruptDataPartition</key><false/>`))
}

// autoplay clicks through the install wizard on a timer
// (WHEELHOUSE_GUI_DEMO=auto), so every page can be captured headlessly.
func (w *window) autoplay() {
	at := func(seconds uint, f func()) {
		ui.TimeoutSecondsAdd(seconds, func() bool { f(); return false })
	}
	// Welcome (0s) -> detect + profiles (3s) -> confirm (12s) -> install (16s).
	at(3, func() { w.nav.Push(w.detectPage()) })
	at(12, func() { w.confirmInstall("2.0.4", "full", "everything", demoInfo().FireWireGUID) })
	at(16, w.sayYes)
}

// sayYes answers the open confirmation, for autoplay.
func (w *window) sayYes() {
	w.confirming.ForceClose()
	w.confirmed()
}

// autoplayShots is autoplay for the homepage's screenshots
// (WHEELHOUSE_GUI_DEMO=shots): at each page it saves the window, at twice
// its size, as <WHEELHOUSE_GUI_SHOTS>/<name>-<WHEELHOUSE_GUI_SCHEME>.png
// (scripts/screenshots-linux.py runs it), and quits after the last. The
// Windows and macOS apps save the same pages under the same names.
func (w *window) autoplayShots() {
	at := func(seconds uint, f func()) {
		ui.TimeoutSecondsAdd(seconds, func() bool { f(); return false })
	}
	dir, scheme := os.Getenv("WHEELHOUSE_GUI_SHOTS"), os.Getenv("WHEELHOUSE_GUI_SCHEME")
	if dir == "" {
		dir = "."
	}
	if scheme != "dark" {
		scheme = "light"
	}
	// A page that keeps redrawing (the progress) has no finished frame
	// between a redraw request and the next frame: tries again for a second.
	shotOf := func(win *ui.ApplicationWindow, name string) {
		if win == nil {
			fmt.Println("shot", name+": no window")
			return
		}
		path := filepath.Join(dir, name+"-"+scheme+".png")
		tries := 0
		ui.TimeoutAdd(20, func() bool {
			err := os.MkdirAll(dir, 0o755)
			if err == nil {
				err = win.SavePNG(path, 2)
			}
			if tries++; err != nil && tries < 50 {
				return true
			}
			if err != nil {
				fmt.Println("shot", name+":", err)
			} else {
				fmt.Println("shot", name, path)
			}
			return false
		})
	}
	shot := func(name string) { shotOf(w.win, name) }
	at(2, func() { shot("welcome") })
	at(3, func() { w.nav.Push(w.detectPage()) })
	at(9, func() { shot("choose") })
	if demoVideo() { // its install is another one: these pages and the iPod Screen
		at(10, func() { w.openScreen() })
		at(13, func() { shotOf(w.screen, "screen") })
		at(15, func() { w.win.Application().Quit() })
		return
	}
	at(12, func() { w.confirmInstall("2.0.4", "full", "everything", demoInfo().FireWireGUID) })
	at(14, func() { shot("confirm") })
	at(16, w.sayYes)
	at(28, func() { shot("progress") }) // flashing, about 70%
	at(36, func() { shot("done") })
	at(37, func() { w.openScreen() }) // the iPod Screen, on the demo's pretend iPod
	at(40, func() { shotOf(w.screen, "screen") })
	at(42, func() { w.win.Application().Quit() })
}
