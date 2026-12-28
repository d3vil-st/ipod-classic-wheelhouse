// SPDX-License-Identifier: GPL-3.0-or-later

// Go port of bluewheel/toolkit/image.py (GPL-3.0-or-later).
// Original authors: see bluewheel COPYING and git history.

package bundle

import (
	"encoding/binary"
	"fmt"
)

// RuntimeBaseClassic is the address OSOS runs its body at on the S5L8702
// (iPod Classic). The iPod Video runs its body at 0 — see bluewheel's
// firmware.json for 1.3. Only the Classic is wired up here for now.
const RuntimeBaseClassic uint32 = 0x08000000

// OSOS size limits that have booted on a real device. bundle.Assemble adds
// img1HeaderSize to the body; place_high rounds the body so the whole image
// is a whole number of MiB.
const (
	img1HeaderSize uint32 = 0x800
	sizeStep       uint32 = 0x100000
	maxOSOSBody    uint32 = 0xC00000
)

// HookKind matches src/core/patch.h in bluewheel. Numbers are the on-disk
// values the .cfw.hook records carry.
type HookKind uint32

const (
	HookWord    HookKind = 1
	HookPointer HookKind = 2
	HookCall    HookKind = 3 // 4-byte ARM bl, keeps the stock condition
	HookJump    HookKind = 4 // 8-byte: ldr pc, [pc, #-4]; .word target
	HookBranch  HookKind = 5 // 4-byte ARM b, always condition
	// 6 (SettingsItem) is a build-time record for menu generation only; not
	// an image write. bluewheel's build.py filters it out before ApplyHooks.
)

// Hook is one entry from a source file's .cfw.hook section after parsing.
type Hook struct {
	Kind    HookKind
	Address uint32 // runtime address of the site (base + offset)
	Before  []byte // 4 or 8 bytes the stock image must hold at the site
	Value   uint32 // literal (for HookWord only)
	Symbol  string // name in the linked payload (every other kind)
}

// RelocatorTail is firmware.json's `relocator_tail`: the file offset of the
// three literals {source, dest, length} and their stock values.
type RelocatorTail struct {
	Offset uint32
	Words  [3]uint32 // source, dest, length
}

// Image mirrors bluewheel's toolkit/image.py:Image. It holds the mutable
// bytes, the pristine copy for before-checks, and a list of already-written
// spans (writes may not overlap).
type Image struct {
	Original    []byte
	Data        []byte
	LoadOffset  uint32 // file offset of RuntimeBase
	RuntimeBase uint32
	spans       []span
}

type span struct{ start, end int }

// NewImage wraps a copy of osos; Original and Data are independent slices,
// so callers may keep editing their input without disturbing the Image.
func NewImage(osos []byte, loadOffset uint32) *Image {
	data := make([]byte, len(osos))
	copy(data, osos)
	orig := make([]byte, len(osos))
	copy(orig, osos)
	return &Image{
		Original:    orig,
		Data:        data,
		LoadOffset:  loadOffset,
		RuntimeBase: RuntimeBaseClassic,
	}
}

// Offset maps a runtime address to a file offset in Data.
func (img *Image) Offset(address uint32) int {
	return int(address-img.RuntimeBase) + int(img.LoadOffset)
}

// Write stores data at offset. If expect != nil, Original[offset:len(expect)]
// must equal it. iram=true allows writes down to 0x800 (below LoadOffset), used
// for the one relocator-literal edit PlaceHigh makes.
func (img *Image) Write(offset int, data, expect []byte, iram bool) error {
	low := int(img.LoadOffset)
	if iram {
		low = 0x800
	}
	end := offset + len(data)
	if offset < low || end > len(img.Data) {
		return fmt.Errorf("write %#x..%#x outside the image", offset, end)
	}
	for _, s := range img.spans {
		if offset < s.end && s.start < end {
			return fmt.Errorf("write %#x..%#x overlaps %#x..%#x", offset, end, s.start, s.end)
		}
	}
	if expect != nil {
		if offset+len(expect) > len(img.Original) {
			return fmt.Errorf("hook at %#x: past the end of the stock image", offset)
		}
		got := img.Original[offset : offset+len(expect)]
		if !bytesEqual(got, expect) {
			return fmt.Errorf("hook at %#x: expected %x, image has %x", offset, expect, got)
		}
	}
	img.spans = append(img.spans, span{offset, end})
	copy(img.Data[offset:end], data)
	return nil
}

