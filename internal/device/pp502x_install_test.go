// SPDX-License-Identifier: GPL-3.0-or-later

package device

import (
	"bytes"
	"fmt"
	"io/fs"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/bundle"
)

// customFor is a custom osos of n bytes and Apple's rsrc, changed with
// extra.
func (f fakeFW) customFor(n int, extra bool) (osos, rsrc []byte) {
	r := rand.New(rand.NewSource(int64(n)))
	osos = randBytes(r, n)
	rsrc = bytes.Clone(f.rsrc)
	if extra {
		copy(rsrc[0x700:], "CFW_EXTRA.BIN goes here")
	}
	return osos, rsrc
}

// checkInstalled checks a plan holds osos and rsrc (rsrc's devOffset
// rsrcDev), changes only the directory, the osos and rsrc's data, keeps
// the aupd and hibe entries, and plans to nothing once written.
func checkInstalled(t *testing.T, f fakeFW, current []byte, plan *VideoRestorePlan, osos, rsrc []byte, rsrcDev uint32) {
	t.Helper()
	if err := checkVideoImages(plan.Partition, f.pins, osos, rsrc); err != nil {
		t.Fatal(err)
	}
	p, _ := ParseVideoPartition(plan.Partition)
	if r, _ := p.Image("rsrc"); r.DevOffset != rsrcDev {
		t.Fatalf("rsrc at %#x, want %#x", r.DevOffset, rsrcDev)
	}
	c, _ := ParseVideoPartition(current)
	co, _ := c.Image("osos")
	oStart, oEnd := 0x800+int(f.ososDev), 0x800+int(f.ososDev)+max(len(osos), int(co.Len))
	rStart, rEnd := 0x800+int(rsrcDev), 0x800+int(rsrcDev)+len(rsrc)
	for _, s := range plan.Sectors {
		if s != 0x4000 && !(s+0x800 > oStart && s < oEnd) && !(s+0x800 > rStart && s < rEnd) {
			t.Fatalf("sector %#x outside the directory, the osos and rsrc", s)
		}
	}
	// The osos's tail up to the old one's end is zero.
	if tail := plan.Partition[oStart+len(osos) : oEnd]; !bytes.Equal(tail, make([]byte, len(tail))) {
		t.Fatal("the rest of the old osos is not zeroed")
	}
	for _, name := range []string{"aupd", "hibe"} {
		ci, ok := c.Image(name)
		if !ok {
			continue
		}
		pi, _ := p.Image(name)
		if pi != ci {
			t.Fatalf("the %s entry changed", name)
		}
		s, e := ci.span(0x800)
		if !bytes.Equal(plan.Partition[s:e], current[s:e]) {
			t.Fatalf("the %s image changed", name)
		}
	}
	again, err := PlanVideoInstall(plan.Partition, f.apple, osos, rsrc, nil, 0x800, f.pins)
	if err != nil || len(again.Sectors) != 0 || !strings.Contains(strings.Join(again.Notes, " "), "already this build") {
		t.Fatalf("again: %v, %d sectors, %q", err, len(again.Sectors), again.Notes)
	}
}

func TestPlanVideoInstall(t *testing.T) {
	f := newFakeFW(t)
	for _, n := range []int{0x800, 0x1000, 0x1800} { // shorter, Apple's length, all the room
		osos, rsrc := f.customFor(n, n == 0x1800)
		for name, current := range map[string][]byte{
			"stock":         f.device(f.stockImages()...),
			"other custom":  f.device(fakeImage{name: "osos", dev: f.ososDev, data: randBytes(rand.New(rand.NewSource(9)), 0x1000), addr: 0x10000000}, f.stockImages()[1], f.stockImages()[2]),
			"Rockbox in it": f.device(fakeImage{name: "osos", dev: f.ososDev, data: f.osos, addr: 0x10000000, entry: 0x400}, f.stockImages()[1], f.stockImages()[2]),
		} {
			t.Run(fmt.Sprintf("%#x/%s", n, name), func(t *testing.T) {
				keep := bytes.Clone(current)
				plan, err := PlanVideoInstall(current, f.apple, osos, rsrc, nil, 0x800, f.pins)
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(current, keep) {
					t.Fatal("the plan changed its input")
				}
				checkInstalled(t, f, current, plan, osos, rsrc, f.rsrcDev)
				// Nothing past the osos/rsrc range: rsrc stays where it is.
				if !bytes.Equal(plan.Partition[0x8000:], current[0x8000:]) || !bytes.Equal(plan.Partition[:0x4000], current[:0x4000]) {
					t.Fatal("bytes outside the range changed")
				}
				if name == "Rockbox in it" && !strings.Contains(strings.Join(plan.Notes, " "), "third-party bootloader") {
					t.Fatalf("notes %q", plan.Notes)
				}
				back, err := PlanVideoRestore(plan.Partition, f.apple, 0x800, f.pins)
				if err != nil {
					t.Fatal(err)
				}
				if name == "stock" && !bytes.Equal(back.Partition, current) {
					t.Fatal("install then restore is not the stock partition")
				}
			})
		}
	}
}

