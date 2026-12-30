// SPDX-License-Identifier: GPL-3.0-or-later

package flow

import (
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/bundle"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
)

// The iPod with video (5G/5.5G): recognised everywhere, refused by every
// Classic path. On a 5.5G, from the command line (Linux, as root):
// Apple's firmware 1.3 can be restored into its firmware partition
// (`wheelhouse restore --fw 1.3`), and custom firmware built from a
// bluewheel 1.3 recipe installed there (`wheelhouse install --fw 1.3`).

// videoDisk is what restoreVideo and installVideo need of the iPod's disk
// (device.VideoDisk); tests fake it.
type videoDisk interface {
	SysInfo() (device.DeviceInfo, error)
	FirmwarePartition() (string, device.FirmwarePartitionLocation, error)
	Mounted() ([]string, error)
}

// The device calls restoreVideo and installVideo make, replaceable in
// tests.
var (
	openVideoDisk = func(node string) (device.VideoDisk, videoDisk, error) {
		v, err := device.OpenVideoDisk(node)
		return v, v, err
	}
	readPartition      = device.ReadPartition
	currentVideoAccess = device.CurrentVideoAccess
	writeSectors       = device.WriteSectors
	planVideoRestore   = device.PlanVideoRestore
	planVideoInstall   = device.PlanVideoInstall
	fetchVideoIPSW     = device.DownloadVideoIPSW
	verifyVideoIPSW    = device.VerifyVideoIPSW
	loadVideoFirmware  = device.LoadVideoFirmware
	buildVideoFirmware = buildCustomVideoFirmware
)

// buildCustomVideoFirmware builds the custom firmware for a 5.5G: the
// recipe applied to the osos and rsrc of Apple's pinned firmware file
// (bundle.ApplyPP, gated by the recipe's input pins and goldens).
func buildCustomVideoFirmware(lr *bundle.LoadedRecipe, apple []byte, pins *device.VideoFirmwarePins) (*bundle.PPResult, error) {
	osos, rsrc, err := device.VideoImages(apple, pins)
	if err != nil {
		return nil, err
	}
	return bundle.ApplyPP(lr, osos, rsrc)
}

// errVideoConnected is the refusal of a Classic flow when an iPod with
// video is what is connected.
func errVideoConnected() error { return device.VideoUnsupported("") }

