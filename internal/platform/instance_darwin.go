// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"errors"
	"os"
	"syscall"
)

var instanceLock *os.File

// HoldInstanceLock (see the Linux build): an flock on a file in /tmp,
// world-writable so the user and root (sudo) share it; the kernel drops
// the lock when the process ends, however it ends.
func HoldInstanceLock() error {
	if instanceLock != nil {
		return nil
	}
	path := "/tmp/" + instanceName + ".lock"
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o666)
	if err != nil {
		return nil // can't lock: don't stand in the way
	}
	_ = f.Chmod(0o666) // past the umask, for whoever comes next
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return ErrAlreadyRunning
		}
		return nil
	}
	instanceLock = f
	return nil
}
