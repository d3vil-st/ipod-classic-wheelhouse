// SPDX-License-Identifier: GPL-3.0-or-later

// Package platform holds the host-OS integration a front end needs around
// the flow: today, USB access for an unprivileged user on Linux.
package platform

import "errors"

// ErrUnsupported means the operation has no meaning on this OS.
var ErrUnsupported = errors.New("not supported on this system")

// ErrSandboxed means wheelhouse runs in a Flatpak or snap, which can't ask
// for the administrator password or change the host's device permissions
// (see ManualAccessSteps).
var ErrSandboxed = errors.New("a Flatpak or snap can't ask for the administrator password; " +
	"see \"How to allow…\" for what to run on this computer instead")

// USBAccess describes whether this user can reach the iPod over USB
// without root.
type USBAccess struct {
	OK     bool   // nothing to do
	Reason string // why not, for the UI ("" when OK)
}
