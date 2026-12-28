// SPDX-License-Identifier: GPL-3.0-or-later

package device

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"io/fs"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	thirdparty "github.com/d3vil-st/ipod-classic-wheelhouse/third_party"
)

// A synthetic firmware partition in the layout of Apple's 1.3 for the 5.5G
// (header, directory at 0x4200, osos / rsrc / aupd back to back after it,
// 2048-byte sectors), small and filled with random bytes: no Apple data.

type fakeImage struct {
	name        string
	dev, entry  uint32
	vers, addr  uint32
	data        []byte
	badChecksum bool
}

const fakeDir = 0x4000 // header field at 0x104; entries at fakeDir + 0x200

func writeEntry(p []byte, slot int, im fakeImage) {
	at := fakeDir + 0x200 + slot*videoEntrySize
	copy(p[at:], "!ATA")
	n := im.name
	copy(p[at+4:], []byte{n[3], n[2], n[1], n[0]})
	sum := VideoChecksum(im.data)
	if im.badChecksum {
		sum ^= 0x5a5a
	}
	vers := im.vers
	if vers == 0 {
		vers = 0xb012
	}
	for i, v := range []uint32{0, im.dev, uint32(len(im.data)), im.addr, im.entry, sum, vers, 0x187c0008} {
		binary.LittleEndian.PutUint32(p[at+8+4*i:], v)
	}
}

func fakePartition(size int, images []fakeImage) []byte {
	return fakePartitionFor(size, VideoSectorStep, images)
}

// fakePartitionFor lays images out for sector-byte sectors: each one's data
// a sector past its devOffset.
func fakePartitionFor(size, sector int, images []fakeImage) []byte {
	p := make([]byte, size)
	copy(p[0x100:], "]ih[")
	binary.LittleEndian.PutUint32(p[0x104:], fakeDir)
	binary.LittleEndian.PutUint16(p[0x108:], 0x10c)
	binary.LittleEndian.PutUint16(p[0x10a:], 3)
	for slot, im := range images {
		writeEntry(p, slot, im)
		// The devOffset sector holds something too (not part of the image).
		copy(p[im.dev:int(im.dev)+sector], bytes.Repeat([]byte{byte(slot + 1)}, sector))
		copy(p[int(im.dev)+sector:], im.data)
	}
	return p
}

func randBytes(r *rand.Rand, n int) []byte {
	b := make([]byte, n)
	r.Read(b)
	return b
}

type fakeFW struct {
	apple                     []byte
	osos, rsrc, aupd          []byte
	pins                      *VideoFirmwarePins
	ososDev, rsrcDev, aupdDev uint32
}

// newFakeFW: osos 0x1000 at 0x4800, rsrc 0x1800 at 0x6000, aupd 0x800 at
// 0x8000; the file ends at 0x9000.
func newFakeFW(t *testing.T) fakeFW {
	r := rand.New(rand.NewSource(1))
	f := fakeFW{osos: randBytes(r, 0x1000), rsrc: randBytes(r, 0x1800), aupd: randBytes(r, 0x800),
		ososDev: 0x4800, rsrcDev: 0x6000, aupdDev: 0x8000}
	clear(f.rsrc[:0x600]) // its volume at the entry offset, as Apple's 5.5G rsrc
	f.apple = fakePartition(0x9000, []fakeImage{
		{name: "osos", dev: f.ososDev, data: f.osos, addr: 0x10000000},
		{name: "rsrc", dev: f.rsrcDev, data: f.rsrc, entry: 0x600},
		{name: "aupd", dev: f.aupdDev, data: f.aupd, badChecksum: true},
	})
	f.pins = &VideoFirmwarePins{Firmware: "1.3", UpdaterFamilyID: 25, SectorSize: 0x800,
		Osos: ImagePin{int64(len(f.osos)), sha256Hex(f.osos)},
		Rsrc: ImagePin{int64(len(f.rsrc)), sha256Hex(f.rsrc)},
		Aupd: ImagePin{int64(len(f.aupd)), sha256Hex(f.aupd)}}
	return f
}

// device: the iPod's partition, 0x10000 bytes: the images given plus the
// hibe entry the iPod adds (its area lies past the file's end).
func (f fakeFW) device(images ...fakeImage) []byte {
	hibe := fakeImage{name: "hibe", dev: 0x9800, data: bytes.Repeat([]byte{0xee}, 0x800)}
	return fakePartition(0x10000, append(images, hibe))
}

