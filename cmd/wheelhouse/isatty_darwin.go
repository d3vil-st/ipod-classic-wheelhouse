// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"os"
	"syscall"
	"unsafe"
)

// isTerminal is a TIOCGETA probe (see the Linux build).
func isTerminal(f *os.File) bool {
	var t syscall.Termios
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(),
		uintptr(syscall.TIOCGETA), uintptr(unsafe.Pointer(&t)))
	return errno == 0
}
