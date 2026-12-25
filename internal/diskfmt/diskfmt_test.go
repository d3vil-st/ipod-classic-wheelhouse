// SPDX-License-Identifier: GPL-3.0-or-later

package diskfmt

import (
	"bytes"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// fileDisk is a disk in a sparse file.
type fileDisk struct {
	f  *os.File
	bs int
	// writes are the LBAs written, in order.
	writes []uint64
}

func (d *fileDisk) ReadBlocks(lba uint64, n int) ([]byte, error) {
	buf := make([]byte, n*d.bs)
	_, err := d.f.ReadAt(buf, int64(lba)*int64(d.bs))
	return buf, err
}

func (d *fileDisk) WriteBlocks(lba uint64, data []byte) error {
	d.writes = append(d.writes, lba)
	_, err := d.f.WriteAt(data, int64(lba)*int64(d.bs))
	return err
}

func newDisk(t *testing.T, g Geometry) *fileDisk {
	t.Helper()
	f, err := os.Create(filepath.Join(t.TempDir(), "disk.img"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	if err := makeSparse(f); err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(int64(g.Bytes())); err != nil {
		t.Fatal(err)
	}
	return &fileDisk{f: f, bs: g.BlockSize}
}

// partition copies a partition of the disk into a file of its own, holes
// kept, for a checker that takes a volume.
func partition(t *testing.T, d *fileDisk, start, blocks uint64) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "volume.img")
	cmd := exec.Command("dd", "if="+d.f.Name(), "of="+out, "bs=1M", "conv=sparse", "iflag=skip_bytes",
		"skip="+itoa(start*uint64(d.bs)), "status=none")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("dd: %v: %s", err, b)
	}
	if err := os.Truncate(out, int64(blocks)*int64(d.bs)); err != nil {
		t.Fatal(err)
	}
	return out
}

func itoa(v uint64) string {
	var b [20]byte
	i := len(b)
	for {
		i--
		b[i] = byte('0' + v%10)
		if v /= 10; v == 0 {
			return string(b[i:])
		}
	}
}

var stamp = time.Date(2026, 11, 11, 20, 0, 0, 0, time.FixedZone("", 3600))

func opts() Options {
	return Options{Now: stamp, Rand: bytes.NewReader([]byte{1, 2, 3, 4, 5, 6, 7, 8})}
}

func TestProbe(t *testing.T) {
	g := Geometry{Blocks: 1 << 20, BlockSize: 4096} // 4 GiB
	d := newDisk(t, g)
	c, err := Probe(d, g)
	if err != nil || !c.Blank {
		t.Fatalf("an empty disk: %+v, %v", c, err)
	}
	if err := Format(d, g, FAT32, opts()); err != nil {
		t.Fatal(err)
	}
	if c, err = Probe(d, g); err != nil || c.Blank || c.What != "a DOS partition table" {
		t.Fatalf("after FAT32: %+v, %v", c, err)
	}
	if err := Format(d, g, HFSPlus, opts()); err != nil {
		t.Fatal(err)
	}
	if c, err = Probe(d, g); err != nil || c.Blank || c.What != "an Apple partition map" {
		t.Fatalf("after HFS+: %+v, %v", c, err)
	}
	// A partition table's signature without partitions is no table.
	sig := make([]byte, 4096)
	sig[510], sig[511] = 0x55, 0xAA
	for lba := uint64(0); lba < 3; lba++ {
		if err := d.WriteBlocks(lba, sig[:4096]); err != nil {
			t.Fatal(err)
		}
		sig[510], sig[511] = 0, 0
	}
	if c, err = Probe(d, g); err != nil || !c.Blank {
		t.Fatalf("a signature alone: %+v, %v", c, err)
	}
}

// The partition table goes last: a format that is cut short leaves a
// blank disk.
func TestTableWrittenLast(t *testing.T) {
	g := Geometry{Blocks: 1 << 20, BlockSize: 4096}
	for _, fs := range []FS{FAT32, HFSPlus} {
		d := newDisk(t, g)
		if err := Format(d, g, fs, opts()); err != nil {
			t.Fatal(err)
		}
		for i, lba := range d.writes {
			if (lba == 0) != (i == len(d.writes)-1) {
				t.Errorf("%s: write %d of %d is at block %d", fs, i+1, len(d.writes), lba)
			}
		}
	}
}

