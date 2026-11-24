// SPDX-License-Identifier: GPL-3.0-or-later
//
// MSE assembly — a Go port of bluewheel's `toolkit/bundle.py:assemble()`
// (bluewheel is GPL-3.0-or-later). Byte-identical with the Python reference
// against pinned albumyear/2.0.4 builds.
//
// The stock MSE keeps an `!ATA` directory at 0x5000 listing four
// components (rsrc / osos / aupd / hash) at 0x1000-aligned offsets,
// each carrying a 0x1000 trailer past its directory `length`. This
// assembler:
//
//   1. parses the directory;
//   2. switches the user's decrypted `osos` to IMG1 format 4 (the
//      format freeboot's patched ONB accepts) and stamps the three
//      IMG1 size words so the on-NOR ONB hashes the whole image;
//   3. pulls each component (its `length + 0x1000`) out of stock;
//   4. drops `aupd` (Apple's updater would re-flash the stock ONB on
//      the next boot and remove freeboot's patch);
//   5. rebuilds the bundle 0x1000-aligned, rewrites each `!ATA`
//      entry's `(offset, length)`, and lays down the six "half"
//      terminator slots the stock format expects.

package bundle

import (
	"bytes"
	"encoding/binary"
	"fmt"
)

// Stock MSE layout constants, identical to bluewheel/toolkit/bundle.py.
const (
	mseDirectoryOff = 0x5000 // first !ATA entry
	mseEntrySize    = 0x28   // one directory entry
	mseSlots        = 16     // directory slots in total
	mseAlign        = 0x1000 // on-disk alignment + per-component trailer
	freebootFormat  = 4      // IMG1 format byte freeboot's ONB accepts
)

var (
	// img1Magic is the leading tag of every stock iPod OSOS image.
	img1Magic = []byte("87021.0")

	// ataTag marks a live directory entry.
	ataTag = []byte("!ATA")

	// halfTerminator is one of the six 0x24 zero + 0xff ff ff ff slots
	// the stock updater fills behind live entries.
	halfTerminator = append(bytes.Repeat([]byte{0}, 0x24),
		0xff, 0xff, 0xff, 0xff)

	// expectedOrder is the component order every stock Classic MSE has;
	// the assembler relies on it when dropping aupd.
	expectedOrder = [4]string{"rsrc", "osos", "aupd", "hash"}
)

// mseEntry is one 0x28-byte !ATA directory slot.
type mseEntry struct {
	raw [mseEntrySize]byte
}

// name returns the entry's four-character component tag. Stock entries
// store the tag little-endian (e.g. "osos" lands as 's','o','s','o'),
// so we read bytes 4..8 reversed, matching bluewheel's `_name()`.
func (e *mseEntry) name() string {
	return string([]byte{e.raw[7], e.raw[6], e.raw[5], e.raw[4]})
}

// offLen returns the component's start offset and (trailer-less) length.
func (e *mseEntry) offLen() (uint32, uint32) {
	return binary.LittleEndian.Uint32(e.raw[0xC:0x10]),
		binary.LittleEndian.Uint32(e.raw[0x10:0x14])
}

// setOffLen rewrites the entry's `(offset, length)` pair in place.
func (e *mseEntry) setOffLen(off, length uint32) {
	binary.LittleEndian.PutUint32(e.raw[0xC:0x10], off)
	binary.LittleEndian.PutUint32(e.raw[0x10:0x14], length)
}

// parseEntries reads the 16-slot directory starting at 0x5000. Live
// slots must carry the "!ATA" tag; the first all-zero slot terminates
// the list. Mirrors `_entries()` in bluewheel's bundle.py.
func parseEntries(stock []byte) ([]mseEntry, error) {
	if len(stock) < mseDirectoryOff+mseSlots*mseEntrySize {
		return nil, fmt.Errorf("mse: directory truncated (%d bytes)", len(stock))
	}
	var entries []mseEntry
	for i := 0; i < mseSlots; i++ {
		base := mseDirectoryOff + i*mseEntrySize
		tag := stock[base : base+4]
		if bytes.Equal(tag, []byte{0, 0, 0, 0}) {
			return entries, nil
		}
		if !bytes.Equal(tag, ataTag) {
			return nil, fmt.Errorf("mse: unexpected directory entry %q at slot %d", tag, i)
		}
		var e mseEntry
		copy(e.raw[:], stock[base:base+mseEntrySize])
		entries = append(entries, e)
	}
	return nil, fmt.Errorf("mse: directory has no terminator")
}

// alignUp rounds n up to the next multiple of mseAlign; mseAlign is a
// power of two so a mask would work, but we keep the formula explicit.
func padToAlign(n int) int {
	r := n % mseAlign
	if r == 0 {
		return 0
	}
	return mseAlign - r
}

