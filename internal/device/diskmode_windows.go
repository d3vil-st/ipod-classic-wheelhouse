// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package device

import (
	"errors"
	"fmt"
	"syscall"
	"time"
)

// WaitDiskMode waits (~60s) for the iPod's disk to appear in Windows, gives
// it the settle time (OSOS needs it before it takes updater commands),
// less how long it has been attached already (connectedFor), and opens it
// for SCSI pass-through. A DFU handle still held is
// released first. Needs administrator rights (ErrNeedAdmin).
//
// It opens only the bound iPod (d.Bound): more than one iPod connected (on
// USB, or as iPod disks) stops it (SeveralIPodsError). Windows doesn't
// give the USB serial number of a disk its storage driver owns: the
// caller checks the FireWire GUID the iPod reports (Binding.CheckInfo).
func (d *Device) WaitDiskMode() error {
	if d == nil {
		return errors.New("device.WaitDiskMode: nil device")
	}
	b := d.binding()
	if d.dev != nil {
		d.dev.Close()
		d.dev = nil
	}
	deadline := time.Now().Add(60 * time.Second)
	late := func() error {
		return lateError("WaitDiskMode: no iPod disk after 60s (connect it with its firmware running)")
	}
	// find is the one iPod disk, checked.
	find := func() (AttachedIPod, bool, string, error) {
		p, known, err := waitIPodOrDFU(b, KindClassic, ModeDisk, deadline, d.StopInDFU)
		if err != nil {
			return p, known, "", err
		}
		drives := FindIPodSGs()
		if len(drives) > 1 {
			list := make([]AttachedIPod, len(drives))
			for i := range list {
				list[i] = AttachedIPod{Mode: ModeDisk}
			}
			return p, known, "", &SeveralIPodsError{IPods: list}
		}
		if len(drives) == 0 {
			return p, known, "", ErrNotAttached
		}
		return p, known, drives[0], nil
	}
	for {
		p, known, path, err := find()
		if err == nil {
			// Only what is left of the settle time since the iPod arrived
			// (Windows' record of it); the full time where it doesn't say.
			wait := diskModeSettle()
			if age, ok := connectedFor(USBVendorID, USBMSProductID); ok {
				wait = max(wait-age, 0)
			}
			if wait > 0 {
				d.log("Waiting %.0f seconds for the iPod to be ready…", wait.Seconds())
				if err := d.settle(wait, b, p, known); err != nil {
					return err
				}
			}
			deadline = time.Now().Add(5 * time.Second) // it is there: look again, briefly
			p, known, again, err := find()
			if errors.Is(err, ErrNotAttached) {
				return fmt.Errorf("WaitDiskMode: the iPod's disk went away while settling")
			}
			if err != nil {
				return err
			}
			if again != path {
				return fmt.Errorf("WaitDiskMode: the iPod's disk changed while settling (%s, then %s); reconnect it", path, again)
			}
			s, err := openIPodSCSI(path)
			if err != nil {
				return fmt.Errorf("WaitDiskMode: %w", err)
			}
			if known {
				b.Bind(p)
			}
			d.disk = s
			d.diskClose = func() error { return syscall.CloseHandle(s.h) }
			return nil
		}
		if !errors.Is(err, ErrNotAttached) {
			return err
		}
		if time.Now().After(deadline) {
			return late()
		}
		if err := sleep(500 * time.Millisecond); err != nil {
			return err
		}
	}
}
