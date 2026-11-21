// SPDX-License-Identifier: GPL-3.0-or-later

package device

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"hash/crc32"
	"testing"
)

// TestInstallDFUEmbeddedPin proves the embedded install.dfu
// (assets/payloads/install.dfu, built by scripts/installer.sh) is
// freeboot's pinned build. A build without it has nothing to check.
func TestInstallDFUEmbeddedPin(t *testing.T) {
	bytes := InstallDFUBytes()
	if bytes == nil {
		if err := CheckInstallDFU(); !errors.Is(err, ErrNoInstaller) {
			t.Fatalf("CheckInstallDFU without install.dfu = %v; want ErrNoInstaller", err)
		}
		t.Skip("no install.dfu embedded (make installer)")
	}
	if len(bytes) != 116268 {
		t.Fatalf("install.dfu len = %d; want 116268", len(bytes))
	}
	sum := sha256.Sum256(bytes)
	if hex.EncodeToString(sum[:]) != InstallDFUPin {
		t.Fatalf("install.dfu sha256 = %x; want %s", sum, InstallDFUPin)
	}
	if string(bytes[:4]) != IMG1Magic {
		t.Fatalf("install.dfu magic = %q; want %q", string(bytes[:4]), IMG1Magic)
	}
	if err := CheckInstallDFU(); err != nil {
		t.Fatalf("CheckInstallDFU: %v", err)
	}
}

// TestInstallDFUWithDiskBlob: the pinned install.dfu has an empty flsh patch
// slot at its end; InstallDFUWith(nil) sends it unchanged, and a blob goes
// in the slot without touching the pinned bytes before it.
func TestInstallDFUWithDiskBlob(t *testing.T) {
	base := InstallDFUBytes()
	if base == nil {
		t.Skip("no install.dfu embedded (make installer)")
	}
	plain, err := InstallDFUWith(nil)
	if err != nil || !bytes.Equal(plain, base) {
		t.Fatalf("InstallDFUWith(nil) changed the installer (%v)", err)
	}
	slot := bytes.LastIndex(base, []byte("BWFPSLOT"))
	if slot < 0 || len(base)-slot > 32 || !bytes.Equal(base[slot+8:slot+16], make([]byte, 8)) {
		t.Fatalf("pinned install.dfu has no empty flsh patch slot near its end (at %d of %d)", slot, len(base))
	}
	blob := append([]byte("BWFP"), make([]byte, 1088)...)
	with, err := InstallDFUWith(blob)
	if err != nil {
		t.Fatal(err)
	}
	off := binary.LittleEndian.Uint32(with[slot+8:])
	if !bytes.Equal(with[:slot+8], base[:slot+8]) || !bytes.Equal(with[slot+int(off):], blob) {
		t.Fatal("blob not in the slot, or the pinned bytes changed")
	}
}

// TestCheckInstallDFURefuses: no installer, and one that isn't the pinned
// build, are both refused before anything is sent.
func TestCheckInstallDFURefuses(t *testing.T) {
	if err := checkInstallDFU(nil); !errors.Is(err, ErrNoInstaller) {
		t.Errorf("checkInstallDFU(nil) = %v; want ErrNoInstaller", err)
	}
	other := append([]byte(IMG1Magic), make([]byte, 64)...)
	if err := checkInstallDFU(other); err == nil || errors.Is(err, ErrNoInstaller) {
		t.Errorf("checkInstallDFU(another build) = %v; want a pin mismatch", err)
	}
}