func (f fakeFW) stockImages() []fakeImage {
	return []fakeImage{
		{name: "osos", dev: f.ososDev, data: f.osos, addr: 0x10000000},
		{name: "rsrc", dev: f.rsrcDev, data: f.rsrc, entry: 0x600},
		{name: "aupd", dev: f.aupdDev, data: f.aupd, badChecksum: true},
	}
}

func TestParseVideoPartition(t *testing.T) {
	f := newFakeFW(t)
	p, err := ParseVideoPartition(f.apple)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Images) != 3 || p.Directory != 0x4200 {
		t.Fatalf("got %+v", p)
	}
	osos, _ := p.Image("osos")
	if osos.DevOffset != 0x4800 || osos.Len != 0x1000 || osos.Addr != 0x10000000 || osos.Vers != 0xb012 {
		t.Fatalf("osos entry %+v", osos)
	}
	if b, err := p.ImageBytes("rsrc", 0x800); err != nil || !bytes.Equal(b, f.rsrc) {
		t.Fatalf("rsrc bytes: %v", err)
	}
	if err := p.verifyPins(f.pins); err != nil {
		t.Fatalf("pins: %v", err)
	}

	bad := map[string]func([]byte){
		"no magic":     func(b []byte) { copy(b[0x100:], "xxxx") },
		"format 2":     func(b []byte) { binary.LittleEndian.PutUint16(b[0x10a:], 2) },
		"not a video":  func(b []byte) { binary.LittleEndian.PutUint32(b[fakeDir+0x200+32:], 0xc012) },
		"no osos":      func(b []byte) { copy(b[fakeDir+0x200+4:], "xxxx") },
		"no directory": func(b []byte) { copy(b[fakeDir+0x200:], "\x00\x00\x00\x00") },
	}
	for name, mutate := range bad {
		b := append([]byte(nil), f.apple...)
		mutate(b)
		if _, err := ParseVideoPartition(b); err == nil {
			t.Errorf("%s: parsed", name)
		}
	}
}

func checkRestored(t *testing.T, f fakeFW, current []byte, plan *VideoRestorePlan) {
	t.Helper()
	got := plan.Partition
	if len(got) != len(current) {
		t.Fatalf("partition size changed: %d -> %d", len(current), len(got))
	}
	// [osos devOffset, rsrc end) is Apple's; the osos and rsrc entries too.
	if !bytes.Equal(got[0x4800:0x8000], f.apple[0x4800:0x8000]) {
		t.Fatal("osos/rsrc range is not Apple's")
	}
	for slot := 0; slot < 2; slot++ {
		at := fakeDir + 0x200 + slot*videoEntrySize
		if !bytes.Equal(got[at:at+videoEntrySize], f.apple[at:at+videoEntrySize]) {
			t.Fatalf("entry %d is not Apple's", slot)
		}
	}
	// Everything else is untouched: header, the aupd and hibe entries,
	// aupd's image and the rest of the partition.
	same := func(lo, hi int) {
		if !bytes.Equal(got[lo:hi], current[lo:hi]) {
			t.Fatalf("bytes %#x..%#x changed", lo, hi)
		}
	}
	same(0, fakeDir+0x200)
	same(fakeDir+0x200+2*videoEntrySize, 0x4800)
	same(0x8000, len(current))
	for _, s := range plan.Sectors {
		if s != 0x4000 && (s < 0x4800 || s >= 0x8000) {
			t.Fatalf("sector %#x outside the directory and osos/rsrc", s)
		}
		if bytes.Equal(current[s:s+VideoSectorStep], got[s:s+VideoSectorStep]) {
			t.Fatalf("sector %#x listed but unchanged", s)
		}
	}
	p, err := ParseVideoPartition(got)
	if err != nil || p.verifyPins(f.pins) != nil {
		t.Fatalf("restored partition does not verify: %v", err)
	}
}

func TestPlanVideoRestoreStock(t *testing.T) {
	f := newFakeFW(t)
	current := f.device(f.stockImages()...)
	plan, err := PlanVideoRestore(current, f.apple, 0x800, f.pins)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Sectors) != 0 || len(plan.Notes) != 0 {
		t.Fatalf("stock iPod: want nothing to write, got %d sectors, notes %v", len(plan.Sectors), plan.Notes)
	}
	checkRestored(t, f, current, plan)
}

