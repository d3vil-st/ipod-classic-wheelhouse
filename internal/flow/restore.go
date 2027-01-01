// SPDX-License-Identifier: GPL-3.0-or-later

package flow

import (
	"errors"
	"fmt"
	"time"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
)

// Restore flashes Apple's stock firmware back onto the iPod. It is the
// first line of defence against a bad install, and works from either of
// the iPod's two USB modes, picked by what is connected:
//
//   - disk mode (05ac:1261; the iPod boots, or holds Select+Play): the
//     Apple MSE is flashed through the 0xC6 USBMS updater (restoreDisk);
//   - DFU (05ac:1223; an iPod whose boot flash no longer starts, or one
//     held in DFU with Menu+Select), or Apple's WTF recovery loader a
//     stopped run left it in: as iTunes does, through Apple's recovery
//     loader and recovery firmware, then the same flash (restoreFromDFU).
//     opts.FromDFU takes this path for an iPod in disk mode too.
//
// Neither path touches the data partition (the music) while the firmware
// partition holds the MSE: only the firmware is written, and Apple's
// bootloader updater in it restores the boot flash on the next start. A
// firmware partition too small for it (a new or wiped disk gets 64 MiB
// from OSOS) is re-created first, which erases the data partition: the user
// is asked if the disk holds files, and the data partition is formatted
// after the restart (planData, erase.go).
//
// Pins (embedded, or opts.PinsFile / $WHEELHOUSE_FIRMWARE_JSON, and the
// recovery images' in internal/device/wtf.go) gate every byte before the
// flash starts. If the hashes don't match (wrong firmware, corrupt IPSW, …)
// Restore refuses to flash and returns.
//
// Its error says whether anything was written to the iPod (Written,
// OutcomeNote).
func Restore(ui UI, opts RestoreOptions) error {
	beginRun()
	startFlow(ui)
	defer endFlow(ui)
	left := stoppedNothing // where a stop leaves the iPod
	err := restore(ui, opts, &left)
	if errors.Is(err, ErrAborted) {
		err = stoppedAs(err, left)
	}
	return ended(err, false)
}

func restore(ui UI, opts RestoreOptions, left *string) error {
	if opts.Firmware == device.VideoFirmware {
		return restoreVideo(ui, opts)
	}
	if opts.Disk != "" || opts.DryRun {
		return fmt.Errorf("restore: --disk and --dry-run are for --fw %s (the iPod with video)",
			device.VideoFirmware)
	}
	// One iPod at a time; an iPod with video never shows up as a Classic in
	// disk mode: say what it is instead of waiting for one.
	if err := onlyOneIPod(true); err != nil {
		return fmt.Errorf("restore: %w", err)
	}
	var override *device.FirmwarePins
	if opts.PinsFile != "" { // fail before USB on an unreadable override
		var err error
		if override, err = device.LoadFirmwarePins(opts.PinsFile); err != nil {
			return fmt.Errorf("restore: %w", err)
		}
	}
	if opts.Firmware != "" { // fail before USB on a bad explicit choice
		if _, err := device.ResolveFirmware(opts.Firmware); err != nil {
			return fmt.Errorf("restore: %w", err)
		}
	}
	mode, err := restoreStart(ui, opts.FromDFU)
	if err != nil {
		return fmt.Errorf("restore: %w", err)
	}
	if mode == device.ModeDFU || mode == device.ModeWTF {
		return restoreFromDFU(ui, opts, override, mode, left)
	}
	return restoreDisk(ui, opts, override)
}

// RestoresFromDFU reports whether Restore, started now, would restore from
// DFU: one iPod classic is connected, in DFU mode or in Apple's recovery
// loader. For front ends' confirmations; Restore looks again itself.
func RestoresFromDFU() bool {
	list, ok := listIPods()
	return ok && len(list) == 1 && list[0].Kind == device.KindClassic && device.NoSerial(list[0].Mode)
}

// restoreStartWait is how long Restore waits for an iPod to be connected
// (in any mode) before it picks the path; restoreDFUWait how long it waits
// for one put into DFU (opts.FromDFU).
var (
	restoreStartWait = 60 * time.Second
	restoreDFUWait   = 2 * time.Minute
)

