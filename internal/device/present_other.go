// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !linux && !darwin

package device

// presentOnBus: elsewhere Present asks libusb and the system's disks.
var presentOnBus func() (diskMode, dfu, ok bool)

// attachedOnBus lists the iPods from libusb's device list, and (Windows)
// the iPod disks the system's storage driver has that libusb doesn't show
// as iPods in disk mode, as disk-mode iPods of unknown kind.
func attachedOnBus() ([]AttachedIPod, bool) {
	list, ok := attachedLibusb()
	disks := 0
	for _, p := range list {
		if p.Mode == ModeDisk {
			disks++
		}
	}
	drives := FindIPodSGs()
	for i := disks; i < len(drives); i++ {
		list, ok = append(list, AttachedIPod{Mode: ModeDisk}), true
	}
	return list, ok
}

// productsOnBus: here USBDeviceMode asks libusb.
var productsOnBus func(pids ...uint16) (map[uint16]bool, bool)
