// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !darwin

package main

// elevate: only macOS reruns commands as root (Linux asks through the
// GUI's helper or sudo; Windows runs the app elevated).
func elevate(bool) {}