// TestPlanVideoInstallMovesRsrc: an osos past where rsrc starts moves rsrc
// to the first free place after every image (make_room); a reinstall keeps
// it there; the restore puts Apple's back in Apple's place.
func TestPlanVideoInstallMovesRsrc(t *testing.T) {
	f := newFakeFW(t)
	stock := f.device(f.stockImages()...) // hibe 0x800 at 0x9800: free from 0xa000
	osos, rsrc := f.customFor(0x2000, true)
	plan, err := PlanVideoInstall(stock, f.apple, osos, rsrc, nil, 0x800, f.pins)
	if err != nil {
		t.Fatal(err)
	}
	checkInstalled(t, f, stock, plan, osos, rsrc, 0xa000)
	if !strings.Contains(strings.Join(plan.Notes, " "), "rsrc moves to 0xa000") {
		t.Fatalf("notes %q", plan.Notes)
	}

	// A smaller build over it: rsrc stays moved; the same one: nothing.
	small, _ := f.customFor(0x800, false)
	again, err := PlanVideoInstall(plan.Partition, f.apple, small, f.rsrc, nil, 0x800, f.pins)
	if err != nil {
		t.Fatal(err)
	}
	checkInstalled(t, f, plan.Partition, again, small, f.rsrc, 0xa000)
	if !strings.Contains(strings.Join(again.Notes, " "), "rsrc stays at 0xa000") {
		t.Fatalf("notes %q", again.Notes)
	}

	// Restore: Apple's osos and rsrc in Apple's places; only the unused
	// moved copy differs from stock.
	back, err := PlanVideoRestore(plan.Partition, f.apple, 0x800, f.pins)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(back.Notes, " "), "go back to Apple's place") {
		t.Fatalf("notes %q", back.Notes)
	}
	if !bytes.Equal(back.Partition[:0xa800], stock[:0xa800]) ||
		!bytes.Equal(back.Partition[0xa800+len(rsrc):], stock[0xa800+len(rsrc):]) {
		t.Fatal("restore after a moved rsrc is not stock outside the moved copy")
	}
	if p, _ := ParseVideoPartition(back.Partition); p.verifyPins(f.pins) != nil {
		t.Fatal("the restored partition is off its pins")
	}
	for _, s := range back.Sectors {
		if s != 0x4000 && (s < int(f.ososDev) || s >= int(f.rsrcDev)+0x800+len(f.rsrc)) {
			t.Fatalf("restore writes sector %#x, outside the directory and Apple's range", s)
		}
	}
}

// TestVideoMovedRsrcPlace: without a hibe entry, the hibernation area
// (a page and a 64 MB dump, or 32 MB when 64 does not fit) stays free.
func TestVideoMovedRsrcPlace(t *testing.T) {
	f := newFakeFW(t)
	last := int(f.aupdDev) + len(f.aupd) // 0x8800
	for _, c := range []struct {
		size, want int
	}{
		{0x800 + last + 0x1000 + 0x4000800 + len(f.rsrc) + 0x800, last + 0x1000 + 0x4000800},
		{0x800 + last + 0x1000 + 0x2000800 + len(f.rsrc) + 0x800, last + 0x1000 + 0x2000800},
	} {
		current := fakePartition(c.size, f.stockImages())
		p, _ := ParseVideoPartition(current)
		at, err := p.videoMovedRsrc(0x800, len(f.rsrc))
		want := (c.want + 0x7ff) &^ 0x7ff
		if err != nil || at != want {
			t.Fatalf("size %#x: %#x, %v; want %#x", c.size, at, err, want)
		}
	}
	// No room after the hibernation area: refused, nothing planned.
	osos, rsrc := f.customFor(0x2000, false)
	current := fakePartition(0x10000, f.stockImages())
	if _, err := PlanVideoInstall(current, f.apple, osos, rsrc, nil, 0x800, f.pins); err == nil ||
		!strings.Contains(err.Error(), "no room for rsrc") {
		t.Fatalf("want no room, got %v", err)
	}
}

