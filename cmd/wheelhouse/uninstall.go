// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/platform"
)

// uninstall removes what wheelhouse put on this computer (see
// platform.Leftovers), and the program itself unless keepProgram. It
// lists everything first and asks, unless yes.
func uninstall(in io.Reader, out io.Writer, interactive, yes, keepProgram bool) error {
	items := platform.Leftovers()
	program, programOK := platform.Program()
	if keepProgram {
		programOK = false
	}
	pkg := platform.PackageRemoval()

	if len(items) == 0 && !programOK {
		fmt.Fprintln(out, "wheelhouse left nothing on this computer.")
	} else {
		fmt.Fprintln(out, "This removes:")
		for _, it := range items {
			fmt.Fprintf(out, "  %s\n    %s%s\n", it.What, it.Path, sizeNote(it))
		}
		if programOK {
			fmt.Fprintf(out, "  The program itself\n    %s\n", program)
		}
	}
	if len(items) > 0 || programOK {
		if !yes {
			if !interactive {
				return errors.New("stdin is not a terminal; pass --yes to confirm")
			}
			fmt.Fprint(out, "Remove these? [y/N] ")
			line, _ := bufio.NewReader(in).ReadString('\n')
			if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
				return errors.New("nothing was removed")
			}
		}
		if err := platform.RemoveLeftovers(items); err != nil {
			return err
		}
		if programOK {
			if err := os.Remove(program); err != nil {
				return fmt.Errorf("removing %s: %w", program, err)
			}
		}
		fmt.Fprintln(out, "Removed.")
	}
	if pkg != "" {
		fmt.Fprintf(out, "\nwheelhouse is installed as a %s; remove it with:\n\n%s",
			platform.PackageName(), indent(pkg))
	} else if !programOK && !keepProgram && runtime.GOOS == "windows" {
		// A running .exe can't delete itself.
		self := "this program"
		if exe, err := os.Executable(); err == nil {
			self = filepath.Base(exe)
		}
		fmt.Fprintf(out, "\nDelete %s, and the wheelhouse app if you have it, when you no longer need "+
			"them: nothing else of wheelhouse is left.\n", self)
	} else if !programOK && !keepProgram {
		fmt.Fprintln(out, "\nThis copy of wheelhouse belongs to a package or app folder: remove it there.")
	}
	return nil
}

func sizeNote(it platform.Leftover) string {
	note := ""
	if it.Bytes >= 1<<20 {
		note = fmt.Sprintf(" (%.0f MB)", float64(it.Bytes)/(1<<20))
	}
	if it.Root {
		note += " (asks for the administrator password)"
	}
	return note
}

func indent(s string) string {
	var b strings.Builder
	for _, line := range strings.Split(strings.TrimRight(s, "\n"), "\n") {
		b.WriteString("  " + line + "\n")
	}
	return b.String()
}
