// SPDX-License-Identifier: GPL-3.0-or-later

package flow

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/bundle"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
)

// TestVideoStoreKeepsSwitches (WHEELHOUSE_VIDEO_IPSW=<iPod_25.1.3.ipsw>, and
// 1.3's base embedded): an install keeps the plugins switched off on the
// iPod off (its store's bits, of the plugins with a file there), when it
// puts the Plugins menu there too.
func TestVideoStoreKeepsSwitches(t *testing.T) {
	path := ""
	for _, p := range filepath.SplitList(os.Getenv("WHEELHOUSE_VIDEO_IPSW")) {
		if filepath.Base(p) == device.Video13.IPSWName {
			path = p
		}
	}
	if path == "" || !bundle.UsesPlugins(device.VideoFirmware) {
		t.Skip("set WHEELHOUSE_VIDEO_IPSW to a path list with Apple's iPod_25.1.3.ipsw (and embed 1.3's base)")
	}
	pins := device.Video13
	apple, err := device.LoadVideoFirmware(&pins, path)
	if err != nil {
		t.Fatal(err)
	}
	osos, rsrc, err := device.VideoImages(apple, &pins)
	if err != nil {
		t.Fatal(err)
	}
	stock := make([]byte, 160<<20)
	copy(stock, apple)
	ui := NewTextUI(&bytes.Buffer{})
	install := func(current []byte, profile string) (*bundle.LoadedRecipe, []byte) {
		t.Helper()
		lr, err := bundle.LoadEmbedded(device.VideoFirmware, profile)
		if err != nil {
			t.Fatal(err)
		}
		res, err := bundle.ApplyPP(lr, osos, rsrc)
		if err != nil {
			t.Fatal(err)
		}
		store, err := videoStore(ui, lr, current, pins.SectorSize)
		if err != nil {
			t.Fatal(err)
		}
		plan, err := device.PlanVideoInstall(current, apple, res.Osos, res.Rsrc, store, pins.SectorSize, &pins)
		if err != nil {
			t.Fatal(err)
		}
		return lr, plan.Partition
	}
	clicker := uint64(1) << 4
	off := func(part []byte, bits uint64) []byte {
		part = bytes.Clone(part)
		copy(part[device.VideoStoreOffset:], bundle.PackStore(uint32(bits)))
		return part
	}

	lr, full := install(stock, "full")
	if lr.Off != 0 || !bytes.Equal(device.VideoStoreRecord(full), bundle.PackStore(0)) {
		t.Fatalf("a first install: off %#x, store %x", lr.Off, device.VideoStoreRecord(full))
	}
	// The clicker switched off in Settings › Plugins: an update keeps it.
	lr, again := install(off(full, clicker), "full")
	if lr.Off != clicker || !bytes.Equal(device.VideoStoreRecord(again), bundle.PackStore(uint32(clicker))) {
		t.Fatalf("update: off %#x", lr.Off)
	}
	// Without the Plugins menu every plugin is on; without the clicker its
	// bit goes; a bit of a plugin not on the iPod is not taken.
	for _, c := range []struct {
		name, profile string
		current       []byte
	}{
		{"no Plugins menu", "default", off(full, clicker)},
		{"the clicker left out", "base+plugins+bt", off(full, clicker)},
		{"the clicker new to the iPod", "full", off(stock, clicker)},
	} {
		if lr, _ := install(c.current, c.profile); lr.Off != 0 {
			t.Errorf("%s: off %#x", c.name, lr.Off)
		}
	}
}
