// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows && cgo

package device

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// The iPod in DFU (and Apple's recovery loader) through Apple's own
// driver, the one iTunes installs, where libusb can't open it (libusb
// needs WinUSB). As Rockbox's mks5lboot (utils/mks5lboot/ipoddfu.c): the
// device is found by Apple's DFU device interface class, opened with
// CreateFile, and each control transfer is one WriteFile (OUT) or
// ReadFile (IN) on its PIPE0 of the 8-byte setup packet followed by the
// data. The I/O is overlapped, for the transfers' timeouts.

// guidAppleDFU is Apple's DFU device interface class
// {B8085869-FEB9-404B-8CB1-1E5C14FA8C54}.
var guidAppleDFU = winGUID{0xB8085869, 0xFEB9, 0x404B, [8]byte{0x8C, 0xB1, 0x1E, 0x5C, 0x14, 0xFA, 0x8C, 0x54}}

type winGUID struct {
	Data1        uint32
	Data2, Data3 uint16
	Data4        [8]byte
}

// spDeviceInterfaceData is SP_DEVICE_INTERFACE_DATA.
type spDeviceInterfaceData struct {
	Size     uint32
	Class    winGUID
	Flags    uint32
	Reserved uintptr
}

var (
	setupapi                         = syscall.NewLazyDLL("setupapi.dll")
	procSetupDiGetClassDevsW         = setupapi.NewProc("SetupDiGetClassDevsW")
	procSetupDiEnumDeviceInterfaces  = setupapi.NewProc("SetupDiEnumDeviceInterfaces")
	procSetupDiGetInterfaceDetailW   = setupapi.NewProc("SetupDiGetDeviceInterfaceDetailW")
	procSetupDiDestroyDeviceInfoList = setupapi.NewProc("SetupDiDestroyDeviceInfoList")
	procCreateEventW                 = syscall.NewLazyDLL("kernel32.dll").NewProc("CreateEventW")
)

const (
	digcfPresent         = 0x02
	digcfDeviceInterface = 0x10
	fileFlagOverlapped   = 0x40000000
	errorIOPending       = syscall.Errno(997)
	errorNoMoreItems     = syscall.Errno(259)
	waitTimeout          = 0x102
)

// appleDFUPaths lists the device paths of the present devices of Apple's
// DFU interface class with vendor 05ac and product pid.
func appleDFUPaths(pid uint16) ([]string, error) {
	set, _, err := procSetupDiGetClassDevsW.Call(uintptr(unsafe.Pointer(&guidAppleDFU)), 0, 0,
		digcfPresent|digcfDeviceInterface)
	if set == uintptr(syscall.InvalidHandle) {
		return nil, fmt.Errorf("SetupDiGetClassDevs: %v", err)
	}
	defer procSetupDiDestroyDeviceInfoList.Call(set)
	want := fmt.Sprintf("USB#VID_%04X&PID_%04X", USBVendorID, pid)
	var paths []string
	for i := 0; ; i++ {
		iface := spDeviceInterfaceData{}
		iface.Size = uint32(unsafe.Sizeof(iface))
		ok, _, err := procSetupDiEnumDeviceInterfaces.Call(set, 0, uintptr(unsafe.Pointer(&guidAppleDFU)),
			uintptr(i), uintptr(unsafe.Pointer(&iface)))
		if ok == 0 {
			if errors.Is(err, errorNoMoreItems) {
				return paths, nil
			}
			return paths, fmt.Errorf("SetupDiEnumDeviceInterfaces: %v", err)
		}
		var size uint32
		procSetupDiGetInterfaceDetailW.Call(set, uintptr(unsafe.Pointer(&iface)), 0, 0,
			uintptr(unsafe.Pointer(&size)), 0)
		if size < 8 {
			continue
		}
		// SP_DEVICE_INTERFACE_DETAIL_DATA_W: cbSize (8 on 64-bit Windows),
		// then the path, NUL-terminated UTF-16.
		buf := make([]uint16, (size+1)/2+1)
		*(*uint32)(unsafe.Pointer(&buf[0])) = 8
		ok, _, err = procSetupDiGetInterfaceDetailW.Call(set, uintptr(unsafe.Pointer(&iface)),
			uintptr(unsafe.Pointer(&buf[0])), uintptr(size), 0, 0)
		if ok == 0 {
			return paths, fmt.Errorf("SetupDiGetDeviceInterfaceDetail: %v", err)
		}
		path := syscall.UTF16ToString(buf[2:])
		if strings.Contains(strings.ToUpper(path), want) {
			paths = append(paths, path)
		}
	}
}