func TestPlanVideoInstallRefuses(t *testing.T) {
	f := newFakeFW(t)
	osos, rsrc := f.customFor(0x1000, false)
	stock := f.device(f.stockImages()...)
	otherAupd := f.stockImages()
	otherAupd[2].data = bytes.Repeat([]byte{1}, 0x800)
	before := f.stockImages()
	before[1].dev = 0x5800 // rsrc before Apple's place
	cases := map[string]struct {
		current, osos, rsrc []byte
		sector              int
		want                string
	}{
		"512-byte sectors":   {stock, osos, rsrc, 0x200, "512-byte sectors"},
		"other aupd":         {f.device(otherAupd...), osos, rsrc, 0x800, "aupd"},
		"rsrc before":        {f.device(before...), osos, rsrc, 0x800, "before Apple's place"},
		"not a partition":    {make([]byte, 0x10000), osos, rsrc, 0x800, "]ih["},
		"too small":          {stock[:0x8800], osos, rsrc, 0x800, "needs at least"},
		"osos not sectors":   {stock, osos[:0x900], rsrc, 0x800, "whole"},
		"empty osos":         {stock, nil, rsrc, 0x800, "whole"},
		"rsrc too long":      {stock, osos, append(bytes.Clone(rsrc), 1), 0x800, "does not fit"},
		"rsrc not a build's": {stock, osos, append([]byte{1}, rsrc[1:]...), 0x800, "not laid out"},
		"osos past aupd":     {stock, make([]byte, 0x6000), rsrc, 0x800, "aupd"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := PlanVideoInstall(c.current, f.apple, c.osos, c.rsrc, nil, c.sector, f.pins); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("want an error containing %q, got %v", c.want, err)
			}
		})
	}
	bad := bytes.Clone(f.apple)
	bad[0x5000] ^= 1 // Apple's osos off its pin
	if _, err := PlanVideoInstall(stock, bad, osos, rsrc, nil, 0x800, f.pins); err == nil {
		t.Error("an Apple file off its pins was taken")
	}
}

// TestVideoInstallFromIPSW (WHEELHOUSE_VIDEO_IPSW=<Apple's iPod_NN.1.3.ipsw
// files, a path list: 13, 20, 25> and WHEELHOUSE_TEST_RECIPES_13=<a tree of
// bluewheel 1.3 recipes, built with the firmware>): every recipe applies
// to the osos and rsrc of each of Apple's real files and passes its
// goldens (a base with its full preset and a store record); its osos and
// rsrc plan onto a partition holding that file (160 MiB, as the 5.5G's,
// without a hibe entry) within the directory, the store, the osos and rsrc
// (moved past the hibernation area when the osos needs its place), plan to
// nothing once written, and restore to Apple's byte for byte (but an
// unused moved rsrc copy). The planned partition's sha256 is logged; with
// WHEELHOUSE_TEST_PP_BUILDS (TestPPPluginsMatchBluewheel's) and
// WHEELHOUSE_TEST_PP_PLANS (lines "<UpdaterFamilyID> <build dir, relative>
// <sha256>" of bluewheel's flash.py video_plan of those builds onto the
// same partition) each of those builds is planned too and compared.
func TestVideoInstallFromIPSW(t *testing.T) {
	paths, root := filepath.SplitList(os.Getenv("WHEELHOUSE_VIDEO_IPSW")), os.Getenv("WHEELHOUSE_TEST_RECIPES_13")
	if len(paths) == 0 || root == "" {
		t.Skip("set WHEELHOUSE_VIDEO_IPSW and WHEELHOUSE_TEST_RECIPES_13")
	}
	for _, path := range paths {
		var pins VideoFirmwarePins
		for _, p := range VideoPins {
			if p.IPSWName == filepath.Base(path) {
				pins = *p
			}
		}
		if pins.IPSWName == "" {
			t.Fatalf("%s: not one of Apple's 1.3 files wheelhouse pins", path)
		}
		t.Run(pins.IPSWName, func(t *testing.T) { videoInstallFromIPSW(t, &pins, path, root) })
	}
}

