// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package platform

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

// UdevRulePath is where InstallUSBRule writes the rule.
var UdevRulePath = "/etc/udev/rules.d/70-wheelhouse.rules"

// UdevRule tags the iPod Classic's DFU and disk-mode devices "uaccess",
// and in disk mode its SCSI generic node too (read-only INQUIRY of its
// SysInfo while the desktop keeps it mounted): systemd-logind then gives
// the user at the seat access, so wheelhouse itself never needs root.
const UdevRule = `# wheelhouse: let the logged-in user reach the iPod Classic over USB
# (DFU 05ac:1223, disk mode 05ac:1261, Screen Sharing 05ac:1362, and Apple's
# recovery loader 05ac:1241, 1245, 1247, 1250 that a restore from DFU runs),
# and read its device information through the iPod's SCSI generic node.
# Remove this file to undo.
SUBSYSTEM=="usb", ATTR{idVendor}=="05ac", ATTR{idProduct}=="1223", TAG+="uaccess"
SUBSYSTEM=="usb", ATTR{idVendor}=="05ac", ATTR{idProduct}=="1261", TAG+="uaccess"
SUBSYSTEM=="usb", ATTR{idVendor}=="05ac", ATTR{idProduct}=="1362", TAG+="uaccess"
SUBSYSTEM=="usb", ATTR{idVendor}=="05ac", ATTR{idProduct}=="1241", TAG+="uaccess"
SUBSYSTEM=="usb", ATTR{idVendor}=="05ac", ATTR{idProduct}=="1245", TAG+="uaccess"
SUBSYSTEM=="usb", ATTR{idVendor}=="05ac", ATTR{idProduct}=="1247", TAG+="uaccess"
SUBSYSTEM=="usb", ATTR{idVendor}=="05ac", ATTR{idProduct}=="1250", TAG+="uaccess"
SUBSYSTEM=="scsi_generic", ATTRS{idVendor}=="05ac", ATTRS{idProduct}=="1261", TAG+="uaccess"
`

// iPodPIDs are the USB product IDs wheelhouse opens in every flow (DFU,
// disk mode); systemCoversIPod asks the system's rules about these.
var iPodPIDs = []string{"1223", "1261"}

// screenSharingPIDs are the iPod's own USB device in Screen Sharing (the
// remote plugin's mode of Settings > USB Mode), which the iPod Screen
// window opens: a connected one must be reachable too.
var screenSharingPIDs = []string{"1362"}

// recoveryPIDs are Apple's recovery loader's, which only a restore from DFU
// opens: a connected one must be reachable too.
var recoveryPIDs = []string{"1241", "1245", "1247", "1250"}

// CheckUSBAccess reports whether this user can open the iPod without root:
// root, or wheelhouse's rule installed, or the system's own rules already
// cover both USB modes (systemd tags media players "uaccess", and the
// hwdb lists the iPod Classic as one in DFU and disk mode). A connected
// iPod whose device node is not writable overrides all of that.
func CheckUSBAccess() USBAccess {
	if os.Geteuid() == 0 {
		return USBAccess{OK: true}
	}
	nodes := connectedIPodNodes()
	for _, node := range nodes {
		if syscall.Access(node, 2 /* W_OK */) != nil {
			return USBAccess{Reason: "no access to the connected iPod (" + node + ")"}
		}
	}
	if Sandbox() != "" {
		// The host's udev rules aren't visible from a sandbox: the
		// connected iPod's node permissions are all there is to go by.
		return USBAccess{OK: true}
	}
	have, err := os.ReadFile(UdevRulePath)
	if err == nil && bytes.Equal(have, []byte(UdevRule)) {
		return USBAccess{OK: true}
	}
	if systemCoversIPod() {
		return USBAccess{OK: true}
	}
	switch {
	case err == nil:
		return USBAccess{Reason: UdevRulePath + " is out of date"}
	case errors.Is(err, os.ErrNotExist):
		return USBAccess{Reason: "the udev rule that gives you access to the iPod is not installed"}
	default:
		return USBAccess{Reason: fmt.Sprintf("cannot read %s: %v", UdevRulePath, err)}
	}
}

// connectedIPodNodes lists /dev/bus/usb nodes of iPods on the bus now.
var connectedIPodNodes = func() []string {
	var nodes []string
	dirs, _ := filepath.Glob("/sys/bus/usb/devices/*")
	for _, d := range dirs {
		read := func(name string) string {
			b, _ := os.ReadFile(filepath.Join(d, name))
			return strings.TrimSpace(string(b))
		}
		pid := read("idProduct")
		if read("idVendor") != "05ac" || !(slices.Contains(iPodPIDs, pid) || slices.Contains(recoveryPIDs, pid) ||
			slices.Contains(screenSharingPIDs, pid)) {
			continue
		}
		bus, err1 := strconv.Atoi(read("busnum"))
		dev, err2 := strconv.Atoi(read("devnum"))
		if err1 == nil && err2 == nil {
			nodes = append(nodes, fmt.Sprintf("/dev/bus/usb/%03d/%03d", bus, dev))
		}
	}
	return nodes
}