// restoreStart picks the restore's path by the iPod connected: its mode
// (device.ModeDisk, ModeDFU or ModeWTF). With nothing connected it asks for
// the iPod and waits for one. fromDFU waits for the iPod in DFU (or WTF),
// asking for DFU if it is in disk mode. Where the system can't list iPods
// it goes by what is on the bus, as before: DFU if a DFU device is there,
// else disk mode (which restoreDisk waits for).
func restoreStart(ui UI, fromDFU bool) (string, error) {
	lone := func() (device.AttachedIPod, bool, error) {
		list, ok := listIPods()
		if !ok {
			return device.AttachedIPod{}, false, nil
		}
		if err := device.SeveralIPods(list); err != nil {
			return device.AttachedIPod{}, true, err
		}
		if len(list) == 1 {
			switch list[0].Kind {
			case device.KindVideo:
				return list[0], true, errVideoConnected()
			case device.KindNano3G:
				return list[0], true, device.ErrNano3G
			}
			return list[0], true, nil
		}
		return device.AttachedIPod{}, true, nil
	}
	p, known, err := lone()
	if err != nil {
		return "", err
	}
	if !known {
		if _, dfu := present(); dfu || fromDFU {
			return device.ModeDFU, nil
		}
		return device.ModeDisk, nil
	}
	wait := restoreStartWait
	switch {
	case p.Mode == "":
		ui.Instruct("Connect the iPod: normally, with its firmware running (or reset it and hold " +
			"Select+Play for disk mode). An iPod that only shows a blank screen is in DFU mode: " +
			"connect it as it is, and it is restored from DFU.")
	case fromDFU && p.Mode == device.ModeDisk:
		ui.Instruct("Put the iPod into DFU: hold Menu+Select about 8 seconds, until the screen " +
			"goes blank. Keep it connected.")
		wait = restoreDFUWait
	default:
		return p.Mode, nil
	}
	deadline := timeNow().Add(wait)
	for {
		if err := pause(500 * time.Millisecond); err != nil {
			return "", err
		}
		p, _, err := lone()
		if err != nil {
			return "", err
		}
		if p.Mode != "" && (!fromDFU || device.NoSerial(p.Mode)) {
			return p.Mode, nil
		}
		if timeNow().After(deadline) {
			if fromDFU {
				return "", fmt.Errorf("no iPod in DFU mode after %s", wait)
			}
			return "", fmt.Errorf("no iPod connected after %s", wait)
		}
	}
}

// ipswCache is where IPSWs and Apple's recovery bundles are kept:
// $WHEELHOUSE_IPSW_CACHE, else <user cache>/wheelhouse/ipsw (the
// convention device.Device.DownloadFirmware uses).
func ipswCache() (string, error) {
	cache := osGetenv("WHEELHOUSE_IPSW_CACHE")
	if cache == "" {
		cacheRoot, _ := osUserCacheDir()
		if cacheRoot == "" {
			cacheRoot = osTempDir()
		}
		cache = filepathJoin(cacheRoot, "wheelhouse", "ipsw")
	}
	if err := osMkdirAll(cache, 0o755); err != nil {
		return "", fmt.Errorf("mkdir %s: %w", cache, err)
	}
	return cache, nil
}

