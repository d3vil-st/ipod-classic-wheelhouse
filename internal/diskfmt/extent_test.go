// SPDX-License-Identifier: GPL-3.0-or-later

package diskfmt

import (
	"encoding/binary"
	"testing"
)

// formatted is a disk of `size` bytes in blocks of bs with fs formatted to
// its first `formatted` bytes (what a firmware that saw only that made).
func formatted(t *testing.T, fs FS, bs int, size, formatted uint64) (*fileDisk, Geometry) {
	t.Helper()
	g := Geometry{Blocks: size / uint64(bs), BlockSize: bs}
	d := newDisk(t, g)
	small := Geometry{Blocks: formatted / uint64(bs), BlockSize: bs}
	if err := Format(d, small, fs, opts()); err != nil {
		t.Fatal(err)
	}
	return d, g
}

func TestExtentAssess(t *testing.T) {
	const gib = 1 << 30
	for _, fs := range []FS{FAT32, HFSPlus} {
		for _, bs := range []int{512, 4096} {
			// formatted at full size: fits
			d, g := formatted(t, fs, bs, 8*gib, 8*gib)
			e, err := Measure(d, g)
			if err != nil || !e.Known() || e.FS != fs {
				t.Fatalf("%s/%d: Measure = %+v, %v", fs, bs, e, err)
			}
			if v := e.Assess(g); v != Fits {
				t.Errorf("%s/%d full size: %v, want Fits", fs, bs, v)
			}
			// formatted while the firmware saw half of it: short
			d, g = formatted(t, fs, bs, 8*gib, 4*gib)
			e, _ = Measure(d, g)
			if v := e.Assess(g); v != Short {
				t.Errorf("%s/%d half: %v (%+v), want Short", fs, bs, v, e)
			}
			// a firmware that sees less of the disk than the volume
			small := Geometry{Blocks: g.Blocks / 4, BlockSize: bs}
			if v := e.Assess(small); v != TooLarge {
				t.Errorf("%s/%d seen smaller: %v, want TooLarge", fs, bs, v)
			}
		}
	}
}

// TestExtentTableOverrun: the iPod of 2026-11-21: a DOS partition past the
// disk's end, a FAT32 volume that fits. FitPartition shortens the entry.
func TestExtentTableOverrun(t *testing.T) {
	const mib = 1 << 20
	d, g := formatted(t, FAT32, 4096, 4096*mib, 4096*mib)
	head, _ := d.ReadBlocks(0, 1)
	start := uint64(binary.LittleEndian.Uint32(head[446+8:]))
	// shrink the volume's own size a little, grow the entry past the end
	boot, _ := d.ReadBlocks(start, 1)
	total := binary.LittleEndian.Uint32(boot[32:])
	binary.LittleEndian.PutUint32(boot[32:], total-256) // 1 MiB short of the partition
	if err := d.WriteBlocks(start, boot); err != nil {
		t.Fatal(err)
	}
	binary.LittleEndian.PutUint32(head[446+12:], uint32(g.Blocks-start+50*mib/4096))
	if err := d.WriteBlocks(0, head); err != nil {
		t.Fatal(err)
	}
	e, err := Measure(d, g)
	if err != nil || e.Assess(g) != TableOverrun {
		t.Fatalf("Assess = %v (%+v, %v), want TableOverrun", e.Assess(g), e, err)
	}
	if err := FitPartition(d, g); err != nil {
		t.Fatal(err)
	}
	e, _ = Measure(d, g)
	if e.Assess(g) != Fits || e.PartitionEnd != g.Bytes() {
		t.Fatalf("after FitPartition: %v, partition end %d, disk %d", e.Assess(g), e.PartitionEnd, g.Bytes())
	}
	if err := FitPartition(d, g); err == nil {
		t.Fatal("FitPartition on a table that fits")
	}
	after, _ := d.ReadBlocks(start, 1)
	if binary.LittleEndian.Uint32(after[32:]) != total-256 {
		t.Fatal("FitPartition touched the volume")
	}
}

func TestExtentUnknown(t *testing.T) {
	g := Geometry{Blocks: 1 << 20, BlockSize: 512}
	d := newDisk(t, g)
	e, err := Measure(d, g)
	if err != nil || e.Known() || e.Assess(g) != Fits {
		t.Fatalf("blank disk: %+v, %v", e, err)
	}
}