// openNativeDFU opens the iPod (05ac:pid) through Apple's driver.
func openNativeDFU(pid uint16) (*USBDevice, error) {
	paths, err := appleDFUPaths(pid)
	if err != nil {
		return nil, fmt.Errorf("Apple's driver: %w", err)
	}
	if len(paths) == 0 {
		return nil, fmt.Errorf("Apple's driver: no %04x:%04x device (iTunes' driver isn't installed for it)",
			USBVendorID, pid)
	}
	if len(paths) > 1 {
		return nil, fmt.Errorf("Apple's driver: %d %04x:%04x devices", len(paths), USBVendorID, pid)
	}
	open := func(path string, flags uint32) (syscall.Handle, error) {
		p, err := syscall.UTF16PtrFromString(path)
		if err != nil {
			return syscall.InvalidHandle, err
		}
		return syscall.CreateFile(p, syscall.GENERIC_READ|syscall.GENERIC_WRITE,
			syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE, nil, syscall.OPEN_EXISTING, flags, 0)
	}
	// The device itself, as mks5lboot opens it, then its control pipe.
	fh, err := open(paths[0], 0)
	if err != nil {
		return nil, fmt.Errorf("Apple's driver: open %s: %w", paths[0], err)
	}
	ph, err := open(paths[0]+`\PIPE0`, fileFlagOverlapped)
	if err != nil {
		syscall.CloseHandle(fh)
		return nil, fmt.Errorf("Apple's driver: open %s\\PIPE0: %w", paths[0], err)
	}
	ev, _, err := procCreateEventW.Call(0, 1, 0, 0) // manual reset, not signaled
	if ev == 0 {
		syscall.CloseHandle(ph)
		syscall.CloseHandle(fh)
		return nil, fmt.Errorf("Apple's driver: CreateEvent: %v", err)
	}
	return &USBDevice{alt: &appleDFU{path: paths[0], fh: fh, ph: ph, ev: syscall.Handle(ev)}}, nil
}

// appleDFU is an iPod opened through Apple's driver.
type appleDFU struct {
	mu         sync.Mutex
	path       string
	fh, ph, ev syscall.Handle
}

func (a *appleDFU) via() string { return "Apple's driver" }

// stuck keeps the buffers of transfers that didn't finish even when
// cancelled: the driver may still write into them.
var stuck [][]byte

func (a *appleDFU) Control(bmRequestType, bRequest uint8, wValue, wIndex uint16,
	data []byte, timeout time.Duration) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.ph == syscall.InvalidHandle {
		return 0, &ControlTransferError{Err: errors.New("Apple's driver: device closed")}
	}
	setup := [8]byte{bmRequestType, bRequest, byte(wValue), byte(wValue >> 8),
		byte(wIndex), byte(wIndex >> 8), byte(len(data)), byte(len(data) >> 8)}
	fail := func(what string, err error) (int, error) {
		return 0, &ControlTransferError{Err: fmt.Errorf("Apple's driver: %s (setup % x): %w", what, setup, err)}
	}
	in := bmRequestType&0x80 != 0
	buf := make([]byte, 8+len(data))
	copy(buf, setup[:])
	if !in {
		copy(buf[8:], data)
	}
	if err := resetEvent(a.ev); err != nil {
		return fail("ResetEvent", err)
	}
	ov := &syscall.Overlapped{HEvent: a.ev}
	var done uint32
	var err error
	if in {
		err = syscall.ReadFile(a.ph, buf, &done, ov)
	} else {
		err = syscall.WriteFile(a.ph, buf, &done, ov)
	}
	if errors.Is(err, errorIOPending) {
		ms := uint32(timeout / time.Millisecond)
		if timeout <= 0 {
			ms = syscall.INFINITE
		}
		if r, _ := syscall.WaitForSingleObject(a.ev, ms); r == waitTimeout {
			syscall.CancelIoEx(a.ph, ov)
			if r, _ := syscall.WaitForSingleObject(a.ev, 2000); r == waitTimeout {
				stuck = append(stuck, buf) // still the driver's
			}
			return fail("timed out", fmt.Errorf("after %s", timeout))
		}
		err = getOverlappedResult(a.ph, ov, &done)
	}
	if err != nil {
		return fail("transfer", err)
	}
	// The driver may count the setup packet in what it moved, or only the
	// data. More than the data means it did; otherwise the count is taken
	// as data, which can over-report a short IN by 8 bytes (harmless here:
	// a string descriptor carries its own length; the other INs are exact).
	n := int(done)
	if n > len(data) {
		n -= 8
	}
	n = max(0, min(n, len(data)))
	if in {
		copy(data, buf[8:8+n])
	}
	return n, nil
}

func (a *appleDFU) Close() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, h := range []*syscall.Handle{&a.ph, &a.fh, &a.ev} {
		if *h != syscall.InvalidHandle && *h != 0 {
			syscall.CloseHandle(*h)
		}
		*h = syscall.InvalidHandle
	}
	return nil
}

var (
	procResetEvent          = syscall.NewLazyDLL("kernel32.dll").NewProc("ResetEvent")
	procGetOverlappedResult = syscall.NewLazyDLL("kernel32.dll").NewProc("GetOverlappedResult")
)

// getOverlappedResult collects a finished overlapped transfer's count.
func getOverlappedResult(h syscall.Handle, ov *syscall.Overlapped, done *uint32) error {
	if ok, _, err := procGetOverlappedResult.Call(uintptr(h), uintptr(unsafe.Pointer(ov)),
		uintptr(unsafe.Pointer(done)), 0); ok == 0 {
		return err
	}
	return nil
}

func resetEvent(h syscall.Handle) error {
	if ok, _, err := procResetEvent.Call(uintptr(h)); ok == 0 {
		return err
	}
	return nil
}
