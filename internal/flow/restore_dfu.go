// SPDX-License-Identifier: GPL-3.0-or-later

package flow

import (
	"errors"
	"fmt"
	"time"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
)

// The restore from DFU, as iTunes does it (device/wtf.go): Apple's WTF
// recovery loader, then Apple's recovery firmware, both run from RAM; in
// the disk mode the recovery firmware serves, Apple's stock MSE goes in
// through the 0xC6 updater as in the restore from disk mode. On the next
// start Apple's bootloader updater (aupd, in the MSE) rewrites the boot
// flash. Only the firmware is written, so the music stays, unless the
// firmware partition is too small for the MSE: then it is re-created first,
// which erases the data partition; the user is asked if the disk holds
// files, and it is formatted after the restart (planData, erase.go).

// The calls the restore from DFU makes (from dfuWaitDisk on, the restore
// from disk mode too), replaceable in tests.
var (
	dfuWaitDFU      = device.WaitDFU
	dfuWaitWTF      = device.WaitWTF
	dfuSendLoader   = (*device.Device).SendRecoveryLoader
	dfuSendFirmware = (*device.Device).SendRecoveryFirmware
	dfuWaitDisk     = (*device.Device).WaitDiskMode
	dfuIdentify     = (*device.Device).Identify
	dfuFlash        = (*device.Device).FlashBundle
	dfuSyncClock    = (*device.Device).SyncClock
	dfuReboot       = (*device.Device).Reboot
	loadRecovery    = device.LoadRecoveryImage
	loadStockMSE    = stockMSE
)

// How long the restore from DFU waits: for the iPod in DFU, for Apple's
// recovery loader to come up after it is sent (wInd3x: 10 s), and for the
// iPod to start after the flash (it rewrites its boot flash first).
var (
	dfuFindWait     = 30 * time.Second
	dfuWTFWait      = 30 * time.Second
	dfuRestartWait  = 6 * time.Minute
	dfuStillDFUWait = 15 * time.Second // DFU this long after the flash: it didn't take
)

// The steps of the restore from DFU.
const dfuRestoreSteps = 8

// Where a stop leaves the iPod, along the restore from DFU.
const (
	stoppedInRecovery = "nothing was written to the iPod; it runs Apple's recovery loader from " +
		"its memory. Run Restore again (it goes on from there), or reset the iPod into DFU (hold " +
		"Menu+Select about 8 seconds, until the screen goes blank) and Restore starts over"
	stoppedInRecoveryDisk = "nothing was written to the iPod; it runs Apple's recovery firmware " +
		"from its memory. Reset it into DFU (hold Menu+Select about 8 seconds, until the screen " +
		"goes blank) and run Restore again"
	stoppedRestoredUnchecked = "Apple's firmware is flashed; wheelhouse stopped before checking " +
		"that the iPod started it"
)

// errBackInDFU: after the flash the iPod came back in DFU mode.
var errBackInDFU = errors.New("the iPod came back in DFU mode after the flash: its boot flash " +
	"was not restored. Leave it connected and run Restore again (it starts from DFU); if it " +
	"ends here again, iTunes' or Finder's own restore is what's left (it erases the iPod)")

