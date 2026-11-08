// SPDX-License-Identifier: GPL-3.0-only

package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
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

// stdinIsTerminal reports whether stdin is an interactive terminal.
func stdinIsTerminal() bool { return isTerminal(os.Stdin) }
