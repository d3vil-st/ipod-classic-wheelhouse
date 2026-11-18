// SPDX-License-Identifier: GPL-3.0-or-later

//go:build cgo

package device

/*
#cgo LDFLAGS: -framework IOKit -framework CoreFoundation
#include <stdint.h>
#include <CoreFoundation/CoreFoundation.h>
#include <IOKit/IOKitLib.h>
#include <mach/mach_time.h>

static int wh_number(io_service_t s, CFStringRef key, int64_t *out) {
	CFTypeRef v = IORegistryEntryCreateCFProperty(s, key, kCFAllocatorDefault, 0);
	if (!v) return 0;
	int ok = CFGetTypeID(v) == CFNumberGetTypeID() &&
		CFNumberGetValue((CFNumberRef)v, kCFNumberSInt64Type, out);
	CFRelease(v);
	return ok;
}

// wh_usb_age_ns: nanoseconds since the one USB device vid:pid attached,
// from its IOKit sessionID (mach_absolute_time when the device was
// registered; libusb uses it as its session); -1 when that isn't known, or
// there isn't exactly one such device.
static int64_t wh_usb_age_ns(int vid, int pid) {
	const char *classes[] = {"IOUSBHostDevice", "IOUSBDevice"};
	for (int c = 0; c < 2; c++) {
		io_iterator_t it;
		if (IOServiceGetMatchingServices(MACH_PORT_NULL, IOServiceMatching(classes[c]), &it) != KERN_SUCCESS)
			continue;
		int found = 0;
		int64_t session = 0;
		io_service_t s;
		while ((s = IOIteratorNext(it))) {
			int64_t v = 0, p = 0, sid = 0;
			if (wh_number(s, CFSTR("idVendor"), &v) && wh_number(s, CFSTR("idProduct"), &p) &&
				v == vid && p == pid && wh_number(s, CFSTR("sessionID"), &sid)) {
				found++;
				session = sid;
			}
			IOObjectRelease(s);
		}
		IOObjectRelease(it);
		if (found > 1)
			return -1;
		if (found == 1) {
			mach_timebase_info_data_t tb;
			if (mach_timebase_info(&tb) != KERN_SUCCESS || tb.denom == 0)
				return -1;
			uint64_t now = mach_absolute_time();
			if ((uint64_t)session > now)
				return -1;
			return (int64_t)((now - (uint64_t)session) * tb.numer / tb.denom);
		}
	}
	return -1;
}
*/
import "C"

import "time"

// EnumeratedAgo is how long the device has been attached, from IOKit
// (wh_usb_age_ns); ok is false when that isn't known, and the caller waits
// the full settle time.
func (d *USBDevice) EnumeratedAgo() (time.Duration, bool) {
	vid, pid, ok := d.ids()
	if !ok {
		return 0, false
	}
	ns := int64(C.wh_usb_age_ns(C.int(vid), C.int(pid)))
	if ns < 0 || time.Duration(ns) > 30*24*time.Hour {
		return 0, false // not a time this can be: don't trust it
	}
	return time.Duration(ns), true
}

// sysfsPort: libusb reports the port here.
func sysfsPort(bus, address int) string { return "" }
