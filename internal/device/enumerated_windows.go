// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows && cgo

package device

import "time"

// EnumeratedAgo is unknown on Windows: callers wait the full settle time.
func (d *USBDevice) EnumeratedAgo() (time.Duration, bool) { return 0, false }

// sysfsPort: libusb reports the port here.
func sysfsPort(bus, address int) string { return "" }
