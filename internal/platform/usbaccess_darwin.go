// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"unsafe"
)

// On macOS only root may take the iPod's USB interfaces from the system's
// own drivers (libusb captures the device, as Windows needs an
// administrator). wheelhouse runs as the user and asks for the
// administrator password when it needs the iPod (RootSelf): nothing on the
// system changes, and there is no rule to install.

// UdevRulePath: there is no rule on macOS.
var UdevRulePath = ""

// CheckUSBAccess: root reaches the iPod; anyone else is asked for the
// password when the iPod is needed.
func CheckUSBAccess() USBAccess {
	if os.Geteuid() == 0 {
		return USBAccess{OK: true}
	}
	return USBAccess{Reason: "macOS lets only the administrator take over the iPod's USB " +
		"connection; wheelhouse asks for the password when it needs the iPod"}
}

// InstallUSBRule: no rule on macOS.
func InstallUSBRule() error { return ErrUnsupported }

// InstallUSBRuleWithPrompt: no rule on macOS.
func InstallUSBRuleWithPrompt() error { return ErrUnsupported }

// RemoveUSBRule: no rule on macOS.
func RemoveUSBRule() error { return ErrUnsupported }

// RemoveUSBRuleWithPrompt: nothing to remove.
func RemoveUSBRuleWithPrompt() error { return nil }

// USBRuleInstalled: never.
func USBRuleInstalled() bool { return false }

// ManualAccessSteps: none on macOS.
func ManualAccessSteps() string { return "" }

// RemoveAccessSteps: none on macOS.
func RemoveAccessSteps() string { return "" }

// AskPassEnv marks this program's runs as sudo's password helper
// (SUDO_ASKPASS): main checks it first and calls AskPass.
const AskPassEnv = "WHEELHOUSE_ASKPASS"

// RootSelf is the command that runs this program as root with args,
// through sudo: in a terminal sudo asks there; otherwise (the app) it asks
// through a password dialog this program shows (AskPass).
func RootSelf(args ...string) (*exec.Cmd, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	sudo := "/usr/bin/sudo"
	if stdinIsTerminal() {
		return exec.Command(sudo, append([]string{self}, args...)...), nil
	}
	cmd := exec.Command(sudo, append([]string{"-A", self}, args...)...)
	cmd.Env = append(os.Environ(), "SUDO_ASKPASS="+self, AskPassEnv+"=1")
	return cmd, nil
}

// ErrNoPkexec: sudo is always there on macOS; kept for the shared code.
var ErrNoPkexec = errors.New("sudo not found")

// CanAskForRoot: always, through sudo.
func CanAskForRoot() bool {
	_, err := os.Stat("/usr/bin/sudo")
	return err == nil
}

// AskPass is the password dialog sudo runs (SUDO_ASKPASS): it shows
// macOS's own dialog through osascript and prints the answer for sudo.
// Returns the exit status.
func AskPass() int {
	script := `display dialog "WheelHouse needs your password to take over the iPod's USB connection ` +
		`(macOS allows that only to an administrator)." default answer "" with hidden answer ` +
		`with title "WheelHouse" with icon caution buttons {"Cancel", "OK"} default button "OK"
text returned of result`
	out, err := exec.Command("/usr/bin/osascript", "-e", script).Output()
	if err != nil {
		return 1 // cancelled
	}
	_, _ = os.Stdout.Write(out)
	return 0
}

func stdinIsTerminal() bool {
	var t syscall.Termios
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, os.Stdin.Fd(),
		uintptr(syscall.TIOCGETA), uintptr(unsafe.Pointer(&t)))
	return errno == 0
}