func TestPlanVideoRestoreCustom(t *testing.T) {
	f := newFakeFW(t)
	r := rand.New(rand.NewSource(2))
	cases := map[string][]fakeImage{
		// A patched osos of the same length and a patched rsrc (CFW_EXTRA).
		"patched": {
			{name: "osos", dev: f.ososDev, data: randBytes(r, 0x1000)},
			{name: "rsrc", dev: f.rsrcDev, data: randBytes(r, 0x1800), entry: 0x600},
			{name: "aupd", dev: f.aupdDev, data: f.aupd, badChecksum: true},
		},
		// A shorter osos (its old tail must go back to Apple's bytes).
		"shorter osos": {
			{name: "osos", dev: f.ososDev, data: randBytes(r, 0x800)},
			{name: "rsrc", dev: f.rsrcDev, data: f.rsrc, entry: 0x600},
			{name: "aupd", dev: f.aupdDev, data: f.aupd, badChecksum: true},
		},
		// A Rockbox-style bootloader: entryOffset set, the image longer.
		"third-party bootloader": {
			{name: "osos", dev: f.ososDev, data: append(append([]byte(nil), f.osos[:0x800]...), randBytes(r, 0x800)...), entry: 0x800},
			{name: "rsrc", dev: f.rsrcDev, data: f.rsrc, entry: 0x600},
			{name: "aupd", dev: f.aupdDev, data: f.aupd, badChecksum: true},
		},
	}
	for name, images := range cases {
		t.Run(name, func(t *testing.T) {
			current := f.device(images...)
			plan, err := PlanVideoRestore(current, f.apple, 0x800, f.pins)
			if err != nil {
				t.Fatal(err)
			}
			if len(plan.Sectors) == 0 || len(plan.Notes) == 0 {
				t.Fatalf("want sectors and notes, got %d, %v", len(plan.Sectors), plan.Notes)
			}
			checkRestored(t, f, current, plan)
			if name == "third-party bootloader" && !strings.Contains(strings.Join(plan.Notes, ";"), "bootloader") {
				t.Fatalf("notes don't mention the bootloader: %v", plan.Notes)
			}
		})
	}
}

func TestPlanVideoRestoreRefuses(t *testing.T) {
	f := newFakeFW(t)
	stock := f.stockImages()
	with := func(i int, change func(*fakeImage)) []fakeImage {
		imgs := append([]fakeImage(nil), stock...)
		change(&imgs[i])
		return imgs
	}
	cases := []struct {
		name       string
		current    []byte
		sectorSize int
		apple      []byte
		errHas     string
	}{
		{"512-byte sectors (a 5G)", f.device(stock...), 512, f.apple, "sectors"},
		// rsrc moved past Apple's place (PlanVideoInstall) is restored
		// (TestPlanVideoInstallMovesRsrc); anywhere else is not.
		{"rsrc before Apple's place", f.device(with(1, func(im *fakeImage) { im.dev = 0x5800 })...), 0x800, f.apple, "before Apple's place"},
		{"osos moved", f.device(with(0, func(im *fakeImage) { im.dev = 0x5000 })...), 0x800, f.apple, "osos image is at"},
		{"other aupd", f.device(with(2, func(im *fakeImage) { im.data = bytes.Repeat([]byte{1}, 0x800) })...),
			0x800, f.apple, "aupd"},
		{"no rsrc", f.device(stock[0], fakeImage{name: "xxxx", dev: f.rsrcDev, data: f.rsrc}, stock[2]),
			0x800, f.apple, "no rsrc"},
		{"slots swapped", f.device(stock[1], stock[0], stock[2]), 0x800, f.apple, "slot"},
		{"too small", f.device(stock...)[:0x8800], 0x800, f.apple, "at least"},
		{"not a firmware partition", make([]byte, 0x10000), 0x800, f.apple, "]ih["},
	}
	// An image of another kind inside the range that is written.
	overlap := f.device(stock...)
	writeEntry(overlap, 4, fakeImage{name: "osbk", dev: 0x5000, data: make([]byte, 0x800)})
	cases = append(cases, struct {
		name       string
		current    []byte
		sectorSize int
		apple      []byte
		errHas     string
	}{"overlapping image", overlap, 0x800, f.apple, "overlaps"})
	// Apple's file not matching the pins.
	badApple := append([]byte(nil), f.apple...)
	badApple[0x5000] ^= 0xff
	cases = append(cases, struct {
		name       string
		current    []byte
		sectorSize int
		apple      []byte
		errHas     string
	}{"Apple file off its pin", f.device(stock...), 0x800, badApple, "Apple's firmware"})
	// Another header (directory elsewhere).
	otherHeader := f.device(stock...)
	binary.LittleEndian.PutUint16(otherHeader[0x108:], 0x10d)
	cases = append(cases, struct {
		name       string
		current    []byte
		sectorSize int
		apple      []byte
		errHas     string
	}{"other header", otherHeader, 0x800, f.apple, "header"})

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			plan, err := PlanVideoRestore(c.current, c.apple, c.sectorSize, f.pins)
			if err == nil {
				t.Fatalf("planned %d sectors", len(plan.Sectors))
			}
			if !strings.Contains(err.Error(), c.errHas) {
				t.Fatalf("want error containing %q, got %v", c.errHas, err)
			}
		})
	}
}

