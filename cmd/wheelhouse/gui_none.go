// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !gtk && !(windows && wingui)

package main

import (
	"fmt"
	"os"
)

// runGUI: this build has no GUI (build with scripts/gtk-build.sh for one, or
// -tags wingui on Windows).
func runGUI() int {
	fmt.Fprint(os.Stderr, usage)
	if len(os.Args) > 1 {
		fmt.Fprintln(os.Stderr, "\nthis build has no GUI; see scripts/gtk-build.sh")
	}
	return 2
}