// appCache is wheelhouse's cache directory sub (created), as the Classic
// restore and DownloadFirmware use it ($WHEELHOUSE_IPSW_CACHE overrides
// the root).
func appCache(sub string) (string, error) {
	cache := osGetenv("WHEELHOUSE_IPSW_CACHE")
	if cache == "" {
		root, _ := osUserCacheDir()
		if root == "" {
			root = osTempDir()
		}
		cache = filepathJoin(root, "wheelhouse")
	}
	dir := filepathJoin(cache, sub)
	if err := osMkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("mkdir %s: %w", dir, err)
	}
	return dir, nil
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]`)

// videoTarget is a 5.5G found and checked for a write: its disk, its
// firmware partition and the pins of the firmware it must be on.
type videoTarget struct {
	v     device.VideoDisk
	node  string
	loc   device.FirmwarePartitionLocation
	pins  *device.VideoFirmwarePins
	bound *device.Binding // the 5.5G, by its USB serial
}

// findVideo finds the iPod with video (disk: its whole-disk node, or ""
// for the only one), checks its SysInfo says the 5.5G when it answers,
// refuses while anything on it is mounted, and finds its firmware
// partition. what names the command, for errors. More than one iPod
// connected, of any kind, refuses it (--disk too: it names the one iPod
// connected, it doesn't pick among several).
func findVideo(ui UI, disk, what string) (*videoTarget, error) {
	if err := onlyOneIPod(false); err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	access := currentVideoAccess()
	if access.UserUnmounts {
		ui.Instruct("Connect the iPod with its firmware running (or reset it and hold Select+Play " +
			"for disk mode), and unmount its disk without ejecting it.")
	} else {
		ui.Instruct("Connect the iPod with its firmware running (or reset it and hold Select+Play " +
			"for disk mode).")
	}
	v, d, err := openVideoDisk(disk)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	bound := &device.Binding{Kind: device.KindVideo, Serial: v.Serial}
	if err := recheck(bound, device.KindVideo, device.ModeDisk); err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	ui.Info(fmt.Sprintf("Found the iPod with video (%.0f GB).", float64(v.DiskBytes)/1e9))
	var pins *device.VideoFirmwarePins
	if info, err := d.SysInfo(); err == nil {
		if err := bound.CheckInfo(info); err != nil {
			return nil, fmt.Errorf("%s: %w", what, err)
		}
		ui.Detected(info)
		if pins, err = device.VideoPinsFor(info.UpdaterFamilyID); err != nil {
			return nil, fmt.Errorf("%s: the iPod reports UpdaterFamilyID %d (%s): %w", what,
				info.UpdaterFamilyID, orUnknown(info.Model), err)
		}
		if info.BluewheelProfile != "" {
			ui.Info("It runs custom firmware.")
		}
	} else {
		// The partition checks identify the firmware on their own (the
		// sector size, Apple's layout, 1.3's flash-ROM updater).
		ui.Info("Its details can't be read; the firmware's own checks decide.")
		pins = videoPinsBySector(v.SectorSize)
	}
	m, err := d.Mounted()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	if len(m) > 0 && access.Unmount != nil {
		// The GUI: the disk service unmounts it (the user's own mount).
		ui.Info("Unmounting the iPod's disk (your music stays on it)…")
		if err := access.Unmount(v.Node); err != nil {
			return nil, fmt.Errorf("%s: %w", what, err)
		}
		if m, err = d.Mounted(); err != nil {
			return nil, fmt.Errorf("%s: %w", what, err)
		}
	}
	if len(m) > 0 {
		return nil, fmt.Errorf("%s: unmount the iPod's disk first, without ejecting it "+
			"(e.g. udisksctl unmount -b <partition>): %v", what, m)
	}
	node, loc, err := d.FirmwarePartition()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	return &videoTarget{v: v, node: node, loc: loc, pins: pins, bound: bound}, nil
}

// videoPinsBySector are the pins of Apple's 1.3 file laid out for an
// iPod whose family is not known, by its disk's sectors: the 5.5G's for
// 2048 bytes, else those of UpdaterFamilyID 13, whose firmware file is
// UpdaterFamilyID 20's byte for byte.
func videoPinsBySector(sectorSize int) *device.VideoFirmwarePins {
	pins := device.Video13Family13
	if sectorSize == device.Video13.SectorSize {
		pins = device.Video13
	}
	return &pins
}

// appleVideoFirmware downloads (into the cache) or reads (ipsw) Apple's
// IPSW for pins and returns its firmware file, every pin checked.
func appleVideoFirmware(ui UI, ipsw string, pins *device.VideoFirmwarePins, step, total int, what string) ([]byte, error) {
	if ipsw == "" {
		dir, err := appCache("ipsw")
		if err != nil {
			return nil, fmt.Errorf("%s: %w", what, err)
		}
		ipsw = filepathJoin(dir, pins.IPSWName)
		ui.Step(step, total, "Get Apple's firmware "+pins.Firmware)
		if err := fetchVideoIPSW(pins, ipsw); err != nil {
			return nil, fmt.Errorf("%s: %w", what, err)
		}
	} else {
		ui.Step(step, total, "Read Apple's firmware "+pins.Firmware)
		if err := verifyVideoIPSW(pins, ipsw); err != nil {
			return nil, fmt.Errorf("%s: %w", what, err)
		}
	}
	apple, err := loadVideoFirmware(pins, ipsw)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	ui.Info("Apple's firmware " + pins.Firmware + " checked.")
	return apple, nil
}

// reportVideoPlan prints a plan's notes and extent; done reports that
// there is nothing to write (or, with dryRun, that nothing will be).
func reportVideoPlan(ui UI, plan *device.VideoRestorePlan, nothing string, dryRun bool) (done bool) {
	for _, n := range plan.Notes {
		ui.Info(n)
	}
	if len(plan.Sectors) == 0 {
		ui.Info(nothing + ": nothing to write.")
		return true
	}
	ui.Info(fmt.Sprintf("%.1f MB of the iPod's firmware to write; everything else, your music "+
		"included, stays as it is.", float64(len(plan.Sectors)*device.VideoSectorStep)/1e6))
	if dryRun {
		ui.Info("Dry run: nothing was written.")
		return true
	}
	return false
}

// writeVideoPlan saves the whole partition (current, as read) to the
// cache's backups, then writes the plan's sectors and reads them back.
// It returns the backup it took, and on a write failure says how to put
// it back.
func writeVideoPlan(ui UI, t *videoTarget, current []byte, plan *device.VideoRestorePlan, what string) (string, error) {
	dir, err := appCache("backup")
	if err != nil {
		return "", fmt.Errorf("%s: %w", what, err)
	}
	name := unsafeName.ReplaceAllString(t.v.Serial, "_")
	if name == "" {
		name = "ipod-video"
	}
	firstBackup := filepathJoin(dir, name+"-first.bin")
	if _, err := os.Stat(firstBackup); errors.Is(err, os.ErrNotExist) {
		if err := os.WriteFile(firstBackup, current, 0o644); err != nil {
			return "", fmt.Errorf("%s: nothing was written: backup: %w", what, err)
		}
	}
	lastBackup := filepathJoin(dir, name+"-last.bin")
	if err := os.WriteFile(lastBackup, current, 0o644); err != nil {
		return "", fmt.Errorf("%s: nothing was written: backup: %w", what, err)
	}
	ui.Info("The iPod's firmware is backed up in " + lastBackup + " (the one from before the " +
		"first change: " + firstBackup + "). Keep a copy somewhere safe.")
	if err := unmountToWrite(ui, t); err != nil {
		if errors.Is(err, ErrAborted) {
			return "", err
		}
		return "", fmt.Errorf("%s: nothing was written: the iPod's disk couldn't be unmounted; close what "+
			"uses it and try again: %w", what, err)
	}
	if err := checkVideoTarget(t); err != nil {
		return "", fmt.Errorf("%s: %w; nothing was written", what, err)
	}
	if err := beginWrite(ui); err != nil {
		return "", err
	}
	ui.Info("Writing the iPod's firmware, then reading it back…")
	err = writeSectors(t.node, plan.Partition, plan.Sectors, device.VideoSectorStep,
		func(f float64) { ui.Progress("Writing", f) })
	endWrite(ui)
	if err != nil {
		return "", fmt.Errorf("%s: %w; to put the partition back as it was: "+
			"sudo dd if=%s of=%s bs=%d conv=fsync", what, err, lastBackup, t.node, device.VideoSectorStep)
	}
	ui.Info("Written and checked.")
	return lastBackup, nil
}

// unmountToWrite unmounts the iPod's music volume right before the write
// where only that needs it (macOS). It tries for videoEjectRetry: something
// that reads the volume in passing (Spotlight) refuses the first try.
func unmountToWrite(ui UI, t *videoTarget) error {
	unmount := currentVideoAccess().UnmountToWrite
	if unmount == nil {
		return nil
	}
	ui.Info("Unmounting the iPod's disk (your music stays on it)…")
	for deadline := time.Now().Add(videoEjectRetry); ; {
		err := unmount(t.v.Node)
		if err == nil || time.Now().After(deadline) {
			return err
		}
		if stop := pause(videoPoll); stop != nil {
			return stop
		}
	}
}

// checkVideoTarget is the last look before writing to t: the 5.5G must
// still be the only iPod connected, and its disk node still the 5.5G's
// (the same serial: a node name is reused by the next disk attached).
func checkVideoTarget(t *videoTarget) error {
	if err := recheck(t.bound, device.KindVideo, device.ModeDisk); err != nil {
		return err
	}
	disks, err := findVideoDisks()
	if err != nil || t.v.Serial == "" {
		return nil // the write itself fails without the disk
	}
	for _, d := range disks {
		if d.Node == t.v.Node && !device.SameSerial(d.Serial, t.v.Serial) {
			return &device.OtherIPodError{Found: device.AttachedIPod{Kind: device.KindVideo,
				Mode: device.ModeDisk, Serial: d.Serial}, Want: *t.bound}
		}
	}
	return nil
}

// restoreVideo puts Apple's firmware 1.3 back into a 5.5G's firmware
// partition. It plans first (device.PlanVideoRestore: every pin, the
// layout, and that only the osos / rsrc range and its two directory
// entries change), writes unless opts.DryRun, keeps a backup of the whole
// partition before writing, and reads every written sector back. First
// run on a 5.5G (000A2700150A0CFA) on 2026-11-07: custom firmware back to
// Apple's 1.3, which started.
func restoreVideo(ui UI, opts RestoreOptions) error {
	if opts.PinsFile != "" {
		return errors.New("restore --fw 1.3: --pins is for the iPod classic; the iPod with video's pins are built in")
	}
	const total = 4
	ui.Step(1, total, "Find the iPod with video")
	t, err := findVideo(ui, opts.Disk, "restore")
	if err != nil {
		return err
	}
	apple, err := appleVideoFirmware(ui, opts.IPSW, t.pins, 2, total, "restore")
	if err != nil {
		return err
	}

	ui.Step(3, total, "Check what to write")
	current, err := readPartition(t.node, t.loc.Size)
	if err != nil {
		return fmt.Errorf("restore: %w", err)
	}
	plan, err := planVideoRestore(current, apple, t.v.SectorSize, t.pins)
	if err != nil {
		return fmt.Errorf("restore: nothing was written: %w", err)
	}
	if reportVideoPlan(ui, plan, "the iPod already has Apple's firmware "+t.pins.Firmware, opts.DryRun) {
		return nil
	}
	ui.Step(4, total, "Back up and write")
	if _, err := writeVideoPlan(ui, t, current, plan, "restore"); err != nil {
		return err
	}
	ejectVideo(ui, t, "Apple's firmware "+t.pins.Firmware)
	return nil
}

// VideoInstallSteps are installVideo's steps, for front ends that list
// them up front.
var VideoInstallSteps = []string{
	"Find the iPod with video",
	"Get Apple's firmware 1.3",
	"Build the custom firmware",
	"Check what to write",
	"Back up and write",
	"Check that it started",
}

// installVideo installs custom firmware on a 5.5G (`install --fw 1.3`;
// `update --fw 1.3` is the same, as there is no bootloader patch to keep
// or skip): the recipe (embedded, or opts.RecipeDir) is applied to the
// osos and rsrc of Apple's pinned 1.3 firmware file and hash-gated by its
// goldens (bundle.ApplyPP), and its osos and rsrc written into the iPod's
// firmware partition (device.PlanVideoInstall: the restore's refusals,
// rsrc moved when the osos needs its place, a backup, a read-back). opts.DryRun stops
// after the plan. Then, for a build with sysinfo, it waits for the iPod to
// restart and checks it runs exactly that build (verifyVideo).
func installVideo(ui UI, opts Options) error {
	startFlow(ui)
	defer endFlow(ui)
	written := false
	err := installVideoSteps(ui, opts, &written)
	if errors.Is(err, ErrAborted) {
		if written {
			return stopped(stoppedVideoWritten)
		}
		return stopped(stoppedNothing)
	}
	return err
}

// stoppedVideoWritten: a stop while waiting for the 5.5G to restart.
const stoppedVideoWritten = "the custom firmware is written to the iPod's firmware partition; " +
	"wheelhouse stopped before checking that the iPod started it (`sudo wheelhouse identify` " +
	"tells which firmware it runs)"

func installVideoSteps(ui UI, opts Options, written *bool) error {
	const what = "install --fw 1.3"
	// Everything that needs no iPod first: the recipe.
	src := newRecipeSource(opts.RecipeDir, device.VideoFirmware, opts.Profile)
	lr, err := src.load()
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	if !lr.IsPP() {
		return fmt.Errorf("%s: recipe %s is not an iPod with video recipe", what, src)
	}
	total := len(VideoInstallSteps)
	ui.Step(1, total, VideoInstallSteps[0])
	t, err := findVideo(ui, opts.Disk, what)
	if err != nil {
		return err
	}
	apple, err := appleVideoFirmware(ui, opts.IPSW, t.pins, 2, total, what)
	if err != nil {
		return err
	}

	ui.Step(3, total, VideoInstallSteps[2])
	custom, err := buildVideoFirmware(lr, apple, t.pins)
	if err != nil {
		return fmt.Errorf("%s: nothing was written: %w", what, err)
	}
	ui.Info("Custom firmware built and checked.")

	ui.Step(4, total, VideoInstallSteps[3])
	current, err := readPartition(t.node, t.loc.Size)
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	store, err := videoStore(ui, lr, current, t.v.SectorSize)
	if err != nil {
		return fmt.Errorf("%s: nothing was written: %w", what, err)
	}
	plan, err := planVideoInstall(current, apple, custom.Osos, custom.Rsrc, store, t.v.SectorSize, t.pins)
	if err != nil {
		return fmt.Errorf("%s: nothing was written: %w", what, err)
	}
	if reportVideoPlan(ui, plan, "the iPod already has this build", opts.DryRun) {
		return nil
	}
	ui.Step(5, total, VideoInstallSteps[4])
	if _, err := writeVideoPlan(ui, t, current, plan, what); err != nil {
		return err
	}
	*written = true
	ui.Info("If the custom firmware doesn't start: reset the iPod (Menu+Select), hold " +
		"Select+Play for disk mode, and run `sudo wheelhouse restore --fw 1.3`.")

	ui.Step(6, total, VideoInstallSteps[5])
	if err := verifyVideo(ui, t, lr); err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	return nil
}

// videoStore is the plugins' store's record a base's install writes (nil
// for another build): the plugins switched off on the iPod stay so
// (LoadedRecipe.KeepOff), those the store at the firmware partition
// (current) has off and that have a file on the iPod (its rsrc's
// plugins/). The watchdog's flags start clean.
func videoStore(ui UI, lr *bundle.LoadedRecipe, current []byte, sectorSize int) ([]byte, error) {
	if lr.Plugins == nil {
		return nil, nil
	}
	if int(lr.Plugins.StoreOffset) != device.VideoStoreOffset {
		return nil, fmt.Errorf("the recipe's plugins' store is at %#x, not %#x", lr.Plugins.StoreOffset,
			device.VideoStoreOffset)
	}
	var off uint64
	if disabled, ok := bundle.ParseStore(device.VideoStoreRecord(current)); ok && disabled != 0 {
		off = videoPluginsOn(current, sectorSize, lr.Plugins) & uint64(disabled)
	}
	kept, err := lr.KeepOff(off)
	if err != nil {
		return nil, err
	}
	if len(kept) > 0 {
		ui.Info("Switched off on the iPod, and kept so: " + strings.Join(kept, ", ") + ".")
	}
	return bundle.PackStore(uint32(lr.Off)), nil
}

// videoPluginsOn is the bits of the plugins with a file on the iPod: in
// plugins/ of the rsrc volume of its firmware partition (current); 0 when
// it can't be read.
func videoPluginsOn(current []byte, sectorSize int, p *bundle.Plugins) uint64 {
	part, err := device.ParseVideoPartition(current)
	if err != nil {
		return 0
	}
	rsrc, err := part.ImageBytes("rsrc", sectorSize)
	if err != nil {
		return 0
	}
	var on uint64
	for _, f := range p.Files {
		if _, err := bundle.ReadRsrcPathInSpan(rsrc, p.Directory+"/"+f.Name+p.Suffix, 0, len(rsrc)); err == nil {
			on |= 1 << f.Bit
		}
	}
	return on
}

// identifyVideo prints what can be read of an iPod with video without
// writing anything: its disk (the one of USB serial serial; "" for the
// only one), SysInfoExtended if it answers, and whether its firmware
// partition holds Apple's 1.3.
func identifyVideo(out io.Writer, info *device.DeviceInfo, serial string) error {
	v, disk, err := openVideoDisk("")
	if serial != "" {
		v, disk, err = videoDiskBySerial(serial)
	}
	if err != nil {
		if info == nil {
			return err
		}
		fmt.Fprintf(out, "    disk:       %v\n", err)
	} else {
		fmt.Fprintf(out, "    disk:       %s, %d-byte sectors, %.0f GB, serial %s\n", v.Node,
			v.SectorSize, float64(v.DiskBytes)/1e9, orUnknown(v.Serial))
		if info == nil {
			if i, err := disk.SysInfo(); err == nil {
				info = &i
			}
		}
		if info == nil {
			fmt.Fprintln(out, "    model:      iPod with video (5G/5.5G); its SysInfoExtended can't be read")
		} else {
			fmt.Fprintf(out, "    model:      %s (UpdaterFamilyID %d)\n", orUnknown(info.Model), info.UpdaterFamilyID)
			fmt.Fprintf(out, "    firmware:   %s running; serial %s\n", orUnknown(info.VisibleBuildID),
				orUnknown(info.SerialNumber))
			printVideoBuild(out, *info)
		}
		if node, loc, err := disk.FirmwarePartition(); err != nil {
			fmt.Fprintf(out, "    partition:  can't be read (%v; try sudo)\n", err)
		} else {
			pins := videoPinsBySector(v.SectorSize)
			if info != nil {
				if p, err := device.VideoPinsFor(info.UpdaterFamilyID); err == nil {
					pins = p
				}
			}
			n := loc.Size
			if n > pins.FirmwareBytes {
				n = pins.FirmwareBytes
			}
			fmt.Fprintf(out, "    partition:  %s (%s, %d MiB): %s\n", node, loc.Scheme, loc.Size>>20,
				videoOsosState(node, n, v.SectorSize, pins))
		}
	}
	model := ""
	if info != nil {
		model = info.Model
	}
	fmt.Fprintf(out, "    install:    %v\n", device.VideoUnsupported(model))
	return nil
}

// videoDiskBySerial is the iPod with video disk of USB serial serial.
func videoDiskBySerial(serial string) (device.VideoDisk, videoDisk, error) {
	disks, err := findVideoDisks()
	if err != nil {
		return device.VideoDisk{}, nil, err
	}
	for _, d := range disks {
		if device.SameSerial(d.Serial, serial) {
			return d, d, nil
		}
	}
	return device.VideoDisk{}, nil, fmt.Errorf("no disk of the iPod with video %s is attached", serial)
}

// printVideoBuild reports the custom build a 5.5G runs, when it names
// itself (bluewheel's sysinfo on 1.3), and whether this wheelhouse has
// another.
func printVideoBuild(out io.Writer, info device.DeviceInfo) {
	bs := CheckBuild(info, device.VideoFirmware)
	if bs.Profile == "" {
		return
	}
	fmt.Fprintf(out, "    custom fw:  %s (%s)\n", bs.Profile, describeBluewheel(info))
	update := "`sudo wheelhouse update --fw " + device.VideoFirmware + " --dry-run`"
	switch bs.Update {
	case "current":
		fmt.Fprintln(out, "    update:     none: this is the build wheelhouse installs")
	case "available":
		fmt.Fprintf(out, "    update:     available (bluewheel %s): %s\n", bs.Available, update)
	case "ipod-newer":
		fmt.Fprintf(out, "    update:     the iPod's build is newer than this wheelhouse's (%s)\n", bs.Available)
	case "different":
		fmt.Fprintf(out, "    update:     this wheelhouse has another build (bluewheel %s): %s\n",
			orUnknown(bs.Available), update)
	}
}

// videoOsosState says whether the partition's osos is Apple's 1.3.
func videoOsosState(node string, n int64, sectorSize int, pins *device.VideoFirmwarePins) string {
	head, err := readPartition(node, n)
	if err != nil {
		return fmt.Sprintf("can't be read (%v; try sudo)", err)
	}
	p, err := device.ParseVideoPartition(head)
	if err != nil {
		return err.Error()
	}
	osos, err := p.ImageBytes("osos", sectorSize)
	if err != nil {
		return err.Error()
	}
	if err := device.VerifyBytes("osos", osos, pins.Osos.Bytes, pins.Osos.SHA256); err == nil {
		return "Apple's firmware 1.3 (stock osos)"
	}
	return "custom or other firmware (the osos is not Apple's 1.3)"
}
