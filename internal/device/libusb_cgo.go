// SPDX-License-Identifier: GPL-3.0-or-later

//go:build (linux || windows || darwin) && cgo

package device

/*
#cgo pkg-config: libusb-1.0
#include <stdlib.h>
#include <libusb.h>
*/
import "C"

import (
	"errors"
	"fmt"
	"time"
	"unsafe"
)

// USBContext owns a libusb context. Create with NewUSBContext; close with
// Close. Not safe for concurrent use — each flow owns one.
type USBContext struct {
	ctx *C.libusb_context
}

// NewUSBContext initializes a libusb context.
func NewUSBContext() (*USBContext, error) {
	var ctx *C.libusb_context
	rc := C.libusb_init(&ctx)
	if rc != 0 {
		return nil, libusbErr("libusb_init", rc)
	}
	return &USBContext{ctx: ctx}, nil
}

// Close releases the libusb context. Safe to call on a nil receiver.
func (c *USBContext) Close() error {
	if c == nil || c.ctx == nil {
		return nil
	}
	C.libusb_exit(c.ctx)
	c.ctx = nil
	return nil
}

// Rescan re-initializes the context, so that its device list is the bus as
// it is now. A wait that opens a device it watched appear calls it before
// each try, with no device open on the context: libusb learns of new
// devices from hotplug events, which don't reach it everywhere. In the
// Flatpak (libusb without udev), the kernel's netlink events arrive from
// an unmapped uid in the sandbox's user namespace and libusb drops them,
// so a context made before the iPod entered DFU never lists it.
func (c *USBContext) Rescan() error {
	if c == nil {
		return errors.New("USB: no context")
	}
	if c.ctx != nil {
		C.libusb_exit(c.ctx)
		c.ctx = nil
	}
	var ctx *C.libusb_context
	if rc := C.libusb_init(&ctx); rc != 0 {
		return libusbErr("libusb_init", rc)
	}
	c.ctx = ctx
	return nil
}

// PresentPIDs reports which of pids are on the bus for vendor vid, from
// the device list alone: nothing is opened, so it needs no access to the
// devices (macOS, where opening a device another driver owns may fail).
func (c *USBContext) PresentPIDs(vid uint16, pids ...uint16) map[uint16]bool {
	out := map[uint16]bool{}
	if c == nil || c.ctx == nil {
		return out
	}
	var list **C.libusb_device
	n := C.libusb_get_device_list(c.ctx, &list)
	if n < 0 {
		return out
	}
	defer C.libusb_free_device_list(list, 1)
	devs := unsafe.Slice(list, int(n))
	for _, dev := range devs {
		var desc C.struct_libusb_device_descriptor
		if C.libusb_get_device_descriptor(dev, &desc) != 0 || uint16(desc.idVendor) != vid {
			continue
		}
		for _, pid := range pids {
			if uint16(desc.idProduct) == pid {
				out[pid] = true
			}
		}
	}
	return out
}

// ListIPods lists the iPods (every product ID wheelhouse knows) in
// libusb's device list, with their USB port path and, in disk mode, their
// serial number where the device opens without being claimed (not on
// Windows, whose storage driver owns the iPod there).
func (c *USBContext) ListIPods() []AttachedIPod {
	var out []AttachedIPod
	if c == nil || c.ctx == nil {
		return out
	}
	var list **C.libusb_device
	n := C.libusb_get_device_list(c.ctx, &list)
	if n < 0 {
		return out
	}
	defer C.libusb_free_device_list(list, 1)
	for _, dev := range unsafe.Slice(list, int(n)) {
		var desc C.struct_libusb_device_descriptor
		if C.libusb_get_device_descriptor(dev, &desc) != 0 || uint16(desc.idVendor) != USBVendorID {
			continue
		}
		pid := uint16(desc.idProduct)
		known, ok := ipodPIDs[pid]
		if !ok {
			continue
		}
		p := AttachedIPod{Kind: known.kind, Mode: known.mode, PID: pid, Port: portPath(dev)}
		if known.mode == ModeDisk && desc.iSerialNumber != 0 {
			var h *C.libusb_device_handle
			if C.libusb_open(dev, &h) == 0 {
				p.Serial = stringDescriptor(h, desc.iSerialNumber)
				C.libusb_close(h)
			}
		}
		out = append(out, p)
	}
	return out
}

