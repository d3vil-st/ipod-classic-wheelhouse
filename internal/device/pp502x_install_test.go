// SPDX-License-Identifier: GPL-3.0-only

package device

import (
	"bytes"
	"math/rand"
	"os"
	"strings"
	"testing"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/bundle"
)

// customFor is the fake firmware file with a custom osos of n bytes and,
// with extra, a changed rsrc.
func (f fakeFW) customFor(t *testing.T, n int, extra bool) (custom, osos, rsrc []byte) {
	t.Helper()
	r := rand.New(rand.NewSource(int64(n)))
	osos = randBytes(r, n)
	rsrc = bytes.Clone(f.rsrc)
	if extra {
		copy(rsrc[0x100:], "CFW_EXTRA.BIN goes here")
	}
	custom, err := CustomVideoFirmware(f.apple, f.pins, osos, rsrc)
	if err != nil {
		t.Fatal(err)
	}
	return custom, osos, rsrc
}

func TestCustomVideoFirmware(t *testing.T) {
	f := newFakeFW(t)
	for _, n := range []int{0x800, 0x1000, 0x1800} { // shorter, Apple's length, all the room
		custom, osos, rsrc := f.customFor(t, n, n == 0x1800)
		p, err := ParseVideoPartition(custom)
		if err != nil {
			t.Fatal(err)
		}
		if err := checkVideoImages(custom, f.pins, osos, rsrc); err != nil {
			t.Fatalf("%#x: %v", n, err)
		}
		if a, _ := p.ImageBytes("aupd", 0x800); !bytes.Equal(a, f.aupd) {
			t.Fatalf("%#x: aupd changed", n)
		}
		// Past the custom osos, up to the next image, all zero (bluewheel's
		// replace_osos zeroes the rest of the longer one).
		start := 0x800 + int(f.ososDev)
		if tail := custom[start+n : start+max(n, len(f.osos))]; !bytes.Equal(tail, make([]byte, len(tail))) {
			t.Fatalf("%#x: the rest of Apple's osos is not zeroed", n)
		}
		// Header, directory slots, the aupd and the rest are Apple's.
		if !bytes.Equal(custom[:0x4200], f.apple[:0x4200]) || !bytes.Equal(custom[0x8000:], f.apple[0x8000:]) {
			t.Fatalf("%#x: bytes outside the osos / rsrc range changed", n)
		}
	}
	for name, c := range map[string]struct {
		osos, rsrc []byte
		want       string
	}{
		"too long":       {make([]byte, 0x2000), f.rsrc, "does not fit"},
		"not sectors":    {make([]byte, 0x900), f.rsrc, "whole"},
		"empty":          {nil, f.rsrc, "whole"},
		"rsrc too short": {make([]byte, 0x800), f.rsrc[:0x800], "rsrc"},
	} {
		if _, err := CustomVideoFirmware(f.apple, f.pins, c.osos, c.rsrc); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: want an error containing %q, got %v", name, c.want, err)
		}
	}
	bad := bytes.Clone(f.apple)
	bad[0x5000] ^= 1 // Apple's osos off its pin
	if _, err := CustomVideoFirmware(bad, f.pins, make([]byte, 0x800), f.rsrc); err == nil {
		t.Error("an Apple file off its pins was taken")
	}
}