// stockMSE is Apple's MSE for fw, from opts.IPSW or the IPSW downloaded
// into the cache, checked against its pins (override, when given, replaces
// the embedded ones). It reports itself as step n of total.
func stockMSE(ui UI, opts RestoreOptions, override *device.FirmwarePins, fw string, n, total int) ([]byte, error) {
	pf, err := device.PinsFor(fw)
	if err != nil {
		return nil, fmt.Errorf("restore: %w", err)
	}
	if override != nil {
		o := *override
		o.Firmware, o.IPSWName = pf.Firmware, pf.IPSWName
		pf = &o
	}
	ipsw := opts.IPSW
	if ipsw == "" {
		cache, err := ipswCache()
		if err != nil {
			return nil, fmt.Errorf("restore: %w", err)
		}
		ipsw = filepathJoin(cache, pf.IPSWName)
		ui.Step(n, total, "Get Apple's firmware "+fw)

		if err := device.DownloadIPSW(fw, ipsw); err != nil {
			return nil, err
		}
	} else {
		ui.Step(n, total, "Read Apple's firmware "+fw)
	}
	ui.Info("Checking Apple's firmware…")
	mse, err := device.ExtractMSEFromIPSW(ipsw, pf.MSEName)
	if err != nil {
		return nil, err
	}
	if err := device.VerifyBytes("stock MSE", mse, pf.MSEBytes, pf.MSESHA256); err != nil {
		return nil, fmt.Errorf("restore: %w", err)
	}
	ui.Info("Apple's firmware checked.")
	return mse, nil
}

// restoreDisk is the restore from disk mode (05ac:1261):
//  1. WaitDiskMode, identify the model (SCSI INQUIRY) and pick its
//     firmware; refuse a --fw it can't run.
//  2. extract the stock MSE from the IPSW (download if --ipsw omitted) and
//     check it against the pins.
//  3. FlashBundle over the 0xC6 updater.
//  4. Reboot (finalize + eject).
func restoreDisk(ui UI, opts RestoreOptions, override *device.FirmwarePins) error {
	// Identify first (INQUIRY only): the model decides which stock
	// firmware is restored.
	ui.Step(1, 4, "Wait for the iPod in disk mode")
	ui.Instruct("Connect the iPod with its firmware running (or reset it and hold Select+Play for disk mode).")
	// The device calls are the restore from DFU's (its last steps are this
	// restore), replaceable in tests.
	d := newDevice(ui, newClassic())
	if err := dfuWaitDisk(d); err != nil {
		return plainTimeout(ui, err, "the iPod didn't appear in disk mode within a minute: connect "+
			"it with its firmware running (or reset it and hold Select+Play for disk mode)")
	}
	defer d.Close()
	info, err := dfuIdentify(d)
	if err != nil {
		return fmt.Errorf("restore: %w", err)
	}
	info = asRecorded(info)
	ui.Detected(info)
	fw, err := device.ResolveRestore(opts.Firmware, info)
	if err != nil {
		return fmt.Errorf("restore: %w", err)
	}
	mse, err := loadStockMSE(ui, opts, override, fw, 2, 4)
	if err != nil {
		return err
	}

	ui.Step(3, 4, "Flash Apple's firmware")
	if err := recheck(d.Bound, device.KindClassic, device.ModeDisk); err != nil {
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
	defer endWrite(ui) // the flash and the restart that finishes it
	if err := plan.recreatePartition(ui, d); err != nil {
		return fmt.Errorf("restore: %w", err)
	}
	err = dfuFlash(d, mse, func(p int) { ui.Progress("Flashing", float64(p)/100) })
	if err != nil {
		return err
	}
	// Apple's bundle carries its bootloader updater, which puts the stock
	// bootloader back on the next start: an install is needed again.
	recordStock(ui, info)
	ui.Step(4, 4, "Restart")
	if err := dfuReboot(d); err != nil {
		return err
	}
	endWrite(ui)
	d.Close() // the iPod restarts: that connection is gone
	if err := plan.format(ui, d.Bound, false); err != nil {
		return fmt.Errorf("restore: %w", err)
	}
	if plan.fs != "" {
		ui.Info("Done: the iPod has Apple's firmware.")
		return nil
	}
	// The music volume against the disk Apple's firmware shows (1.1.2 sees
	// a disk above 128 GiB as 128 GiB): asked before anything is written.
	ui.Info("Waiting for the iPod to restart, to check its music partition…")
	if err := waitRestartGone(); err != nil {
		return err
	}
	if err := checkVolume(ui, d.Bound, mse[:min(len(mse), 4096)], opts.Erase, "Restore", false); err != nil {
		return fmt.Errorf("restore: %w", err)
	}
	ui.Info("Done: the iPod restarts with Apple's firmware.")
	return nil
}
