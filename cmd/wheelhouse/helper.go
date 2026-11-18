// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"errors"
	"os"
	"os/signal"
	"syscall"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/helper"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/platform"
)

// keepRunningWithoutReader: a front end reading our stdout may go away
// (closed, crashed) in the middle of a flash. Writing to the closed pipe
// must then fail quietly instead of killing wheelhouse with SIGPIPE: the
// flash finishes, and the iPod is never left half-written.
func keepRunningWithoutReader() {
	signal.Notify(make(chan os.Signal, 1), syscall.SIGPIPE)
}

// runHelper is `wheelhouse helper`, which the GUI starts through pkexec.
func runHelper(cacheDir string) error {
	if os.Geteuid() != 0 {
		return errors.New("run by the GUI through pkexec, as root")
	}
	keepRunningWithoutReader()
	if cacheDir != "" {
		platform.SetUserCacheDir(cacheDir)
	}
	return helper.ServeStdio(os.Stdin, os.Stdout, helper.DefaultOps())
}
