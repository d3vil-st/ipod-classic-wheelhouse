// SPDX-License-Identifier: GPL-3.0-or-later

package bundle

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
)

// DonorSlice is a piece of another firmware's plaintext osos.bin that a
// recipe op copies (lba48: 2.0.4 code into 1.1.2). The recipe carries
// only its address, size and sha256; the bytes come from the user's own
// device at install time.
type DonorSlice struct {
	Source uint32 // runtime address in the donor firmware
	Size   uint32
	SHA256 string
}

// LBA48 is the recipe's lba48 op, the data form of bluewheel's
// toolkit/lba48.py: 2.0.4's PATA read and write bodies replace 1.1.2's
// (calls relinked), and a thunk on the IDENTIFY load falls back to
// words 100-101 for disks above 128 GiB.
type LBA48 struct {
	DonorFirmware   string
	DonorOsosSHA256 string // the donor's plaintext osos pin, for reference
	DonorLoad       uint32 // donor runtime address = osos.bin offset + DonorLoad
	Bodies          []LBA48Body
	Calls           []LBA48Call
	IdentifyLoad    uint32 // the 1.1.2 instruction the thunk replaces
	Fallback        DonorSlice
	Thunk           uint32
	BXLR            uint32
}

// LBA48Body is one donor body and the 1.1.2 slot it overwrites.
type LBA48Body struct {
	DonorSlice
	Slot uint32
}

// LBA48Call is a BL inside a donor body, relinked to a 1.1.2 target.
type LBA48Call struct {
	Site      uint32 // donor address of the call
	Condition uint32
	Target    uint32 // 1.1.2 address
}

// Slices lists every donor piece the op needs.
func (l *LBA48) Slices() []DonorSlice {
	out := make([]DonorSlice, 0, len(l.Bodies)+1)
	for _, b := range l.Bodies {
		out = append(out, b.DonorSlice)
	}
	return append(out, l.Fallback)
}

// FileOffset is the slice's offset in the donor's plaintext osos.bin.
func (l *LBA48) FileOffset(s DonorSlice) int { return int(s.Source - l.DonorLoad) }

// DonorBytes maps a slice's donor address to its bytes.
type DonorBytes map[uint32][]byte

func (d DonorBytes) get(s DonorSlice) ([]byte, error) {
	data, ok := d[s.Source]
	if !ok {
		return nil, fmt.Errorf("lba48: donor slice %#x (+%#x) not provided", s.Source, s.Size)
	}
	if uint32(len(data)) != s.Size {
		return nil, fmt.Errorf("lba48: donor slice %#x is %d bytes, want %d", s.Source, len(data), s.Size)
	}
	sum := sha256.Sum256(data)
	if got := hex.EncodeToString(sum[:]); got != s.SHA256 {
		return nil, fmt.Errorf("lba48: donor slice %#x sha256 %s, recipe pins %s", s.Source, got, s.SHA256)
	}
	return data, nil
}

// ApplyLBA48 is lba48.apply: write the bodies with their calls relinked,
// then the thunk (the stock IDENTIFY load, the donor's 8-byte fallback,
// bx lr) and the BL to it. Every donor slice is checked against its pin.
func ApplyLBA48(img *Image, l *LBA48, donor DonorBytes) error {
	word := func(v uint32) []byte {
		b := make([]byte, 4)
		binary.LittleEndian.PutUint32(b, v)
		return b
	}
	for _, b := range l.Bodies {
		src, err := donor.get(b.DonorSlice)
		if err != nil {
			return err
		}
		body := append([]byte(nil), src...)
		for _, c := range l.Calls {
			if c.Site < b.Source || c.Site >= b.Source+b.Size {
				continue
			}
			at := c.Site - b.Source
			bl, err := ArmBL(b.Slot+at, c.Target, c.Condition, true)
			if err != nil {
				return fmt.Errorf("lba48: %w", err)
			}
			copy(body[at:at+4], word(bl))
		}
		if err := img.Write(img.Offset(b.Slot), body, nil, false); err != nil {
			return fmt.Errorf("lba48: body %#x: %w", b.Slot, err)
		}
	}
	fallback, err := donor.get(l.Fallback)
	if err != nil {
		return err
	}
	at := img.Offset(l.IdentifyLoad)
	if at < 0 || at+4 > len(img.Original) {
		return fmt.Errorf("lba48: IDENTIFY load %#x outside the image", l.IdentifyLoad)
	}
	thunk := append(append(append([]byte(nil), img.Original[at:at+4]...), fallback...), word(l.BXLR)...)
	if err := img.Write(img.Offset(l.Thunk), thunk, nil, false); err != nil {
		return fmt.Errorf("lba48: thunk: %w", err)
	}
	bl, err := ArmBL(l.IdentifyLoad, l.Thunk, 0xE, true)
	if err != nil {
		return fmt.Errorf("lba48: %w", err)
	}
	if err := img.Write(at, word(bl), nil, false); err != nil {
		return fmt.Errorf("lba48: IDENTIFY hook: %w", err)
	}
	return nil
}
