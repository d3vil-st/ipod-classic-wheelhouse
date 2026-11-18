// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package device

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

// On Windows the iPod in disk mode belongs to the system's USB storage
// driver, so libusb can't claim it as wheelhouse does on Linux. Instead
// every SCSI command -- the 0xC6 updater, the SysInfo INQUIRY -- goes
// through IOCTL_SCSI_PASS_THROUGH_DIRECT on the iPod's \\.\PhysicalDriveN.
// Opening a drive for pass-through needs administrator rights.

const (
	ioctlStorageQueryProperty  = 0x2D1400
	ioctlScsiPassThroughDirect = 0x4D014
	ioctlDiskGetLengthInfo     = 0x7405C

	scsiIoctlDataOut  = 0
	scsiIoctlDataIn   = 1
	scsiIoctlDataNone = 2

	maxPhysicalDrives = 32
)

// ErrNoIPodSG means no iPod disk is attached to Windows (not connected,
// in DFU mode, or not yet enumerated).
var ErrNoIPodSG = errors.New("no iPod disk attached to the system")

// ErrNeedAdmin means opening the iPod's drive for SCSI pass-through was
// refused: wheelhouse has to run as administrator on Windows.
var ErrNeedAdmin = errors.New("wheelhouse needs to run as administrator to talk to the iPod's disk")

func openDrive(path string, access uint32) (syscall.Handle, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return syscall.InvalidHandle, err
	}
	return syscall.CreateFile(p, access, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE, nil,
		syscall.OPEN_EXISTING, 0, 0)
}

// driveVendorProduct asks a drive for its vendor and product strings
// (IOCTL_STORAGE_QUERY_PROPERTY, StorageDeviceProperty); no admin needed.
func driveVendorProduct(path string) (vendor, product string, err error) {
	h, err := openDrive(path, 0)
	if err != nil {
		return "", "", err
	}
	defer syscall.CloseHandle(h)
	query := [3]uint32{0 /* StorageDeviceProperty */, 0 /* PropertyStandardQuery */, 0}
	var buf [1024]byte
	var n uint32
	if err := syscall.DeviceIoControl(h, ioctlStorageQueryProperty,
		(*byte)(unsafe.Pointer(&query[0])), uint32(unsafe.Sizeof(query)),
		&buf[0], uint32(len(buf)), &n, nil); err != nil {
		return "", "", err
	}
	// STORAGE_DEVICE_DESCRIPTOR: VendorIdOffset at 12, ProductIdOffset at 16.
	str := func(at int) string {
		off := int(uint32(buf[at]) | uint32(buf[at+1])<<8 | uint32(buf[at+2])<<16 | uint32(buf[at+3])<<24)
		if off <= 0 || off >= int(n) {
			return ""
		}
		end := off
		for end < int(n) && buf[end] != 0 {
			end++
		}
		return strings.TrimSpace(string(buf[off:end]))
	}
	return str(12), str(16), nil
}

// FindIPodSG returns the \\.\PhysicalDriveN of an iPod in disk mode (the
// first, when there are several: callers refuse more than one iPod first).
func FindIPodSG() (string, error) {
	if drives := FindIPodSGs(); len(drives) > 0 {
		return drives[0], nil
	}
	return "", ErrNoIPodSG
}

// FindIPodSGs lists the \\.\PhysicalDriveN of every iPod in disk mode.
func FindIPodSGs() []string {
	var out []string
	for i := 0; i < maxPhysicalDrives; i++ {
		path := fmt.Sprintf(`\\.\PhysicalDrive%d`, i)
		vendor, product, err := driveVendorProduct(path)
		if err == nil && vendor == "Apple" && product == "iPod" {
			out = append(out, path)
		}
	}
	return out
}

// winSCSI is the SCSI transport over a pass-through drive handle.
type winSCSI struct{ h syscall.Handle }

// sptdWithSense is SCSI_PASS_THROUGH_DIRECT followed by its sense buffer;
// Go lays the struct out as the Windows headers do on amd64/arm64.
type sptdWithSense struct {
	length             uint16
	scsiStatus         uint8
	pathID             uint8
	targetID           uint8
	lun                uint8
	cdbLength          uint8
	senseInfoLength    uint8
	dataIn             uint8
	dataTransferLength uint32
	timeOutValue       uint32
	dataBuffer         uintptr
	senseInfoOffset    uint32
	cdb                [16]byte
	_                  [4]byte // tail padding: sizeof(SCSI_PASS_THROUGH_DIRECT) is 56 on 64-bit Windows
	sense              [32]byte
}