func TestPlanVideoInstall(t *testing.T) {
	f := newFakeFW(t)
	custom, osos, rsrc := f.customFor(t, 0x1800, true)
	for name, current := range map[string][]byte{
		"stock":         f.device(f.stockImages()...),
		"other custom":  f.device(fakeImage{name: "osos", dev: f.ososDev, data: randBytes(rand.New(rand.NewSource(9)), 0x1000), addr: 0x10000000}, f.stockImages()[1], f.stockImages()[2]),
		"Rockbox in it": f.device(fakeImage{name: "osos", dev: f.ososDev, data: f.osos, addr: 0x10000000, entry: 0x400}, f.stockImages()[1], f.stockImages()[2]),
	} {
		t.Run(name, func(t *testing.T) {
			keep := bytes.Clone(current)
			plan, err := PlanVideoInstall(current, f.apple, custom, 0x800, f.pins)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(current, keep) {
				t.Fatal("the plan changed its input")
			}
			if err := checkVideoImages(plan.Partition, f.pins, osos, rsrc); err != nil {
				t.Fatal(err)
			}
			for _, s := range plan.Sectors {
				if s != 0x4000 && (s < int(f.ososDev) || s >= int(f.rsrcDev)+0x800+len(f.rsrc)) {
					t.Fatalf("sector %#x outside the directory and the osos/rsrc range", s)
				}
			}
			// The hibe entry and area, the aupd and the header stay.
			if !bytes.Equal(plan.Partition[0x8000:], current[0x8000:]) || !bytes.Equal(plan.Partition[:0x4000], current[:0x4000]) {
				t.Fatal("bytes outside the range changed")
			}
			p, _ := ParseVideoPartition(plan.Partition)
			if _, ok := p.Image("hibe"); !ok {
				t.Fatal("the hibe entry went")
			}
			if name == "Rockbox in it" && !strings.Contains(strings.Join(plan.Notes, " "), "third-party bootloader") {
				t.Fatalf("notes %q", plan.Notes)
			}
			// Written, the plan is done: nothing more to write.
			again, err := PlanVideoInstall(plan.Partition, f.apple, custom, 0x800, f.pins)
			if err != nil || len(again.Sectors) != 0 || !strings.Contains(strings.Join(again.Notes, " "), "already this build") {
				t.Fatalf("again: %v, %d sectors, %q", err, len(again.Sectors), again.Notes)
			}
			// And the restore puts Apple's back exactly.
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

func TestPlanVideoInstallRefuses(t *testing.T) {
	f := newFakeFW(t)
	custom, _, _ := f.customFor(t, 0x1000, false)
	stock := f.device(f.stockImages()...)
	otherAupd := f.stockImages()
	otherAupd[2].data = bytes.Repeat([]byte{1}, 0x800)
	moved := f.stockImages()
	moved[1].dev = 0x6800
	cases := map[string]struct {
		current, custom []byte
		sector          int
		want            string
	}{
		"512-byte sectors": {stock, custom, 0x200, "512-byte sectors"},
		"other aupd":       {f.device(otherAupd...), custom, 0x800, "aupd"},
		"moved rsrc":       {f.device(moved...), custom, 0x800, "moved"},
		"not a partition":  {make([]byte, 0x10000), custom, 0x800, "]ih["},
		"too small":        {stock[:0x8800], custom, 0x800, "needs at least"},
		"custom off its checksum": {stock, func() []byte {
			c := bytes.Clone(custom)
			c[0x5000] ^= 1
			return c
		}(), 0x800, "checksum"},
		"custom of another size": {stock, custom[:0x8800], 0x800, "bytes"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := PlanVideoInstall(c.current, f.apple, c.custom, c.sector, f.pins); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("want an error containing %q, got %v", c.want, err)
			}
		})
	}
}

// TestVideoInstallFromIPSW (WHEELHOUSE_VIDEO_IPSW=<iPod_25.1.3.ipsw> and
// WHEELHOUSE_TEST_RECIPES_13=<a tree of bluewheel 1.3 recipes, built with
// the firmware>): every recipe applies to the osos and rsrc of Apple's real
// file and passes its goldens; its custom firmware file plans onto a
// partition holding Apple's 1.3 (160 MiB, as the 5.5G's) within the
// directory and the osos/rsrc range, plans to nothing once written, and
// restores to Apple's byte for byte. The planned partition's sha256 is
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
			custom, err := CustomVideoFirmware(apple, &pins, res.Osos, res.Rsrc)
			if err != nil {
				t.Fatal(err)
			}
			plan, err := PlanVideoInstall(stock, apple, custom, 0x800, &pins)
			if err != nil {
				t.Fatal(err)
			}
			first, last := plan.Sectors[0], plan.Sectors[len(plan.Sectors)-1]
			if first < 0x4000 || last >= 0xc3c000 {
				t.Fatalf("sectors %#x..%#x", first, last)
			}
			again, err := PlanVideoInstall(plan.Partition, apple, custom, 0x800, &pins)
			if err != nil || len(again.Sectors) != 0 {
				t.Fatalf("again: %v, %d sectors", err, len(again.Sectors))
			}
			back, err := PlanVideoRestore(plan.Partition, apple, 0x800, &pins)
			if err != nil || !bytes.Equal(back.Partition, stock) {
				t.Fatalf("restore after install: %v", err)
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
