// SPDX-License-Identifier: GPL-3.0-or-later

package flow

import (
	"slices"
	"strings"
	"testing"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/diskfmt"
)

// The disk of the 2026-11-21 iPod as the lba48 firmware shows it: 4 KiB
// blocks, 238 GiB; its FAT32 volume formatted at 128 GiB under a partition
// entry that runs past the end.
var (
	bigDisk = diskfmt.Geometry{Blocks: 62488444, BlockSize: 4096}
	short   = diskfmt.Extent{What: "FAT32 in a DOS partition", FS: diskfmt.FAT32, Table: true,
		PartitionEnd: 256154275840 + 1<<20, VolumeEnd: 137204236288}
	overrun = diskfmt.Extent{What: "FAT32 in a DOS partition", FS: diskfmt.FAT32, Table: true,
		PartitionEnd: bigDisk.Bytes() + 200<<20, VolumeEnd: bigDisk.Bytes() - 1<<20}
	fits = diskfmt.Extent{What: "FAT32 in a DOS partition", FS: diskfmt.FAT32, Table: true,
		PartitionEnd: bigDisk.Bytes(), VolumeEnd: bigDisk.Bytes()}
)

// fakeVolume makes checkVolume's device calls answer with g and e, and
// records the writes.
func fakeVolume(t *testing.T, g diskfmt.Geometry, e diskfmt.Extent) *[]string {
	t.Helper()
	var calls []string
	saved := []any{dfuWaitDisk, dataViewCheck, volumeMeasure, volumeFit, dataFormat}
	t.Cleanup(func() {
		dfuWaitDisk = saved[0].(func(*device.Device) error)
		dataViewCheck = saved[1].(func(*device.Device, []byte) error)
		volumeMeasure = saved[2].(func(*device.Device) (diskfmt.Geometry, diskfmt.Extent, error))
		volumeFit = saved[3].(func(*device.Device) error)
		dataFormat = saved[4].(func(*device.Device, diskfmt.FS, func(float64)) (diskfmt.Geometry, error))
	})
	dfuWaitDisk = func(*device.Device) error { return nil }
	dataViewCheck = func(*device.Device, []byte) error { return nil }
	volumeMeasure = func(*device.Device) (diskfmt.Geometry, diskfmt.Extent, error) { return g, e, nil }
	volumeFit = func(*device.Device) error { calls = append(calls, "fit"); return nil }
	dataFormat = func(_ *device.Device, fs diskfmt.FS, p func(float64)) (diskfmt.Geometry, error) {
		calls = append(calls, "format "+string(fs))
		p(1)
		return g, nil
	}
	return &calls
}

func TestCheckVolumeShortAsksAndWarns(t *testing.T) {
	calls := fakeVolume(t, bigDisk, short)
	ui := &askUI{stepUI: newStepUI(), ok: true, fs: defaultFS}
	if err := checkVolume(ui, nil, fakeMSE, Erase{}, "Update", false); err != nil {
		t.Fatal(err)
	}
	if len(ui.asked) != 1 || ui.asked[0].Kind != AskErase || ui.asked[0].Choices[0] != defaultFS ||
		!strings.Contains(ui.asked[0].Text, "ERASES EVERYTHING") ||
		!strings.Contains(ui.asked[0].Text, "partition table runs past") {
		t.Fatalf("asked %+v", ui.asked)
	}
	if !slices.Equal(*calls, []string{"format " + string(defaultFS)}) {
		t.Fatalf("calls %q", *calls)
	}
}

func TestCheckVolumeShortDeclined(t *testing.T) {
	calls := fakeVolume(t, bigDisk, short)
	ui := &askUI{stepUI: newStepUI()}
	if err := checkVolume(ui, nil, fakeMSE, Erase{}, "Update", false); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 0 || !strings.Contains(ui.out.String(), "left as it is") {
		t.Fatalf("calls %q\n%s", *calls, ui.out)
	}
	// a UI that can't ask is a no
	calls = fakeVolume(t, bigDisk, short)
	plain := newStepUI()
	if err := checkVolume(plain, nil, fakeMSE, Erase{}, "Update", false); err != nil || len(*calls) != 0 {
		t.Fatalf("no prompter: %v, calls %q", err, *calls)
	}
}

func TestCheckVolumeShortAllowed(t *testing.T) {
	calls := fakeVolume(t, bigDisk, short)
	ui := &askUI{stepUI: newStepUI()}
	if err := checkVolume(ui, nil, fakeMSE, Erase{Allowed: true}, "Update", false); err != nil {
		t.Fatal(err)
	}
	if len(ui.asked) != 0 || len(*calls) != 1 || !strings.HasPrefix((*calls)[0], "format ") {
		t.Fatalf("asked %d, calls %q", len(ui.asked), *calls)
	}
}

