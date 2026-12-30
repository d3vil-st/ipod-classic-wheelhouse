// SPDX-License-Identifier: GPL-3.0-or-later

package flow

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/bundle"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
)

// bootWait is how long the iPod has to restart after the flash and come
// back on USB.
var bootWait = 3 * time.Minute

// stepVerify is the last step of an install or an update: wait for the
// iPod to start the firmware just flashed, and check it runs that build. A
// build with bluewheel's sysinfo names itself in its Bluewheel key: its
// version (a development build's commit included) and features, the
// recipe's; without sysinfo (a development recipe) it can't be told, and
// the user is asked to look.
func stepVerify(st *state) error {
	lr, err := st.recipe.load()
	if err != nil || !namesItself(lr) {
		st.ui.Info("Check that the iPod shows its menu.")
		return nil
	}
	st.dev.Close() // the iPod restarts: that connection is gone
	st.dev = newDevice(st.ui, st.bound)
	st.ui.Info("Waiting for the iPod to start the new firmware…")
	info, err := readRestarted(st.ui, st.bound)
	if errors.Is(err, device.ErrSeveralIPods) || errors.Is(err, device.ErrOtherIPod) {
		return fmt.Errorf("%w; the custom firmware is flashed to %s, but wheelhouse can't check "+
			"that it started (`wheelhouse identify` with only that iPod connected tells)", err, st.bound)
	}
	if err != nil {
		return err
	}
	st.restarted = true
	if err := checkStarted(info, lr, classicRestoreHint); err != nil {
		return err
	}
	st.ui.Info("The iPod runs the new custom firmware.")
	clockAfterRestart(st.ui, st.bound)
	return nil
}

// clockAfterRestart sets the clock of the iPod just checked, now on its new
// firmware and in disk mode (syncClock: never before a flash). Everything
// goes to the log; nothing stops the flow. A variable for the tests.
var clockAfterRestart = func(ui UI, b *device.Binding) {
	d := &device.Device{Log: func(s string) { logOnly(ui, s) }, Bound: b}
	defer d.Close()
	if err := d.WaitDiskMode(); err != nil {
		logOnly(ui, fmt.Sprintf("Couldn't set the iPod's clock (%v).", err))
		return
	}
	syncClock(ui, d)
}

// namesItself reports whether the recipe's build reports what it is once
// it runs: it has bluewheel's sysinfo feature, and a version to report.
func namesItself(lr *bundle.LoadedRecipe) bool {
	return lr != nil && lr.Version != "" &&
		(lr.Plugins != nil || slices.Contains(strings.Split(lr.Profile, "+"), "sysinfo"))
}

// How checkStarted tells the user to get Apple's firmware back.
const (
	classicRestoreHint = "Restore puts Apple's firmware back cleanly; then try again"
	videoRestoreHint   = "`sudo wheelhouse restore --fw 1.3` puts Apple's 1.3 back (if the iPod " +
		"doesn't show its menu: reset it with Menu+Select, then hold Select+Play for disk mode)"
)