// The plan for a working iPod's disk (2026-11-11): 62,450,625 blocks of 4 KiB,
// no disk written. The bytes are checked on a 4 GiB disk: an image of the
// iPod's size takes minutes (and real space where files aren't sparse).
func TestFAT32Layout(t *testing.T) {
	big, err := fat32Plan(Geometry{Blocks: 62450625, BlockSize: 4096})
	if err != nil {
		t.Fatal(err)
	}
	if big.start != 256 || big.sectors != 62450369 || big.perCluster != 8 {
		t.Errorf("iPod plan %+v", big)
	}
	if need := (big.clusters + 2 + 1023) / 1024; big.fatSectors < need || big.fatSectors > need+1 {
		t.Errorf("iPod plan: %d FAT sectors for %d clusters", big.fatSectors, big.clusters)
	}

	g := Geometry{Blocks: 1 << 20, BlockSize: 4096}
	l, err := fat32Plan(g)
	if err != nil {
		t.Fatal(err)
	}
	d := newDisk(t, g)
	var last float64
	o := opts()
	o.Progress = func(f float64) { last = f }
	if err := Format(d, g, FAT32, o); err != nil {
		t.Fatal(err)
	}
	if last != 1 {
		t.Errorf("progress ended at %v", last)
	}
	mbr, _ := d.ReadBlocks(0, 1)
	e := mbr[446:462]
	le := binary.LittleEndian
	if e[4] != 0x0C || le.Uint32(e[8:]) != 256 || uint64(le.Uint32(e[12:])) != l.sectors ||
		!bytes.Equal(e[1:4], []byte{4, 5, 0}) || mbr[510] != 0x55 || mbr[511] != 0xAA {
		t.Errorf("partition entry % x", e)
	}
	bs, _ := d.ReadBlocks(256, 8)
	if le.Uint16(bs[11:]) != 4096 || bs[13] != 8 || le.Uint16(bs[14:]) != 32 || bs[16] != 2 ||
		le.Uint32(bs[28:]) != 256 || uint64(le.Uint32(bs[32:])) != l.sectors ||
		string(bs[71:82]) != "IPOD       " || string(bs[82:90]) != "FAT32   " {
		t.Errorf("boot sector % x", bs[:90])
	}
	if !bytes.Equal(bs[:512], bs[6*4096:6*4096+512]) || !bytes.Equal(bs[4096:4096+512], bs[7*4096:7*4096+512]) {
		t.Error("the backup boot sector or FSInfo differs")
	}
	fat := uint64(le.Uint32(bs[36:]))
	clusters := (l.sectors - 32 - 2*fat) / 8
	if need := (clusters + 2 + 1023) / 1024; fat < need || fat > need+1 {
		t.Errorf("%d FAT sectors for %d clusters", fat, clusters)
	}
	if free := le.Uint32(bs[4096+488:]); uint64(free) != clusters-1 {
		t.Errorf("FSInfo says %d free of %d", free, clusters)
	}
}

func TestFAT32Fsck(t *testing.T) {
	fsck, err := exec.LookPath("fsck.fat")
	if err != nil {
		t.Skip("no fsck.fat")
	}
	for _, g := range []Geometry{{1 << 20, 4096}, {1 << 23, 512}} {
		d := newDisk(t, g)
		if err := Format(d, g, FAT32, opts()); err != nil {
			t.Fatal(err)
		}
		l, _ := fat32Plan(g)
		vol := partition(t, d, l.start, l.sectors)
		if out, err := exec.Command(fsck, "-n", "-v", vol).CombinedOutput(); err != nil {
			t.Errorf("%+v: fsck.fat: %v\n%s", g, err, out)
		}
	}
}

// The plan for another iPod's disk (2026-11-11): 125,124,545 blocks of
// 4 KiB, what mkfs.hfsplus -b 16384 gives a volume of that size; no disk
// written. The map and the volume headers are checked on a 4 GiB disk
// (TestHFSPlusAgainstMkfs compares whole volumes with mkfs.hfsplus).
func TestHFSPlusLayout(t *testing.T) {
	l, err := hfsPlan(Geometry{Blocks: 125124545, BlockSize: 4096})
	if err != nil {
		t.Fatal(err)
	}
	want := hfsLayout{partStart: 64, partBlocks: 125124472, total: 31281118, bitmap: [2]uint64{1, 239},
		extents: [2]uint64{240, 576}, attributes: [2]uint64{816, 12416}, catalog: [2]uint64{137392, 10816}}
	if l != want {
		t.Errorf("layout %+v, want %+v", l, want)
	}

	g := Geometry{Blocks: 1 << 20, BlockSize: 4096}
	if l, err = hfsPlan(g); err != nil {
		t.Fatal(err)
	}
	d := newDisk(t, g)
	if err := Format(d, g, HFSPlus, opts()); err != nil {
		t.Fatal(err)
	}
	be := binary.BigEndian
	m, _ := d.ReadBlocks(0, 3)
	if string(m[:2]) != "ER" || be.Uint16(m[2:]) != 4096 || uint64(be.Uint32(m[4:])) != g.Blocks {
		t.Errorf("block 0 % x", m[:16])
	}
	for i, w := range []struct {
		start, blocks uint32
		name, kind    string
	}{{1, 62, "partition map", "Apple_partition_map"}, {64, uint32(l.partBlocks), "disk", "Apple_HFS"}} {
		e := m[4096*(i+1):]
		if string(e[:2]) != "PM" || be.Uint32(e[4:]) != 2 || be.Uint32(e[8:]) != w.start ||
			be.Uint32(e[12:]) != w.blocks || string(bytes.TrimRight(e[16:48], "\x00")) != w.name ||
			string(bytes.TrimRight(e[48:80], "\x00")) != w.kind || be.Uint32(e[84:]) != w.blocks {
			t.Errorf("map entry %d: % x", i+1, e[:92])
		}
	}
	vh, _ := d.ReadBlocks(64, 1)
	alt, _ := d.ReadBlocks(64+l.partBlocks-1, 1)
	if !bytes.Equal(vh[1024:1536], alt[4096-1024:4096-512]) {
		t.Error("the alternate volume header differs")
	}
	if total := be.Uint32(vh[1024+44:]); uint64(total) != l.total {
		t.Errorf("%d allocation blocks, want %d", total, l.total)
	}
}

