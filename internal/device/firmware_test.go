// SPDX-License-Identifier: GPL-3.0-or-later

package device

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestFirmwarePins2_0_4 proves: given the IPSW path and bluewheel's
// firmware/2.0.4/firmware.json, wheelhouse can unpack the MSE, pull the
// encrypted osos out of it, and gate all three against the pins — the
// three byte-identical sha256s bluewheel pins. This is the whole
// "extract" step except for the on-device decrypt loop (which needs a
// real device; Stage 3).
func TestFirmwarePins2_0_4(t *testing.T) {
	bwRoot := os.Getenv("WHEELHOUSE_TEST_BLUEWHEEL_ROOT")
	ipsw := os.Getenv("WHEELHOUSE_TEST_IPSW_204")
	if bwRoot == "" || ipsw == "" {
		t.Skipf("set WHEELHOUSE_TEST_BLUEWHEEL_ROOT and WHEELHOUSE_TEST_IPSW_204 to run")
	}

	pins, err := LoadFirmwarePins(filepath.Join(bwRoot, "firmware/2.0.4/firmware.json"))
	if err != nil {
		t.Fatalf("LoadFirmwarePins: %v", err)
	}
	if pins.MSEName == "" || pins.MSESHA256 == "" || pins.OsosEncryptedSHA == "" {
		t.Fatalf("pins missing fields: %+v", pins)
	}

	mse, err := ExtractMSEFromIPSW(ipsw, pins.MSEName)
	if err != nil {
		t.Fatalf("ExtractMSEFromIPSW: %v", err)
	}
	if err := VerifyBytes("stock MSE", mse, pins.MSEBytes, pins.MSESHA256); err != nil {
		t.Fatalf("%v", err)
	}

	encOsos, err := ExtractFromMSE(mse, "osos", true)
	if err != nil {
		t.Fatalf("ExtractFromMSE osos: %v", err)
	}
	if err := VerifyBytes("encrypted osos (with trailer)", encOsos, pins.OsosEncryptedBytes,
		pins.OsosEncryptedSHA); err != nil {
		t.Fatalf("%v", err)
	}

	t.Logf("MSE %s: %d bytes, sha256 %s", pins.MSEName, len(mse), pins.MSESHA256)
	t.Logf("encrypted osos: %d bytes, sha256 %s", len(encOsos), pins.OsosEncryptedSHA)
}

// TestIPSWMatchesEmbeddedPins is the same check for every supported
// firmware, against the pins built into wheelhouse: set
// WHEELHOUSE_TEST_IPSW_<fw without dots> (e.g. WHEELHOUSE_TEST_IPSW_112).
func TestIPSWMatchesEmbeddedPins(t *testing.T) {
	t.Setenv("WHEELHOUSE_FIRMWARE_JSON", "")
	ran := 0
	for _, fw := range SupportedFirmwares {
		ipsw := os.Getenv("WHEELHOUSE_TEST_IPSW_" + strings.ReplaceAll(fw, ".", ""))
		if ipsw == "" {
			continue
		}
		t.Run(fw, func(t *testing.T) {
			pins, err := PinsFor(fw)
			if err != nil {
				t.Fatal(err)
			}
			if filepath.Base(ipsw) != pins.IPSWName {
				t.Fatalf("IPSW %s, pins expect %s", filepath.Base(ipsw), pins.IPSWName)
			}
			mse, err := ExtractMSEFromIPSW(ipsw, pins.MSEName)
			if err != nil {
				t.Fatal(err)
			}
			if err := VerifyBytes("stock MSE", mse, pins.MSEBytes, pins.MSESHA256); err != nil {
				t.Fatal(err)
			}
			enc, err := ExtractFromMSE(mse, "osos", true)
			if err != nil {
				t.Fatal(err)
			}
			if err := VerifyBytes("encrypted osos", enc, pins.OsosEncryptedBytes, pins.OsosEncryptedSHA); err != nil {
				t.Fatal(err)
			}
		})
		ran++
	}
	if ran == 0 {
		t.Skip("set WHEELHOUSE_TEST_IPSW_204 / WHEELHOUSE_TEST_IPSW_112")
	}
}