func videoInstallFromIPSW(t *testing.T, pins *VideoFirmwarePins, path, root string) {
	if err := VerifyVideoIPSW(pins, path); err != nil {
		t.Fatal(err)
	}
	apple, err := LoadVideoFirmware(pins, path)
	if err != nil {
		t.Fatal(err)
	}
	osos, rsrc, err := VideoImages(apple, pins)
	if err != nil {
		t.Fatal(err)
	}
	stock := make([]byte, 160<<20)
	copy(stock, apple)
	a, _ := ParseVideoPartition(apple)
	ar, _ := a.Image("rsrc")
	aupd, _ := a.Image("aupd")
	sector := pins.SectorSize
	plan := func(t *testing.T, name string, res *bundle.PPResult, store []byte) *VideoRestorePlan {
		plan, err := PlanVideoInstall(stock, apple, res.Osos, res.Rsrc, store, sector, pins)
		if err != nil {
			t.Fatal(err)
		}
		first, last := plan.Sectors[0], plan.Sectors[len(plan.Sectors)-1]
		p, _ := ParseVideoPartition(plan.Partition)
		r, _ := p.Image("rsrc")
		moved := r.DevOffset != ar.DevOffset
		if moved {
			t.Logf("%s: rsrc moved to %#x", name, r.DevOffset)
		}
		if first < VideoStoreOffset || (!moved && last >= int(aupd.DevOffset)) {
			t.Fatalf("sectors %#x..%#x", first, last)
		}
		again, err := PlanVideoInstall(plan.Partition, apple, res.Osos, res.Rsrc, store, sector, pins)
		if err != nil || len(again.Sectors) != 0 {
			t.Fatalf("again: %v, %d sectors", err, len(again.Sectors))
		}
		back, err := PlanVideoRestore(plan.Partition, apple, sector, pins)
		if err != nil {
			t.Fatalf("restore after install: %v", err)
		}
		if !moved && !bytes.Equal(back.Partition, stock) {
			t.Fatal("restore after install is not stock")
		} else if moved {
			s := sector + int(r.DevOffset)
			if !bytes.Equal(back.Partition[:s], stock[:s]) || !bytes.Equal(back.Partition[s+int(r.Len):], stock[s+int(r.Len):]) {
				t.Fatal("restore after install is not stock outside the moved rsrc copy")
			}
		}
		t.Logf("%s: osos %#x bytes, %d sectors %#x..%#x, planned partition sha256 %s",
			name, len(res.Osos), len(plan.Sectors), first, last+VideoSectorStep, sha256Hex(plan.Partition))
		return plan
	}
	dirs, _ := findRecipeDirs(root)
	ran := 0
	for _, dir := range dirs {
		lr, err := bundle.LoadRecipeDir(dir)
		if err != nil || !lr.IsPP() {
			continue
		}
		ran++
		t.Run(lr.Profile, func(t *testing.T) {
			if !lr.FullyPinned() {
				t.Fatalf("%s is not pinned", dir)
			}
			var store []byte
			if lr.Plugins != nil {
				spec := strings.Replace(lr.Profile, bundle.BaseProfile, bundle.FullProfile, 1)
				if err := lr.SelectSpec(spec); err != nil {
					t.Fatal(err)
				}
				store = bundle.PackStore(0)
			}
			res, err := bundle.ApplyPP(lr, osos, rsrc)
			if err != nil {
				t.Fatal(err)
			}
			plan(t, lr.InstallName(), res, store)
		})
	}
	if ran == 0 {
		t.Fatalf("no 1.3 recipe under %s", root)
	}
	builds, plans := os.Getenv("WHEELHOUSE_TEST_PP_BUILDS"), os.Getenv("WHEELHOUSE_TEST_PP_PLANS")
	if builds == "" || plans == "" {
		return
	}
	want := map[string]string{}
	raw, err := os.ReadFile(plans)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if f := strings.Fields(line); len(f) == 3 && f[0] == fmt.Sprint(pins.UpdaterFamilyID) {
			want[f[1]] = f[2]
		}
	}
	compared := 0
	err = filepath.WalkDir(builds, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.Name() != "store.bin" {
			return err
		}
		dir := filepath.Dir(p)
		rel, _ := filepath.Rel(builds, dir)
		t.Run(rel, func(t *testing.T) {
			read := func(name string) []byte {
				b, err := os.ReadFile(filepath.Join(dir, name))
				if err != nil {
					t.Fatal(err)
				}
				return b
			}
			got := sha256Hex(plan(t, rel, &bundle.PPResult{Osos: read("osos.bin"), Rsrc: read("rsrc.bin")},
				read("store.bin")).Partition)
			if want[rel] == "" {
				t.Fatalf("no bluewheel plan of %s for UpdaterFamilyID %d", rel, pins.UpdaterFamilyID)
			}
			if got != want[rel] {
				t.Fatalf("planned partition %s; bluewheel's video_plan %s", got, want[rel])
			}
			compared++
		})
		return nil
	})
	if err != nil || compared == 0 {
		t.Fatalf("compared %d of bluewheel's plans: %v", compared, err)
	}
}