// ArmBL encodes an ARM B, or with link a BL, at address to target, under the
// 4-bit condition (0xE: always). The instruction holds the distance in words
// from the PC, which reads two instructions ahead, in its low 24 bits. A
// branch that can't be encoded is found by decoding it again: it would land
// somewhere else.
func ArmBL(address, target, condition uint32, link bool) (uint32, error) {
	pc := address + 8
	field := (target - pc) >> 2 & 0xFFFFFF
	lands := pc + uint32(int32(field<<8)>>6) // sign-extended, in bytes
	if lands != target || address&3 != 0 {
		return 0, fmt.Errorf("no ARM branch goes from %#x to %#x", address, target)
	}
	word := condition<<28 | 0b101<<25 | field
	if link {
		word |= 1 << 24
	}
	return word, nil
}

// PlacePayload writes `code` at the file offset the payload was linked for,
// after checking the whole reservation is zero in Original. The reservation
// is start..limit by default, or start..*upto (1.3's partial-reserve case).
// Returns (used, reserved) bytes.
func PlacePayload(img *Image, code []byte, symbols map[string]uint32, upto *uint32) (used, reserved int, err error) {
	start, ok := symbols["__payload_start"]
	if !ok {
		return 0, 0, fmt.Errorf("__payload_start not linked")
	}
	end, ok := symbols["__payload_end"]
	if !ok {
		return 0, 0, fmt.Errorf("__payload_end not linked")
	}
	limit, ok := symbols["__payload_limit"]
	if !ok {
		return 0, 0, fmt.Errorf("__payload_limit not linked")
	}
	fileOffset, ok := symbols["__payload_file_offset"]
	if !ok {
		return 0, 0, fmt.Errorf("__payload_file_offset not linked")
	}
	oosos, ok := symbols["__osos_load_offset"]
	if !ok {
		return 0, 0, fmt.Errorf("__osos_load_offset not linked")
	}
	if oosos != img.LoadOffset {
		return 0, 0, fmt.Errorf("payload linked for a different OSOS_LOAD_OFFSET")
	}
	if uint32(img.Offset(start)) != fileOffset {
		return 0, 0, fmt.Errorf("CFW_PAYLOAD_FILE_OFFSET does not match CFW_PAYLOAD_BASE")
	}
	if uint32(len(code)) > limit-start || end > limit {
		return 0, 0, fmt.Errorf("payload is %d bytes; the dead zone holds %d", end-start, limit-start)
	}
	reserveEnd := limit
	if upto != nil {
		reserveEnd = *upto
	}
	reserved32 := reserveEnd - start
	// Only what the stock image has is checked (1.3's reservation runs past
	// its end, into the zeros the image grew by), as bluewheel's slice does.
	stock := img.Original[min(int(fileOffset), len(img.Original)):min(int(fileOffset+reserved32), len(img.Original))]
	for _, b := range stock {
		if b != 0 {
			return 0, 0, fmt.Errorf("the payload dead zone is not all zero in this osos.bin")
		}
	}
	buf := make([]byte, max(int(reserved32), len(code)))
	copy(buf, code)
	if err := img.Write(int(fileOffset), buf, nil, false); err != nil {
		return 0, 0, err
	}
	return int(end - start), int(limit - start), nil
}