// portPath is a device's USB port path as Linux's sysfs names it: the bus,
// a dash, then the port on each hub ("1-2", "3-1.4"); "" if libusb can't
// tell.
func portPath(dev *C.libusb_device) string {
	var ports [8]C.uint8_t
	n := C.libusb_get_port_numbers(dev, &ports[0], C.int(len(ports)))
	if n <= 0 {
		// libusb reading /dev/bus/usb only (the Flatpak): sysfs knows.
		return sysfsPort(int(C.libusb_get_bus_number(dev)), int(C.libusb_get_device_address(dev)))
	}
	s := fmt.Sprintf("%d-%d", int(C.libusb_get_bus_number(dev)), int(ports[0]))
	for _, p := range ports[1:n] {
		s += fmt.Sprintf(".%d", int(p))
	}
	return s
}

// stringDescriptor reads string descriptor index as ASCII; "" on failure.
func stringDescriptor(h *C.libusb_device_handle, index C.uint8_t) string {
	var buf [256]C.uchar
	n := C.libusb_get_string_descriptor_ascii(h, index, &buf[0], C.int(len(buf)))
	if n <= 0 {
		return ""
	}
	return C.GoStringN((*C.char)(unsafe.Pointer(&buf[0])), n)
}

// OpenAt opens the device (vid, pid) on USB port path port (as
// ListIPods reports it); port "" opens the first one, as OpenVIDPID.
// Caller must Close.
func (c *USBContext) OpenAt(vid, pid uint16, port string) (*USBDevice, error) {
	if port == "" {
		return c.OpenVIDPID(vid, pid)
	}
	if c == nil || c.ctx == nil {
		return nil, errors.New("USB: context closed")
	}
	var list **C.libusb_device
	n := C.libusb_get_device_list(c.ctx, &list)
	if n < 0 {
		return nil, libusbErr("libusb_get_device_list", C.int(n))
	}
	defer C.libusb_free_device_list(list, 1)
	for _, dev := range unsafe.Slice(list, int(n)) {
		var desc C.struct_libusb_device_descriptor
		if C.libusb_get_device_descriptor(dev, &desc) != 0 || uint16(desc.idVendor) != vid ||
			uint16(desc.idProduct) != pid || portPath(dev) != port {
			continue
		}
		var h *C.libusb_device_handle
		if rc := C.libusb_open(dev, &h); rc != 0 {
			return nil, libusbErr(fmt.Sprintf("libusb_open(%04x:%04x on port %s)", vid, pid, port), rc)
		}
		return &USBDevice{handle: h, ctx: c}, nil
	}
	return nil, fmt.Errorf("USB: no device %04x:%04x on port %s", vid, pid, port)
}

// Serial reads the open device's USB serial number; "" if it has none or
// it can't be read.
func (d *USBDevice) Serial() string {
	if d == nil || d.handle == nil {
		return ""
	}
	var desc C.struct_libusb_device_descriptor
	if C.libusb_get_device_descriptor(C.libusb_get_device(d.handle), &desc) != 0 || desc.iSerialNumber == 0 {
		return ""
	}
	return stringDescriptor(d.handle, desc.iSerialNumber)
}

// ids is the open device's vendor and product ID.
func (d *USBDevice) ids() (vid, pid uint16, ok bool) {
	if d == nil || d.handle == nil {
		return 0, 0, false
	}
	var desc C.struct_libusb_device_descriptor
	if C.libusb_get_device_descriptor(C.libusb_get_device(d.handle), &desc) != 0 {
		return 0, 0, false
	}
	return uint16(desc.idVendor), uint16(desc.idProduct), true
}

// Port is the open device's USB port path (ListIPods); "" if unknown.
func (d *USBDevice) Port() string {
	if d == nil || d.handle == nil {
		return ""
	}
	return portPath(C.libusb_get_device(d.handle))
}