// checkStarted compares what the restarted iPod reports (sysinfo's
// Bluewheel key) with the recipe just flashed: the same features and the
// same version, which for a development build carries its commit (and
// -dirty), so a development build is told from the release it follows and
// from another commit's. restore says how to put Apple's firmware back.
func checkStarted(info device.DeviceInfo, lr *bundle.LoadedRecipe, restore string) error {
	switch {
	case info.BootloaderDisk:
		return errors.New("the iPod stopped while it started the custom firmware, and is in its bootloader's " +
			"disk mode. Hold Menu + Select for 8 seconds and connect it again: WheelHouse may then say " +
			"what stopped it. " + restore)
	case info.BluewheelProfile == "":
		return errors.New("the iPod came back on Apple's firmware: the custom firmware didn't " +
			"start. " + restore)
	case lr.Plugins != nil && info.BluewheelPlugins && info.BluewheelVersion == lr.Version &&
		info.BluewheelProfile == lr.InstallName() && info.BluewheelIdle != bundle.Features().IdleName(lr.Off):
		// Every plugin went on the iPod loaded, but those kept switched
		// off (KeepOff): another that isn't, the loader refused (or a start
		// that failed left it out).
		return fmt.Errorf("the custom firmware started without some of its plugins (%s): "+
			"the iPod didn't load them. %s", info.BluewheelIdle, restore)
	case info.BluewheelProfile == lr.InstallName() && info.BluewheelVersion == lr.Version &&
		info.BluewheelPlugins == (lr.Plugins != nil):
		return nil
	}
	return fmt.Errorf("the iPod runs another build (%s, bluewheel %s), not the one just flashed "+
		"(%s, bluewheel %s)", info.BluewheelProfile, orUnknown(info.BluewheelVersion), lr.InstallName(),
		lr.Version)
}

// The calls readRestarted makes, replaceable in tests.
var (
	present      = device.Present
	readIPodInfo = ReadIPodInfo
)

// readRestarted waits for the iPod to leave USB (it restarts) and come
// back in disk mode, then reads its SysInfo: through the system's SCSI
// layer where it can (the iPod stays mounted), else over USB. macOS's copy
// on the volume is written by Finder, not by the running firmware: over
// USB there. What comes back must be the bound iPod (b), alone: more than
// one iPod connected, or another one, is an error.
// sysInfoFromDisk: the restarted iPod's SysInfo is read through the
// system's SCSI layer first, except on macOS, where the copy on the volume
// is Finder's, not what the running firmware reports (over USB there).
// A variable so tests take the same path on every system.
var sysInfoFromDisk = runtime.GOOS != "darwin"

func readRestarted(ui UI, b *device.Binding) (device.DeviceInfo, error) {
	deadline := time.Now().Add(bootWait)
	late := func() error {
		return fmt.Errorf("the iPod didn't come back on USB within %s; if it shows Apple's logo "+
			"for long, or a sad iPod, Restore puts Apple's firmware back", bootWait)
	}
	for gone := time.Now().Add(30 * time.Second); time.Now().Before(gone); {
		if disk, _ := present(); !disk {
			break
		}
		if err := pause(500 * time.Millisecond); err != nil {
			return device.DeviceInfo{}, err
		}
	}
	for {
		if list, ok := listIPods(); ok {
			_, err := b.Check(list, device.KindClassic, device.ModeDisk)
			if err == nil {
				break
			}
			if !errors.Is(err, device.ErrNotAttached) {
				return device.DeviceInfo{}, err
			}
		} else if disk, _ := present(); disk {
			break
		}
		if time.Now().After(deadline) {
			return device.DeviceInfo{}, late()
		}
		if err := pause(time.Second); err != nil {
			return device.DeviceInfo{}, err
		}
	}
	ui.Info("The iPod is back; checking its firmware…")
	if sysInfoFromDisk {
		for time.Now().Before(deadline) {
			info, _, err := readIPodInfo()
			if err == nil {
				return info, b.CheckInfo(info)
			}
			if errors.Is(err, device.ErrSeveralIPods) {
				return device.DeviceInfo{}, err
			}
			if errors.Is(err, os.ErrPermission) {
				break
			}
			if err := pause(2 * time.Second); err != nil { // the disk attaches a moment later
				return device.DeviceInfo{}, err
			}
		}
	}
	d := newDevice(ui, b)
	defer d.Close()
	if err := d.WaitDiskMode(); err != nil {
		return device.DeviceInfo{}, err
	}
	return d.Identify()
}

// pause is a stoppable sleep.
func pause(d time.Duration) error {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		if err := checkAbort(); err != nil {
			return err
		}
	}
	return nil
}

