// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"os"
	"syscall"
	"unsafe"
)

// isTerminal is a TCGETS probe: it succeeds only on a real TTY, unlike
// a ModeCharDevice check, which /dev/null also passes.
func isTerminal(f *os.File) bool {
	var t syscall.Termios
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(),
		uintptr(syscall.TCGETS), uintptr(unsafe.Pointer(&t)))
	return errno == 0
}
