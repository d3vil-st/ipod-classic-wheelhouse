// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package device

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

// sgIOHdr is struct sg_io_hdr (<scsi/sg.h>); Go lays it out as C does.
type sgIOHdr struct {
	interfaceID    int32
	dxferDirection int32
	cmdLen         uint8
	mxSbLen        uint8
	iovecCount     uint16
	dxferLen       uint32
	dxferp         uintptr
	cmdp           uintptr
	sbp            uintptr
	timeout        uint32
	flags          uint32
	packID         int32
	usrPtr         uintptr
	status         uint8
	maskedStatus   uint8
	msgStatus      uint8
	sbLenWr        uint8
	hostStatus     uint16
	driverStatus   uint16
	resid          int32
	duration       uint32
	info           uint32
}

const (
	sgIO          = 0x2285
	sgDxferFromDv = -3
)

// ErrNoIPodSG means no iPod is attached to the kernel's SCSI layer (not
// connected, in DFU mode, or claimed by wheelhouse's own USB access).
var ErrNoIPodSG = errors.New("no iPod disk attached to the system")

// FindIPodSG returns the SCSI generic node (/dev/sgN) of an iPod in disk
// mode, as the kernel's usb-storage driver presents it (the first, when
// there are several: callers refuse more than one iPod first).
func FindIPodSG() (string, error) {
	if nodes := FindIPodSGs(); len(nodes) > 0 {
		return nodes[0], nil
	}
	return "", ErrNoIPodSG
}

// FindIPodSGs lists the SCSI generic nodes of every iPod in disk mode
// (an iPod classic's or an iPod with video's).
func FindIPodSGs() []string {
	nodes, _ := filepath.Glob("/sys/class/scsi_generic/sg*")
	var out []string
	for _, n := range nodes {
		read := func(name string) string {
			b, _ := os.ReadFile(filepath.Join(n, "device", name))
			return strings.TrimSpace(string(b))
		}
		if read("vendor") == "Apple" && read("model") == "iPod" {
			out = append(out, "/dev/"+filepath.Base(n))
		}
	}
	return out
}

// ReadSysInfoSG reads the iPod's SysInfoExtended through the kernel's SCSI
// generic driver: the same INQUIRY pages as Device.Identify, but the
// usb-storage driver stays bound, so the iPod's disk stays mounted. Needs
// read access to the node (wheelhouse's udev rule grants it to the user at
// the seat; see platform.InstallUSBRule).
func ReadSysInfoSG(node string) (DeviceInfo, []byte, error) {
	f, err := os.Open(node)
	if err != nil {
		return DeviceInfo{}, nil, err
	}
	defer f.Close()
	info, plist, err := ReadSysInfoFile(f)
	if err == nil {
		info.DiskBytes = diskBytes(filepath.Base(node))
	}
	return info, plist, err
}

// ReadSysInfoFile reads SysInfoExtended through f, an open SCSI generic
// node or SCSI disk (SG_IO works on both; on a disk opened read-only the
// kernel allows INQUIRY without CAP_SYS_RAWIO, so a descriptor that
// UDisks2 hands an unprivileged GUI will do). DiskBytes is left 0.
func ReadSysInfoFile(f *os.File) (DeviceInfo, []byte, error) {
	inquiry := func(page uint8) ([]byte, error) {
		cdb := inquiryVPDCDB(page)
		data := make([]byte, vpdPageBytes)
		sense := make([]byte, 32)
		var pin runtime.Pinner
		pin.Pin(&cdb[0])
		pin.Pin(&data[0])
		pin.Pin(&sense[0])
		defer pin.Unpin()
		hdr := sgIOHdr{
			interfaceID:    'S',
			dxferDirection: sgDxferFromDv,
			cmdLen:         uint8(len(cdb)),
			mxSbLen:        uint8(len(sense)),
			dxferLen:       uint32(len(data)),
			dxferp:         uintptr(unsafe.Pointer(&data[0])),
			cmdp:           uintptr(unsafe.Pointer(&cdb[0])),
			sbp:            uintptr(unsafe.Pointer(&sense[0])),
			timeout:        10000,
		}
		if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), sgIO,
			uintptr(unsafe.Pointer(&hdr))); errno != 0 {
			return nil, fmt.Errorf("VPD page %#02x: SG_IO: %w", page, errno)
		}
		if hdr.status != 0 || hdr.hostStatus != 0 || hdr.driverStatus&^0x08 != 0 {
			return nil, fmt.Errorf("VPD page %#02x: SCSI status %#x host %#x driver %#x",
				page, hdr.status, hdr.hostStatus, hdr.driverStatus)
		}
		got := len(data) - int(hdr.resid)
		if got < 0 || got > len(data) {
			got = len(data)
		}
		return vpdPayload(page, data[:got])
	}
	plist, err := readSysInfo(inquiry)
	if err != nil {
		return DeviceInfo{}, nil, err
	}
	return ParseSysInfo(plist), plist, nil
}

// diskBytes is the size of the block device behind SCSI generic node sg
// (sysfs counts 512-byte sectors), or 0.
func diskBytes(sg string) int64 {
	blocks, _ := filepath.Glob(filepath.Join("/sys/class/scsi_generic", sg, "device", "block", "*", "size"))
	for _, p := range blocks {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var sectors int64
		if _, err := fmt.Sscan(strings.TrimSpace(string(b)), &sectors); err == nil {
			return sectors * 512
		}
	}
	return 0
}
