// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/diskfmt"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/flow"
)

// errNotConfirmed is returned when the user (or a non-interactive caller
// without --yes) did not approve a flashing command.
var errNotConfirmed = errors.New("not confirmed — nothing was written to the iPod")

// confirmFlash guards every command that writes to the iPod. With --yes
// it proceeds silently. Otherwise it needs an interactive terminal on
// stdin and the literal answer "yes"; with no terminal it fails closed,
// so a stray script or CI job can never flash by accident.
func confirmFlash(in io.Reader, out io.Writer, interactive, yes bool, what string) error {
	if yes {
		return nil
	}
	if !interactive {
		return fmt.Errorf("%s writes to the iPod; stdin is not a terminal, pass --yes to confirm: %w",
			what, errNotConfirmed)
	}
	fmt.Fprintf(out, "%s will write to the iPod's flash.\nType \"yes\" to continue: ", what)
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && line == "" {
		return errNotConfirmed
	}
	if strings.TrimSpace(line) != "yes" {
		return errNotConfirmed
	}
	return nil
}

// promptUI is the text UI that can ask whether the music partition may be
// erased, or a blank disk formatted (flow.ErasePrompter): on a terminal, by
// the literal answer "yes" and, where there is a choice, the filesystem to
// format it with. Without a terminal the answer is no: --erase-data (or,
// for a blank disk, --format) is how a script allows it.
type promptUI struct {
	*flow.TextUI
	in          io.Reader
	out         io.Writer
	interactive bool
}

func (p promptUI) ConfirmErase(req flow.EraseRequest) (bool, diskfmt.FS) {
	p.Info(req.Text)
	flag, what := "--erase-data", "erase the music partition and go on"
	switch req.Kind {
	case flow.AskFormat:
		flag, what = "--format <fs>", "format it (anything else: go on without)"
	case flow.AskFixTable:
		flag, what = "--erase-data", "fix it (anything else: leave it)"
	}
	if !p.interactive {
		fmt.Fprintf(p.out, "stdin is not a terminal: pass %s to allow it.\n", flag)
		return false, ""
	}
	in := bufio.NewReader(p.in)
	fmt.Fprintf(p.out, "Type \"yes\" to %s: ", what)
	line, _ := in.ReadString('\n')
	if strings.TrimSpace(line) != "yes" {
		return false, ""
	}
	fs := req.Choices[0]
	if len(req.Choices) > 1 {
		names := make([]string, len(req.Choices))
		for i, c := range req.Choices {
			names[i] = string(c)
		}
		fmt.Fprintf(p.out, "Format it as %s (Enter: %s; FAT32 for iTunes on Windows, HFS+ for a Mac): ",
			strings.Join(names, " or "), fs)
		line, _ = in.ReadString('\n')
		if a := strings.TrimSpace(line); a != "" {
			chosen, err := diskfmt.ParseFS(a)
			if err != nil || !slices.Contains(req.Choices, chosen) {
				fmt.Fprintf(p.out, "%q is not one of them.\n", a)
				return false, ""
			}
			fs = chosen
		}
	}
	return true, fs
}

// stdinIsTerminal reports whether stdin is an interactive terminal.
func stdinIsTerminal() bool { return isTerminal(os.Stdin) }
