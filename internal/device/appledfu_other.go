// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !(windows && cgo)

package device

// openNativeDFU: only Windows opens the iPod through the system's own
// driver (appledfu_windows.go); elsewhere libusb reaches it.
func openNativeDFU(pid uint16) (*USBDevice, error) {
	return nil, errNoNativeDFU
}