// systemCoversIPod reports whether systemd's uaccess rule for media
// players applies to both iPod USB modes on this system.
var systemCoversIPod = func() bool {
	rules := false
	for _, dir := range []string{"/usr/lib/udev/rules.d", "/lib/udev/rules.d", "/etc/udev/rules.d"} {
		if b, err := os.ReadFile(filepath.Join(dir, "70-uaccess.rules")); err == nil &&
			bytes.Contains(b, []byte(`ENV{ID_MEDIA_PLAYER}=="?*"`)) {
			rules = true
		}
	}
	if !rules {
		return false
	}
	for _, pid := range iPodPIDs {
		out, err := exec.Command("systemd-hwdb", "query", "usb:v05ACp"+pid).Output()
		if err != nil || !bytes.Contains(out, []byte("ID_MEDIA_PLAYER=")) {
			return false
		}
	}
	return true
}

// InstallUSBRule writes the rule and reloads udev. It needs root; see
// InstallUSBRuleWithPrompt for the unprivileged path.
func InstallUSBRule() error {
	if os.Geteuid() != 0 {
		return errors.New("installing the udev rule needs root")
	}
	if err := writeRule(UdevRulePath); err != nil {
		return err
	}
	for _, args := range [][]string{
		{"control", "--reload-rules"},
		{"trigger", "--subsystem-match=usb", "--attr-match=idVendor=05ac"},
		{"trigger", "--subsystem-match=scsi_generic"},
	} {
		if out, err := exec.Command("udevadm", args...).CombinedOutput(); err != nil {
			return fmt.Errorf("udevadm %s: %v: %s", args[0], err, bytes.TrimSpace(out))
		}
	}
	return nil
}

func writeRule(path string) error {
	if have, err := os.ReadFile(path); err == nil && bytes.Equal(have, []byte(UdevRule)) {
		return nil
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(UdevRule), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// RemoveUSBRule deletes the rule (if it is there) and reloads udev. It
// needs root; see RemoveUSBRuleWithPrompt.
func RemoveUSBRule() error {
	if os.Geteuid() != 0 {
		return errors.New("removing the udev rule needs root")
	}
	if err := os.Remove(UdevRulePath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if out, err := exec.Command("udevadm", "control", "--reload-rules").CombinedOutput(); err != nil {
		return fmt.Errorf("udevadm control: %v: %s", err, bytes.TrimSpace(out))
	}
	return nil
}

// USBRuleInstalled reports whether wheelhouse's rule is on this system
// (as far as this process can see: not from inside a sandbox).
func USBRuleInstalled() bool {
	_, err := os.Stat(UdevRulePath)
	return err == nil
}

// InstallUSBRuleWithPrompt runs `<this program> setup-usb` as root through
// pkexec, which asks for the administrator password (a dialog on a
// desktop, a prompt in a terminal). Already root: installs directly.
func InstallUSBRuleWithPrompt() error {
	if os.Geteuid() == 0 && Sandbox() == "" {
		return InstallUSBRule()
	}
	return runAsRoot("setup-usb")
}

// RemoveUSBRuleWithPrompt is InstallUSBRuleWithPrompt's undo:
// `<this program> setup-usb --remove` through pkexec.
func RemoveUSBRuleWithPrompt() error {
	if !USBRuleInstalled() {
		return nil
	}
	if os.Geteuid() == 0 && Sandbox() == "" {
		return RemoveUSBRule()
	}
	return runAsRoot("setup-usb", "--remove")
}

func runAsRoot(args ...string) error {
	cmd, err := RootSelf(args...)
	if err != nil {
		return err
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("pkexec: %w (cancelled, or the password was not accepted)", err)
	}
	return nil
}

// ErrNoPkexec means this system has no pkexec to ask for the
// administrator password with.
var ErrNoPkexec = errors.New("pkexec not found; run wheelhouse with sudo instead")

// RootSelf is the command that runs this program as root with args. On
// Linux it goes through pkexec, which asks for the administrator password
// (a dialog on a desktop, a prompt in a terminal); nothing on the system
// changes.
func RootSelf(args ...string) (*exec.Cmd, error) {
	if Sandbox() != "" {
		return nil, ErrSandboxed
	}
	pkexec, err := exec.LookPath("pkexec")
	if err != nil {
		return nil, ErrNoPkexec
	}
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	return exec.Command(pkexec, append([]string{self}, args...)...), nil
}

// CanAskForRoot reports whether wheelhouse can run its privileged part
// through pkexec here (not in a sandbox, pkexec installed).
func CanAskForRoot() bool {
	_, err := RootSelf()
	return err == nil
}

// ManualAccessSteps are the host commands that give the user access to
// the iPod when wheelhouse can't do it itself (a sandbox, or no pkexec).
// RemoveAccessSteps undoes them.
func ManualAccessSteps() string {
	if Sandbox() == "snap" {
		// The snap's own root service reaches the iPod (wheelhouse serve);
		// it only needs its interfaces, not a udev rule.
		return "sudo snap connect wheelhouse:raw-usb\n" +
			"sudo snap connect wheelhouse:hardware-observe\n" +
			"sudo snap connect wheelhouse:block-devices\n" +
			"sudo snap connect wheelhouse:polkit\n"
	}
	return "sudo tee " + UdevRulePath + " <<'EOF'\n" + UdevRule + "EOF\n" +
		"sudo udevadm control --reload-rules\n" +
		"sudo udevadm trigger --subsystem-match=usb --attr-match=idVendor=05ac\n" +
		"sudo udevadm trigger --subsystem-match=scsi_generic\n"
}

// RemoveAccessSteps are the host commands that undo ManualAccessSteps'
// udev rule.
func RemoveAccessSteps() string {
	return "sudo rm -f " + UdevRulePath + "\n" +
		"sudo udevadm control --reload-rules\n"
}
