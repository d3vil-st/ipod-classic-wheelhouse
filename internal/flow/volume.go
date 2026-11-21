// SPDX-License-Identifier: GPL-3.0-or-later

package flow

import (
	"errors"
	"fmt"
	"slices"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/diskfmt"
)

// AskFixTable: the music partition's table runs past the end of the disk
// the iPod shows, and the volume in it fits; shorten the entry? Nothing is
// lost. The answer's filesystem is the volume's own (the only choice).
const AskFixTable = "fix-table"

// The device calls checkVolume makes, replaceable in tests.
var (
	volumeMeasure = (*device.Device).MeasureData
	volumeFit     = (*device.Device).FitDataPartition
)

// checkVolume runs after the restart into a newly flashed firmware (install,
// Update, Restore): the music volume against the disk that firmware shows,
// waiting (formatWait) for the iPod in disk mode. On 1.1.2 how much of a
// disk above 128 GiB the firmware sees depends on lba48: with it the whole
// disk, without it (Apple's firmware, or a custom one without lba48) 128 GiB.
// So a volume formatted under one can be short of the disk, or larger than
// it, under the other. It offers the fix, always asking first:
//
//   - the table runs past the end, the volume fits: shorten the partition
//     entry, nothing lost (AskFixTable);
//   - the volume leaves part of the disk unused, or is larger than the
//     disk: re-create the partition table and format the music partition
//     at the disk's size, which erases it (AskErase); --erase-data answers
//     yes, and no answer leaves it as it is.
//
// Checks it can't make are noted and skipped; its errors are failed
// writes. head is the flashed bundle's first block, for
// device.CheckDataView; again names the flow to run for a later fix.
func checkVolume(ui UI, b *device.Binding, head []byte, e Erase, again string) error {
	d := newDevice(ui, b)
	defer func() { d.Close() }()
	skip := func(err error) error {
		ui.Info(fmt.Sprintf("Couldn't check the music partition's size (%v).", err))
		return nil
	}
	for deadline := timeNow().Add(formatWait); ; {
		err := dfuWaitDisk(d)
		if err == nil {
			break
		}
		if !errors.Is(err, device.ErrTimedOut) || timeNow().After(deadline) {
			return skip(err)
		}
	}
	if err := dataViewCheck(d, head); err != nil {
		return skip(err)
	}
	g, ext, err := volumeMeasure(d)
	if err != nil {
		return skip(err)
	}
	disk := gb(g.Bytes())
	verdict := ext.Assess(g)
	switch verdict {
	case diskfmt.TableOverrun:
		text := fmt.Sprintf("The iPod's music partition table is wrong: its partition ends at %s, past "+
			"the end of the disk the iPod shows (%s). The %s volume in it fits the disk, so the "+
			"partition can be shortened to the disk's end without losing anything.", gb(ext.PartitionEnd),
			disk, ext.FS)
		if !confirmVolumeFix(ui, e, AskFixTable, text+" Fix the partition table?", []diskfmt.FS{ext.FS}) {
			ui.Info(text + " Left as it is.")
			return nil
		}
		if err := beginWrite(ui); err != nil {
			return err
		}
		defer endWrite(ui)
		if err := volumeFit(d); err != nil {
			return fmt.Errorf("fixing the music partition table: %w; the firmware is flashed", err)
		}
		ui.Info("The music partition table is fixed: the partition ends at the disk's end, its files kept.")
	case diskfmt.Short, diskfmt.TooLarge:
		var why, left string
		if verdict == diskfmt.Short {
			table := ""
			if ext.PartitionEnd > g.Bytes() {
				table = fmt.Sprintf(", and its partition table runs past the disk's end (%s)",
					gb(ext.PartitionEnd))
			}
			why = fmt.Sprintf("The iPod now shows a %s music disk, but its %s music volume uses only %s of "+
				"it (it was formatted while the iPod's firmware saw less of the disk)%s. Using all of it",
				disk, ext.FS, gb(ext.VolumeEnd), table)
			left = fmt.Sprintf("The music partition is left as it is: %s of the %s disk. To use all of "+
				"it later, run %s again with --erase-data (it erases the music partition).",
				gb(ext.VolumeEnd), disk, again)
		} else {
			why = fmt.Sprintf("The iPod's firmware shows a %s music disk, but the %s music volume on it "+
				"is %s: it was formatted by a firmware that saw more of the disk (on the 2007 iPod, a "+
				"firmware without the fix for disks above 128 GB shows them as 128 GB). As it is, the "+
				"iPod may report a problem with its storage, and filling it past %s can damage the "+
				"music partition. Making it match the disk", disk, ext.FS, gb(ext.VolumeEnd), disk)
			left = fmt.Sprintf("The music partition is left as it is: %s on a %s disk. The iPod may "+
				"report a storage problem, and filling it past %s can damage it. Run %s again with "+
				"--erase-data to make it match (it erases the music partition), or put a firmware "+
				"with the large-disk fix on it.", gb(ext.VolumeEnd), disk, disk, again)
		}
		text := why + " means re-creating the partition table and formatting the music partition, " +
			"which ERASES EVERYTHING on it: music, playlists, photos, settings and any other files. " +
			"Back up what you need before you go on. Afterwards the music partition is formatted, " +
			"empty, ready to be set up and synced."
		choices, err := e.choices()
		if err != nil {
			return err
		}
		if i := slices.Index(choices, ext.FS); i > 0 { // the volume's filesystem first
			choices[0], choices[i] = choices[i], choices[0]
		}
		fs, ok := choices[0], false
		if e.Allowed {
			ui.Info(text + " Formatting it, as you allowed (--erase-data).")
			ok = true
		} else {
			ok, fs = confirmVolume(ui, AskErase, text, choices)
		}
		if !ok {
			ui.Info(left)
			return nil
		}
		if err := checkAbort(); err != nil {
			return err
		}
		if err := beginWrite(ui); err != nil {
			return err
		}
		defer endWrite(ui)
		label := "Formatting the music partition"
		got, err := dataFormat(d, fs, func(f float64) { ui.Progress(label, f) })
		if err != nil {
			return fmt.Errorf("formatting the music partition: %w; the firmware is flashed, but the "+
				"music partition is not formatted: %s", err, manualFormat(fs))
		}
		ui.Info(fmt.Sprintf("The music partition is formatted to fit the disk: %s, %s, empty. The iPod "+
			"is in disk mode: set it up in iTunes (or Finder), or eject it.", fs, gb(got.Bytes())))
	}
	return nil
}

// confirmVolumeFix asks a yes/no question with one choice; --erase-data
// answers yes.
func confirmVolumeFix(ui UI, e Erase, kind, text string, choices []diskfmt.FS) bool {
	if e.Allowed {
		ui.Info(text + " Yes, as you allowed (--erase-data).")
		return true
	}
	ok, _ := confirmVolume(ui, kind, text, choices)
	return ok
}

// confirmVolume asks through the UI's ErasePrompter; a UI without one
// answers no.
func confirmVolume(ui UI, kind, text string, choices []diskfmt.FS) (bool, diskfmt.FS) {
	p, ok := ui.(ErasePrompter)
	if !ok {
		return false, ""
	}
	ok, fs := p.ConfirmErase(EraseRequest{Kind: kind, Choices: choices, Text: text})
	if !ok || !slices.Contains(choices, fs) {
		return false, ""
	}
	return true, fs
}

func gb(n uint64) string { return fmt.Sprintf("%.1f GB", float64(n)/1e9) }