func TestCheckVolumeTableOverrun(t *testing.T) {
	calls := fakeVolume(t, bigDisk, overrun)
	// Fixing the table keeps the volume: its own filesystem is the one choice.
	ui := &askUI{stepUI: newStepUI(), ok: true, fs: overrun.FS}
	if err := checkVolume(ui, nil, fakeMSE, Erase{}, "Update", false); err != nil {
		t.Fatal(err)
	}
	if len(ui.asked) != 1 || ui.asked[0].Kind != AskFixTable ||
		!strings.Contains(ui.asked[0].Text, "without losing anything") {
		t.Fatalf("asked %+v", ui.asked)
	}
	if !slices.Equal(*calls, []string{"fit"}) {
		t.Fatalf("calls %q", *calls)
	}
}

func TestCheckVolumeLeavesFits(t *testing.T) {
	for name, e := range map[string]diskfmt.Extent{"fits": fits, "unknown": {}} {
		calls := fakeVolume(t, bigDisk, e)
		ui := &askUI{stepUI: newStepUI(), ok: true, fs: defaultFS}
		if err := checkVolume(ui, nil, fakeMSE, Erase{Allowed: true}, "Update", false); err != nil {
			t.Fatal(err)
		}
		if len(ui.asked) != 0 || len(*calls) != 0 {
			t.Errorf("%s: asked %d, calls %q", name, len(ui.asked), *calls)
		}
	}
}

// TestCheckVolumeTooLarge: the full-size volume of an lba48 build, after a
// restore to Apple's 1.1.2 or a custom build without lba48 (128 GiB seen):
// asked with the erase warning, formatted to the disk on a yes, left with a
// warning on a no.
func TestCheckVolumeTooLarge(t *testing.T) {
	capped := diskfmt.Geometry{Blocks: 33505216, BlockSize: 4096}
	calls := fakeVolume(t, capped, fits)
	ui := &askUI{stepUI: newStepUI(), ok: true, fs: defaultFS}
	if err := checkVolume(ui, nil, fakeMSE, Erase{}, "Restore", false); err != nil {
		t.Fatal(err)
	}
	if len(ui.asked) != 1 || ui.asked[0].Kind != AskErase ||
		!strings.Contains(ui.asked[0].Text, "ERASES EVERYTHING") ||
		!strings.Contains(ui.asked[0].Text, "can damage the music partition") {
		t.Fatalf("asked %+v", ui.asked)
	}
	if !slices.Equal(*calls, []string{"format " + string(defaultFS)}) {
		t.Fatalf("calls %q", *calls)
	}
	calls = fakeVolume(t, capped, fits)
	no := &askUI{stepUI: newStepUI()}
	if err := checkVolume(no, nil, fakeMSE, Erase{}, "Restore", false); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 0 || !strings.Contains(no.out.String(), "Run Restore again with --erase-data") {
		t.Fatalf("calls %q\n%s", *calls, no.out)
	}
}

// TestCheckVolumeAnyway: the menu's check on a partition that matches the
// disk offers to erase and format it anyway, with the warning; a blank disk
// gets the format question (nothing to lose).
func TestCheckVolumeAnyway(t *testing.T) {
	calls := fakeVolume(t, bigDisk, fits)
	ui := &askUI{stepUI: newStepUI(), ok: true, fs: defaultFS}
	if err := checkVolume(ui, nil, nil, Erase{}, "", true); err != nil {
		t.Fatal(err)
	}
	if len(ui.asked) != 1 || ui.asked[0].Kind != AskErase ||
		!strings.Contains(ui.asked[0].Text, "Erasing it anyway") ||
		!strings.Contains(ui.asked[0].Text, "ERASES EVERYTHING") {
		t.Fatalf("asked %+v", ui.asked)
	}
	if !slices.Equal(*calls, []string{"format " + string(defaultFS)}) || !strings.Contains(ui.out.String(), "matches the disk") {
		t.Fatalf("calls %q\n%s", *calls, ui.out)
	}

	calls = fakeVolume(t, bigDisk, fits)
	no := &askUI{stepUI: newStepUI()}
	if err := checkVolume(no, nil, nil, Erase{}, "", true); err != nil || len(*calls) != 0 ||
		!strings.Contains(no.out.String(), "left as it is") {
		t.Fatalf("declined: %v, calls %q\n%s", err, *calls, no.out)
	}

	calls = fakeVolume(t, bigDisk, diskfmt.Extent{})
	saved := dataProbe
	t.Cleanup(func() { dataProbe = saved })
	dataProbe = func(*device.Device) (diskfmt.Content, error) { return diskfmt.Content{Blank: true}, nil }
	blank := &askUI{stepUI: newStepUI(), ok: true, fs: defaultFS}
	if err := checkVolume(blank, nil, nil, Erase{}, "", true); err != nil {
		t.Fatal(err)
	}
	if len(blank.asked) != 1 || blank.asked[0].Kind != AskFormat || strings.Contains(blank.asked[0].Text, "ERASES") ||
		!slices.Equal(*calls, []string{"format " + string(defaultFS)}) {
		t.Fatalf("blank: asked %+v, calls %q", blank.asked, *calls)
	}
}
