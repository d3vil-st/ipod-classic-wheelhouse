// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package win32

import (
	"fmt"
	"sync/atomic"
	"time"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/flow"
)

// backend is what the GUI drives: the flows themselves, in this process
// (the GUI runs as administrator: its manifest asks for it), or the demo.
type backend struct {
	present func() (diskMode, dfu bool)
	// several is the refusal while more than one iPod is connected
	// (flow.Attached), "" otherwise.
	several func() string
	info    func() (device.DeviceInfo, error) // SysInfo, without disturbing the iPod
	detect  func(flow.UI) (device.DeviceInfo, error)
	// install: guid is the FireWire GUID of the iPod read on the start
	// page (flow.Options.IPodGUID), "" when its model wasn't read.
	install func(ui flow.UI, fw, profile, guid string) error
	update  func(ui flow.UI, fw, profile string, freebooted bool) error
	restore func(flow.UI) error
	// partition: the music partition check on its own (flow.CheckPartition)
	partition func(flow.UI) error
	// abort asks the running flow to stop where it writes nothing
	// (flow.Abort); flow.ErrWriting while it writes.
	abort func() error
	// The iPod with video (5.5G, firmware 1.3), nil where not offered:
	// video says one is attached; videoInfo reads its SysInfo; videoInstall
	// and videoRestore run its flows (dryRun: check and plan, write
	// nothing). Its drive is read and written directly (the app runs
	// elevated).
	video        func() bool
	videoInfo    func() (device.DeviceInfo, error)
	videoInstall func(ui flow.UI, profile string, dryRun bool) error
	videoRestore func(ui flow.UI, dryRun bool) error
}

func realBackend() backend {
	be := backend{
		present: device.Present,
		several: func() string { _, msg := flow.Attached(); return msg },
		info: func() (device.DeviceInfo, error) {
			info, _, err := flow.ReadIPodInfo()
			return info, err
		},
		// The model is read through the iPod's disk (it stays mounted);
		// else by taking over its USB connection.
		detect: func(ui flow.UI) (device.DeviceInfo, error) {
			ui.Info("Reading the iPod…")
			if info, _, err := flow.ReadIPodInfo(); err == nil {
				ui.Detected(info)
				return info, nil
			}
			ui.Info("Taking over the iPod's USB connection to read the model…")
			return flow.DetectIPod(ui)
		},
		install: func(ui flow.UI, fw, profile, guid string) error {
			return flow.Run(ui, flow.Options{Firmware: fw, Profile: profile, IPodGUID: guid})
		},
		update: func(ui flow.UI, fw, profile string, freebooted bool) error {
			return flow.Update(ui, flow.UpdateOptions{Firmware: fw, Profile: profile, Freebooted: freebooted})
		},
		restore: func(ui flow.UI) error { return flow.Restore(ui, flow.RestoreOptions{}) },
		partition: func(ui flow.UI) error {
			return flow.CheckPartition(ui, flow.PartitionOptions{})
		},
		abort:   flow.Abort,
		video: func() bool {
			disks, err := device.FindVideoDisks()
			return err == nil && len(disks) > 0
		},
		videoInfo: func() (device.DeviceInfo, error) {
			v, err := device.OpenVideoDisk("")
			if err != nil {
				return device.DeviceInfo{}, err
			}
			return v.SysInfo()
		},
		videoInstall: func(ui flow.UI, profile string, dryRun bool) error {
			return flow.Run(ui, flow.Options{Firmware: device.VideoFirmware, Profile: profile, DryRun: dryRun})
		},
		videoRestore: func(ui flow.UI, dryRun bool) error {
			return flow.Restore(ui, flow.RestoreOptions{Firmware: device.VideoFirmware, DryRun: dryRun})
		},
	}
	if !device.VideoSupport { // no iPod with video in this build
		be.video, be.videoInfo, be.videoInstall, be.videoRestore = nil, nil, nil, nil
	}
	return be
}

// demoBackend simulates an iPod classic 160 GB (2.0.4) and the flows'
// reports, for developing and previewing the GUI (WHEELHOUSE_GUI_DEMO=1).
// It never opens USB. As the GTK app's (internal/gui/gtk/demo.go).
var demoStop atomic.Bool

func demoAbortable(ui flow.UI, ok bool) {
	if a, is := ui.(flow.AbortableUI); is {
		a.Abortable(ok)
	}
}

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
			if ok, fs := p.ConfirmErase(flow.EraseRequest{Kind: flow.AskErase, Choices: flow.OfferedFilesystems(),
				Text: "Erasing it anyway means re-creating the partition table and formatting the music " +
					"partition, which ERASES EVERYTHING on it (demo: nothing is written)."}); ok {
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
