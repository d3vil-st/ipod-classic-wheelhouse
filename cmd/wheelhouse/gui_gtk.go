// SPDX-License-Identifier: GPL-3.0-only

//go:build gtk

package main

import gtkui "github.com/d3vil-st/ipod-classic-wheelhouse/internal/gui/gtk"

func runGUI() int { return gtkui.Run() }
