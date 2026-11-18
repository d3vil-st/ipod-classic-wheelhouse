// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !linux && !windows && !darwin

package platform

// HoldInstanceLock: not yet on this OS.
func HoldInstanceLock() error { return nil }