// PlaceHigh appends `high` past Apple's BSS and widens the self-relocator's
// copy length so OSOS brings `.high` along with it at boot. Returns the full
// body size in bytes (IMG1 header included).
func PlaceHigh(img *Image, high []byte, symbols map[string]uint32, tail RelocatorTail, stockBssEnd uint32) (body int, err error) {
	base, ok := symbols["__high_start"]
	if !ok {
		return 0, fmt.Errorf("__high_start not linked")
	}
	endHigh, ok := symbols["__high_end"]
	if !ok {
		return 0, fmt.Errorf("__high_end not linked")
	}
	if uint32(len(high)) != endHigh-base {
		return 0, fmt.Errorf(".high size differs from its symbols")
	}
	if base < stockBssEnd {
		return 0, fmt.Errorf(".high at %#x is inside Apple's BSS (ends %#x)", base, stockBssEnd)
	}
	source, dest, length := tail.Words[0], tail.Words[1], tail.Words[2]
	stock := make([]byte, 12)
	binary.LittleEndian.PutUint32(stock[0:], source)
	binary.LittleEndian.PutUint32(stock[4:], dest)
	binary.LittleEndian.PutUint32(stock[8:], length)
	if !bytesEqual(img.Original[int(tail.Offset):int(tail.Offset)+12], stock) {
		return 0, fmt.Errorf("relocator literals differ from firmware.json")
	}
	// The second copy reads the body straight from its own buffer at `source`
	// into `dest`; dest-base must equal source. The stock file ends a short
	// trailer past the end of that copy, which the copy skips: a few bytes
	// of Apple's, then the decrypt's padding of the body (12 bytes on 2.0.4,
	// 0x24 on 2.0.5; bluewheel toolkit/image.py bounds it below 0x40).
	if dest-img.RuntimeBase != source {
		return 0, fmt.Errorf("relocator tail does not end at the stock body end")
	}
	trailer := len(img.Original) - img.Offset(dest+length)
	if trailer < 0 || trailer >= 0x40 {
		return 0, fmt.Errorf("relocator tail does not end at the stock body end")
	}

	offset := img.Offset(base)
	size := offset + len(high)
	// Round up so size + img1HeaderSize is a whole-MiB multiple.
	rem := (uint32(size) + img1HeaderSize) % sizeStep
	if rem != 0 {
		size += int(sizeStep - rem)
	}
	if uint32(size)+img1HeaderSize > maxOSOSBody {
		return 0, fmt.Errorf("OSOS body would be %#x bytes; only %#x has booted on a device",
			uint32(size)+img1HeaderSize, maxOSOSBody)
	}
	if size > len(img.Data) {
		img.Data = append(img.Data, make([]byte, size-len(img.Data))...)
	}
	if err := img.Write(offset, high, nil, false); err != nil {
		return 0, err
	}
	newLen := base + uint32(len(high)) - dest
	lenBuf := make([]byte, 4)
	binary.LittleEndian.PutUint32(lenBuf, newLen)
	expBuf := make([]byte, 4)
	binary.LittleEndian.PutUint32(expBuf, length)
	if err := img.Write(int(tail.Offset)+8, lenBuf, expBuf, true); err != nil {
		return 0, err
	}
	return size + int(img1HeaderSize), nil
}

