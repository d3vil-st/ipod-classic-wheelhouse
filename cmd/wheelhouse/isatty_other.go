// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !linux && !darwin

package main

import "os"

// isTerminal falls back to a character-device check off Linux (the
// device layer is Linux-only today, so this only gates usage errors).
func isTerminal(f *os.File) bool {
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}