// USBDevice is one opened device handle. Implements ControlTransferer.
type USBDevice struct {
	handle  *C.libusb_device_handle
	claimed int // bit set = interface n claimed
	ctx     *USBContext
	// alt: the device opened through the system's own driver instead of
	// libusb (Windows: Apple's, openNativeDFU), for control transfers only.
	alt altDevice
}

// altDevice is a device opened without libusb (USBDevice.alt).
type altDevice interface {
	Control(bmRequestType, bRequest uint8, wValue, wIndex uint16, data []byte, timeout time.Duration) (int, error)
	Close() error
	via() string
}

// Via names what the device was opened through: "libusb", or the
// system's driver.
func (d *USBDevice) Via() string {
	if d != nil && d.alt != nil {
		return d.alt.via()
	}
	return "libusb"
}

// OpenVIDPID opens the first device matching (vid, pid). Returns a
// descriptive error if none is present. Caller must Close.
func (c *USBContext) OpenVIDPID(vid, pid uint16) (*USBDevice, error) {
	if c == nil || c.ctx == nil {
		return nil, errors.New("USB: context closed")
	}
	h := C.libusb_open_device_with_vid_pid(c.ctx, C.uint16_t(vid), C.uint16_t(pid))
	if h == nil {
		return nil, fmt.Errorf("USB: no device %04x:%04x present", vid, pid)
	}
	return &USBDevice{handle: h, ctx: c}, nil
}

// Claim takes interface iface. libusb kernel drivers (hid, usbmuxd, …)
// are auto-detached if attached — same convention as wInd3x / libusb's
// SET_AUTO_DETACH_KERNEL_DRIVER.
func (d *USBDevice) Claim(iface int) error {
	if d != nil && d.alt != nil {
		return nil // the system's driver has it
	}
	if d == nil || d.handle == nil {
		return errors.New("USB: device closed")
	}
	C.libusb_set_auto_detach_kernel_driver(d.handle, 1)
	rc := C.libusb_claim_interface(d.handle, C.int(iface))
	if rc != 0 {
		return libusbErr(fmt.Sprintf("libusb_claim_interface(%d)", iface), rc)
	}
	d.claimed |= 1 << iface
	return nil
}

// Location returns the device's bus number and address (its
// /dev/bus/usb/BBB/AAA node on Linux).
func (d *USBDevice) Location() (bus, address int, ok bool) {
	if d == nil || d.handle == nil {
		return 0, 0, false
	}
	dev := C.libusb_get_device(d.handle)
	return int(C.libusb_get_bus_number(dev)), int(C.libusb_get_device_address(dev)), true
}

// Close releases any claimed interface and closes the handle.
func (d *USBDevice) Close() error {
	if d != nil && d.alt != nil {
		err := d.alt.Close()
		d.alt = nil
		return err
	}
	if d == nil || d.handle == nil {
		return nil
	}
	for i := 0; i < 32 && d.claimed != 0; i++ {
		if d.claimed&(1<<i) != 0 {
			C.libusb_release_interface(d.handle, C.int(i))
			d.claimed &^= 1 << i
		}
	}
	C.libusb_close(d.handle)
	d.handle = nil
	return nil
}

// Control implements ControlTransferer against libusb-1.0.
// For OUT transfers (bmRequestType bit 7 = 0), data is sent and len(data)
// is returned on success. For IN transfers (bit 7 = 1), the provided slice
// is filled in place (libusb writes up to len(data) bytes) and the number
// of bytes received is returned.
func (d *USBDevice) Control(bmRequestType, bRequest uint8, wValue, wIndex uint16,
	data []byte, timeout time.Duration) (int, error) {
	if d != nil && d.alt != nil {
		return d.alt.Control(bmRequestType, bRequest, wValue, wIndex, data, timeout)
	}
	if d == nil || d.handle == nil {
		return 0, &ControlTransferError{Err: errors.New("USB: device closed")}
	}
	var buf *C.uchar
	if len(data) > 0 {
		buf = (*C.uchar)(unsafe.Pointer(&data[0]))
	}
	ms := C.uint(timeout / time.Millisecond)
	if ms == 0 && timeout > 0 {
		ms = 1
	}
	n := C.libusb_control_transfer(
		d.handle,
		C.uint8_t(bmRequestType),
		C.uint8_t(bRequest),
		C.uint16_t(wValue),
		C.uint16_t(wIndex),
		buf,
		C.uint16_t(len(data)),
		ms,
	)
	if n < 0 {
		return 0, &ControlTransferError{Err: libusbErr("libusb_control_transfer", n)}
	}
	return int(n), nil
}

