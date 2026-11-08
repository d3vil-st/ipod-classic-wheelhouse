// SPDX-License-Identifier: GPL-3.0-only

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
	dirs, _ := filepath.Glob(filepath.Join(sysUSBDevices, "*"))
	read := func(dir, name string) string {
		b, _ := os.ReadFile(filepath.Join(dir, name))
		return strings.TrimSpace(string(b))
	}
	for _, dir := range dirs {
		if read(dir, "busnum") != strconv.Itoa(bus) || read(dir, "devnum") != strconv.Itoa(address) {
			continue
		}
		ms, err := strconv.ParseInt(read(dir, "power/connected_duration"), 10, 64)
		if err != nil || ms < 0 {
			return 0, false
		}
		return time.Duration(ms) * time.Millisecond, true
	}
	return 0, false
}
