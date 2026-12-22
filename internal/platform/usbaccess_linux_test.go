// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package platform

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUSBRuleCheckAndWrite(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("CheckUSBAccess is always OK as root")
	}
	prev, prevCovers, prevNodes := UdevRulePath, systemCoversIPod, connectedIPodNodes
	t.Cleanup(func() { UdevRulePath, systemCoversIPod, connectedIPodNodes = prev, prevCovers, prevNodes })
	dir := t.TempDir()
	UdevRulePath = filepath.Join(dir, "70-wheelhouse.rules")
	systemCoversIPod = func() bool { return false }
	connectedIPodNodes = func() []string { return nil }

	if a := CheckUSBAccess(); a.OK || !strings.Contains(a.Reason, "not installed") {
		t.Fatalf("missing rule: got %+v", a)
	}
	if err := os.WriteFile(UdevRulePath, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if a := CheckUSBAccess(); a.OK || !strings.Contains(a.Reason, "out of date") {
		t.Fatalf("stale rule: got %+v", a)
	}
	if err := writeRule(UdevRulePath); err != nil {
		t.Fatal(err)
	}
	if a := CheckUSBAccess(); !a.OK {
		t.Fatalf("after write: got %+v", a)
	}
	if err := InstallUSBRule(); err == nil {
		t.Fatal("InstallUSBRule ran without root")
	}
	if err := os.Remove(UdevRulePath); err != nil {
		t.Fatal(err)
	}
	systemCoversIPod = func() bool { return true }
	if a := CheckUSBAccess(); !a.OK {
		t.Fatalf("system rules cover the iPod: got %+v", a)
	}
	// A connected iPod we cannot write to overrides the rules.
	locked := filepath.Join(dir, "node")
	if err := os.WriteFile(locked, nil, 0o444); err != nil {
		t.Fatal(err)
	}
	connectedIPodNodes = func() []string { return []string{locked} }
	if a := CheckUSBAccess(); a.OK || !strings.Contains(a.Reason, "no access") {
		t.Fatalf("unwritable node: got %+v", a)
	}
	for _, pid := range []string{"1223", "1261", "1362", "1241", "1245", "1247", "1250"} {
		if !strings.Contains(UdevRule, `ATTR{idProduct}=="`+pid+`", TAG+="uaccess"`) {
			t.Fatalf("rule lacks %s", pid)
		}
	}
	if !strings.Contains(UdevRule, `SUBSYSTEM=="scsi_generic", ATTRS{idVendor}=="05ac", ATTRS{idProduct}=="1261"`) {
		t.Fatal("rule lacks the disk-mode SCSI generic node")
	}
}