// Against mkfs.hfsplus: the same volume, but for the dates, the
// identifier and the next-allocation hint.
func TestHFSPlusAgainstMkfs(t *testing.T) {
	mkfs, err := exec.LookPath("mkfs.hfsplus")
	if err != nil {
		t.Skip("no mkfs.hfsplus")
	}
	fsck, _ := exec.LookPath("fsck.hfsplus")
	for _, g := range []Geometry{{1 << 20, 4096}, {1 << 23, 512}} {
		d := newDisk(t, g)
		if err := Format(d, g, HFSPlus, opts()); err != nil {
			t.Fatal(err)
		}
		l, _ := hfsPlan(g)
		vol := partition(t, d, l.partStart, l.partBlocks)
		if fsck != "" {
			if out, err := exec.Command(fsck, "-n", "-f", vol).CombinedOutput(); err != nil {
				t.Errorf("%+v: fsck.hfsplus: %v\n%s", g, err, out)
			}
		}
		ref := filepath.Join(t.TempDir(), "ref.img")
		if err := os.WriteFile(ref, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Truncate(ref, int64(l.partBlocks)*int64(g.BlockSize)); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(mkfs, "-b", "16384", "-v", "iPod", ref).CombinedOutput(); err != nil {
			t.Fatalf("mkfs.hfsplus: %v\n%s", err, out)
		}
		a, b := mapped(t, vol), mapped(t, ref)
		// Volume header and its alternate: creation, modification and
		// check dates, the next allocation, the identifier.
		for _, at := range []int64{1024, int64(l.total)*hfsBlockBytes - 1024} {
			for _, f := range [][2]int64{{16, 8}, {28, 4}, {52, 4}, {104, 8}} {
				a.mask(at+f[0], f[1])
				b.mask(at+f[0], f[1])
			}
		}
		// The root folder's dates.
		leaf := int64(l.catalog[0])*hfsBlockBytes + 8192
		a.mask(leaf+42, 8)
		b.mask(leaf+42, 8)
		if !a.same(t, b) {
			t.Errorf("%+v: differs from mkfs.hfsplus", g)
		}
	}
}

// sparse is a volume's data, by 64 KiB piece, without the all-zero ones.
type sparse map[int64][]byte

func mapped(t *testing.T, path string) sparse {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	const step = 64 << 10
	out := sparse{}
	end, _ := f.Seek(0, 2)
	for pos := int64(0); pos < end; {
		data, err := f.Seek(pos, 3) // SEEK_DATA
		if err != nil {
			break
		}
		hole, _ := f.Seek(data, 4) // SEEK_HOLE
		for at := data / step * step; at < hole; at += step {
			buf := make([]byte, step)
			n, _ := f.ReadAt(buf, at)
			if bytes.Count(buf[:n], []byte{0}) != n {
				out[at] = buf
			}
		}
		pos = hole
	}
	return out
}

func (s sparse) mask(off, n int64) {
	const step = 64 << 10
	if p, ok := s[off/step*step]; ok {
		clear(p[off%step : off%step+n])
	}
}

func (s sparse) same(t *testing.T, o sparse) bool {
	ok := true
	for _, pair := range [][2]sparse{{s, o}, {o, s}} {
		for at, p := range pair[0] {
			q, has := pair[1][at]
			if !has {
				q = make([]byte, len(p))
			}
			if !bytes.Equal(p, q) {
				for i := range p {
					if p[i] != q[i] {
						t.Logf("first difference at byte %d: % x / % x", at+int64(i), p[i:min(i+16, len(p))],
							q[i:min(i+16, len(q))])
						break
					}
				}
				ok = false
			}
		}
	}
	return ok
}