// LibusbErrPipe is the sentinel for a stalled endpoint. MassStorage
// catches it on a data phase and clears the halt before reading the CSW.
const LibusbErrPipe = int(C.LIBUSB_ERROR_PIPE)

// BulkOut writes `data` to `endpoint` (an OUT endpoint address, bit 7 = 0)
// in one libusb_bulk_transfer. Returns bytes written or a USB-level error
// whose Code() == LIBUSB_ERROR_PIPE on a stall.
func (d *USBDevice) BulkOut(endpoint uint8, data []byte, timeout time.Duration) (int, error) {
	if d == nil || d.handle == nil {
		return 0, &ControlTransferError{Err: errors.New("USB: device closed")}
	}
	var buf *C.uchar
	if len(data) > 0 {
		buf = (*C.uchar)(unsafe.Pointer(&data[0]))
	}
	var transferred C.int
	rc := C.libusb_bulk_transfer(
		d.handle,
		C.uchar(endpoint),
		buf,
		C.int(len(data)),
		&transferred,
		cTimeoutMS(timeout),
	)
	if rc != 0 {
		return int(transferred), &ControlTransferError{
			Err: libusbErrWithCode("libusb_bulk_transfer(OUT)", rc),
		}
	}
	return int(transferred), nil
}

// BulkIn reads up to `length` bytes from `endpoint` (IN, bit 7 = 1).
// Returns the slice actually read.
func (d *USBDevice) BulkIn(endpoint uint8, length int, timeout time.Duration) ([]byte, error) {
	if d == nil || d.handle == nil {
		return nil, &ControlTransferError{Err: errors.New("USB: device closed")}
	}
	buf := make([]byte, length)
	var pbuf *C.uchar
	if length > 0 {
		pbuf = (*C.uchar)(unsafe.Pointer(&buf[0]))
	}
	var transferred C.int
	rc := C.libusb_bulk_transfer(
		d.handle,
		C.uchar(endpoint),
		pbuf,
		C.int(length),
		&transferred,
		cTimeoutMS(timeout),
	)
	if rc != 0 {
		return buf[:transferred], &ControlTransferError{
			Err: libusbErrWithCode("libusb_bulk_transfer(IN)", rc),
		}
	}
	return buf[:transferred], nil
}

// ClearHalt clears a stalled endpoint.
func (d *USBDevice) ClearHalt(endpoint uint8) error {
	if d == nil || d.handle == nil {
		return errors.New("USB: device closed")
	}
	rc := C.libusb_clear_halt(d.handle, C.uchar(endpoint))
	if rc != 0 {
		return libusbErr("libusb_clear_halt", rc)
	}
	return nil
}

