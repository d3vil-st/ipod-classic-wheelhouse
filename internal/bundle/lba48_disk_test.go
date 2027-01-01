// SPDX-License-Identifier: GPL-3.0-or-later

package bundle

import (
	"bytes"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"os"
	"slices"
	"testing"
)

// deviceTestedDiskBlobSHA256 is the sha256 of the Disk Mode blob that
// freeboot's install.dfu applied on a 1.1.2 iPod (2026-11-21), as freeboot's
// tools/flsh_patch/disk_lba48.py builds it from the pinned 2.0.4 osos: the
// Go port must give the same bytes.
const deviceTestedDiskBlobSHA256 = "e35b48a4ddc07351d1ff78c98bfb0546e7dfc52ae4a049612d0f6d55c071bef3"

func embeddedDiskPatch(t *testing.T, fw string) *DiskPatch {
	t.Helper()
	p, err := DiskPatchFor(fw)
	if err != nil || p == nil {
		t.Fatalf("%s: %v, %v", fw, p, err)
	}
	return p
}

// TestDiskPatchDefinition: freeboot's definitions parse into what the
// installer needs, for 1.1.2 and 2.0.1 alone, from the same donor pieces.
func TestDiskPatchDefinition(t *testing.T) {
	for _, fw := range []string{"1.1.2", "2.0.1"} {
		p := embeddedDiskPatch(t, fw)
		if p.ID != "ksid" || p.ONB != fw || p.DonorFirmware != "2.0.4" || len(p.Bodies) != 2 ||
			len(p.Calls) != 18 || len(p.Slices()) != 3 || p.Bodies[0].Disk+p.Bodies[0].Size != p.Thunk {
			t.Fatalf("unexpected definition: %+v", p)
		}
		if !slices.Equal(p.Slices(), embeddedDiskPatch(t, "1.1.2").Slices()) {
			t.Fatalf("%s takes other donor pieces: %+v", fw, p.Slices())
		}
	}
	for _, fw := range []string{"2.0.2", "2.0.3", "2.0.4", "2.0.5"} {
		if p, err := DiskPatchFor(fw); p != nil || err != nil {
			t.Fatalf("%s: %+v, %v; want none", fw, p, err)
		}
	}
}

// TestDiskPatch201Image: 2.0.1's records turn Apple's `disk`
// (WHEELHOUSE_TEST_DISK_201: cut out of the decrypted aupd of iPod_33.2.0.1)
// into the pinned patched image.
func TestDiskPatch201Image(t *testing.T) {
	donorPath, diskPath := os.Getenv(envStockOsos204), os.Getenv("WHEELHOUSE_TEST_DISK_201")
	if donorPath == "" || diskPath == "" {
		t.Skipf("set %s and WHEELHOUSE_TEST_DISK_201", envStockOsos204)
	}
	donorOsos, err := os.ReadFile(donorPath)
	if err != nil {
		t.Fatal(err)
	}
	disk, err := os.ReadFile(diskPath)
	if err != nil {
		t.Fatal(err)
	}
	p := embeddedDiskPatch(t, "2.0.1")
	sum := func() string { s := sha1.Sum(disk); return hex.EncodeToString(s[:]) }
	if len(disk) != int(p.Length) || sum() != p.StockSHA1 {
		t.Fatalf("not the stock 2.0.1 disk: %d bytes, %s", len(disk), sum())
	}
	donor := DonorBytes{}
	for _, s := range p.Slices() {
		at := p.FileOffset(s)
		donor[s.Source] = donorOsos[at : at+int(s.Size)]
	}
	recs, err := p.Records(donor)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range recs {
		copy(disk[r.Offset:], r.Data)
	}
	if sum() != p.PatchedSHA1 {
		t.Fatalf("patched disk %s, want %s", sum(), p.PatchedSHA1)
	}
}

