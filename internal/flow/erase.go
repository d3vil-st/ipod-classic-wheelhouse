// SPDX-License-Identifier: GPL-3.0-or-later

package flow

import (
	"errors"
	"fmt"
	"runtime"
	"slices"
	"time"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/diskfmt"
)

// The music partition and a firmware that doesn't fit the firmware
// partition. Re-creating the firmware partition (0xC6 0x94) moves the music
// partition behind it, so what was on it is gone. A flow therefore:
//
//  1. before it writes anything, asks the iPod whether the firmware fits,
//     and looks whether the disk has a partition table or a filesystem
//     (planData). If the firmware doesn't fit and the disk has one (files
//     to lose), the user is asked whether it may be erased. If the disk
//     has neither (nothing on it can be used, whether or not the firmware
//     fits), the user is asked whether to format it. These are the only
//     questions a flow puts to its front end (ErasePrompter), because only
//     here is the answer to "is it needed" known;
//  2. re-creates the partition and flashes (dataPlan.recreate);
//  3. after the restart, writes a partition table and an empty filesystem
//     (dataPlan.format, internal/diskfmt), so the iPod is ready to be set
//     up and synced.

// Erase is what the user said about erasing before the flow started (the
// command line's --erase-data and --format).
type Erase struct {
	// Allowed: the music partition may be erased without asking.
	Allowed bool
	// Format is the filesystem to write after an erase: "fat32" or
	// "hfsplus"; "" is this system's first (OfferedFilesystems).
	Format string
}

// The two questions (EraseRequest.Kind).
const (
	// AskErase: may the music partition, which holds files, be erased? A
	// no stops the flow.
	AskErase = "erase-data"
	// AskFormat: the disk has no partition table and no filesystem; format
	// it? A no leaves it so, and the flow goes on.
	AskFormat = "format"
)

// EraseRequest is the question: Kind is AskErase or AskFormat; Text says
// what happens and why; Choices are the filesystems the music partition
// can be formatted with here, the default first (one: nothing to choose).
type EraseRequest struct {
	Kind    string
	Text    string
	Choices []diskfmt.FS
}

// ErasePrompter is a UI that can ask the user whether the music partition
// may be erased, or an empty disk formatted. The flow waits for the answer
// with nothing written; fs is one of the request's Choices. A UI without
// it answers no.
type ErasePrompter interface {
	ConfirmErase(req EraseRequest) (ok bool, fs diskfmt.FS)
}

// OfferedFilesystems are the filesystems an erased music partition can get
// on this system, the default first: iTunes for Windows takes only FAT32,
// macOS only HFS+ (iTunes, Music and Finder refuse a FAT32 iPod there
// after a restore); on Linux both work.
func OfferedFilesystems() []diskfmt.FS { return offeredFilesystems(runtime.GOOS) }

func offeredFilesystems(goos string) []diskfmt.FS {
	switch goos {
	case "darwin":
		return []diskfmt.FS{diskfmt.HFSPlus}
	case "windows":
		return []diskfmt.FS{diskfmt.FAT32}
	}
	return []diskfmt.FS{diskfmt.FAT32, diskfmt.HFSPlus}
}

// CheckErase refuses an Erase that names a filesystem this system doesn't
// offer: for a command line to say so before it does anything.
func CheckErase(e Erase) error {
	_, err := e.choices()
	return err
}

// choices are the filesystems to offer: the one asked for, or all.
func (e Erase) choices() ([]diskfmt.FS, error) {
	offered := OfferedFilesystems()
	if e.Format == "" {
		return offered, nil
	}
	fs, err := diskfmt.ParseFS(e.Format)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(offered, fs) {
		return nil, fmt.Errorf("the music partition can't be formatted as %s here: on this system "+
			"an iPod takes %s", fs, offered[0])
	}
	return []diskfmt.FS{fs}, nil
}

// errEraseDeclined: the user didn't allow the erase (a stop: ErrAborted).
var errEraseDeclined = fmt.Errorf("%w: erasing the music partition was not confirmed", ErrAborted)

// eraseDeclined opens the message of a flow stopped by that answer.
const eraseDeclined = "the firmware doesn't fit the iPod's firmware partition, and re-creating " +
	"it erases the music partition, which was not confirmed: back up the iPod's files, then " +
	"run it again. Now "

// stoppedAs is stopped(state) for the stop err is.
func stoppedAs(err error, state string) error {
	if errors.Is(err, errEraseDeclined) {
		return stopped(eraseDeclined + state)
	}
	return stopped(state)
}

// The device calls, replaceable in tests.
var (
	dataFwPartFits     = (*device.Device).FirmwarePartitionFits
	dataFwPartRecreate = (*device.Device).RecreateFirmwarePartition
	dataProbe          = (*device.Device).ProbeData
	dataFormat         = (*device.Device).FormatData
	dataViewCheck      = (*device.Device).CheckDataView
	// formatWait is how long the restarted iPod has to come back in disk
	// mode to be formatted (a restore runs Apple's bootloader updater first).
	formatWait = 6 * time.Minute
	// replugWait is how long the user has to unplug an iPod that shows the
	// wrong disk.
	replugWait = 2 * time.Minute
)