// restoreFromDFU restores an iPod in DFU (start device.ModeDFU) or one a
// stopped run left in Apple's recovery loader (device.ModeWTF):
//
//  1. wait for it in DFU (bound by its USB port);
//  2. get Apple's recovery loader, checked against its pin;
//  3. send it; the iPod comes up in WTF mode, whose product ID says the
//     model (device.WTFModels): one wheelhouse has no restore from DFU for
//     (or a nano 3G) is refused here, nothing written;
//  4. get Apple's recovery firmware for that model and the stock MSE,
//     checked against their pins;
//  5. send the recovery firmware; the iPod comes up in disk mode; its
//     SysInfo, where it reports one, must name the same model;
//  6. flash the MSE over the 0xC6 updater;
//  7. finalize and eject: the iPod restarts, rewrites its boot flash and
//     starts Apple's firmware;
//  8. wait for it to come back in disk mode (back in DFU: it didn't take).
//
// Steps 1-5 write nothing (both of Apple's images run from RAM): a stop or
// a failure there leaves an iPod that a reset puts back into DFU.
func restoreFromDFU(ui UI, opts RestoreOptions, override *device.FirmwarePins, start string, left *string) error {
	const n = dfuRestoreSteps
	b := newClassic()
	cache, err := ipswCache()
	if err != nil {
		return fmt.Errorf("restore: %w", err)
	}
	var d *device.Device
	defer func() { d.Close() }()

	if start == device.ModeWTF {
		// A run stopped after the recovery loader: carry on from there.
		*left = stoppedInRecovery
		ui.Step(1, n, "Find the iPod in recovery mode")
		ui.Info("The iPod is already in recovery mode; going on from there.")
		ui.Step(2, n, "Get Apple's recovery mode")
		ui.Info("Not needed.")
		ui.Step(3, n, "Start recovery mode")
	} else {
		ui.Step(1, n, "Wait for the iPod in DFU mode")
		ui.Info("Restoring from DFU mode, as iTunes does. Only the firmware is written: your " +
			"music stays, unless the firmware partition is too small for it (then you are asked).")
		if d, err = dfuWaitDFU(dfuFindWait, b); err != nil {
			return fmt.Errorf("restore: %w", plainTimeout(ui, err, "the iPod didn't stay in DFU mode: "+
				"connect it as it is (a blank screen), or hold Menu+Select about 8 seconds until the "+
				"screen goes blank, then try again"))
		}
		d.Log = ui.Info
		ui.Info("iPod in DFU mode.")

		ui.Step(2, n, "Get Apple's recovery mode")

		wtf, err := loadRecovery(device.WTFImage, cache, "")
		if err != nil {
			return fmt.Errorf("restore: %w", err)
		}

		ui.Step(3, n, "Start recovery mode")
		if err := checkAbort(); err != nil {
			return err
		}
		if err := recheck(b, device.KindClassic, device.ModeDFU); err != nil {
			return fmt.Errorf("restore: %w; nothing was sent to the iPod", err)
		}
		ui.Info("Starting Apple's recovery mode on the iPod (nothing is written yet)…")
		*left = stoppedInRecovery
		if err := dfuSendLoader(d, wtf); err != nil {
			return fmt.Errorf("restore: %w; nothing was written: reset the iPod (Menu+Select) "+
				"into DFU and try again", err)
		}
		d.Close()
		d = nil
	}
	ui.Info("Waiting for recovery mode…")
	d, pid, err := dfuWaitWTF(dfuWTFWait, b)
	if err != nil {
		return fmt.Errorf("restore: %w; nothing was written: reset the iPod (Menu+Select) into "+
			"DFU and try again", err)
	}
	d.Log = ui.Info
	model, known := device.WTFModels[pid]
	switch {
	case !known:
		return fmt.Errorf("restore: Apple's recovery loader came up as 05ac:%04x, a model wheelhouse "+
			"doesn't know; nothing was written: reset the iPod (Menu+Select)", pid)
	case model.Recovery == nil:
		return fmt.Errorf("restore: this is an %s (recovery mode 05ac:%04x): %s, so wheelhouse "+
			"doesn't restore it from DFU; nothing was written: reset the iPod (Menu+Select)",
			model.Model, pid, model.Unsupported)
	}
	ui.Info("Recovery mode is running: " + model.Model + ", Apple's firmware " + model.Firmware + ".")
	hw := device.DeviceInfo{UpdaterFamilyID: model.UpdaterFamilyID, Model: model.Model,
		Firmware: model.Firmware}
	fw, err := device.ResolveDetected(opts.Firmware, hw)
	if err != nil {
		return fmt.Errorf("restore: %w; nothing was written: reset the iPod (Menu+Select)", err)
	}

	ui.Step(4, n, "Get Apple's recovery firmware")

	recovery, err := loadRecovery(*model.Recovery, cache, "")
	if err != nil {
		return fmt.Errorf("restore: %w", err)
	}

	mse, err := loadStockMSE(ui, opts, override, fw, 5, n)
	if err != nil {
		return err
	}

	ui.Step(6, n, "Start the recovery firmware")
	if err := checkAbort(); err != nil {
		return err
	}
	if err := recheck(b, device.KindClassic, device.ModeWTF); err != nil {
		return fmt.Errorf("restore: %w; nothing was written", err)
	}
	ui.Info("Sending Apple's recovery firmware (nothing is written yet)…")
	if err := dfuSendFirmware(d, recovery); err != nil {
		return fmt.Errorf("restore: %w; nothing was written: reset the iPod (Menu+Select) into "+
			"DFU and try again", err)
	}
	*left = stoppedInRecoveryDisk
	ui.Info("Waiting for the iPod to come back…")
	// This disk mode is the recovery firmware's, running from RAM: the USB
	// serial number it gives is bound for this connection only (rb), not as
	// the iPod's. The FireWire GUID its SysInfo reports, if it has one, is
	// the iPod's (b); else the iPod's own firmware tells it after the restart.
	rb := *b
	d.Bound = &rb
	if err := dfuWaitDisk(d); err != nil {
		return fmt.Errorf("restore: %w; nothing was written: reset the iPod (Menu+Select) into "+
			"DFU and try again", err)
	}
	rb.Serial = ""
	info, err := dfuIdentify(d)
	if err == nil {
		err = b.CheckInfo(info)
	}
	switch {
	case errors.Is(err, device.ErrSeveralIPods) || errors.Is(err, device.ErrOtherIPod):
		return fmt.Errorf("restore: %w; nothing was written", err)
	case err != nil:
		info = device.DeviceInfo{}
		ui.Info("Going by recovery mode: " + model.Model + ".")
	case info.UpdaterFamilyID > 0 && info.UpdaterFamilyID != model.UpdaterFamilyID:
		return fmt.Errorf("restore: in disk mode the iPod reports UpdaterFamilyID %d, but its "+
			"recovery mode (05ac:%04x) says %d (%s); nothing was written", info.UpdaterFamilyID,
			pid, model.UpdaterFamilyID, model.Model)
	default:
		if info.Model == "" {
			info.Model = model.Model
		}
		ui.Detected(info)
	}

	ui.Step(7, n, "Flash Apple's firmware")
	if err := recheck(b, device.KindClassic, device.ModeDisk); err != nil {
		return fmt.Errorf("restore: %w; nothing was written", err)
	}
	plan, err := planData(ui, d, mse, opts.Erase)
	if err != nil {
		if errors.Is(err, ErrAborted) {
			return err
		}
		return fmt.Errorf("restore: %w; nothing was written", err)
	}
	if err := beginWrite(ui); err != nil {
		return err
	}
	err = plan.recreatePartition(ui, d)
	if err == nil {
		err = dfuFlash(d, mse, func(p int) { ui.Progress("Flashing", float64(p)/100) })
	}
	if err == nil {
		ui.Info("Finishing: the iPod restarts and may show Apple's logo with a progress bar for a " +
			"while. Keep it connected.")
		err = dfuReboot(d)
	}
	endWrite(ui)
	if err != nil {
		return fmt.Errorf("restore: %w; the firmware may be partly written: reset the iPod "+
			"(Menu+Select) into DFU and run Restore again", err)
	}
	// Apple's bundle carries its bootloader updater, which puts the stock
	// bootloader back on the next start: whether or not the check below
	// sees it start, the record of the patch goes now (by the SysInfo the
	// recovery firmware reported, if any; again below by the iPod's own).
	recordStock(ui, info)
	*left = stoppedRestoredUnchecked
	d.Close()
	d = nil

	ui.Step(8, n, "Check that it started")
	back, serial, err := waitRestoredFromDFU(ui, b)
	if err != nil {
		return err
	}
	read := back.FireWireGUID != "" || back.SerialNumber != ""
	if read {
		info = back
		recordStock(ui, info)
	} else if serial != "" {
		// Its SysInfo can't be read here (macOS), but its disk mode's USB
		// serial is its FireWire GUID.
		recordStock(ui, device.DeviceInfo{FireWireGUID: serial})
	}
	if info.CorruptData {
		ui.Info("Note: the iPod reports its music partition as damaged. This restore leaves it as " +
			"it is; iTunes' or Finder's restore repairs it but erases the music.")
	}
	if err := plan.format(ui, b, read || serial != ""); err != nil {
		return fmt.Errorf("restore: %w", err)
	}
	if plan.fs == "" {
		// The music volume against the disk Apple's firmware shows (1.1.2
		// sees a disk above 128 GiB as 128 GiB): asked before anything is
		// written.
		if err := checkVolume(ui, b, mse[:min(len(mse), 4096)], opts.Erase, "Restore", false); err != nil {
			return fmt.Errorf("restore: %w", err)
		}
	}
	if !read {
		ui.Info("Done: Apple's firmware " + fw + " is installed. Check that the iPod shows its menu.")
		return nil
	}
	ui.Info("Done: the iPod runs Apple's firmware " + fw + ".")
	return nil
}

