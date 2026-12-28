// SPDX-License-Identifier: GPL-3.0-or-later

package device

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"hash/crc32"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestWTFModels: every WTF product ID is a known iPod (a Classic in WTF
// mode, the nano 3G as itself); each supported one restores a supported
// firmware whose family matches FamilyFirmware's, from a fully pinned
// recovery image; each refused one says why.
func TestWTFModels(t *testing.T) {
	for _, pid := range []uint16{USBProductWTF6G, USBProductWTF2008, USBProductWTF2009, USBProductWTF205} {
		if k := ipodPIDs[pid]; k.kind != KindClassic || k.mode != ModeWTF {
			t.Errorf("%04x: %+v", pid, k)
		}
		m, ok := WTFModels[pid]
		if !ok || m.Model == "" || m.UpdaterFamilyID == 0 {
			t.Fatalf("%04x: %+v", pid, m)
		}
		if m.Recovery == nil {
			if m.Firmware != "" || m.Unsupported == "" {
				t.Errorf("%04x refused without a reason: %+v", pid, m)
			}
			continue
		}
		if !slices.Contains(SupportedFirmwares, m.Firmware) || FamilyFirmware[m.UpdaterFamilyID].Firmware != m.Firmware {
			t.Errorf("%04x: firmware %s, family %d", pid, m.Firmware, m.UpdaterFamilyID)
		}
		checkPin(t, *m.Recovery)
		if !strings.Contains(m.Recovery.Entry, "x"+hex.EncodeToString([]byte{byte(pid >> 8), byte(pid)})) {
			t.Errorf("%04x: recovery image %s is for another product ID", pid, m.Recovery.Entry)
		}
	}
	if WTFModels[USBProductWTF6G].Firmware != "1.1.2" || WTFModels[USBProductWTF2009].Firmware != "2.0.4" ||
		WTFModels[USBProductWTF205].Firmware != "2.0.5" || WTFModels[USBProductWTF2008].Firmware != "2.0.1" {
		t.Fatal("WTF product IDs mapped to the wrong firmware")
	}
	if k := ipodPIDs[USBProductWTFNano3]; k.kind != KindNano3G || k.mode != ModeWTF {
		t.Fatalf("nano 3G: %+v", k)
	}
	if _, ok := WTFModels[USBProductWTFNano3]; ok {
		t.Fatal("the nano 3G has a restore")
	}
	checkPin(t, WTFImage)
}

func checkPin(t *testing.T, p RecoveryImage) {
	t.Helper()
	if !strings.HasPrefix(p.URL, "https://secure-appldnld.apple.com/") || !strings.HasSuffix(p.URL, "/"+p.Bundle) ||
		p.BundleBytes <= 0 || len(p.BundleSHA256) != 64 || p.Bytes <= 0 || len(p.SHA256) != 64 ||
		!strings.HasPrefix(p.Entry, "Firmware/dfu/") {
		t.Errorf("incomplete pin: %+v", p)
	}
}

// fakeBundle writes a recovery bundle holding entry and returns its pin.
func fakeBundle(t *testing.T, dir, entry string, image []byte) (RecoveryImage, string) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range map[string][]byte{entry: image, "Restore.plist": []byte("<plist/>")} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		w.Write(data)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "x12470000_Recovery.ipsw")
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	sum := func(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }
	return RecoveryImage{Bundle: filepath.Base(path), BundleBytes: int64(buf.Len()),
		BundleSHA256: sum(buf.Bytes()), Entry: entry, Bytes: int64(len(image)), SHA256: sum(image)}, path
}

// TestLoadRecoveryImage: a local bundle, the cache (downloaded once, from
// the pinned URL), and the refusals: a bundle or an image that misses its
// pin, a cached bundle that does is dropped, not an IMG1.
func TestLoadRecoveryImage(t *testing.T) {
	image := append([]byte(IMG1Magic+"1.0\x03"), bytes.Repeat([]byte{0xa5}, 5000)...)
	src := t.TempDir()
	pin, path := fakeBundle(t, src, "Firmware/dfu/FIRMWARE.x1247.RELEASE.dfu", image)

	got, err := LoadRecoveryImage(pin, "", path)
	if err != nil || !bytes.Equal(got, image) {
		t.Fatalf("local bundle: %v", err)
	}

	served := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		served++
		http.ServeFile(w, r, path)
	}))
	defer srv.Close()
	pin.URL = srv.URL + "/" + pin.Bundle
	cache := filepath.Join(t.TempDir(), "ipsw")
	for i := 0; i < 2; i++ {
		got, err := LoadRecoveryImage(pin, cache, "")
		if err != nil || !bytes.Equal(got, image) {
			t.Fatalf("cache, run %d: %v", i, err)
		}
	}
	if served != 1 {
		t.Fatalf("downloaded %d times", served)
	}

	bad := pin
	bad.SHA256 = strings.Repeat("0", 64)
	if _, err := LoadRecoveryImage(bad, "", path); err == nil || !strings.Contains(err.Error(), "pin says") {
		t.Fatalf("image off its pin: %v", err)
	}
	bad = pin
	bad.BundleSHA256 = strings.Repeat("0", 64)
	if _, err := LoadRecoveryImage(bad, cache, ""); err == nil {
		t.Fatal("bundle off its pin accepted")
	}
	if _, err := os.Stat(filepath.Join(cache, pin.Bundle)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the cached bundle that missed its pin stayed: %v", err)
	}
	if _, err := LoadRecoveryImage(bad, "", path); err == nil {
		t.Fatal("local bundle off its pin accepted")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal("a local bundle was removed")
	}

	notIMG1, path2 := fakeBundle(t, t.TempDir(), "Firmware/dfu/FIRMWARE.x1247.RELEASE.dfu", []byte("not an image"))
	if _, err := LoadRecoveryImage(notIMG1, "", path2); err == nil || !strings.Contains(err.Error(), "IMG1") {
		t.Fatalf("not an IMG1: %v", err)
	}
	missing := pin
	missing.Entry = "Firmware/dfu/FIRMWARE.x1241.RELEASE.dfu"
	if _, err := LoadRecoveryImage(missing, "", path); err == nil {
		t.Fatal("an image not in the bundle was found")
	}
}

