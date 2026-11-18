// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"errors"
	"net"
	"syscall"
)

var instanceLock net.Listener

// HoldInstanceLock makes this process the one wheelhouse that may use the
// iPod, until it exits, or returns ErrAlreadyRunning. The lock is a unix
// socket in the abstract namespace: one per network namespace, so it is
// the same for the user, root (sudo, pkexec) and a Flatpak or snap (they
// share the host's network), and the kernel drops it when the process
// ends, however it ends. Where it can't be taken for another reason, it
// does not stand in the way.
func HoldInstanceLock() error {
	if instanceLock != nil {
		return nil
	}
	l, err := net.Listen("unix", "@"+instanceName)
	if err != nil {
		if errors.Is(err, syscall.EADDRINUSE) {
			return ErrAlreadyRunning
		}
		return nil
	}
	instanceLock = l
	return nil
}
