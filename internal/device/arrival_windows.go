// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package device

import (
	"fmt"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

// connectedFor is how long the USB device vid:pid has been attached, from
// Windows' own record of its last arrival (DEVPKEY_Device_LastArrivalDate,
// Windows 8 and later), so the disk-mode settle waits only what is left of
// it, as on Linux. ok is false when Windows doesn't say, or there is more
// than one such device: the caller waits the full time.
func connectedFor(vid, pid uint16) (age time.Duration, ok bool) {
	arrived, n := lastArrival(vid, pid)
	if n != 1 {
		return 0, false
	}
	age = time.Since(arrived)
	if age < 0 || age > 30*24*time.Hour {
		return 0, false // a clock change, or not a time: don't trust it
	}
	return age, true
}

var (
	procSetupDiGetClassDevsWAll   = setupapiDLL.NewProc("SetupDiGetClassDevsW")
	procSetupDiEnumDeviceInfo     = setupapiDLL.NewProc("SetupDiEnumDeviceInfo")
	procSetupDiGetDeviceInstanceW = setupapiDLL.NewProc("SetupDiGetDeviceInstanceIdW")
	procSetupDiGetDevicePropertyW = setupapiDLL.NewProc("SetupDiGetDevicePropertyW")
	procSetupDiDestroyInfoList    = setupapiDLL.NewProc("SetupDiDestroyDeviceInfoList")
	setupapiDLL                   = syscall.NewLazyDLL("setupapi.dll")
)

const (
	digcfPresentAll  = 0x02
	digcfAllClasses  = 0x04
	devpropTypeFTime = 0x10 // DEVPROP_TYPE_FILETIME
)

// spDevinfoData is SP_DEVINFO_DATA.
type spDevinfoData struct {
	Size     uint32
	Class    [16]byte
	DevInst  uint32
	Reserved uintptr
}

// devpropKey is DEVPROPKEY.
type devpropKey struct {
	Fmtid [16]byte
	Pid   uint32
}

// devpkeyLastArrivalDate is DEVPKEY_Device_LastArrivalDate:
// {83da6326-97a6-4088-9453-a1923f573b29}, 102.
var devpkeyLastArrivalDate = devpropKey{
	Fmtid: [16]byte{0x26, 0x63, 0xda, 0x83, 0xa6, 0x97, 0x88, 0x40, 0x94, 0x53, 0xa1, 0x92, 0x3f, 0x57, 0x3b, 0x29},
	Pid:   102,
}

// lastArrival is the last arrival time of the present USB devices vid:pid
// (the latest of them) and how many there are.
func lastArrival(vid, pid uint16) (time.Time, int) {
	enum, _ := syscall.UTF16PtrFromString("USB")
	set, _, _ := procSetupDiGetClassDevsWAll.Call(0, uintptr(unsafe.Pointer(enum)), 0,
		digcfPresentAll|digcfAllClasses)
	if set == uintptr(syscall.InvalidHandle) {
		return time.Time{}, 0
	}
	defer procSetupDiDestroyInfoList.Call(set)
	want := fmt.Sprintf(`USB\VID_%04X&PID_%04X\`, vid, pid)
	var latest time.Time
	n := 0
	for i := 0; ; i++ {
		info := spDevinfoData{}
		info.Size = uint32(unsafe.Sizeof(info))
		if ok, _, _ := procSetupDiEnumDeviceInfo.Call(set, uintptr(i), uintptr(unsafe.Pointer(&info))); ok == 0 {
			break
		}
		var id [256]uint16
		if ok, _, _ := procSetupDiGetDeviceInstanceW.Call(set, uintptr(unsafe.Pointer(&info)),
			uintptr(unsafe.Pointer(&id[0])), uintptr(len(id)), 0); ok == 0 {
			continue
		}
		if !strings.HasPrefix(strings.ToUpper(syscall.UTF16ToString(id[:])), want) {
			continue
		}
		n++
		var typ uint32
		var ft syscall.Filetime
		if ok, _, _ := procSetupDiGetDevicePropertyW.Call(set, uintptr(unsafe.Pointer(&info)),
			uintptr(unsafe.Pointer(&devpkeyLastArrivalDate)), uintptr(unsafe.Pointer(&typ)),
			uintptr(unsafe.Pointer(&ft)), unsafe.Sizeof(ft), 0, 0); ok == 0 || typ != devpropTypeFTime {
			continue
		}
		if t := time.Unix(0, ft.Nanoseconds()); t.After(latest) {
			latest = t
		}
	}
	if latest.IsZero() {
		return latest, 0
	}
	return latest, n
}
