// SPDX-License-Identifier: GPL-3.0-or-later

package diskfmt

import (
	"encoding/binary"
	"fmt"
)

// Extent is how much of the disk the music volume at its start uses: the
// partition table's partition and the filesystem inside it, as Measure
// reads them. An iPod formatted while its firmware saw less of the disk
// (1.1.2 without lba48 shows a disk above 128 GiB as 128 GiB) keeps that
// size after a firmware that sees all of it.
type Extent struct {
	What         string // the layout found ("FAT32 in a DOS partition", …); "" if not understood
	FS           FS     // its filesystem, "" if not one Format writes
	PartitionEnd uint64 // bytes: where the partition ends (the volume's own end with no table)
	VolumeEnd    uint64 // bytes: where the filesystem ends

	Table bool // a DOS partition table holds it (FitPartition can fit that)

	entry int // the entry that does
}

// Known reports whether Measure understood the layout.
func (e Extent) Known() bool { return e.What != "" && e.VolumeEnd > 0 }

// Verdict is what an Extent needs on a disk of a given size.
type Verdict int

const (
	// Fits: leave it (also: not understood).
	Fits Verdict = iota
	// TableOverrun: the DOS partition runs past the disk's end but the
	// filesystem fits; FitPartition shortens the entry, nothing is lost.
	TableOverrun
	// Short: the filesystem leaves more than 1% of the disk (and at least
	// 256 MiB) unused; only re-creating the volume (Format) uses it, which
	// erases it.
	Short
	// TooLarge: the filesystem is larger than the disk, formatted by a
	// firmware that saw more of it (1.1.2 with lba48, before Apple's 1.1.2
	// or a custom one without lba48, which see a disk above 128 GiB as
	// 128 GiB). Only re-creating it at the disk's size (Format) makes it
	// match, which erases it.
	TooLarge
)

// Assess says what the volume needs on disk g.
func (e Extent) Assess(g Geometry) Verdict {
	if !e.Known() {
		return Fits
	}
	disk := g.Bytes()
	if e.VolumeEnd > disk {
		return TooLarge
	}
	if unused := disk - e.VolumeEnd; unused > disk/100 && unused >= 256<<20 {
		return Short
	}
	if e.PartitionEnd > disk && e.Table {
		return TableOverrun
	}
	return Fits
}

// FitPartition shortens the DOS partition entry that holds the volume to
// end at the disk's end, when the filesystem in it fits there (Assess
// says TableOverrun). It writes block 0 only.
func FitPartition(d Disk, g Geometry) error {
	e, err := Measure(d, g)
	if err != nil {
		return err
	}
	if e.Assess(g) != TableOverrun {
		return fmt.Errorf("diskfmt: the partition table doesn't need fitting")
	}
	head, err := d.ReadBlocks(0, 1)
	if err != nil {
		return err
	}
	le := binary.LittleEndian
	entry := head[446+16*e.entry : 462+16*e.entry]
	start := uint64(le.Uint32(entry[8:]))
	if start >= g.Blocks || (g.Blocks-start)*uint64(g.BlockSize) < e.VolumeEnd-start*uint64(g.BlockSize) {
		return fmt.Errorf("diskfmt: the volume doesn't fit the disk")
	}
	out := append([]byte(nil), head...)
	le.PutUint32(out[446+16*e.entry+12:], uint32(g.Blocks-start))
	return d.WriteBlocks(0, out)
}

