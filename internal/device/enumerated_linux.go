// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux && cgo

package device

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// EnumeratedAgo is the time since the iPod enumerated (bluewheel/flash.py
// enumerated_seconds_ago); ok is false when it can't be told.
//
// The kernel's own count comes first: power/connected_duration of the
// device in sysfs, milliseconds since it connected (also readable from a
// Flatpak). The ctime of its /dev/bus/usb node is the fallback: udev
// creates the node at enumeration, but also bumps its ctime whenever it
// re-applies the node's permissions (uaccess), which makes an iPod on the
// bus for an hour look freshly connected.
func (d *USBDevice) EnumeratedAgo() (time.Duration, bool) {
	bus, address, ok := d.Location()
	if !ok {
		return 0, false
	}
	if age, ok := connectedDuration(bus, address); ok {
		return age, true
	}
	var st syscall.Stat_t
	if err := syscall.Stat(fmt.Sprintf("/dev/bus/usb/%03d/%03d", bus, address), &st); err != nil {
		return 0, false
	}
	return time.Since(time.Unix(st.Ctim.Sec, st.Ctim.Nsec)), true
}

// sysUSBDevices is sysfs's USB device directory (tests point it elsewhere).
var sysUSBDevices = "/sys/bus/usb/devices"

// connectedDuration reads power/connected_duration of the USB device at
// bus/address.
func connectedDuration(bus, address int) (time.Duration, bool) {
	dir, ok := sysUSBDevice(bus, address)
	if !ok {
		return 0, false
	}
	ms, err := strconv.ParseInt(readSys(dir, "power/connected_duration"), 10, 64)
	if err != nil || ms < 0 {
		return 0, false
	}
	return time.Duration(ms) * time.Millisecond, true
}

// sysfsPort is the USB port path ("1-2", "3-1.4") of the device at
// bus/address, from sysfs, where libusb can't tell it: in the Flatpak,
// whose /sys libusb doesn't take for sysfs ("sysfs not mounted"), it
// reads /dev/bus/usb only and reports no port numbers. "" if not found.
func sysfsPort(bus, address int) string {
	if dir, ok := sysUSBDevice(bus, address); ok {
		return filepath.Base(dir)
	}
	return ""
}

// sysUSBDevice finds the sysfs directory of the USB device at bus/address.
func sysUSBDevice(bus, address int) (string, bool) {
	dirs, _ := filepath.Glob(filepath.Join(sysUSBDevices, "*"))
	for _, dir := range dirs {
		if strings.Contains(filepath.Base(dir), ":") {
			continue // an interface, not a device
		}
		if readSys(dir, "busnum") == strconv.Itoa(bus) && readSys(dir, "devnum") == strconv.Itoa(address) {
			return dir, true
		}
	}
	return "", false
}

func readSys(dir, name string) string {
	b, _ := os.ReadFile(filepath.Join(dir, name))
	return strings.TrimSpace(string(b))
}