// The 5.5G's restart after `install --fw 1.3`, replaceable in tests. It
// restarts into what was written when it is ejected (or reset, or
// unplugged), leaves USB and comes back as a disk; wheelhouse waits for
// that, as long as the user may take to eject it and it to start.
var (
	videoEjectWait   = 10 * time.Minute
	videoEjectRetry  = 30 * time.Second // powerOffVideo's tries (macOS takes 15 s to mount a large FAT32 disk again)
	videoBootWait    = 5 * time.Minute
	videoPoll        = time.Second
	findVideoDisks   = device.FindVideoDisks
	videoChecksStart = device.VideoChecksStart
	videoDiskSysInfo = func(v device.VideoDisk) (device.DeviceInfo, error) { return v.SysInfo() }
)

// powerOffVideo ejects the iPod with video t, so it restarts into the
// firmware just written. The desktop mounts its music volume again by
// itself once the firmware partition was written and closed, and a mounted
// disk is refused as in use: each try unmounts first, for videoEjectRetry,
// as that mount may come a moment later. An iPod that is gone after a
// failed try was ejected (by the user, or by the try itself).
func powerOffVideo(access device.VideoAccess, t *videoTarget) error {
	for deadline := time.Now().Add(videoEjectRetry); ; {
		var err error
		if access.Unmount != nil {
			err = access.Unmount(t.v.Node)
		}
		if err == nil {
			err = access.PowerOff(t.v.Node)
		}
		if err == nil || videoGone(t) {
			return nil
		}
		if errors.Is(err, device.ErrUDisksDenied) || time.Now().After(deadline) {
			return err // refused by the user: not asked again
		}
		if stop := pause(videoPoll); stop != nil {
			return stop
		}
	}
}

// videoGone: the iPod t is no longer attached as a disk.
func videoGone(t *videoTarget) bool {
	disks, err := findVideoDisks()
	return err == nil && !slices.ContainsFunc(disks, func(d device.VideoDisk) bool {
		return d.Node == t.v.Node && device.SameSerial(d.Serial, t.v.Serial)
	})
}

// ejectVideo ejects the iPod with video where this process can (the GUI,
// through UDisks2; macOS and Windows), so it restarts into the firmware
// just written, called firmware. Where it can't (the command line on
// Linux, or the eject failed: why) it says what the user does instead, and
// returns false.
func ejectVideo(ui UI, t *videoTarget, firmware string) bool {
	access := currentVideoAccess()
	why := ""
	if access.PowerOff != nil {
		ui.Info("Ejecting the iPod: it restarts into " + firmware + "…")
		err := powerOffVideo(access, t)
		if err == nil {
			ui.Instruct("The iPod restarts into " + firmware + "; if it doesn't, hold Menu+Select. " +
				"Keep it connected during its first start.")
			return true
		}
		why = "WheelHouse couldn't eject the iPod (" + err.Error() + "). The firmware is written; the iPod " +
			"only has to restart. Close what uses the iPod's disk, then: "
	}
	ui.Instruct(why + "Eject the iPod now (your file manager's Eject). It restarts into " + firmware +
		"; if it doesn't, hold Menu+Select. Keep it on power for its first start; if you unplug it, " +
		"plug it back in once it shows its menu.")
	return false
}

// verifyVideo is the 5.5G's "Check that it started" (stepVerify's
// counterpart): wait for the iPod to restart and come back on USB, read
// its SysInfoExtended through its own SCSI generic node as identify does
// (bluewheel's sysinfo on 1.3 adds the Bluewheel key: version, features
// and a development build's commit), and check it runs the build just
// written (checkStarted). A recipe without sysinfo can't be told: the user
// is asked to look.
func verifyVideo(ui UI, t *videoTarget, lr *bundle.LoadedRecipe) error {
	ejectVideo(ui, t, "the new firmware")
	if !namesItself(lr) || !videoChecksStart {
		// Nothing to read the build from (a recipe without sysinfo; on
		// macOS SysInfo is the volume's file, which Finder last kept).
		ui.Info("Check that the iPod shows its menu.")
		return nil
	}
	info, err := readRestartedVideo(ui, t.v, t.bound)
	if errors.Is(err, device.ErrSeveralIPods) || errors.Is(err, device.ErrOtherIPod) {
		return fmt.Errorf("%w; the custom firmware is written to %s, but wheelhouse can't check "+
			"that it started (`sudo wheelhouse identify` with only that iPod connected tells)", err, t.bound)
	}
	if err != nil {
		return err
	}
	if err := checkStarted(info, lr, videoRestoreHint); err != nil {
		return err
	}
	ui.Info("The iPod runs the new custom firmware.")
	return nil
}

