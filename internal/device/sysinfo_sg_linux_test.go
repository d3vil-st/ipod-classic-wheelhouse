// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package device

import (
	"os"
	"testing"
)

// TestLiveSysInfoSG reads a connected iPod's SysInfoExtended through the
// kernel's SCSI generic driver (read-only INQUIRY; the iPod stays mounted).
// WHEELHOUSE_TEST_LIVE_SG=1 and read access to its /dev/sgN.
func TestLiveSysInfoSG(t *testing.T) {
	if os.Getenv("WHEELHOUSE_TEST_LIVE_SG") == "" {
		t.Skip("set WHEELHOUSE_TEST_LIVE_SG=1 with an iPod connected in disk mode")
	}
	node, err := FindIPodSG()
	if err != nil {
		t.Fatal(err)
	}
	info, plist, err := ReadSysInfoSG(node)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s: %s", node, info)
	t.Logf("%d plist bytes:\n%s", len(plist), plist)
	if info.UpdaterFamilyID < 0 || info.SerialNumber == "" {
		t.Fatalf("incomplete: %+v", info)
	}
}