// aligned returns an n-byte slice whose start is 4 KiB aligned (pass-through
// buffers must meet the adapter's alignment; a page satisfies any).
func aligned(n int) []byte {
	buf := make([]byte, n+4096)
	off := 4096 - int(uintptr(unsafe.Pointer(&buf[0]))&4095)
	return buf[off : off+n]
}

// Command implements SCSI.
func (w *winSCSI) Command(cdb []byte, dataOut []byte, dataIn int, timeout time.Duration) ([]byte, error) {
	if len(cdb) > 16 {
		return nil, fmt.Errorf("CDB of %d bytes", len(cdb))
	}
	var req sptdWithSense
	req.length = uint16(unsafe.Offsetof(req.sense))
	req.cdbLength = uint8(len(cdb))
	copy(req.cdb[:], cdb)
	req.senseInfoLength = uint8(len(req.sense))
	req.senseInfoOffset = uint32(unsafe.Offsetof(req.sense))
	secs := uint32(timeout / time.Second)
	if secs == 0 {
		secs = 10
	}
	req.timeOutValue = secs

	var buf []byte
	switch {
	case dataOut != nil:
		buf = aligned(len(dataOut))
		copy(buf, dataOut)
		req.dataIn = scsiIoctlDataOut
	case dataIn > 0:
		buf = aligned(dataIn)
		req.dataIn = scsiIoctlDataIn
	default:
		req.dataIn = scsiIoctlDataNone
	}
	var pin runtime.Pinner
	defer pin.Unpin()
	if len(buf) > 0 {
		pin.Pin(&buf[0])
		req.dataBuffer = uintptr(unsafe.Pointer(&buf[0]))
		req.dataTransferLength = uint32(len(buf))
	}
	var n uint32
	err := syscall.DeviceIoControl(w.h, ioctlScsiPassThroughDirect,
		(*byte)(unsafe.Pointer(&req)), uint32(unsafe.Sizeof(req)),
		(*byte)(unsafe.Pointer(&req)), uint32(unsafe.Sizeof(req)), &n, nil)
	runtime.KeepAlive(buf)
	if err != nil {
		return nil, &CommandFailed{Msg: fmt.Sprintf("CDB %#02x: pass-through: %v", cdb[0], err)}
	}
	if req.scsiStatus != 0 {
		return nil, &CommandFailed{Msg: fmt.Sprintf("CDB %#02x: SCSI status %#x, sense %x",
			cdb[0], req.scsiStatus, req.sense[:18])}
	}
	if dataIn > 0 {
		got := int(req.dataTransferLength)
		if got > len(buf) {
			got = len(buf)
		}
		return append([]byte(nil), buf[:got]...), nil
	}
	return nil, nil
}

// openIPodSCSI opens the iPod's drive for pass-through.
func openIPodSCSI(path string) (*winSCSI, error) {
	h, err := openDrive(path, syscall.GENERIC_READ|syscall.GENERIC_WRITE)
	if errors.Is(err, syscall.ERROR_ACCESS_DENIED) {
		return nil, ErrNeedAdmin
	}
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	return &winSCSI{h: h}, nil
}

// driveBytes is the drive's capacity (IOCTL_DISK_GET_LENGTH_INFO), or 0.
func driveBytes(h syscall.Handle) int64 {
	var length int64
	var n uint32
	if syscall.DeviceIoControl(h, ioctlDiskGetLengthInfo, nil, 0,
		(*byte)(unsafe.Pointer(&length)), 8, &n, nil) != nil {
		return 0
	}
	return length
}

// ReadSysInfoSG reads the iPod's SysInfoExtended through SCSI pass-through
// on its drive (Windows keeps its own driver, so nothing is disturbed).
// Needs administrator rights (ErrNeedAdmin).
func ReadSysInfoSG(path string) (DeviceInfo, []byte, error) {
	s, err := openIPodSCSI(path)
	if err != nil {
		return DeviceInfo{}, nil, err
	}
	defer syscall.CloseHandle(s.h)
	plist, err := SysInfo(s)
	if err != nil {
		return DeviceInfo{}, nil, err
	}
	info := ParseSysInfo(plist)
	info.DiskBytes = driveBytes(s.h)
	return info, plist, nil
}