// findRecipeDirs lists the directories under root holding a recipe.json.
func findRecipeDirs(root string) ([]string, error) {
	var dirs []string
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(root + "/recipe.json"); err == nil {
		dirs = append(dirs, root)
	}
	for _, e := range entries {
		if e.IsDir() {
			sub, _ := findRecipeDirs(root + "/" + e.Name())
			dirs = append(dirs, sub...)
		}
	}
	return dirs, nil
}

// TestPlanVideoInstallStore: a base's install writes the store's record at
// 0x2000; another build's restore clears a record of ours and leaves
// bytes that are not ours, which refuse a base's install.
func TestPlanVideoInstallStore(t *testing.T) {
	f := newFakeFW(t)
	osos, rsrc := f.customFor(0x1000, true)
	stock := f.device(f.stockImages()...)
	record := bundle.PackStore(1 << 4)
	plan, err := PlanVideoInstall(stock, f.apple, osos, rsrc, record, 0x800, f.pins)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(VideoStoreRecord(plan.Partition), record) || plan.Sectors[0] != VideoStoreOffset {
		t.Fatalf("store %x, sectors from %#x", VideoStoreRecord(plan.Partition), plan.Sectors[0])
	}
	if again, err := PlanVideoInstall(plan.Partition, f.apple, osos, rsrc, record, 0x800, f.pins); err != nil || len(again.Sectors) != 0 {
		t.Fatalf("again: %v, %d sectors", err, len(again.Sectors))
	}
	// Another record replaces it; a restore clears it.
	other, err := PlanVideoInstall(plan.Partition, f.apple, osos, rsrc, bundle.PackStore(0), 0x800, f.pins)
	if err != nil || len(other.Sectors) != 1 || other.Sectors[0] != VideoStoreOffset {
		t.Fatalf("another record: %v, %v", err, other.Sectors)
	}
	restored, err := PlanVideoRestore(plan.Partition, f.apple, 0x800, f.pins)
	if err != nil || bundle.IsStoreRecord(VideoStoreRecord(restored.Partition)) {
		t.Fatalf("restore: %v, store %x", err, VideoStoreRecord(restored.Partition))
	}
	// Bytes that are not ours.
	foreign := bytes.Clone(stock)
	foreign[VideoStoreOffset+0x100] = 1
	if _, err := PlanVideoInstall(foreign, f.apple, osos, rsrc, record, 0x800, f.pins); err == nil ||
		!strings.Contains(err.Error(), "not empty at 0x2000") {
		t.Fatalf("foreign bytes: %v", err)
	}
	if p, err := PlanVideoRestore(foreign, f.apple, 0x800, f.pins); err != nil || p.Partition[VideoStoreOffset+0x100] != 1 {
		t.Fatalf("restore over foreign bytes: %v", err)
	}
	if p, err := PlanVideoInstall(foreign, f.apple, osos, rsrc, nil, 0x800, f.pins); err != nil || p.Partition[VideoStoreOffset+0x100] != 1 {
		t.Fatalf("another build over foreign bytes: %v", err)
	}
}

