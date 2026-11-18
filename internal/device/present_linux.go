// SPDX-License-Identifier: GPL-3.0-or-later

package device

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// presentOnBus reads the USB devices the kernel lists in sysfs: whether an
// iPod is on the bus does not depend on being allowed to open it, so a
// front end without USB access still sees it arrive (also in DFU).
var presentOnBus = func() (diskMode, dfu, ok bool) {
	dirs, err := filepath.Glob("/sys/bus/usb/devices/*")
	if err != nil || len(dirs) == 0 {
		return false, false, false
	}
	read := func(dir, name string) string {
		b, _ := os.ReadFile(filepath.Join(dir, name))
		return strings.TrimSpace(string(b))
	}
	vid := fmt.Sprintf("%04x", USBVendorID)
	ms, dfuPID := fmt.Sprintf("%04x", USBMSProductID), fmt.Sprintf("%04x", USBProductDFU)
	for _, d := range dirs {
		if read(d, "idVendor") != vid {
			continue
		}
		switch read(d, "idProduct") {
		case ms:
			diskMode = true
		case dfuPID:
			dfu = true
		}
	}
	return diskMode, dfu, true
}

// attachedOnBus lists the iPods from sysfs: the USB device directories
// (named by their port path, "1-2") with Apple's vendor ID and an iPod's
// product ID, and their serial attribute, all readable without access to
// the devices. Without sysfs (a sandbox without /sys), libusb's list.
func attachedOnBus() ([]AttachedIPod, bool) {
	dirs, err := filepath.Glob(filepath.Join(sysfsRoot, "bus", "usb", "devices", "*"))
	if err != nil || len(dirs) == 0 {
		return attachedLibusb()
	}
	read := func(dir, name string) string {
		b, _ := os.ReadFile(filepath.Join(dir, name))
		return strings.TrimSpace(string(b))
	}
	vid := fmt.Sprintf("%04x", USBVendorID)
	var out []AttachedIPod
	for _, d := range dirs {
		if strings.Contains(filepath.Base(d), ":") || read(d, "idVendor") != vid {
			continue // an interface, or not Apple's
		}
		var pid uint16
		if _, err := fmt.Sscanf(read(d, "idProduct"), "%04x", &pid); err != nil {
			continue
		}
		known, ok := ipodPIDs[pid]
		if !ok {
			continue
		}
		p := AttachedIPod{Kind: known.kind, Mode: known.mode, PID: pid, Port: filepath.Base(d)}
		if known.mode == ModeDisk {
			p.Serial = read(d, "serial")
		}
		out = append(out, p)
	}
	return out, true
}
