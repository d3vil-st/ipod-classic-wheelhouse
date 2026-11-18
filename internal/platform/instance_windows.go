// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"syscall"
	"unsafe"
)

var instanceMutex uintptr

// HoldInstanceLock: a named mutex for this session, held until exit (see
// the Linux build).
func HoldInstanceLock() error {
	if instanceMutex != 0 {
		return nil
	}
	name, err := syscall.UTF16PtrFromString(`Local\` + instanceName)
	if err != nil {
		return nil
	}
	create := syscall.NewLazyDLL("kernel32.dll").NewProc("CreateMutexW")
	h, _, callErr := create.Call(0, 0, uintptr(unsafe.Pointer(name)))
	if h == 0 {
		return nil
	}
	const errorAlreadyExists = syscall.Errno(183)
	if callErr == errorAlreadyExists {
		syscall.CloseHandle(syscall.Handle(h))
		return ErrAlreadyRunning
	}
	instanceMutex = h
	return nil
}