// ApplyHooks walks the hook list, checks each site against its stock bytes,
// encodes the new word (ARM bl for Call, ARM b for Branch, ldr-pc for Jump,
// raw for Word and Pointer) and writes it.
//
// Two shapes of hook are accepted:
//   - with Symbol set: resolve via the symbols map and range-check against
//     the linked payload / high extents (this is the shape the .work-tree
//     fixture loader produces).
//   - with Symbol empty: trust hook.Value as the already-resolved target
//     address (recipe.json path; the emitter did the range check at CI
//     time). Only alignment is re-checked.
func ApplyHooks(img *Image, hooks []Hook, symbols map[string]uint32) error {
	// Range extents are optional: the recipe path never uses them.
	payloadStart := symbols["__payload_start"]
	payloadEnd := symbols["__payload_end"]
	highStart := symbols["__high_start"]
	highEnd := symbols["__high_end"]

	for _, hook := range hooks {
		var value uint32
		switch {
		case hook.Kind == HookWord:
			value = hook.Value
		case hook.Symbol != "":
			v, ok := symbols[hook.Symbol]
			if !ok {
				return fmt.Errorf("hook target %q is not linked", hook.Symbol)
			}
			inPayload := payloadEnd > 0 && v >= payloadStart && v < payloadEnd
			inHigh := highEnd > 0 && v >= highStart && v < highEnd
			if v%4 != 0 || (!inPayload && !inHigh) {
				return fmt.Errorf("hook target %q must be ARM code in the payload", hook.Symbol)
			}
			value = v
		default:
			value = hook.Value
			if value%4 != 0 {
				return fmt.Errorf("hook at %#x: pre-resolved target %#x is unaligned",
					hook.Address, value)
			}
		}
		if hook.Address%4 != 0 {
			return fmt.Errorf("unaligned hook at %#x", hook.Address)
		}
		switch hook.Kind {
		case HookCall:
			// Keep the stock condition nibble (PATCH_CALL_COND): top 4 bits
			// of the before-word's MSB byte.
			if len(hook.Before) < 4 {
				return fmt.Errorf("Call hook at %#x: before is %d bytes, need 4", hook.Address, len(hook.Before))
			}
			cond := uint32(hook.Before[3] >> 4)
			v, err := ArmBL(hook.Address, value, cond, true)
			if err != nil {
				return err
			}
			value = v
		case HookBranch:
			v, err := ArmBL(hook.Address, value, 0xE, false)
			if err != nil {
				return err
			}
			value = v
		}
		var data []byte
		if hook.Kind == HookJump {
			data = make([]byte, 8)
			binary.LittleEndian.PutUint32(data[0:], 0xE51FF004) // ldr pc, [pc, #-4]
			binary.LittleEndian.PutUint32(data[4:], value)
		} else {
			data = make([]byte, 4)
			binary.LittleEndian.PutUint32(data, value)
		}
		if err := img.Write(img.Offset(hook.Address), data, hook.Before, false); err != nil {
			return err
		}
	}
	return nil
}

// Recipe bundles everything PatchOSOS needs. Payload + Symbols + Hooks are
// always present; High / RelocatorTail / StockBSSEnd are set for profiles
// that carry a .high section (full, bt, formats on 2.0.4).
type Recipe struct {
	LoadOffset    uint32
	Payload       []byte
	Symbols       map[string]uint32
	Hooks         []Hook
	High          []byte // empty for profiles with no .high
	RelocatorTail RelocatorTail
	StockBSSEnd   uint32
	LBA48         *LBA48 // 1.1.2 and 2.0.1 add-on; needs donor bytes (PatchOSOSDonor)
}

// PatchOSOS runs the three operations in bluewheel's order and returns the
// patched image bytes. The input slice is not mutated.
func PatchOSOS(stockOsos []byte, r Recipe) ([]byte, error) {
	return PatchOSOSDonor(stockOsos, r, nil)
}

// PatchOSOSDonor is PatchOSOS for recipes whose ops copy another
// firmware's code (lba48), with those pieces in donor; each is checked
// against its pin. Ops run in bluewheel's order: payload, hooks, high,
// lba48.
func PatchOSOSDonor(stockOsos []byte, r Recipe, donor DonorBytes) ([]byte, error) {
	img := NewImage(stockOsos, r.LoadOffset)
	if _, _, err := PlacePayload(img, r.Payload, r.Symbols, nil); err != nil {
		return nil, err
	}
	if err := ApplyHooks(img, r.Hooks, r.Symbols); err != nil {
		return nil, err
	}
	if len(r.High) > 0 {
		if _, err := PlaceHigh(img, r.High, r.Symbols, r.RelocatorTail, r.StockBSSEnd); err != nil {
			return nil, err
		}
	}
	if r.LBA48 != nil {
		if err := ApplyLBA48(img, r.LBA48, donor); err != nil {
			return nil, err
		}
	}
	return img.Data, nil
}

func bytesEqual(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
