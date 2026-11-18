// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import "os"

// Sandbox names the app sandbox wheelhouse runs in: "flatpak", "snap", or
// "" for none. Inside one, wheelhouse cannot install the host's udev rule
// (no pkexec, and the host's rules are not visible); ManualAccessSteps
// says what the user runs on the host instead.
func Sandbox() string {
	if _, err := os.Stat("/.flatpak-info"); err == nil {
		return "flatpak"
	}
	if os.Getenv("SNAP_NAME") != "" {
		return "snap"
	}
	return ""
}
