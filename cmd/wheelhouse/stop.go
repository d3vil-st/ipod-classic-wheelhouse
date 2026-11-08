// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"bufio"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/flow"
)

// listenForStop lets the user stop a running flow where it writes nothing
// to the iPod (flow.Abort): Ctrl-C or SIGTERM, and in --json mode an
// "abort" line on stdin (the GUIs: killing the process would be unsafe
// while it writes). A stop refused while writing is reported through
// refused, and the flow carries on.
func listenForStop(stdinToo bool, refused func(string)) {
	ask := func() {
		if err := flow.Abort(); err != nil {
			refused(err.Error())
		}
	}
	sig := make(chan os.Signal, 2)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() {
		for range sig {
			ask()
		}
	}()
	if stdinToo {
		go func() {
			sc := bufio.NewScanner(os.Stdin)
			for sc.Scan() {
				if strings.TrimSpace(sc.Text()) == "abort" {
					ask()
				}
			}
		}()
	}
}