func TestFindFirmwarePartition(t *testing.T) {
	disk := func(b []byte) func(int64, int) ([]byte, error) {
		return func(off int64, n int) ([]byte, error) {
			out := make([]byte, n)
			if off < int64(len(b)) {
				copy(out, b[off:])
			}
			return out, nil
		}
	}
	// DOS (a Windows-formatted iPod): partition 1 type 0, partition 2 FAT32.
	mbr := make([]byte, 512)
	mbr[510], mbr[511] = 0x55, 0xaa
	put := func(i int, typ byte, start, size uint32) {
		e := mbr[0x1be+16*i:]
		e[4] = typ
		binary.LittleEndian.PutUint32(e[8:], start)
		binary.LittleEndian.PutUint32(e[12:], size)
	}
	put(0, 0, 4, 0x14000)
	put(1, 0x0b, 0x14004, 0x100000)
	loc, err := FindFirmwarePartition(disk(mbr), 2048)
	if err != nil || loc != (FirmwarePartitionLocation{4 * 2048, 0x14000 * 2048, "mbr"}) {
		t.Fatalf("mbr: %+v, %v", loc, err)
	}
	// OSOS takes the first entry of type 0 (or 0x3f) that is not empty,
	// wherever it is (bluewheel flash.py firmware_span).
	put(0, 0x0b, 0x14004, 0x100000)
	put(1, 0x3f, 4, 0x14000)
	if loc, err := FindFirmwarePartition(disk(mbr), 512); err != nil ||
		loc != (FirmwarePartitionLocation{4 * 512, 0x14000 * 512, "mbr"}) {
		t.Fatalf("mbr, type 0x3f second: %+v, %v", loc, err)
	}
	put(1, 0x83, 4, 0x14000)
	if _, err := FindFirmwarePartition(disk(mbr), 2048); err == nil {
		t.Fatal("accepted a DOS table with no firmware partition")
	}

	// Apple Partition Map (a Mac-formatted iPod), 2048-byte blocks.
	apm := make([]byte, 4*2048)
	copy(apm, "ER")
	binary.BigEndian.PutUint16(apm[2:], 2048)
	entry := func(i int, typ string, start, count uint32) {
		e := apm[i*2048:]
		copy(e, "PM")
		binary.BigEndian.PutUint32(e[4:], 3)
		binary.BigEndian.PutUint32(e[8:], start)
		binary.BigEndian.PutUint32(e[12:], count)
		copy(e[48:80], typ)
	}
	entry(1, "Apple_partition_map", 1, 63)
	entry(2, "Apple_MDFW", 64, 0x14000)
	entry(3, "Apple_HFS", 0x14040, 0x100000)
	loc, err = FindFirmwarePartition(disk(apm), 2048)
	if err != nil || loc != (FirmwarePartitionLocation{64 * 2048, 0x14000 * 2048, "apm"}) {
		t.Fatalf("apm: %+v, %v", loc, err)
	}
	entry(3, "Apple_Free", 0x14040, 0x100000)
	if _, err := FindFirmwarePartition(disk(apm), 2048); err == nil {
		t.Fatal("accepted an APM without a data partition")
	}

	if _, err := FindFirmwarePartition(disk(make([]byte, 512)), 2048); err == nil {
		t.Fatal("accepted a disk with no partition table")
	}
}