// TestSendRecoveryFirmwareBlocks: the recovery firmware goes to the WTF
// loader in 0x400-byte DNLOAD blocks, the ~CRC32 appended as for every DFU
// image, then the zero-length DNLOAD.
func TestSendRecoveryFirmwareBlocks(t *testing.T) {
	img := make([]byte, 2500) // + 4 CRC bytes = 2504: 1024 + 1024 + 456
	copy(img, IMG1Magic)
	for i := range img[4:] {
		img[4+i] = byte(i * 7)
	}
	fake := &fakeCT{t: t, script: []scriptStep{
		{}, // product string
		{reply: []byte{DFUStateIdle}},
		{}, {reply: dfuStatus(0, DFUStateDnloadIdle, 0)},
		{}, {reply: dfuStatus(0, DFUStateDnloadIdle, 0)},
		{}, {reply: dfuStatus(0, DFUStateDnloadIdle, 0)},
		{}, {reply: dfuStatus(0, DFUStateManifest, 0)},
	}}
	if err := sendRecoveryFirmware(fake, img); err != nil {
		t.Fatal(err)
	}
	var sent []byte
	var sizes []int
	for _, c := range fake.calls {
		if c.bRequest == DFUDnload {
			sizes = append(sizes, c.dataLen)
			sent = append(sent, c.payload...)
		}
	}
	if !slices.Equal(sizes, []int{0x400, 0x400, 456, 0}) {
		t.Fatalf("DNLOAD sizes %v", sizes)
	}
	want := binary.LittleEndian.AppendUint32(append([]byte(nil), img...), ^crc32.ChecksumIEEE(img))
	if !bytes.Equal(sent, want) {
		t.Fatal("the bytes sent are not the image and its ~CRC32")
	}
}

// TestSendRecoveryFirmwareRetries: a failed transfer is aborted (DFU
// ABORT) and tried again; one that keeps failing gives up after
// recoveryAttempts.
func TestSendRecoveryFirmwareRetries(t *testing.T) {
	saved := recoveryRetryWait
	recoveryRetryWait = 0
	t.Cleanup(func() { recoveryRetryWait = saved })
	img := append([]byte(IMG1Magic), make([]byte, 100)...)
	ok := []scriptStep{
		{}, {reply: []byte{DFUStateIdle}},
		{}, {reply: dfuStatus(0, DFUStateDnloadIdle, 0)},
		{}, {reply: dfuStatus(0, DFUStateManifest, 0)},
	}
	failing := []scriptStep{{}, {reply: []byte{DFUStateIdle}}, {err: usbErr("pipe")}}
	fake := &fakeCT{t: t, script: append(append(append([]scriptStep(nil), failing...), scriptStep{}), ok...)}
	if err := sendRecoveryFirmware(fake, img); err != nil {
		t.Fatal(err)
	}
	if c := fake.calls[3]; c.bRequest != DFUAbort || c.bmRequestType != bmRequestClassOut {
		t.Fatalf("no DFU ABORT before the retry: %+v", c)
	}

	var script []scriptStep
	for i := 0; i < recoveryAttempts; i++ {
		if i > 0 {
			script = append(script, scriptStep{})
		}
		script = append(script, failing...)
	}
	fake = &fakeCT{t: t, script: script}
	if err := sendRecoveryFirmware(fake, img); err == nil || !strings.Contains(err.Error(), "attempts") {
		t.Fatalf("got %v", err)
	}
	if fake.ix != len(script) {
		t.Fatalf("%d of %d calls", fake.ix, len(script))
	}
}

