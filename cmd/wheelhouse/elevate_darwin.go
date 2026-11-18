// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/platform"
)

// sudo runs this program as its password dialog (SUDO_ASKPASS, see
// platform.RootSelf): show it and exit before anything else. Never as root
// (an environment kept through sudo must not turn the real run into one).
func init() {
	if os.Getenv(platform.AskPassEnv) == "1" && os.Geteuid() != 0 {
		os.Exit(platform.AskPass())
	}
}

// elevate reruns this command as root when it isn't (macOS lets only root
// take over the iPod's USB connection), and exits with its status. The
// password is asked for in the terminal, or by a dialog. With --json the
// events pass through, and a run that ends without its closing event (the
// password not given) gets one, so a front end always has an answer.
func elevate(jsonOut bool) {
	if os.Geteuid() == 0 {
		return
	}
	cmd, err := platform.RootSelf(os.Args[1:]...)
	if err != nil {
		fmt.Fprintln(os.Stderr, "wheelhouse:", err)
		os.Exit(1)
	}
	cmd.Stdin, cmd.Stderr = os.Stdin, os.Stderr
	// A stop (Ctrl-C, SIGTERM) is the root run's to decide (sudo relays
	// it): this process doesn't die of it, and passes on what it gets.
	sig := make(chan os.Signal, 2)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() {
		for s := range sig {
			if cmd.Process != nil {
				_ = cmd.Process.Signal(s)
			}
		}
	}()
	if !jsonOut {
		cmd.Stdout = os.Stdout
		os.Exit(exitCode(cmd.Run()))
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		fmt.Fprintln(os.Stderr, "wheelhouse:", err)
		os.Exit(1)
	}
	keepRunningWithoutReader()
	if err := cmd.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "wheelhouse:", err)
		os.Exit(1)
	}
	closed := false
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		line := sc.Bytes()
		var e struct{ Event string }
		if json.Unmarshal(line, &e) == nil && (e.Event == "done" || e.Event == "error") {
			closed = true
		}
		os.Stdout.Write(append(line, '\n'))
	}
	code := exitCode(cmd.Wait())
	if !closed && code != 0 {
		msg, _ := json.Marshal(map[string]string{"event": "error",
			"message": "the administrator password was not given or not accepted"})
		os.Stdout.Write(append(msg, '\n'))
	}
	os.Exit(code)
}

func exitCode(err error) int {
	var exit *exec.ExitError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &exit):
		return exit.ExitCode()
	}
	fmt.Fprintln(os.Stderr, "wheelhouse:", strings.TrimSpace(err.Error()))
	return 1
}
