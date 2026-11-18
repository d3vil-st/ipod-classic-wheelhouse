// SPDX-License-Identifier: GPL-3.0-or-later

package device

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestSysInfoFromVolume(t *testing.T) {
	dir := t.TempDir()
	prev := volumesDir
	volumesDir = dir
	defer func() { volumesDir = prev }()
	if _, err := FindIPodSG(); !errors.Is(err, ErrNoIPodSG) {
		t.Fatalf("no volume: %v", err)
	}
	vol := filepath.Join(dir, "MY IPOD")
	if err := os.MkdirAll(filepath.Dir(sysInfoPath(vol)), 0o755); err != nil {
		t.Fatal(err)
	}
	plist := `<key>SerialNumber</key><string>SER1</string><key>UpdaterFamilyID</key><integer>35</integer>`
	if err := os.WriteFile(sysInfoPath(vol), []byte(plist), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := FindIPodSG()
	if err != nil || got != vol {
		t.Fatalf("FindIPodSG = %q, %v", got, err)
	}
	info, _, err := ReadSysInfoSG(got)
	if err != nil || info.SerialNumber != "SER1" || info.UpdaterFamilyID != 35 || info.DiskBytes <= 0 {
		t.Fatalf("ReadSysInfoSG = %+v, %v", info, err)
	}
}