// dataPlan is what a flow does about the firmware and music partitions.
type dataPlan struct {
	recreate  bool       // the firmware partition is re-created before the flash
	sizeKiB   uint32     // its size now
	bundleLen int        // the firmware to fit
	head      []byte     // its first block (device.CheckDataView)
	fs        diskfmt.FS // the music partition is formatted with it after the restart
}

// planData checks that the firmware bundle fits the firmware partition of
// the iPod open in disk mode, and whether its disk is blank (no partition
// table, no filesystem). Nothing is written.
//
//   - It doesn't fit, and the disk holds files: the plan is to re-create
//     the partition and format the music partition, and unless e allows
//     it, the user is asked first (errEraseDeclined when the answer is no,
//     or can't be had).
//   - The disk is blank: the user is asked whether to format it (askFormat;
//     e answers for them), and the firmware partition is re-created if the
//     firmware doesn't fit, which loses nothing.
//
// An iPod that doesn't report the size is flashed as before.
func planData(ui UI, d *device.Device, bundle []byte, e Erase) (dataPlan, error) {
	bundleLen := len(bundle)
	size, fits, err := dataFwPartFits(d, bundleLen)
	switch {
	case errors.Is(err, device.ErrFirmwarePartitionUnknown):
		ui.Info(fmt.Sprintf("Couldn't read the iPod's firmware partition size (%v); flashing "+
			"without checking it.", err))
		return dataPlan{}, nil
	case err != nil:
		return dataPlan{}, err
	}
	content, probeErr := dataProbe(d)
	blank := probeErr == nil && content.Blank
	if fits && !blank {
		return dataPlan{}, nil
	}
	choices, err := e.choices()
	if err != nil {
		return dataPlan{}, err
	}
	plan := dataPlan{recreate: !fits, sizeKiB: size, bundleLen: bundleLen, head: bundle[:min(len(bundle), 4096)]}
	small := fmt.Sprintf("The iPod's firmware partition is %d KiB, too small for this firmware "+
		"(%d KiB), so it has to be re-created.", size, (bundleLen+1023)/1024)
	if blank {
		text := "The iPod's disk has no partition table and no filesystem: the iPod can't keep " +
			"music on it as it is, and there are no files on it to lose."
		if !fits {
			text = small + " " + text
		}
		plan.fs, err = askFormat(ui, e, choices, text)
		return plan, err
	}
	if probeErr != nil {
		ui.Info(fmt.Sprintf("Couldn't read the start of the iPod's disk (%v): taking it to hold files.", probeErr))
		content = diskfmt.Content{What: "a disk that couldn't be read"}
	}
	plan.fs = choices[0]
	if e.Allowed {
		ui.Info(small + " That erases the music partition (" + content.What + " is on the disk), " +
			"as you allowed; it is formatted afterwards (" + plan.fs.String() + ").")
		return plan, nil
	}
	p, ok := ui.(ErasePrompter)
	if !ok {
		return dataPlan{}, errEraseDeclined
	}
	ok, fs := p.ConfirmErase(EraseRequest{Kind: AskErase, Choices: choices, Text: small + " That ERASES " +
		"EVERYTHING on the iPod's music partition: music, playlists, photos, settings and any other " +
		"files (" + content.What + " is on the disk). Back up what you need before you go on. " +
		"Afterwards the music partition is formatted, empty, ready to be set up and synced."})
	if !ok {
		return dataPlan{}, errEraseDeclined
	}
	if !slices.Contains(choices, fs) {
		return dataPlan{}, fmt.Errorf("the answer names %q, which wasn't offered", fs)
	}
	if err := checkAbort(); err != nil {
		return dataPlan{}, err
	}
	plan.fs = fs
	return plan, nil
}

// askFormat asks whether a blank disk is to be formatted, and with what:
// the filesystem, or "" for a no (the flow goes on; the disk stays blank).
// e answers for the user when it allows erasing or names a filesystem. A
// UI that can't ask leaves the disk as it is.
func askFormat(ui UI, e Erase, choices []diskfmt.FS, text string) (diskfmt.FS, error) {
	if e.Allowed || e.Format != "" {
		ui.Info(text + " It is formatted after the restart (" + choices[0].String() + "), as you asked.")
		return choices[0], nil
	}
	left := " It is left unformatted: run this again to format it (--format on the command line)."
	p, ok := ui.(ErasePrompter)
	if !ok {
		ui.Info(text + left)
		return "", nil
	}
	ok, fs := p.ConfirmErase(EraseRequest{Kind: AskFormat, Choices: choices, Text: text + " Format it " +
		"after the flash and the restart, empty, ready to be set up and synced?"})
	if err := checkAbort(); err != nil {
		return "", err
	}
	if !ok {
		ui.Info("The iPod's disk has no partition table and no filesystem." + left)
		return "", nil
	}
	if !slices.Contains(choices, fs) {
		return "", fmt.Errorf("the answer names %q, which wasn't offered", fs)
	}
	return fs, nil
}

