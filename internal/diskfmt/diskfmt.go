// SPDX-License-Identifier: GPL-3.0-or-later

// Package diskfmt writes an empty music volume onto an iPod classic's disk
// as the host sees it in disk mode: a partition table and a filesystem,
// with the parameters the iPod's firmware and iTunes work with. It is
// WheelHouse's own writer (no mkfs): it runs over the SCSI connection the
// flash uses, the same on Linux, macOS and Windows.
//
// The two layouts are those of two working iPods (2026-11-11):
//
//   - FAT32 (a "Windows-formatted" iPod): a DOS partition table with one
//     partition, type 0x0C, from 1 MiB to the disk's end; FAT32 with
//     32 KiB clusters, 32 reserved sectors, 2 FATs. Bigger clusters, which
//     mkfs.fat picks by itself on a big disk, the firmware can't use.
//   - HFS+ (a "Mac-formatted" iPod): an Apple Partition Map with the
//     map's own entry (blocks 1-62) and one Apple_HFS partition "disk"
//     from block 64; HFS+ (not journaled, not case-sensitive) with 16 KiB
//     allocation blocks, laid out as mkfs.hfsplus -b 16384 does (Apple's
//     newfs_hfs: its B-tree sizes by volume size, the gap after the
//     attributes file).
//
// On an iPod classic the firmware partition is not in these tables: the
// iPod keeps it in a map of its own before the host's block 0.
package diskfmt

import (
	"errors"
	"fmt"
	"io"
	"time"
)

// Disk is the iPod's disk as the host sees it: whole blocks by LBA.
type Disk interface {
	ReadBlocks(lba uint64, n int) ([]byte, error)
	WriteBlocks(lba uint64, data []byte) error
}

// Geometry is the disk's size: Blocks blocks of BlockSize bytes.
type Geometry struct {
	Blocks    uint64
	BlockSize int
}

// Bytes is the disk's size in bytes.
func (g Geometry) Bytes() uint64 { return g.Blocks * uint64(g.BlockSize) }

func (g Geometry) check() error {
	bs := g.BlockSize
	if bs < 512 || bs > 4096 || bs&(bs-1) != 0 {
		return fmt.Errorf("a disk with %d-byte blocks can't be formatted for an iPod", bs)
	}
	if g.Bytes() < 1<<30 {
		return fmt.Errorf("the disk is %d bytes, too small for an iPod's music volume", g.Bytes())
	}
	return nil
}

// FS is a filesystem Format writes.
type FS string

const (
	FAT32   FS = "fat32"
	HFSPlus FS = "hfsplus"
)

// ParseFS reads a filesystem's name as the CLI takes it.
func ParseFS(s string) (FS, error) {
	switch s {
	case "fat32", "FAT32", "fat", "vfat":
		return FAT32, nil
	case "hfsplus", "hfs+", "HFS+", "hfs":
		return HFSPlus, nil
	}
	return "", fmt.Errorf("unknown filesystem %q (fat32 or hfsplus)", s)
}

// String names the filesystem for people.
func (f FS) String() string {
	switch f {
	case FAT32:
		return "FAT32"
	case HFSPlus:
		return "HFS+"
	}
	return string(f)
}

// Options are what Format may be told; the zero value works.
type Options struct {
	// Name is the volume's name ("IPOD" on FAT32, "iPod" on HFS+ when "").
	Name string
	// Now stamps the volume (time.Now when zero).
	Now time.Time
	// Rand gives the volume's serial number or identifier (crypto/rand
	// when nil).
	Rand io.Reader
	// Progress is told how much is written, in [0, 1].
	Progress func(float64)
}

// chunkBytes is how much one WriteBlocks call carries: the size of the
// flash's chunks, which every SCSI transport WheelHouse uses takes.
const chunkBytes = 32 << 10

// span is a run of blocks Format writes: zeros, with the pieces laid over.
type span struct {
	lba, blocks uint64
}

// piece is bytes at a byte offset of the disk.
type piece struct {
	off  uint64
	data []byte
}

// image is what a format writes: every span, in order, zero except where a
// piece lies. The partition table's span comes last, so a format that is
// cut short leaves a disk without one, not a table over half a volume.
type image struct {
	spans  []span
	pieces []piece
}

func (im *image) zero(lba, blocks uint64) { im.spans = append(im.spans, span{lba, blocks}) }
func (im *image) put(off uint64, data []byte) {
	im.pieces = append(im.pieces, piece{off, data})
}