// TestVideo512 is the 5G's layout: 512-byte sectors, images at any of
// them (not 2 KiB steps), rsrc's volume at its start (entry offset 0), an
// osos of whole 512-byte sectors. A build's rsrc (the 5.5G's layout) goes
// in as this directory has it, and Apple's osos is restored.
func TestVideo512(t *testing.T) {
	r := rand.New(rand.NewSource(5))
	osos, rsrc, aupd := randBytes(r, 0x1a00), randBytes(r, 0x1200), randBytes(r, 0x600)
	images := []fakeImage{
		{name: "osos", dev: 0x4400, data: osos, addr: 0x10000000},
		{name: "rsrc", dev: 0x6000, data: rsrc},
		{name: "aupd", dev: 0x7400, data: aupd, badChecksum: true},
	}
	apple := fakePartitionFor(0x8000, 0x200, images)
	pins := &VideoFirmwarePins{Firmware: "1.3", UpdaterFamilyID: 13, SectorSize: 0x200,
		Osos: ImagePin{int64(len(osos)), sha256Hex(osos)},
		Rsrc: ImagePin{int64(len(rsrc)), sha256Hex(rsrc)},
		Aupd: ImagePin{int64(len(aupd)), sha256Hex(aupd)}}
	hibe := fakeImage{name: "hibe", dev: 0x8800, data: bytes.Repeat([]byte{0xee}, 0x200)}
	stock := fakePartitionFor(0x10000, 0x200, append(slices.Clone(images), hibe))

	// A build: a 2 KiB-step osos, and rsrc in the 5.5G's layout (0x600 zeros,
	// the volume, 0x200 zeros), with an addition.
	custom := randBytes(r, 0x1800)
	built := append(append(make([]byte, 0x600), rsrc...), make([]byte, 0x200)...)
	copy(built[0x700:], "CFW_EXTRA.BIN")
	plan, err := PlanVideoInstall(stock, apple, custom, built, bundle.PackStore(0), 0x200, pins)
	if err != nil {
		t.Fatal(err)
	}
	want := bytes.Clone(rsrc)
	copy(want[0x100:], "CFW_EXTRA.BIN")
	if err := checkVideoImages(plan.Partition, pins, custom, want); err != nil {
		t.Fatal(err)
	}
	if got := plan.Partition[0x6200 : 0x6200+len(want)]; !bytes.Equal(got, want) {
		t.Fatal("rsrc is not where the directory says, as it says")
	}
	p, _ := ParseVideoPartition(plan.Partition)
	if h, _ := p.Image("hibe"); h.DevOffset != 0x8800 || !bytes.Equal(plan.Partition[0x8800:0x8c00], stock[0x8800:0x8c00]) {
		t.Fatal("the hibe entry or its sector changed")
	}
	if again, err := PlanVideoInstall(plan.Partition, apple, custom, built, bundle.PackStore(0), 0x200, pins); err != nil || len(again.Sectors) != 0 {
		t.Fatalf("again: %v, %d sectors", err, len(again.Sectors))
	}
	// Back to Apple's: the osos of whole 512-byte sectors and rsrc.
	restore, err := PlanVideoRestore(plan.Partition, apple, 0x200, pins)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(restore.Partition[0x4400:0x7400], apple[0x4400:0x7400]) ||
		bundle.IsStoreRecord(VideoStoreRecord(restore.Partition)) {
		t.Fatal("the restore is not Apple's")
	}
	if again, err := PlanVideoRestore(restore.Partition, apple, 0x200, pins); err != nil || len(again.Sectors) != 0 {
		t.Fatalf("restored again: %v, %d sectors", err, len(again.Sectors))
	}
	// A change in a 512-byte sector outside what an install writes, inside a
	// 2 KiB step it writes, is refused: the hibe entry's data sector.
	after := bytes.Clone(plan.Partition)
	after[0x7c00] ^= 1 // past aupd, in the 2 KiB step 0x7800 the plan does not write
	if _, err := videoSectors(plan.Partition, after, 0x200, [][2]int{{0x7800, 0x7c00}}, "aupd"); err == nil {
		t.Fatal("a change outside the allowed 512-byte sectors was taken")
	}
	if _, err := videoSectors(plan.Partition, after, 0x200, [][2]int{{0x7c00, 0x7e00}}, "x"); err != nil {
		t.Fatal(err)
	}
}
