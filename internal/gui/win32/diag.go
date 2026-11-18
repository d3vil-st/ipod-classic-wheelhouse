// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package win32

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/flow"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/version"
)

// The app's log, %LOCALAPPDATA%\WheelHouse\wheelhouse.log (the previous
// run's in wheelhouse.prev.log): its start, every call into the iPod
// layer with its result and time, the flows' reports, and how it ended.
// A GUI program has no console, so a crash would otherwise leave no
// trace: Go's crash report (any goroutine; also an exception in C code)
// goes into the same file (debug.SetCrashOutput), and a panic in the
// window's code is also shown in a message box (recoverCrash).
var (
	diagMu   sync.Mutex
	diagFile *os.File
	diagPath string
)

// openDiag starts the log; without one (no writable folder) diag is a
// no-op.
func openDiag() {
	dir := os.Getenv("LOCALAPPDATA")
	if dir == "" {
		dir = os.TempDir()
	}
	dir = filepath.Join(dir, "WheelHouse")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	path := filepath.Join(dir, "wheelhouse.log")
	_ = os.Rename(path, filepath.Join(dir, "wheelhouse.prev.log"))
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return
	}
	diagFile, diagPath = f, path
	_ = debug.SetCrashOutput(f, debug.CrashOptions{})
	exe, _ := os.Executable()
	diag("WheelHouse %s (%s/%s, %s), %s", version.String(), runtime.GOOS, runtime.GOARCH,
		runtime.Version(), exe)
}

// diag writes one line (or a few) to the log, with the time.
func diag(format string, args ...any) {
	diagMu.Lock()
	defer diagMu.Unlock()
	if diagFile == nil {
		return
	}
	text := strings.TrimRight(fmt.Sprintf(format, args...), "\n")
	fmt.Fprintf(diagFile, "%s %s\n", time.Now().Format("15:04:05.000"), text)
}

// recoverCrash, deferred in the window's code (Run: message 0; wndProc:
// the message it handles), logs a panic with its stack, shows it, and ends
// the program (its state is unknown from here on).
func recoverCrash(message uint32) {
	r := recover()
	if r == nil {
		return
	}
	stack := string(debug.Stack())
	diag("PANIC (window message 0x%x): %v\n%s", message, r, stack)
	text := fmt.Sprintf("WheelHouse stopped because of an error:\n\n%v\n\n", r)
	if diagPath != "" {
		text += "The details are in " + diagPath + ". Please send that file along when you report it."
	}
	messageBox(0, "WheelHouse stopped", text, mbIconError)
	os.Exit(2)
}

// logged is be with every call into the iPod layer logged: what was
// asked, what came back, and how long it took.
func logged(be backend) backend {
	timed := func(name string) func(format string, args ...any) {
		start := time.Now()
		diag("%s…", name)
		return func(format string, args ...any) {
			diag("%s: "+format+" (%s)", append(append([]any{name}, args...),
				time.Since(start).Round(time.Millisecond))...)
		}
	}
	out := be
	out.present = func() (bool, bool) {
		done := timed("present")
		disk, dfu := be.present()
		done("disk mode %v, DFU %v", disk, dfu)
		return disk, dfu
	}
	out.several = func() string {
		done := timed("several")
		msg := be.several()
		done("%q", msg)
		return msg
	}
	out.info = func() (device.DeviceInfo, error) {
		done := timed("info")
		info, err := be.info()
		if err != nil {
			done("error: %v", err)
		} else {
			done("%s", info.String())
		}
		return info, err
	}
	out.detect = func(ui flow.UI) (device.DeviceInfo, error) {
		done := timed("detect")
		info, err := be.detect(ui)
		done("%s, error %v", info.String(), err)
		return info, err
	}
	out.install = func(ui flow.UI, fw, profile, guid string) error {
		done := timed(fmt.Sprintf("install (firmware %q, profile %q, guid %q)", fw, profile, guid))
		err := be.install(ui, fw, profile, guid)
		done("error %v", err)
		return err
	}
	out.update = func(ui flow.UI, fw, profile string, freebooted bool) error {
		done := timed(fmt.Sprintf("update (firmware %q, profile %q, freebooted %v)", fw, profile, freebooted))
		err := be.update(ui, fw, profile, freebooted)
		done("error %v", err)
		return err
	}
	out.restore = func(ui flow.UI) error {
		done := timed("restore")
		err := be.restore(ui)
		done("error %v", err)
		return err
	}
	return out
}