// Measure reads the partition table and the filesystem at the start of the
// disk: a DOS table with FAT32 or HFS+ in it, a bare FAT32 volume, or an
// Apple partition map with HFS+. Anything else is an Extent that isn't
// Known. It only reads.
func Measure(d Disk, g Geometry) (Extent, error) {
	bs := uint64(g.BlockSize)
	if bs < 512 {
		return Extent{}, fmt.Errorf("diskfmt: block size under 512")
	}
	head, err := d.ReadBlocks(0, 1)
	if err != nil {
		return Extent{}, err
	}
	le, be := binary.LittleEndian, binary.BigEndian

	// fsAt measures the filesystem starting at block lba.
	fsAt := func(lba uint64) (FS, uint64, error) {
		n := max(1, 2048/int(bs))
		b, err := d.ReadBlocks(lba, n)
		if err != nil {
			return "", 0, err
		}
		base := lba * bs
		if b[510] == 0x55 && b[511] == 0xAA && string(b[82:87]) == "FAT32" {
			sector := uint64(le.Uint16(b[11:]))
			total := uint64(le.Uint32(b[32:]))
			if t16 := uint64(le.Uint16(b[19:])); t16 != 0 {
				total = t16
			}
			if sector < 512 || total == 0 {
				return "", 0, nil
			}
			return FAT32, base + total*sector, nil
		}
		if len(b) >= 1024+48 && (string(b[1024:1026]) == "H+" || string(b[1024:1026]) == "HX") {
			blockSize := uint64(be.Uint32(b[1024+40:]))
			total := uint64(be.Uint32(b[1024+44:]))
			if blockSize < 512 || total == 0 {
				return "", 0, nil
			}
			return HFSPlus, base + total*blockSize, nil
		}
		return "", 0, nil
	}

	switch {
	case string(head[:2]) == "ER": // Apple partition map: the driver descriptor, then entries
		mapBlock := uint64(be.Uint16(head[2:]))
		if mapBlock == 0 {
			mapBlock = 512
		}
		for i := uint64(1); i < 64; i++ {
			e, err := d.ReadBlocks(i*mapBlock/bs, 1)
			if err != nil {
				return Extent{}, err
			}
			e = e[(i*mapBlock)%bs:]
			if string(e[:2]) != "PM" {
				break
			}
			if string(e[48:57]) != "Apple_HFS" {
				continue
			}
			start, blocks := uint64(be.Uint32(e[8:]))*mapBlock, uint64(be.Uint32(e[12:]))*mapBlock
			fs, end, err := fsAt(start / bs)
			if err != nil || fs == "" {
				return Extent{}, err
			}
			return Extent{What: fs.String() + " in an Apple partition map", FS: fs,
				PartitionEnd: start + blocks, VolumeEnd: end}, nil
		}
		return Extent{}, nil
	case head[510] == 0x55 && head[511] == 0xAA && string(head[82:87]) == "FAT32":
		fs, end, err := fsAt(0)
		if err != nil || fs == "" {
			return Extent{}, err
		}
		return Extent{What: "FAT32 without a partition table", FS: fs, PartitionEnd: end, VolumeEnd: end}, nil
	case head[510] == 0x55 && head[511] == 0xAA:
		// DOS partition table: the partition with the furthest end holds the volume
		var start, end uint64
		entry := -1
		for i := 0; i < 4; i++ {
			e := head[446+16*i : 462+16*i]
			if e[4] == 0 || e[4] == 0xEE { // empty, or a GPT's protective entry
				if e[4] == 0xEE {
					return Extent{}, nil
				}
				continue
			}
			s, n := uint64(le.Uint32(e[8:])), uint64(le.Uint32(e[12:]))
			if n != 0 && (s+n)*bs > end {
				start, end, entry = s*bs, (s+n)*bs, i
			}
		}
		if end == 0 {
			return Extent{}, nil
		}
		if start/bs >= g.Blocks {
			return Extent{What: "a DOS partition starting past the disk's end", PartitionEnd: end, VolumeEnd: end}, nil
		}
		fs, vend, err := fsAt(start / bs)
		if err != nil || fs == "" {
			return Extent{}, err
		}
		return Extent{What: fs.String() + " in a DOS partition", FS: fs, PartitionEnd: end, VolumeEnd: vend,
			Table: true, entry: entry}, nil
	}
	return Extent{}, nil
}
