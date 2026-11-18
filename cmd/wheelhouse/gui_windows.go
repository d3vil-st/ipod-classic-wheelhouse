// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows && wingui

package main

import win32ui "github.com/d3vil-st/ipod-classic-wheelhouse/internal/gui/win32"

// The Windows GUI build (scripts/windows-build.ps1): -tags wingui, linked
// as a GUI program (-H windowsgui), with tools/winres's manifest asking
// for administrator rights.
func runGUI() int { return win32ui.Run() }
