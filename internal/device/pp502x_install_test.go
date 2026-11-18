// SPDX-License-Identifier: GPL-3.0-or-later

package device

import (
	"bytes"
	"fmt"
	"math/rand"
	"os"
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
		copy(rsrc[0x100:], "CFW_EXTRA.BIN goes here")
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
	again, err := PlanVideoInstall(plan.Partition, f.apple, osos, rsrc, 0x800, f.pins)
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
				plan, err := PlanVideoInstall(current, f.apple, osos, rsrc, 0x800, f.pins)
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
	plan, err := PlanVideoInstall(stock, f.apple, osos, rsrc, 0x800, f.pins)
	if err != nil {
		t.Fatal(err)
	}
	checkInstalled(t, f, stock, plan, osos, rsrc, 0xa000)
	if !strings.Contains(strings.Join(plan.Notes, " "), "rsrc moves to 0xa000") {
		t.Fatalf("notes %q", plan.Notes)
	}

	// A smaller build over it: rsrc stays moved; the same one: nothing.
	small, _ := f.customFor(0x800, false)
	again, err := PlanVideoInstall(plan.Partition, f.apple, small, f.rsrc, 0x800, f.pins)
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
	if _, err := PlanVideoInstall(current, f.apple, osos, rsrc, 0x800, f.pins); err == nil ||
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
		"512-byte sectors": {stock, osos, rsrc, 0x200, "512-byte sectors"},
		"other aupd":       {f.device(otherAupd...), osos, rsrc, 0x800, "aupd"},
		"rsrc before":      {f.device(before...), osos, rsrc, 0x800, "before Apple's place"},
		"not a partition":  {make([]byte, 0x10000), osos, rsrc, 0x800, "]ih["},
		"too small":        {stock[:0x8800], osos, rsrc, 0x800, "needs at least"},
		"osos not sectors": {stock, osos[:0x900], rsrc, 0x800, "whole"},
		"empty osos":       {stock, nil, rsrc, 0x800, "whole"},
		"rsrc too short":   {stock, osos, rsrc[:0x800], 0x800, "rsrc"},
		"osos past aupd":   {stock, make([]byte, 0x6000), rsrc, 0x800, "aupd"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := PlanVideoInstall(c.current, f.apple, c.osos, c.rsrc, c.sector, f.pins); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("want an error containing %q, got %v", c.want, err)
			}
		})
	}
	bad := bytes.Clone(f.apple)
	bad[0x5000] ^= 1 // Apple's osos off its pin
	if _, err := PlanVideoInstall(stock, bad, osos, rsrc, 0x800, f.pins); err == nil {
		t.Error("an Apple file off its pins was taken")
	}
}

// TestVideoInstallFromIPSW (WHEELHOUSE_VIDEO_IPSW=<iPod_25.1.3.ipsw> and
// WHEELHOUSE_TEST_RECIPES_13=<a tree of bluewheel 1.3 recipes, built with
// the firmware>): every recipe applies to the osos and rsrc of Apple's real
// file and passes its goldens; its osos and rsrc plan onto a partition
// holding Apple's 1.3 (160 MiB, as the 5.5G's, without a hibe entry) within
// the directory, the osos and rsrc (moved past the hibernation area when
// the osos needs its place), plan to nothing once written, and restore to
// Apple's byte for byte (but an unused moved rsrc copy). The planned partition's sha256 is
// logged, to compare with bluewheel's flash.py video_plan of the same build.
func TestVideoInstallFromIPSW(t *testing.T) {
	path, root := os.Getenv("WHEELHOUSE_VIDEO_IPSW"), os.Getenv("WHEELHOUSE_TEST_RECIPES_13")
	if path == "" || root == "" {
		t.Skip("set WHEELHOUSE_VIDEO_IPSW and WHEELHOUSE_TEST_RECIPES_13")
	}
	pins := Video13
	if err := VerifyVideoIPSW(&pins, path); err != nil {
		t.Fatal(err)
	}
	apple, err := LoadVideoFirmware(&pins, path)
	if err != nil {
		t.Fatal(err)
	}
	osos, rsrc, err := VideoImages(apple, &pins)
	if err != nil {
		t.Fatal(err)
	}
	stock := make([]byte, 160<<20)
	copy(stock, apple)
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
			res, err := bundle.ApplyPP(lr, osos, rsrc)
			if err != nil {
				t.Fatal(err)
			}
			plan, err := PlanVideoInstall(stock, apple, res.Osos, res.Rsrc, 0x800, &pins)
			if err != nil {
				t.Fatal(err)
			}
			first, last := plan.Sectors[0], plan.Sectors[len(plan.Sectors)-1]
			p, _ := ParseVideoPartition(plan.Partition)
			moved := false
			if r, _ := p.Image("rsrc"); r.DevOffset != 0x73b000 { // Apple's place
				moved = true
				t.Logf("%s: rsrc moved to %#x", lr.Profile, r.DevOffset)
			}
			if first < 0x4000 || (!moved && last >= 0xc3c000) {
				t.Fatalf("sectors %#x..%#x", first, last)
			}
			again, err := PlanVideoInstall(plan.Partition, apple, res.Osos, res.Rsrc, 0x800, &pins)
			if err != nil || len(again.Sectors) != 0 {
				t.Fatalf("again: %v, %d sectors", err, len(again.Sectors))
			}
			back, err := PlanVideoRestore(plan.Partition, apple, 0x800, &pins)
			if err != nil {
				t.Fatalf("restore after install: %v", err)
			}
			if r, _ := p.Image("rsrc"); !moved && !bytes.Equal(back.Partition, stock) {
				t.Fatal("restore after install is not stock")
			} else if moved {
				s := 0x800 + int(r.DevOffset)
				if !bytes.Equal(back.Partition[:s], stock[:s]) || !bytes.Equal(back.Partition[s+len(res.Rsrc):], stock[s+len(res.Rsrc):]) {
					t.Fatal("restore after install is not stock outside the moved rsrc copy")
				}
			}
			t.Logf("%s: osos %#x bytes, %d sectors %#x..%#x, planned partition sha256 %s",
				lr.Profile, len(res.Osos), len(plan.Sectors), first, last+VideoSectorStep,
				sha256Hex(plan.Partition))
		})
	}
	if ran == 0 {
		t.Fatalf("no 1.3 recipe under %s", root)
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