// BulkEndpoints walks the active config of interface `iface` and returns
// the first IN endpoint address and the first OUT endpoint address.
// Mirrors bluewheel's libusb.device.bulk_endpoints.
func (d *USBDevice) BulkEndpoints(iface int) (inEP, outEP uint8, err error) {
	if d == nil || d.handle == nil {
		return 0, 0, errors.New("USB: device closed")
	}
	dev := C.libusb_get_device(d.handle)
	var cfg *C.struct_libusb_config_descriptor
	rc := C.libusb_get_active_config_descriptor(dev, &cfg)
	if rc != 0 {
		return 0, 0, libusbErr("libusb_get_active_config_descriptor", rc)
	}
	defer C.libusb_free_config_descriptor(cfg)

	ifaces := (*[1 << 10]C.struct_libusb_interface)(unsafe.Pointer(cfg._interface))[:cfg.bNumInterfaces:cfg.bNumInterfaces]
	for i := range ifaces {
		settings := (*[1 << 10]C.struct_libusb_interface_descriptor)(unsafe.Pointer(ifaces[i].altsetting))[:ifaces[i].num_altsetting:ifaces[i].num_altsetting]
		for j := range settings {
			if int(settings[j].bInterfaceNumber) != iface {
				continue
			}
			endpoints := (*[1 << 8]C.struct_libusb_endpoint_descriptor)(unsafe.Pointer(settings[j].endpoint))[:settings[j].bNumEndpoints:settings[j].bNumEndpoints]
			for k := range endpoints {
				if int(endpoints[k].bmAttributes)&0x03 != C.LIBUSB_TRANSFER_TYPE_BULK {
					continue
				}
				addr := uint8(endpoints[k].bEndpointAddress)
				if addr&0x80 != 0 && inEP == 0 {
					inEP = addr
				} else if addr&0x80 == 0 && outEP == 0 {
					outEP = addr
				}
			}
		}
	}
	if inEP == 0 || outEP == 0 {
		return 0, 0, fmt.Errorf("USB: interface %d has no bulk IN/OUT endpoint pair (in=%#x out=%#x)",
			iface, inEP, outEP)
	}
	return inEP, outEP, nil
}

// FindInterface returns the number of the active configuration's
// interface of this class, subclass and protocol (any of its alternate
// settings), or -1 when it has none.
func (d *USBDevice) FindInterface(class, subclass, protocol uint8) (int, error) {
	if d == nil || d.handle == nil {
		return -1, errors.New("USB: device closed")
	}
	dev := C.libusb_get_device(d.handle)
	var cfg *C.struct_libusb_config_descriptor
	if rc := C.libusb_get_active_config_descriptor(dev, &cfg); rc != 0 {
		return -1, libusbErr("libusb_get_active_config_descriptor", rc)
	}
	defer C.libusb_free_config_descriptor(cfg)
	ifaces := (*[1 << 10]C.struct_libusb_interface)(unsafe.Pointer(cfg._interface))[:cfg.bNumInterfaces:cfg.bNumInterfaces]
	for i := range ifaces {
		settings := (*[1 << 10]C.struct_libusb_interface_descriptor)(unsafe.Pointer(ifaces[i].altsetting))[:ifaces[i].num_altsetting:ifaces[i].num_altsetting]
		for _, set := range settings {
			if uint8(set.bInterfaceClass) == class && uint8(set.bInterfaceSubClass) == subclass &&
				uint8(set.bInterfaceProtocol) == protocol {
				return int(set.bInterfaceNumber), nil
			}
		}
	}
	return -1, nil
}

// libusbErr turns a libusb negative rc into a Go error with the human name.
func libusbErr(op string, rc C.int) error {
	cname := C.libusb_error_name(rc)
	return fmt.Errorf("%s: %s (%d)", op, C.GoString(cname), int(rc))
}

// libusbErrWithCode is libusbErr but keeps the raw code accessible via
// Code() on the returned error (so MassStorage can detect ERROR_PIPE).
func libusbErrWithCode(op string, rc C.int) error {
	return &libusbCodedError{op: op, code: int(rc),
		msg: C.GoString(C.libusb_error_name(rc))}
}

// libusbCodedError lets callers test for the LIBUSB_ERROR_PIPE sentinel
// without depending on cgo in their error-handling path.
type libusbCodedError struct {
	op   string
	code int
	msg  string
}

func (e *libusbCodedError) Error() string { return fmt.Sprintf("%s: %s (%d)", e.op, e.msg, e.code) }

// Code returns the libusb error code (negative for failures).
func (e *libusbCodedError) Code() int { return e.code }

func cTimeoutMS(t time.Duration) C.uint {
	ms := C.uint(t / time.Millisecond)
	if ms == 0 && t > 0 {
		ms = 1
	}
	return ms
}
