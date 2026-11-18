// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux || darwin

package helper

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/platform"
)

// ErrCancelled means the user dismissed the password prompt (on macOS:
// or the password was not accepted).
var ErrCancelled = errors.New("the administrator password was not given")

// ErrNotAuthorized means polkit refused (wrong password, or a user who
// may not administer this computer).
var ErrNotAuthorized = errors.New("not authorized to manage the iPod")

// StartPkexec starts `<this program> helper` as root for this GUI session
// (platform.RootSelf: pkexec on Linux, sudo on macOS) and waits until the
// user has answered the password prompt. cacheDir is the GUI's own cache
// dir (the root side's environment doesn't say), so the root helper keeps
// the firmware where the user's later runs find it.
func StartPkexec(cacheDir string) (*Client, error) {
	cmd, err := platform.RootSelf("helper", "--cache-dir", cacheDir)
	if err != nil {
		return nil, err
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	end := func() error {
		stdin.Close()
		return cmd.Wait()
	}
	c, err := NewClient(stdout, stdin, end)
	if err == nil {
		return c, nil
	}
	werr := end()
	var exit *exec.ExitError
	if errors.As(werr, &exit) {
		switch {
		case runtime.GOOS == "darwin": // sudo: cancelled, or a wrong password
			return nil, ErrCancelled
		case exit.ExitCode() == 126: // pkexec: the dialog was dismissed
			return nil, ErrCancelled
		case exit.ExitCode() == 127: // pkexec: not authorized
			return nil, ErrNotAuthorized
		}
	}
	return nil, fmt.Errorf("starting the privileged helper: %w", err)
}
