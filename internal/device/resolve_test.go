// SPDX-License-Identifier: GPL-3.0-or-later

package device

import "testing"

func TestResolveFirmware(t *testing.T) {
	if fw, err := ResolveFirmware(""); err != nil || fw != SupportedFirmwares[0] {
		t.Fatalf("default: got %q, %v", fw, err)
	}
	if fw, err := ResolveFirmware("2.0.4"); err != nil || fw != "2.0.4" {
		t.Fatalf("2.0.4: got %q, %v", fw, err)
	}
	if fw, err := ResolveFirmware("2.0.5"); err != nil || fw != "2.0.5" {
		t.Fatalf("2.0.5: got %q, %v", fw, err)
	}
	if fw, err := ResolveFirmware("2.0.1"); err != nil || fw != "2.0.1" {
		t.Fatalf("2.0.1: got %q, %v", fw, err)
	}
	for _, bad := range []string{"2.0.0", "1.3", "2.0.4 ", "latest"} {
		if _, err := ResolveFirmware(bad); err == nil {
			t.Fatalf("ResolveFirmware(%q) accepted an unsupported version", bad)
		}
	}
}

func TestIdentifyOFHonoursEnvAndFailsClosed(t *testing.T) {
	t.Setenv("WHEELHOUSE_FW", "")
	if fw, err := (&Device{}).IdentifyOF(); err != nil || fw != "2.0.4" {
		t.Fatalf("default: got %q, %v", fw, err)
	}
	t.Setenv("WHEELHOUSE_FW", "3.0")
	if _, err := (&Device{}).IdentifyOF(); err == nil {
		t.Fatal("IdentifyOF accepted unsupported WHEELHOUSE_FW")
	}
}
