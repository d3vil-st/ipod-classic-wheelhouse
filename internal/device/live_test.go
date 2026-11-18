// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux && cgo

package device

import (
	"fmt"
	"os"
	"testing"
	"time"
)

// TestLiveDecryptOsos2_0_4Golden is the device-side golden: with a
// real iPod in DFU (Menu+Select), reproduce bluewheel's third pin —
// the decrypted plaintext osos sha256 f4368251… — straight from the
// IPSW the device decrypts for us. Skipped unless the dev explicitly
// sets WHEELHOUSE_TEST_LIVE_DEVICE=1; the three env vars below select
// the firmware.json and the IPSW cache.
//
// Expected behaviour on a connected 6G/6.5G/7G Classic:
//
//	WaitDFU -> OpenVIDPID 05ac:1223 and Claim(0)
//	Haxdfu  -> EnsureHaxedDFU (CallPayload the 304-byte haxdfu payload)
//	DownloadFirmware(2.0.4)
//	        -> DownloadIPSW (cached under WHEELHOUSE_IPSW_CACHE)
//	        -> ExtractMSEFromIPSW  pins match firmware.json
//	        -> ExtractFromMSE(osos)
//	        -> DecryptIMG1 (CBC-chained 0x40-in / 0x30-out loop; ~5 min
//	                        for the ~10 MB body on a Classic)
//	        -> VerifyBytes against firmware.json's osos pin
//
// If this passes on-device, every piece of the wind3x subset is
// device-verified in Go — matching the bluewheel ec1f24a result.
func TestLiveDecryptOsos2_0_4Golden(t *testing.T) {
	if os.Getenv("WHEELHOUSE_TEST_LIVE_DEVICE") != "1" {
		t.Skip("set WHEELHOUSE_TEST_LIVE_DEVICE=1 and connect an iPod in DFU to run")
	}
	bwRoot := os.Getenv("WHEELHOUSE_TEST_BLUEWHEEL_ROOT")
	if bwRoot == "" {
		t.Skip("set WHEELHOUSE_TEST_BLUEWHEEL_ROOT (for firmware.json pins)")
	}
	// Point the device methods at bluewheel's firmware.json for the pins.
	t.Setenv("WHEELHOUSE_FIRMWARE_JSON", bwRoot+"/firmware/2.0.4/firmware.json")

	d, err := WaitDFU(30*time.Second, nil)
	if err != nil {
		t.Fatalf("WaitDFU: %v", err)
	}
	defer d.Close()

	if err := d.Haxdfu(); err != nil {
		t.Fatalf("Haxdfu: %v", err)
	}
	fw, err := d.IdentifyOF()
	if err != nil {
		t.Fatalf("IdentifyOF: %v", err)
	}
	t.Logf("firmware: %s", fw)

	in, err := d.DownloadFirmware(fw, nil, func(p float64) {
		fmt.Fprintf(os.Stderr, "\rdecrypt %3d%%", int(p*100))
	})
	fmt.Fprintln(os.Stderr)
	if err != nil {
		t.Fatalf("DownloadFirmware: %v", err)
	}
	mse, osos := in.MSE, in.Osos
	// All three pins verified inside DownloadFirmware; log the result
	// so a run captures what bluewheel's build.py would see.
	t.Logf("MSE = %d bytes, decrypted osos = %d bytes", len(mse), len(osos))
	if len(osos) != 10_599_920 {
		t.Fatalf("decrypted osos length = %d; want 10,599,920", len(osos))
	}
	fmt.Fprintln(os.Stderr, "live-device test green — the three bluewheel pins reproduce in Go")
}

// TestLiveDataView reads, and only reads, a connected iPod classic's disk
// as the host sees it in disk mode: its size (READ CAPACITY), what is at
// its start (ProbeData), that it is the music partition's area
// (CheckDataView) and the firmware partition's size. For a disk formatted
// by WheelHouse it shows what the iPod made of it. It takes over the
// iPod's USB connection while it runs: unmount the iPod first.
func TestLiveDataView(t *testing.T) {
	if os.Getenv("WHEELHOUSE_TEST_LIVE_DEVICE") != "1" {
		t.Skip("set WHEELHOUSE_TEST_LIVE_DEVICE=1 and connect an iPod in disk mode to run")
	}
	d := &Device{Log: func(s string) { t.Log(s) }}
	if err := d.WaitDiskMode(); err != nil {
		t.Fatalf("WaitDiskMode: %v", err)
	}
	defer d.Close()
	g, err := DataGeometry(d.disk)
	if err != nil {
		t.Fatalf("DataGeometry: %v", err)
	}
	t.Logf("disk: %d blocks of %d bytes (%.1f GB)", g.Blocks, g.BlockSize, float64(g.Bytes())/1e9)
	c, err := d.ProbeData()
	if err != nil {
		t.Fatalf("ProbeData: %v", err)
	}
	t.Logf("start of the disk: blank %v, %q", c.Blank, c.What)
	if err := d.CheckDataView(nil); err != nil {
		t.Errorf("CheckDataView: %v", err)
	}
	size, err := FirmwarePartitionSize(d.disk)
	if err != nil {
		t.Fatalf("FirmwarePartitionSize: %v", err)
	}
	t.Logf("firmware partition: %d KiB", size)
}
