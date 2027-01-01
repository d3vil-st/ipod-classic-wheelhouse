// SPDX-License-Identifier: GPL-3.0-or-later

package bundle

import (
	"bytes"
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"

	thirdparty "github.com/d3vil-st/ipod-classic-wheelhouse/third_party"
)

// DiskPatch is one of freeboot's disk_lba48*.json (tools/flsh_patch, embedded
// from the third_party/freeboot submodule): 2.0.4's PATA fix ported to the
// NOR `disk` image that 1.1.2's or 2.0.1's ONB runs for button Disk Mode.
// Addresses and hashes only; the 2.0.4 pieces come from the user's iPod like
// lba48's. freeboot's install.dfu applies the blob built from it on a stock
// ONB of that firmware (disk_lba48.py there is the reference builder).
type DiskPatch struct {
	ID          string // flsh directory id bytes ("ksid")
	Load        uint32 // the image's runtime base
	Length      uint32 // body length in the flsh directory
	StockSHA1   string // SHA-1 of the stock body (Length bytes)
	PatchedSHA1 string // ... patched
	ONB         string // the ONB install.dfu applies it on ("1.1.2", "2.0.1")

	DonorFirmware string
	DonorLoad     uint32 // donor runtime address = osos.bin offset + DonorLoad
	Bodies        []DiskBody
	Calls         []DiskCall
	Thunk         uint32 // `disk` address of the thunk
	IdentifyInsn  uint32 // the IDENTIFY load the thunk repeats (ldr r2, [r1, #0x78])
	Fallback      DonorSlice
	BXLR          uint32
	Identify      uint32 // `disk` address of the IDENTIFY load, hooked to the thunk
}

// DiskBody is a donor body and its `disk` address.
type DiskBody struct {
	DonorSlice
	Disk uint32
}

// DiskCall is a BL in a donor body and its `disk` target.
type DiskCall struct {
	Site, Condition, Disk uint32
}

type diskPatchFile struct {
	Schema string `json:"schema"`
	ONB    string `json:"onb"`
	File   struct {
		ID          string `json:"id"`
		Load        uint32 `json:"load"`
		Length      uint32 `json:"length"`
		StockSHA1   string `json:"stock_sha1"`
		PatchedSHA1 string `json:"patched_sha1"`
	} `json:"file"`
	Donor struct {
		Firmware string `json:"firmware"`
		Load     uint32 `json:"load"`
	} `json:"donor"`
	Bodies []struct {
		recipeSlice
		Disk uint32 `json:"disk"`
	} `json:"bodies"`
	Calls []struct {
		Site      uint32 `json:"site"`
		Condition uint32 `json:"condition"`
		Disk      uint32 `json:"disk"`
	} `json:"calls"`
	Thunk struct {
		Disk         uint32      `json:"disk"`
		IdentifyInsn uint32      `json:"identify_insn"`
		Fallback     recipeSlice `json:"fallback"`
		BXLR         uint32      `json:"bx_lr"`
	} `json:"thunk"`
	Identify struct {
		Disk uint32 `json:"disk"`
	} `json:"identify"`
}

// DiskPatchFor is freeboot's Disk Mode patch for firmware fw, or nil where
// there is none (2.0.2 and later need none).
func DiskPatchFor(fw string) (*DiskPatch, error) {
	files, err := fs.Glob(thirdparty.FreebootDiskLBA48, "freeboot/tools/flsh_patch/*.json")
	if err != nil {
		return nil, err
	}
	for _, name := range files {
		raw, err := thirdparty.FreebootDiskLBA48.ReadFile(name)
		if err != nil {
			return nil, err
		}
		p, err := ParseDiskPatch(raw)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if p.ONB == fw {
			return p, nil
		}
	}
	return nil, nil
}

