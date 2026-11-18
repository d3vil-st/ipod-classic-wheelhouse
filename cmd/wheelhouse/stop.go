// SPDX-License-Identifier: GPL-3.0-or-later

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
//
// In --json mode stdin also carries the front end's answer to a confirm
// event (flow.JSONUI.ConfirmErase), of either kind: "erase-data" for yes
// (with the filesystem chosen: "erase-data hfsplus") or "keep-data" for
// no. Stdin closing is a no.
func listenForStop(json *flow.JSONUI, refused func(string)) {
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
	if json != nil {
		go func() {
			sc := bufio.NewScanner(os.Stdin)
			for sc.Scan() {
				switch f := strings.Fields(sc.Text()); {
				case len(f) == 1 && f[0] == "abort":
					ask()
				case len(f) >= 1 && f[0] == "erase-data":
					json.Answer(true, strings.Join(f[1:], ""))
				case len(f) == 1 && f[0] == "keep-data":
					json.Answer(false, "")
				}
			}
			json.NoAnswers()
		}()
	}
}
