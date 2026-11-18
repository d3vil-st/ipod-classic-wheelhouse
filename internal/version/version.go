// SPDX-License-Identifier: GPL-3.0-or-later

// Package version is wheelhouse's version: the git tag it was built from
// (without the "v"), as scripts/version.sh works it out.
package version

import (
	"runtime/debug"
	"strings"
)

// Version is set at build time:
//
//	go build -ldflags "-X github.com/d3vil-st/ipod-classic-wheelhouse/internal/version.Version=$(scripts/version.sh)"
var Version string

// String is Version, else the module version Go stamped from git (a plain
// go build in a checkout at a tag), else "dev".
func String() string {
	if Version != "" {
		return Version
	}
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		return strings.TrimPrefix(bi.Main.Version, "v")
	}
	return "dev"
}