// write sends the image to the disk.
func (im *image) write(d Disk, g Geometry, progress func(float64)) error {
	bs := uint64(g.BlockSize)
	var total, done uint64
	for _, s := range im.spans {
		if s.lba+s.blocks > g.Blocks {
			return fmt.Errorf("diskfmt: blocks %d+%d are past the disk's end (%d)", s.lba, s.blocks, g.Blocks)
		}
		total += s.blocks
	}
	for _, p := range im.pieces {
		if !im.covered(p, bs) {
			return fmt.Errorf("diskfmt: %d bytes at %d are outside what is written", len(p.data), p.off)
		}
	}
	per := uint64(chunkBytes) / bs
	for _, s := range im.spans {
		for at := s.lba; at < s.lba+s.blocks; at += per {
			n := min(per, s.lba+s.blocks-at)
			buf := make([]byte, n*bs)
			lo, hi := at*bs, (at+n)*bs
			for _, p := range im.pieces {
				pLo, pHi := p.off, p.off+uint64(len(p.data))
				if pHi <= lo || pLo >= hi {
					continue
				}
				from, to := max(lo, pLo), min(hi, pHi)
				copy(buf[from-lo:to-lo], p.data[from-pLo:to-pLo])
			}
			if err := d.WriteBlocks(at, buf); err != nil {
				return fmt.Errorf("writing blocks %d-%d: %w", at, at+n-1, err)
			}
			done += n
			if progress != nil {
				progress(float64(done) / float64(total))
			}
		}
	}
	return nil
}

// covered: the piece lies inside one span.
func (im *image) covered(p piece, bs uint64) bool {
	for _, s := range im.spans {
		if p.off >= s.lba*bs && p.off+uint64(len(p.data)) <= (s.lba+s.blocks)*bs {
			return true
		}
	}
	return false
}

// Format writes an empty volume of the given filesystem over the whole
// disk. Whatever the disk held is gone.
func Format(d Disk, g Geometry, fs FS, o Options) error {
	if err := g.check(); err != nil {
		return err
	}
	if o.Now.IsZero() {
		o.Now = time.Now()
	}
	var (
		im  *image
		err error
	)
	switch fs {
	case FAT32:
		im, err = fat32Image(g, o)
	case HFSPlus:
		im, err = hfsPlusImage(g, o)
	default:
		return fmt.Errorf("diskfmt: unknown filesystem %q", fs)
	}
	if err != nil {
		return err
	}
	return im.write(d, g, o.Progress)
}

// Content is what Probe found at the start of a disk.
type Content struct {
	// Blank: no partition table and no filesystem, so no files to lose.
	Blank bool
	// What names what was found ("a DOS partition table", …); "" if Blank.
	What string
}

// Probe looks at the start of the disk for a partition table or a
// filesystem. A disk with neither is blank: nothing on it can be read as
// files. It only reads.
func Probe(d Disk, g Geometry) (Content, error) {
	bs := g.BlockSize
	if bs < 512 {
		return Content{}, errors.New("diskfmt: block size under 512")
	}
	n := max(1, 2048/bs) + 1 // through byte 2048: the block after the first, and an HFS+ header
	head, err := d.ReadBlocks(0, n)
	if err != nil {
		return Content{}, err
	}
	if len(head) < n*bs {
		return Content{}, fmt.Errorf("diskfmt: read %d bytes of the disk's start, want %d", len(head), n*bs)
	}
	b1 := head[bs:]
	switch {
	case string(head[:2]) == "ER" || string(b1[:2]) == "PM":
		return Content{What: "an Apple partition map"}, nil
	case string(b1[:8]) == "EFI PART":
		return Content{What: "a GUID partition table"}, nil
	case string(head[1024:1026]) == "H+" || string(head[1024:1026]) == "HX" || string(head[1024:1026]) == "BD":
		return Content{What: "an HFS volume"}, nil
	}
	if head[510] == 0x55 && head[511] == 0xAA {
		if string(head[82:87]) == "FAT32" || string(head[54:57]) == "FAT" || string(head[3:8]) == "EXFAT" ||
			string(head[3:7]) == "NTFS" {
			return Content{What: "a filesystem"}, nil
		}
		for i := 0; i < 4; i++ {
			e := head[446+16*i : 462+16*i]
			if e[4] != 0 && (e[12]|e[13]|e[14]|e[15]) != 0 {
				return Content{What: "a DOS partition table"}, nil
			}
		}
	}
	return Content{Blank: true}, nil
}