// waitRestoredFromDFU waits (dfuRestartWait) for the iPod to start after
// the flash and come back in disk mode: the bound iPod, alone. It reads its
// SysInfo through the system's SCSI layer when it can (DeviceInfo{} when
// not), and returns its disk mode's USB serial (its FireWire GUID; "" if
// the system doesn't give it). Back in DFU for dfuStillDFUWait is
// errBackInDFU.
func waitRestoredFromDFU(ui UI, b *device.Binding) (device.DeviceInfo, string, error) {
	deadline := timeNow().Add(dfuRestartWait)
	var inDFU time.Time // when it was first seen back in DFU
	var serial string
	for gone := timeNow().Add(30 * time.Second); timeNow().Before(gone); {
		if disk, _ := present(); !disk {
			break
		}
		if err := pause(500 * time.Millisecond); err != nil {
			return device.DeviceInfo{}, "", err
		}
	}
	for {
		list, ok := listIPods()
		if !ok {
			ui.Info("Check that the iPod shows its menu.")
			return device.DeviceInfo{}, serial, nil
		}
		p, err := b.Check(list, device.KindClassic, device.ModeDisk)
		if err == nil {
			serial = p.Serial
			break
		}
		if !errors.Is(err, device.ErrNotAttached) {
			return device.DeviceInfo{}, "", fmt.Errorf("%w; Apple's firmware is flashed to %s, but "+
				"wheelhouse can't check that it started", err, b)
		}
		if len(list) == 1 && list[0].Mode == device.ModeDFU {
			if inDFU.IsZero() {
				inDFU = timeNow()
			} else if timeNow().Sub(inDFU) >= dfuStillDFUWait {
				return device.DeviceInfo{}, "", errBackInDFU
			}
		} else {
			inDFU = time.Time{}
		}
		if timeNow().After(deadline) {
			return device.DeviceInfo{}, "", fmt.Errorf("the iPod didn't come back on USB within %s "+
				"after the flash; if it still shows Apple's logo with a progress bar, let it finish. "+
				"If it ends with a blank screen (DFU mode), run Restore again", dfuRestartWait)
		}
		if err := pause(time.Second); err != nil {
			return device.DeviceInfo{}, "", err
		}
	}
	ui.Info("The iPod is back.")
	if sysInfoFromDisk {
		for end := timeNow().Add(20 * time.Second); timeNow().Before(end); {
			info, _, err := readIPodInfo()
			if err == nil {
				if err := b.CheckInfo(info); err != nil {
					return info, serial, err
				}
				ui.Detected(info)
				return info, serial, nil
			}
			if errors.Is(err, device.ErrSeveralIPods) {
				return device.DeviceInfo{}, "", err
			}
			if err := pause(2 * time.Second); err != nil {
				return device.DeviceInfo{}, "", err
			}
		}
	}
	return device.DeviceInfo{}, serial, nil
}

// syncClock sets the iPod's clock to this computer's time
// (device.SyncClock), as bluewheel's flash.py --sync-clock does. Never
// before a flash: an update with the clock set just before it was ignored,
// and the iPod restarted into the firmware it had (2.0.4, 2026-11-12); the
// same update without it took. Install and update set it once the new
// firmware runs (stepVerify). The result goes to the log only (logOnly),
// not the step's status; a failure is only logged.
func syncClock(ui UI, d *device.Device) {
	before, after, drift, err := dfuSyncClock(d)
	switch {
	case err != nil:
		logOnly(ui, fmt.Sprintf("Couldn't set the iPod's clock (%v); going on.", err))
	case drift > device.ClockTolerance:
		logOnly(ui, fmt.Sprintf("Set the iPod's clock, but it reads %s, %s off this computer's time.",
			device.FormatClock(after), drift.Round(time.Second)))
	default:
		logOnly(ui, fmt.Sprintf("Set the iPod's clock to this computer's time: %s (it had %s).",
			device.FormatClock(after), device.FormatClock(before)))
	}
}