// TestSendDFUImageSendsEveryBlock verifies the DNLOAD loop: one DNLOAD
// per 2048-byte block + one zero-length DNLOAD, with a GET_STATE at
// the start, a GET_STATUS after each DNLOAD, and (optionally) one
// after the ZLP.
func TestSendDFUImageSendsEveryBlock(t *testing.T) {
	// 5000-byte image = 3 blocks (2048 + 2048 + 904). Append a 4-byte
	// CRC inside SendDFUImage; one extra block? 5004 bytes → still 3
	// blocks (2048 + 2048 + 908).
	img := make([]byte, 5000)
	copy(img, IMG1Magic)
	for i := range img[4:] {
		img[4+i] = byte(i)
	}

	fake := &fakeCT{t: t}
	fake.script = append(fake.script,
		// Startup GetStringDescriptor(#2) — fake replies empty (not haxed).
		scriptStep{},
		// GET_STATE at the start: idle.
		scriptStep{reply: []byte{DFUStateIdle}},
		// Block 0: DNLOAD + GET_STATUS → dnload-idle.
		scriptStep{},
		scriptStep{reply: dfuStatus(0, DFUStateDnloadIdle, 0)},
		// Block 1 + status.
		scriptStep{},
		scriptStep{reply: dfuStatus(0, DFUStateDnloadIdle, 0)},
		// Block 2 + status.
		scriptStep{},
		scriptStep{reply: dfuStatus(0, DFUStateDnloadIdle, 0)},
		// ZLP + post-ZLP GET_STATUS → manifest.
		scriptStep{},
		scriptStep{reply: dfuStatus(0, DFUStateManifest, 0)},
	)

	if err := SendDFUImage(fake, img); err != nil {
		t.Fatalf("SendDFUImage: %v", err)
	}
	// Expected control-transfer count: 1 (GetStringDescriptor haxdfu
	// check) + 1 (GET_STATE) + 3*(DNLOAD + GET_STATUS) + ZLP + GET_STATUS = 10.
	if n := len(fake.calls); n != 10 {
		t.Fatalf("made %d control transfers; want 10", n)
	}

	// Call 0 — GET_DESCRIPTOR (bRequest=6, bmRequestType=0x80).
	if c := fake.calls[0]; c.bRequest != 6 || c.bmRequestType != 0x80 {
		t.Errorf("call 0 is not GET_DESCRIPTOR (got bm=%#x br=%#x)",
			c.bmRequestType, c.bRequest)
	}
	// Call 1 — GET_STATE.
	if c := fake.calls[1]; c.bRequest != DFUGetState {
		t.Errorf("call 1 is not GET_STATE (got %#x)", c.bRequest)
	}

	// Blocks 0/1/2 — each pair: DNLOAD(blockno=i) + GET_STATUS.
	// Calls offset by 1 for the added GetStringDescriptor at index 0.
	for i := 0; i < 3; i++ {
		dn := fake.calls[2+i*2]
		if dn.bRequest != DFUDnload {
			t.Errorf("block %d: expected DNLOAD, got %#x", i, dn.bRequest)
		}
		if dn.wValue != uint16(i) {
			t.Errorf("block %d: wValue = %d; want %d", i, dn.wValue, i)
		}
	}

	// ZLP — DNLOAD with blockno=3 and empty data.
	zlp := fake.calls[8]
	if zlp.bRequest != DFUDnload || zlp.wValue != 3 {
		t.Errorf("ZLP: bRequest %#x wValue %d; want DNLOAD block 3", zlp.bRequest, zlp.wValue)
	}
	if zlp.dataLen != 0 {
		t.Errorf("ZLP: data len = %d; want 0", zlp.dataLen)
	}

	// Block 0's data: the first 2048 bytes of img (call index 2 due
	// to the added GetStringDescriptor + GET_STATE at indices 0 and 1).
	dnload0Payload := fake.calls[2].payload
	if !bytes.Equal(dnload0Payload, img[:2048]) {
		t.Fatal("block 0 payload != img[:2048]")
	}
	// Block 2's data: img[4096:5000] + 4-byte ~CRC little-endian,
	// matching mks5lboot's ipoddfu_send (which appends ~standard_crc).
	wantBlk2 := make([]byte, 904+4)
	copy(wantBlk2[:904], img[4096:5000])
	crc := ^crc32.ChecksumIEEE(img)
	binary.LittleEndian.PutUint32(wantBlk2[904:], crc)
	if !bytes.Equal(fake.calls[6].payload, wantBlk2) {
		t.Fatalf("block 2 payload mismatch:\n got %x\nwant %x",
			fake.calls[6].payload[:16], wantBlk2[:16])
	}
}

func TestSendDFUImageRejectsNonIMG1(t *testing.T) {
	if err := SendDFUImage(&fakeCT{t: t}, []byte("NOT!")); err == nil {
		t.Fatal("SendDFUImage accepted a non-IMG1 input")
	}
}

// dfuStatus packs a 6-byte DFU GET_STATUS reply.
func dfuStatus(err uint8, state uint8, timeoutMs uint32) []byte {
	return []byte{
		err,
		byte(timeoutMs), byte(timeoutMs >> 8), byte(timeoutMs >> 16),
		state, 0,
	}
}