// ParseDiskPatch reads a freeboot-flsh-patch-v1 definition.
func ParseDiskPatch(data []byte) (*DiskPatch, error) {
	var f diskPatchFile
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("disk patch: %w", err)
	}
	if f.Schema != "freeboot-flsh-patch-v1" {
		return nil, fmt.Errorf("disk patch: schema %q, not freeboot-flsh-patch-v1", f.Schema)
	}
	if len(f.File.ID) != 4 || f.File.Length == 0 || len(f.File.StockSHA1) != 40 ||
		len(f.File.PatchedSHA1) != 40 || len(f.Bodies) == 0 || len(f.Calls) == 0 ||
		f.Donor.Firmware == "" || f.Thunk.Fallback.SHA256 == "" {
		return nil, fmt.Errorf("disk patch: the definition is incomplete")
	}
	p := &DiskPatch{
		ID: f.File.ID, Load: f.File.Load, Length: f.File.Length,
		StockSHA1: f.File.StockSHA1, PatchedSHA1: f.File.PatchedSHA1, ONB: f.ONB,
		DonorFirmware: f.Donor.Firmware, DonorLoad: f.Donor.Load,
		Thunk: f.Thunk.Disk, IdentifyInsn: f.Thunk.IdentifyInsn,
		Fallback: DonorSlice(f.Thunk.Fallback), BXLR: f.Thunk.BXLR,
		Identify: f.Identify.Disk,
	}
	for _, b := range f.Bodies {
		p.Bodies = append(p.Bodies, DiskBody{DonorSlice: DonorSlice(b.recipeSlice), Disk: b.Disk})
	}
	for _, c := range f.Calls {
		p.Calls = append(p.Calls, DiskCall{Site: c.Site, Condition: c.Condition, Disk: c.Disk})
	}
	return p, nil
}

// Slices lists the donor pieces the patch needs.
func (p *DiskPatch) Slices() []DonorSlice {
	out := make([]DonorSlice, 0, len(p.Bodies)+1)
	for _, b := range p.Bodies {
		out = append(out, b.DonorSlice)
	}
	return append(out, p.Fallback)
}

// FileOffset is the slice's offset in the donor's plaintext osos.bin.
func (p *DiskPatch) FileOffset(s DonorSlice) int { return int(s.Source - p.DonorLoad) }

// The flsh-patch blob and the DFU slot that carries it (freeboot's
// tools/flsh_patch/flsh_patch.h).
var (
	flshBlobMagic = []byte("BWFP")
	flshSlotMagic = []byte("BWFPSLOT")
)

const (
	flshBlobVersion = 1
	flshSlotMaxOff  = 64      // the blob starts at most this far past the slot
	dfuMaxSize      = 0x20000 // what the S5L8702 DFU loads
)

// FlshRecord is one patch record: bytes at an offset of the file's body.
type FlshRecord struct {
	Offset uint32
	Data   []byte
}

// Records is disk_lba48.py's install_records: the donor bodies with their
// calls relinked into `disk`, the thunk (the IDENTIFY load, the donor's
// fallback, bx lr) after the read body, and the BL to it.
func (p *DiskPatch) Records(donor DonorBytes) ([]FlshRecord, error) {
	word := func(v uint32) []byte {
		b := make([]byte, 4)
		binary.LittleEndian.PutUint32(b, v)
		return b
	}
	var out []FlshRecord
	for _, b := range p.Bodies {
		src, err := donor.get(b.DonorSlice)
		if err != nil {
			return nil, err
		}
		if b.Disk < p.Load {
			return nil, fmt.Errorf("disk patch: body slot %#x below the image", b.Disk)
		}
		code := append([]byte(nil), src...)
		for _, c := range p.Calls {
			if c.Site < b.Source || c.Site >= b.Source+b.Size {
				continue
			}
			at := c.Site - b.Source
			bl, err := ArmBL(b.Disk+at, c.Disk, c.Condition, true)
			if err != nil {
				return nil, fmt.Errorf("disk patch: %w", err)
			}
			copy(code[at:at+4], word(bl))
		}
		if b.Disk+b.Size == p.Thunk { // the read body; the thunk follows it
			fallback, err := donor.get(p.Fallback)
			if err != nil {
				return nil, err
			}
			code = append(append(append(code, word(p.IdentifyInsn)...), fallback...), word(p.BXLR)...)
		}
		out = append(out, FlshRecord{Offset: b.Disk - p.Load, Data: code})
	}
	if p.Identify < p.Load {
		return nil, fmt.Errorf("disk patch: IDENTIFY load %#x below the image", p.Identify)
	}
	bl, err := ArmBL(p.Identify, p.Thunk, 0xE, true)
	if err != nil {
		return nil, fmt.Errorf("disk patch: %w", err)
	}
	return append(out, FlshRecord{Offset: p.Identify - p.Load, Data: word(bl)}), nil
}