// TestVideo13PinsMatchBluewheel: the osos and rsrc pins are the ones
// bluewheel dumped from a real 5.5G (firmware/1.3/firmware.json), when the
// submodule carries that descriptor.
func TestVideo13PinsMatchBluewheel(t *testing.T) {
	raw, err := fs.ReadFile(thirdparty.BluewheelFirmware, "bluewheel/firmware/1.3/firmware.json")
	if err != nil {
		t.Skipf("no 1.3 descriptor embedded: %v", err)
	}
	var d struct {
		Osos, Rsrc struct {
			Bytes  int64  `json:"bytes"`
			SHA256 string `json:"sha256"`
		}
	}
	if err := json.Unmarshal(raw, &d); err != nil {
		t.Fatal(err)
	}
	if d.Osos.Bytes != Video13.Osos.Bytes || d.Osos.SHA256 != Video13.Osos.SHA256 ||
		d.Rsrc.Bytes != Video13.Rsrc.Bytes || d.Rsrc.SHA256 != Video13.Rsrc.SHA256 {
		t.Fatalf("bluewheel 1.3 %+v differs from Video13 %+v / %+v", d, Video13.Osos, Video13.Rsrc)
	}
	for _, fam := range []int{13, 20, 25} {
		if p, err := VideoPinsFor(fam); err != nil || p.UpdaterFamilyID != fam {
			t.Fatalf("VideoPinsFor(%d) = %v, %v", fam, p, err)
		}
	}
	// The 512-byte files' osos and rsrc are bluewheel's "same" (the 5.5G's
	// without their zeros), and their sizes add up with them.
	var same struct {
		Same map[string]struct {
			Bytes  int64  `json:"bytes"`
			SHA256 string `json:"sha256"`
			Zeros  [2]int64
		} `json:"same"`
	}
	if err := json.Unmarshal(raw, &same); err != nil {
		t.Fatal(err)
	}
	for _, pins := range []VideoFirmwarePins{Video13Family13, Video13Family20} {
		for name, pin := range map[string]ImagePin{"osos": pins.Osos, "rsrc": pins.Rsrc} {
			s := same.Same[name]
			if pin.Bytes != s.Bytes || pin.SHA256 != s.SHA256 {
				t.Errorf("family %d %s %+v differs from bluewheel's same %+v", pins.UpdaterFamilyID, name, pin, s)
			}
		}
	}
	for _, fam := range []int{12, 35, -1} {
		if _, err := VideoPinsFor(fam); err == nil {
			t.Fatalf("VideoPinsFor(%d) returned pins", fam)
		}
	}
}

// TestVideo13FromIPSW (WHEELHOUSE_VIDEO_IPSW=<Apple's iPod_NN.1.3.ipsw
// files, a path list>): each IPSW checks against every pin, and restoring
// it onto a partition that already holds it changes nothing.
func TestVideo13FromIPSW(t *testing.T) {
	paths := filepath.SplitList(os.Getenv("WHEELHOUSE_VIDEO_IPSW"))
	if len(paths) == 0 {
		t.Skip("set WHEELHOUSE_VIDEO_IPSW to Apple's iPod_NN.1.3.ipsw files (a path list)")
	}
	for _, path := range paths {
		pins := videoPinsNamed(t, path)
		t.Run(pins.IPSWName, func(t *testing.T) {
			if err := DownloadVideoIPSW(&pins, path); err != nil { // present: only verified
				t.Fatal(err)
			}
			apple, err := LoadVideoFirmware(&pins, path)
			if err != nil {
				t.Fatal(err)
			}
			// A 160 MiB partition holding the file, as a stock iPod's does.
			current := make([]byte, 160<<20)
			copy(current, apple)
			plan, err := PlanVideoRestore(current, apple, pins.SectorSize, &pins)
			if err != nil || len(plan.Sectors) != 0 {
				t.Fatalf("stock: %v, %d sectors", err, len(plan.Sectors))
			}
			// A different osos: only the directory and osos/rsrc sectors change.
			current[0x5000+0x100] ^= 0xff
			plan, err = PlanVideoRestore(current, apple, pins.SectorSize, &pins)
			if err != nil || len(plan.Sectors) != 1 || !bytes.Equal(plan.Partition[:len(apple)], apple) {
				t.Fatalf("one changed byte: %v, %d sectors", err, len(plan.Sectors))
			}
		})
	}
}

// videoPinsNamed are the pins of the IPSW at path, by its file name.
func videoPinsNamed(t *testing.T, path string) VideoFirmwarePins {
	t.Helper()
	for _, p := range VideoPins {
		if p.IPSWName == filepath.Base(path) {
			return *p
		}
	}
	t.Fatalf("%s: not one of Apple's 1.3 files wheelhouse pins", path)
	return VideoFirmwarePins{}
}
