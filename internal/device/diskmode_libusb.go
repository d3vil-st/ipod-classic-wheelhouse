// SPDX-License-Identifier: GPL-3.0-only

//go:build !windows

package device

import (
	"errors"
	"fmt"
	"time"
)

// WaitDiskMode re-opens the device on the disk-mode USB PID and
// claims interface 0 for the 0xC6 USBMS updater path. If the current
// handle is still a DFU handle, it is released first. Waits ~60s for
// enumeration, then makes sure the iPod has been on the bus for
// DiskModeSettleSeconds before returning (no wait if it already has),
// so OSOS is ready for updater commands.
//
// It opens only the bound iPod (d.Bound): while more than one iPod is
// connected, or the one in disk mode has another serial number than the
// bound one, it stops (SeveralIPodsError, OtherIPodError); the device it
// opens is checked again by the serial number it answers with.
//
// On a Classic: after flashing the ONB over DFU and rebooting, the
// iPod comes back in OSOS disk mode (05ac:1261). WaitDiskMode is also
// the single entry point for `wheelhouse restore`, which assumes the
// device is already in disk mode.
func (d *Device) WaitDiskMode() error {
	if d == nil {
		return errors.New("device.WaitDiskMode: nil device")
	}
	b := d.binding()
	// If we still hold a DFU handle, drop it so libusb lets us reopen.
	if d.dev != nil {
		d.dev.Close()
		d.dev = nil
	}
	if d.ctx == nil {
		ctx, err := NewUSBContext()
		if err != nil {
			return err
		}
		d.ctx = ctx
	}
	deadline := time.Now().Add(60 * time.Second)
	late := func() error {
		return lateError("WaitDiskMode: no iPod in disk mode (%04x:%04x) after 60s",
			USBVendorID, USBMSProductID)
	}
	settled := false // waited the full settle time (its age unknown)
	for {
		p, known, err := waitIPodOrDFU(b, KindClassic, ModeDisk, deadline, d.StopInDFU)
		if errors.Is(err, ErrNotAttached) {
			return late()
		}
		if err != nil {
			return err
		}
		err = d.ctx.Rescan() // the bus as it is now: no device is open on it here (see Rescan)
		var dev *USBDevice
		if err == nil {
			dev, err = d.ctx.OpenAt(USBVendorID, USBMSProductID, p.Port) // p.Port "" (unknown): the first
		}
		if err != nil {
			if time.Now().After(deadline) {
				return late()
			}
			if err := sleep(500 * time.Millisecond); err != nil {
				return err
			}
			continue
		}
		// Settle: OSOS needs 10-20s on the bus before it takes 0xC6
		// updater commands (bluewheel/flash.py SETTLE_SECONDS). Wait only
		// for what is left of that; close + wait + look again (and check
		// again), as the iPod may re-enumerate meanwhile.
		settle := DiskModeSettleSeconds * time.Second
		if age, ok := dev.EnumeratedAgo(); (ok && age < settle) || (!ok && !settled) {
			dev.Close()
			wait := settle
			if ok {
				wait = settle - age
				d.log("iPod on USB for %.0fs; waiting %.0fs more before writing (it needs %ds after it connects)",
					age.Seconds(), wait.Seconds(), DiskModeSettleSeconds)
			} else {
				d.log("iPod in disk mode; waiting %.0fs for it to settle...", wait.Seconds())
				settled = true
			}
			if err := d.settle(wait, b, p, known); err != nil {
				return err
			}
			continue
		}
		if cerr := dev.Claim(0); cerr != nil {
			dev.Close()
			return fmt.Errorf("WaitDiskMode: claim: %w", cerr)
		}
		// The device opened answers with its own serial number.
		if s := dev.Serial(); s != "" && known {
			if (p.Serial != "" && !SameSerial(s, p.Serial)) || (b.Serial != "" && !SameSerial(s, b.Serial)) {
				dev.Close()
				return &OtherIPodError{Found: AttachedIPod{Kind: p.Kind, Mode: ModeDisk, Serial: s,
					Port: p.Port}, Want: *b}
			}
			p.Serial = s
		}
		inEP, outEP, err := dev.BulkEndpoints(0)
		if err != nil {
			dev.Close()
			return fmt.Errorf("WaitDiskMode: %w", err)
		}
		if known {
			b.Bind(p)
		}
		d.dev = dev
		d.disk = &MassStorage{Dev: dev, EpIn: inEP, EpOut: outEP}
		return nil
	}
}