// Blob is the patch blob install.dfu applies: the records with the stock
// and patched SHA-1s. freeboot's payload decrypts `disk` with the iPod's key
// and patches it only if it is exactly the stock image and the records give
// exactly the patched one.
func (p *DiskPatch) Blob(donor DonorBytes) ([]byte, error) {
	recs, err := p.Records(donor)
	if err != nil {
		return nil, err
	}
	return FlshBlob(p.ID, p.Length, p.StockSHA1, p.PatchedSHA1, recs)
}

// FlshBlob is disk_lba48.py's blob: the patch blob freeboot's payload
// parses. before/after are hex SHA-1s of the file's first `length` bytes.
func FlshBlob(id string, length uint32, before, after string, records []FlshRecord) ([]byte, error) {
	if len(id) != 4 {
		return nil, fmt.Errorf("flsh blob: id %q is not 4 bytes", id)
	}
	b1, err1 := hex.DecodeString(before)
	b2, err2 := hex.DecodeString(after)
	if err1 != nil || err2 != nil || len(b1) != 20 || len(b2) != 20 {
		return nil, fmt.Errorf("flsh blob: the before/after hashes are not SHA-1s")
	}
	var buf bytes.Buffer
	le := func(v uint32) { _ = binary.Write(&buf, binary.LittleEndian, v) }
	buf.Write(flshBlobMagic)
	le(flshBlobVersion)
	le(0) // size, below
	buf.WriteString(id)
	le(length)
	buf.Write(b1)
	buf.Write(b2)
	le(uint32(len(records)))
	for _, r := range records {
		le(r.Offset)
		le(uint32(len(r.Data)))
		buf.Write(r.Data)
		buf.Write(make([]byte, (4-len(r.Data)%4)%4))
	}
	blob := buf.Bytes()
	binary.LittleEndian.PutUint32(blob[8:], uint32(len(blob)+sha1.Size))
	sum := sha1.Sum(blob)
	return append(blob, sum[:]...), nil
}

// FillFlshSlot is disk_lba48.py's fill_slot: a copy of a freeboot DFU
// (install.dfu, flsh-patch.dfu) with the blob appended at the next 16-byte
// boundary and the image's slot (the 16 bytes "BWFPSLOT", u32 offset, u32
// size, at the end of its binary) pointed at it.
func FillFlshSlot(dfu, blob []byte) ([]byte, error) {
	slot := bytes.LastIndex(dfu, flshSlotMagic)
	if len(dfu) < 4 || !bytes.Equal(dfu[:4], []byte("8702")) || slot < 0 || len(dfu)-slot > 32 {
		return nil, fmt.Errorf("not a freeboot DFU with a flsh patch slot (BWFPSLOT)")
	}
	if !bytes.Equal(dfu[slot+8:slot+16], make([]byte, 8)) {
		return nil, fmt.Errorf("the DFU's flsh patch slot is already filled")
	}
	at := (len(dfu) + 15) &^ 15
	if at-slot > flshSlotMaxOff {
		return nil, fmt.Errorf("flsh patch slot too far from the end of the DFU")
	}
	if at+len(blob) > dfuMaxSize {
		return nil, fmt.Errorf("DFU with the flsh patch is %d bytes, over %d", at+len(blob), dfuMaxSize)
	}
	out := make([]byte, at, at+len(blob))
	copy(out, dfu)
	binary.LittleEndian.PutUint32(out[slot+8:], uint32(at-slot))
	binary.LittleEndian.PutUint32(out[slot+12:], uint32(len(blob)))
	return append(out, blob...), nil
}