// recreatePartition re-creates the firmware partition, if that is the
// plan. It comes after beginWrite, right before the flash.
func (p dataPlan) recreatePartition(ui UI, d *device.Device) error {
	if !p.recreate {
		return nil
	}
	after, err := dataFwPartRecreate(d, p.bundleLen)
	if err != nil {
		return fmt.Errorf("re-creating the firmware partition: %w; the firmware was not flashed", err)
	}
	note := ""
	if p.fs != "" {
		note = " The music partition behind it is formatted after the restart."
	}
	ui.Info(fmt.Sprintf("The firmware partition was %d KiB: re-created at %d KiB.%s", p.sizeKiB, after, note))
	return nil
}

// format writes the empty music volume, if that is the plan: after the
// restart that followed the flash, when the iPod shows its disk from the
// new firmware partition's end. back: the iPod was already seen back in
// disk mode. The iPod stays in disk mode, as if just connected. Its errors
// say that the firmware is flashed; a stop here is such an error too, not
// an ErrAborted the flow would word as its own.
func (p dataPlan) format(ui UI, b *device.Binding, back bool) error {
	if p.fs == "" {
		return nil
	}
	manual := "the firmware is flashed, but the music partition is not formatted: " + manualFormat(p.fs)
	ui.Info("Waiting for the iPod to restart, to format its music partition…")
	if !back {
		if err := waitRestartGone(); err != nil {
			return fmt.Errorf("%v; %s", err, manual)
		}
	}
	// The iPod in disk mode, showing the music partition's area (see
	// device.CheckDataView): if it shows its whole disk, a replug puts it
	// right.
	d := newDevice(ui, b)
	defer func() { d.Close() }()
	for deadline := timeNow().Add(formatWait); ; {
		err := dfuWaitDisk(d)
		if err == nil {
			if err = dataViewCheck(d, p.head); err == nil {
				break
			}
			d.Close()
			if !errors.Is(err, device.ErrAborted) && timeNow().Before(deadline) {
				ui.Info(fmt.Sprintf("The iPod's disk can't be formatted as it shows it now (%v).", err))
				ui.Instruct("Unplug the iPod, wait a few seconds and connect it again.")
				if err := waitReplug(); err != nil {
					return fmt.Errorf("%v; %s", err, manual)
				}
				d = newDevice(ui, b)
				continue
			}
		}
		if !errors.Is(err, device.ErrTimedOut) || timeNow().After(deadline) {
			return fmt.Errorf("the iPod didn't come back in disk mode, showing its music partition "+
				"(%v); %s", err, manual)
		}
	}
	if err := beginWrite(ui); err != nil {
		return fmt.Errorf("%v; %s", err, manual)
	}
	defer endWrite(ui)
	label := "Formatting the music partition"
	g, err := dataFormat(d, p.fs, func(f float64) { ui.Progress(label, f) })
	if err != nil {
		return fmt.Errorf("formatting the music partition: %w; %s", err, manual)
	}
	ui.Info(fmt.Sprintf("The music partition is formatted: %s, %.1f GB, empty. The iPod is in disk "+
		"mode: set it up in iTunes (or Finder), or eject it.", p.fs, float64(g.Bytes())/1e9))
	return nil
}

// waitRestartGone waits (30 s at most) for the iPod that was just told to
// restart to leave USB, so that what is waited for next is the restarted
// one, not the session before it.
func waitRestartGone() error {
	for gone := timeNow().Add(30 * time.Second); timeNow().Before(gone); {
		if disk, _ := present(); !disk {
			return nil
		}
		if err := pause(500 * time.Millisecond); err != nil {
			return err
		}
	}
	return nil
}

// waitReplug waits for the iPod to leave USB (replugWait at most; the wait
// for it to come back is the caller's).
func waitReplug() error {
	for gone := timeNow().Add(replugWait); timeNow().Before(gone); {
		if disk, _ := present(); !disk {
			break
		}
		if err := pause(500 * time.Millisecond); err != nil {
			return err
		}
	}
	return nil
}

// manualFormat says how to format the music partition by hand.
func manualFormat(fs diskfmt.FS) string {
	if fs == diskfmt.HFSPlus {
		return "run this again, which offers to format it, or format it in disk mode yourself " +
			"(an Apple partition map with one HFS+ partition, not journaled)"
	}
	return "run this again, which offers to format it, or format it in disk mode yourself (one " +
		"FAT32 partition with 32 KiB clusters; the README says how)"
}