// TestDiskPatchBlobGolden: freeboot's definition and the 2.0.4 donor pieces
// give the device-tested blob byte for byte.
func TestDiskPatchBlobGolden(t *testing.T) {
	donorPath := os.Getenv(envStockOsos204)
	if donorPath == "" {
		t.Skipf("set %s", envStockOsos204)
	}
	donorOsos, err := os.ReadFile(donorPath)
	if err != nil {
		t.Fatal(err)
	}
	p := embeddedDiskPatch(t, "1.1.2")
	donor := DonorBytes{}
	for _, s := range p.Slices() {
		at := p.FileOffset(s)
		donor[s.Source] = donorOsos[at : at+int(s.Size)]
	}
	blob, err := p.Blob(donor)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(blob)
	if got := hex.EncodeToString(sum[:]); got != deviceTestedDiskBlobSHA256 {
		t.Fatalf("disk blob sha256 %s, want %s", got, deviceTestedDiskBlobSHA256)
	}
	bad := DonorBytes{}
	for k, v := range donor {
		bad[k] = append([]byte{v[0] ^ 1}, v[1:]...)
	}
	if _, err := p.Blob(bad); err == nil {
		t.Fatal("blob built from donor pieces that miss their pins")
	}
}

func TestFlshBlobLayout(t *testing.T) {
	recs := []FlshRecord{{0x10, []byte("abc")}, {0x2000, []byte("12345678")}}
	blob, err := FlshBlob("ksid", 0x34514, "11111111111111111111111111111111111111ff",
		"2222222222222222222222222222222222222222", recs)
	if err != nil {
		t.Fatal(err)
	}
	le := binary.LittleEndian
	if string(blob[:4]) != "BWFP" || le.Uint32(blob[4:]) != 1 || le.Uint32(blob[8:]) != uint32(len(blob)) ||
		string(blob[12:16]) != "ksid" || le.Uint32(blob[16:]) != 0x34514 || le.Uint32(blob[60:]) != 2 {
		t.Fatalf("header % x", blob[:64])
	}
	if blob[39] != 0xff || blob[40] != 0x22 || len(blob)%4 != 0 {
		t.Fatal("hashes or padding")
	}
	pos := 64
	for _, r := range recs {
		if le.Uint32(blob[pos:]) != r.Offset || int(le.Uint32(blob[pos+4:])) != len(r.Data) ||
			!bytes.Equal(blob[pos+8:pos+8+len(r.Data)], r.Data) {
			t.Fatalf("record at %d", pos)
		}
		pos += 8 + (len(r.Data)+3)&^3
	}
	if sum := sha1.Sum(blob[:len(blob)-20]); pos != len(blob)-20 || !bytes.Equal(sum[:], blob[pos:]) {
		t.Fatal("trailer")
	}
	if _, err := FlshBlob("disk!", 1, "", "", nil); err == nil {
		t.Fatal("5-byte id accepted")
	}
}

// fakeFreebootDFU is a freeboot-like DFU of `size` bytes, its slot 0x1c
// from the end as in install.dfu and flsh-patch.dfu.
func fakeFreebootDFU(size int) []byte {
	d := make([]byte, size)
	copy(d, "8702")
	copy(d[size-0x1c:], "BWFPSLOT")
	return d
}

func TestFillFlshSlot(t *testing.T) {
	dfu := fakeFreebootDFU(0x1c444)
	blob := []byte("BWFP-a-blob-of-some-length")
	out, err := FillFlshSlot(dfu, blob)
	if err != nil {
		t.Fatal(err)
	}
	slot := bytes.LastIndex(out, []byte("BWFPSLOT"))
	off, size := binary.LittleEndian.Uint32(out[slot+8:]), binary.LittleEndian.Uint32(out[slot+12:])
	if (slot+int(off))%16 != 0 || off > 64 || int(size) != len(blob) ||
		!bytes.Equal(out[slot+int(off):], blob) {
		t.Fatalf("slot %#x off %d size %d", slot, off, size)
	}
	if !bytes.Equal(out[:slot+8], dfu[:slot+8]) || !bytes.Equal(out[slot+16:len(dfu)], dfu[slot+16:]) {
		t.Fatal("bytes outside the slot changed")
	}
	if !bytes.Equal(dfu, fakeFreebootDFU(0x1c444)) {
		t.Fatal("input DFU modified")
	}
	if _, err := FillFlshSlot(out, blob); err == nil {
		t.Fatal("filled slot accepted twice")
	}
	if _, err := FillFlshSlot(append([]byte("8702"), make([]byte, 60)...), blob); err == nil {
		t.Fatal("DFU without a slot accepted")
	}
	if _, err := FillFlshSlot(fakeFreebootDFU(0x1fff0), make([]byte, 64)); err == nil {
		t.Fatal("oversized DFU accepted")
	}
}
