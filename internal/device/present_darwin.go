// SPDX-License-Identifier: GPL-3.0-or-later

package device

// presentOnBus reads libusb's device list: whether an iPod is on the bus
// does not depend on opening it (macOS's own storage driver owns it in
// disk mode).
var presentOnBus = func() (diskMode, dfu, ok bool) {
	ctx, err := NewUSBContext()
	if err != nil {
		return false, false, false
	}
	defer ctx.Close()
	pids := ctx.PresentPIDs(USBVendorID, USBMSProductID, USBProductDFU)
	return pids[USBMSProductID], pids[USBProductDFU], true
}

// attachedOnBus lists the iPods from libusb's device list.
func attachedOnBus() ([]AttachedIPod, bool) { return attachedLibusb() }

// productsOnBus: here USBDeviceMode asks libusb.
var productsOnBus func(pids ...uint16) (map[uint16]bool, bool)