// TestBindingCheckWTF: in WTF mode, as in DFU, the iPod is told by its USB
// port; a nano 3G's loader is not the bound Classic.
func TestBindingCheckWTF(t *testing.T) {
	b := &Binding{Kind: KindClassic, Port: "1-2"}
	wtf := AttachedIPod{Kind: KindClassic, Mode: ModeWTF, Port: "1-2", PID: USBProductWTF2009}
	if _, err := b.Check([]AttachedIPod{wtf}, KindClassic, ModeWTF); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Check([]AttachedIPod{classicDFU}, KindClassic, ModeWTF); !errors.Is(err, ErrNotAttached) {
		t.Fatalf("still in DFU: %v", err)
	}
	moved := wtf
	moved.Port = "1-3"
	_, err := b.Check([]AttachedIPod{moved}, KindClassic, ModeWTF)
	if !errors.Is(err, ErrOtherIPod) || !strings.Contains(err.Error(), "in recovery (WTF) mode is on USB port 1-3") {
		t.Fatalf("moved: %v", err)
	}
	nano := AttachedIPod{Kind: KindNano3G, Mode: ModeWTF, Port: "1-2", PID: USBProductWTFNano3}
	if _, err := b.Check([]AttachedIPod{nano}, KindClassic, ModeWTF); !errors.Is(err, ErrOtherIPod) {
		t.Fatalf("nano 3G: %v", err)
	}
	if s := wtf.String(); s != "iPod classic in recovery (WTF) mode" {
		t.Fatal(s)
	}
	if !NoSerial(ModeWTF) || !NoSerial(ModeDFU) || NoSerial(ModeDisk) {
		t.Fatal("NoSerial")
	}
}

// TestStockMSECarriesAupd: the restore from DFU leaves the boot flash to
// Apple's bootloader updater (aupd) in the stock MSE, which runs on the
// first start after the flash: each IPSW's MSE must carry it. Set
// WHEELHOUSE_TEST_IPSW_204 / WHEELHOUSE_TEST_IPSW_112 (as
// TestIPSWMatchesEmbeddedPins).
func TestStockMSECarriesAupd(t *testing.T) {
	t.Setenv("WHEELHOUSE_FIRMWARE_JSON", "")
	ran := 0
	for _, fw := range SupportedFirmwares {
		ipsw := os.Getenv("WHEELHOUSE_TEST_IPSW_" + strings.ReplaceAll(fw, ".", ""))
		if ipsw == "" {
			continue
		}
		pins, err := PinsFor(fw)
		if err != nil {
			t.Fatal(err)
		}
		mse, err := ExtractMSEFromIPSW(ipsw, pins.MSEName)
		if err != nil {
			t.Fatal(err)
		}
		aupd, err := ExtractFromMSE(mse, "aupd", false)
		if err != nil {
			t.Fatalf("%s: %v", fw, err)
		}
		if len(aupd) < 4 || string(aupd[:4]) != IMG1Magic {
			t.Fatalf("%s: aupd is not an IMG1", fw)
		}
		t.Logf("%s: aupd %d bytes", fw, len(aupd))
		ran++
	}
	if ran == 0 {
		t.Skip("set WHEELHOUSE_TEST_IPSW_204 / WHEELHOUSE_TEST_IPSW_112")
	}
}

// TestRecoveryImagesFromApple checks the pins against Apple's own recovery
// bundles: WHEELHOUSE_TEST_RECOVERY_DIR holds the x12….ipsw of the loader and
// of every model (or is an empty directory they are downloaded into, with
// WHEELHOUSE_TEST_RECOVERY_DOWNLOAD=1).
// Each image must be an IMG1 "8702" 1.0, format 3 (signed, encrypted), as
// the boot ROM and the WTF loader take it.
func TestRecoveryImagesFromApple(t *testing.T) {
	dir := os.Getenv("WHEELHOUSE_TEST_RECOVERY_DIR")
	if dir == "" {
		t.Skip("set WHEELHOUSE_TEST_RECOVERY_DIR (and WHEELHOUSE_TEST_RECOVERY_DOWNLOAD=1 to fetch from Apple)")
	}
	download := os.Getenv("WHEELHOUSE_TEST_RECOVERY_DOWNLOAD") == "1"
	for _, pin := range []RecoveryImage{WTFImage, RecoveryFirmware6G, RecoveryFirmware2008,
		RecoveryFirmware2009, RecoveryFirmware205} {
		local := filepath.Join(dir, pin.Bundle)
		if download {
			local = ""
		} else if _, err := os.Stat(local); err != nil {
			t.Fatalf("%s: %v", pin.Bundle, err)
		}
		img, err := LoadRecoveryImage(pin, dir, local)
		if err != nil {
			t.Fatalf("%s: %v", pin.Bundle, err)
		}
		if string(img[:7]) != IMG1Magic+"1.0" || img[7] != 3 {
			t.Fatalf("%s: header %x", pin.Entry, img[:8])
		}
		t.Logf("%s: %d bytes, sha256 %s", pin.Entry, len(img), pin.SHA256)
	}
}