// readRestartedVideo waits for the 5.5G v (by its USB serial, the FireWire
// GUID: the bound iPod b) to leave USB and come back, then reads its
// SysInfo. Every wait is stoppable. More than one iPod connected meanwhile,
// or another one coming back, is an error.
func readRestartedVideo(ui UI, v device.VideoDisk, b *device.Binding) (device.DeviceInfo, error) {
	find := func() (device.VideoDisk, bool) {
		disks, _ := findVideoDisks()
		for _, d := range disks {
			if v.Serial == "" || device.SameSerial(d.Serial, v.Serial) {
				return d, true
			}
		}
		return device.VideoDisk{}, false
	}
	// here: is the bound 5.5G on the bus (USB; its disk follows)?
	here := func() (bool, error) {
		list, ok := listIPods()
		if !ok {
			_, there := find()
			return there, nil
		}
		_, err := b.Check(list, device.KindVideo, device.ModeDisk)
		if errors.Is(err, device.ErrNotAttached) {
			return false, nil
		}
		return err == nil, err
	}
	for deadline := time.Now().Add(videoEjectWait); ; {
		there, err := here()
		if err != nil {
			return device.DeviceInfo{}, err
		}
		if !there {
			break
		}
		if time.Now().After(deadline) {
			return device.DeviceInfo{}, fmt.Errorf("the iPod wasn't ejected within %s. The custom "+
				"firmware is written: eject the iPod, and `sudo wheelhouse identify` then tells "+
				"which firmware it runs", videoEjectWait)
		}
		if err := pause(videoPoll / 2); err != nil {
			return device.DeviceInfo{}, err
		}
	}
	ui.Info("Waiting for the iPod to start the new firmware…")
	deadline := time.Now().Add(videoBootWait)
	var d device.VideoDisk
	for {
		there, err := here()
		if err != nil {
			return device.DeviceInfo{}, err
		}
		if there {
			var found bool
			if d, found = find(); found {
				break
			}
		}
		if time.Now().After(deadline) {
			return device.DeviceInfo{}, fmt.Errorf("the iPod didn't come back on USB within %s "+
				"(plug it back in if you unplugged it; `sudo wheelhouse identify` then tells which "+
				"firmware it runs). If it shows Apple's logo for long, or a sad iPod: %s",
				videoBootWait, videoRestoreHint)
		}
		if err := pause(videoPoll); err != nil {
			return device.DeviceInfo{}, err
		}
	}
	ui.Info("The iPod is back; checking its firmware…")
	for {
		info, err := videoDiskSysInfo(d)
		if err == nil {
			return info, b.CheckInfo(info)
		}
		if time.Now().After(deadline) {
			return device.DeviceInfo{}, fmt.Errorf("the iPod is back on USB, but its "+
				"SysInfoExtended can't be read (%v). If it is in disk mode (after Select+Play), "+
				"reset it with Menu+Select; `sudo wheelhouse identify` tells which firmware it "+
				"runs. %s", err, videoRestoreHint)
		}
		if err := pause(2 * videoPoll); err != nil { // its SCSI generic node comes a moment later
			return device.DeviceInfo{}, err
		}
		if again, ok := find(); ok {
			d = again
		}
	}
}