// Assemble produces a freeboot-flashable MSE from the user's stock
// bundle (`stock`) and their decrypted, patched OSOS image (`osos`).
//
// It is a direct port of bluewheel/toolkit/bundle.py:assemble() and
// must stay byte-identical: wheelhouse's host step verifies the final
// bundle against a device-tested golden hash before flashing, so any
// divergence from the Python reference turns into a fail-closed refuse,
// not a bricked device.
//
// Steps (same numbering as the Python):
//   - parse the 16-slot !ATA directory; require the Classic's
//     rsrc / osos / aupd / hash order.
//   - set osos[7] = 4 (freeboot plaintext format) and stamp three
//     IMG1 size words at osos+0xC with len(osos)+0x1000-0x800.
//   - take each component as stock[start : start+length+0x1000] so
//     the trailer rides along; replace the osos component with the
//     patched image plus a 0x1000 zero pad; drop aupd.
//   - copy stock[:rsrc_start], append each kept component, 0x1000-
//     align, rewriting each entry's (offset, len(data)-0x1000).
//   - lay down six HALF_TERMINATOR slots after the live entries,
//     then zero slots to fill the 16.
//
// Assemble does not mutate `stock` or `osos`.
func Assemble(stock, osos []byte) ([]byte, error) {
	entries, err := parseEntries(stock)
	if err != nil {
		return nil, err
	}
	if len(entries) != len(expectedOrder) {
		names := make([]string, len(entries))
		for i := range entries {
			names[i] = entries[i].name()
		}
		return nil, fmt.Errorf("mse: unexpected component order %v", names)
	}
	for i := range entries {
		if entries[i].name() != expectedOrder[i] {
			names := make([]string, len(entries))
			for j := range entries {
				names[j] = entries[j].name()
			}
			return nil, fmt.Errorf("mse: unexpected component order %v", names)
		}
	}
	if !bytes.HasPrefix(osos, img1Magic) {
		return nil, fmt.Errorf("mse: osos is not an IMG1 image (missing %q)", img1Magic)
	}
	if len(osos) < 0x18 {
		return nil, fmt.Errorf("mse: osos is truncated (%d bytes)", len(osos))
	}

	// Stamp format=4 + the three IMG1 size words (header + body + the
	// 0x1000 trailer the MSE carries, minus the IMG1 header area; see
	// bluewheel for why 2.0.4's ONB hashes exactly this many bytes).
	patched := make([]byte, len(osos))
	copy(patched, osos)
	patched[7] = freebootFormat
	size := uint32(len(patched) + mseAlign - 0x800)
	binary.LittleEndian.PutUint32(patched[0xC:0x10], size)
	binary.LittleEndian.PutUint32(patched[0x10:0x14], size)
	binary.LittleEndian.PutUint32(patched[0x14:0x18], size)

	// Pull each component out of stock (its on-disk length is the
	// directory `length` plus the 0x1000 trailer).
	components := make([][]byte, len(entries))
	for i := range entries {
		off, length := entries[i].offLen()
		start := int(off)
		end := start + int(length) + mseAlign
		if start < 0 || end > len(stock) || start > end {
			return nil, fmt.Errorf("mse: component %s out of range [%d,%d) of %d",
				entries[i].name(), start, end, len(stock))
		}
		components[i] = stock[start:end]
	}

	// Replace osos with the patched image + 0x1000 zero padding, matching
	// `components[1] = bytes(osos) + bytes(ALIGN)` in bluewheel.
	newOsos := make([]byte, len(patched)+mseAlign)
	copy(newOsos, patched)
	components[1] = newOsos

	// Drop aupd (index 2 in both parallel slices).
	entries = append(entries[:2], entries[3:]...)
	components = append(components[:2], components[3:]...)

	// Rebuild. Copy stock bytes up to rsrc_start (directory + any pad),
	// then place each component on a 0x1000 boundary.
	rsrcStart, _ := entries[0].offLen()
	if int(rsrcStart) > len(stock) {
		return nil, fmt.Errorf("mse: rsrc start %#x past stock size %d",
			rsrcStart, len(stock))
	}
	// One allocation of the bundle's exact size (a ~95 MB buffer grown by
	// append was copied several times over), each component at its aligned
	// offset, the gaps zero.
	total := int(rsrcStart)
	for _, data := range components {
		total += len(data)
		total += padToAlign(total)
	}
	out := make([]byte, total)
	copy(out, stock[:int(rsrcStart)])
	at := int(rsrcStart)
	for i := range entries {
		data := components[i]
		entries[i].setOffLen(uint32(at), uint32(len(data)-mseAlign))
		copy(out[at:], data)
		at += len(data)
		at += padToAlign(at)
	}

	// Rewrite the 16 directory slots: live entries first, then six
	// HALF_TERMINATORs, then zero slots. The directory sits at 0x5000
	// and therefore inside the stock-preserved prefix we copied above.
	if mseDirectoryOff+mseSlots*mseEntrySize > len(out) {
		return nil, fmt.Errorf("mse: output %d too short for directory", len(out))
	}
	for i := 0; i < mseSlots; i++ {
		slot := mseDirectoryOff + i*mseEntrySize
		switch {
		case i < len(entries):
			copy(out[slot:slot+mseEntrySize], entries[i].raw[:])
		case i < len(entries)+6:
			copy(out[slot:slot+mseEntrySize], halfTerminator)
		default:
			for j := 0; j < mseEntrySize; j++ {
				out[slot+j] = 0
			}
		}
	}
	return out, nil
}
