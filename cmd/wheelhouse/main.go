// SPDX-License-Identifier: GPL-3.0-or-later
//
// wheelhouse: one-click custom firmware for the iPod Classic.
//
// The guided flow lives in internal/flow, which drives internal/device
// (DFU, decrypt, USB mass-storage flashing) and internal/bundle (the
// recipe applier).
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/bundle"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/flow"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/platform"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/update"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/version"
)

const usageTemplate = `wheelhouse — one-click custom firmware for the iPod Classic

Usage:
  wheelhouse <command> [options]

Commands:
  install    Run the full guided install flow (headless).
  restore    Flash the user's stock Apple firmware back: over disk mode, or,
             for an iPod that only reaches DFU mode, from DFU through Apple's
             recovery mode, as iTunes does. The music stays either way,
             unless the firmware partition is too small for the firmware (a
             new or wiped disk): then it has to be re-created, which erases
             the music partition. wheelhouse asks first, and formats it
             afterwards (--erase-data, --format below).
             Safety net before/after an install attempt.
  update     Flash custom firmware on an iPod that already has the patched
             bootloader (an earlier install): no bootloader patch, and no
             DFU unless the firmware isn't decrypted on this computer yet.
  partition  Check the music partition against the disk the iPod's firmware
             shows (disk mode; iPod classic), as install, update and restore
             do after the restart. Offers to fix a table that runs past the
             disk's end (nothing lost), or to format it to fit, which erases
             it; when it matches, to erase and format it anyway. Asks first
             every time (--erase-data, --format below).
  flash-osos Development: update with the decrypted firmware from the cache
             only (never DFU), the bootloader patch taken as given.
  identify   Read the connected iPod's model and firmware (disk mode;
             read-only), and the profiles that fit it.
  sync-clock Set the iPod's clock to this computer's local time (disk mode;
             iPod classic), and print what it read before and after. Install
             and update do the same once the new firmware runs.
  remote     The iPod's screen and buttons over USB (the Screen sharing
             plugin, Settings > USB Mode on Screen Sharing): info, shot out.png,
             key <button>..., wheel <steps>... ("wheelhouse remote help").
  web        WheelHouse in a browser, on this computer or another on your
             network: it prints the address to open ("wheelhouse web --help").
  profiles   List the features this build can install, and how to combine them.
  features   --json: the feature manifest and embedded recipes, for front ends.
  setup-usb  Optional, Linux: always let your user reach the iPod, so
             wheelhouse stops asking for the administrator password
             (installs a udev rule). --remove takes it out again.
  uninstall  Remove everything wheelhouse put on this computer: its cache
             (downloaded and decrypted firmware), the udev rule if you
             installed it, and this program (keep it: --keep-program).
             In a Flatpak or snap: prints the commands that remove it.
  doctor     Check the host: USB access, embedded payloads and recipes.
  version    Print version information.
  check-update
             Ask GitHub whether a newer wheelhouse is out, and where to get
             it. Says nothing it can't tell (offline, or no public releases).
  gui        Open the graphical installer (the default with no command, in
             builds with a GUI).
  help       Show this message.

install options:
  --profile <name> what to install (default: @default-profile@; see 'wheelhouse profiles')
  --recipe <dir>   development override: a bluewheel --emit-recipe dir
                   instead of the embedded recipe
  --fw <version>   iPod firmware (default: read off the iPod if it is
                   connected normally first, else $WHEELHOUSE_FW or 2.0.4;
                   checked against the model before the OSOS flash)
  --yes            don't ask for confirmation (required without a TTY)

@video-install@restore options:
  --fw <version>   iPod firmware to restore (default: detected)
  --ipsw <path>    local IPSW path; omitted = download into the cache
  --pins <path>    development override for the pinned hashes (a bluewheel
                   firmware.json); default: the pins built into wheelhouse
  --dfu            restore from DFU mode even if the iPod is in disk mode
                   (it asks you to hold Menu+Select). Without it an iPod in
                   DFU mode (a blank screen) is restored from DFU anyway:
                   Apple's recovery loader (WTF) and recovery firmware,
                   downloaded from Apple and checked against pinned hashes,
                   run from the iPod's memory, then the stock firmware is
                   flashed as from disk mode and the iPod rewrites its boot
                   flash on the next start. Nothing is formatted, unless
                   the firmware doesn't fit the firmware partition (below).
                   iPod classic only (1.1.2, 2.0.1, 2.0.4, 2.0.5);
                   On Windows, DFU and the recovery mode go through
                   Apple's driver (installed with iTunes), else WinUSB.
  --yes            don't ask for confirmation (required without a TTY)

@video-restore@update options:
  --profile <name> features to install (default: @default-profile@; see 'wheelhouse profiles')
  --fw <version>   iPod firmware (default: detected)
  --freebooted     the iPod has the patched bootloader, though wheelhouse didn't
                   install it on this computer (bluewheel, another computer).
                   wheelhouse remembers the iPods it patched; a restore puts
                   Apple's bootloader back, after which 'install' is needed.
  --recipe <dir>   development override: a bluewheel --emit-recipe dir
  --yes            don't ask for confirmation (required without a TTY)

flash-osos options:
  --profile <name> embedded recipe to flash (default: the default preset)
  --recipe <dir>   development override: a bluewheel --emit-recipe dir
  --fw <version>   iPod firmware (default: detected)
  --yes            don't ask for confirmation (required without a TTY)
  Needs the decrypted osos in the cache from an earlier 'install' run.

install, update, restore and flash-osos, when the firmware doesn't fit the
iPod's firmware partition (a new or wiped disk gets a 64 MiB one; Apple's
2.0.4 is 89 MiB):
  The partition has to be re-created, which erases the music partition. If
  the disk has a partition table or a filesystem, wheelhouse stops and asks
  (type "yes"; --yes doesn't answer this), with nothing written yet. After
  the flash and the restart it formats the music partition, empty, ready to
  be set up and synced: FAT32 with 32 KiB clusters, or HFS+ (an Apple
  partition map, 16 KiB allocation blocks, not journaled).
  The same check finds a disk with no partition table and no filesystem (a
  new card), whether or not the firmware fits: wheelhouse asks whether to
  format it; a no flashes and leaves the disk as it is.
  --erase-data     allow the erase without asking (required without a TTY)
  --format <fs>    fat32 or hfsplus; also the yes to formatting a disk
                   with no filesystem. Linux offers both (default fat32);
                   macOS formats HFS+ (iTunes, Music and Finder refuse a
                   FAT32 iPod there), Windows FAT32.

Without USB access (Linux, no udev rule) wheelhouse runs as your user and
the GUI asks for the administrator password once per session, through
pkexec; nothing on the system changes. On the command line, run it with
sudo instead.

Recipes are embedded at build time (make recipes-fetch / recipes-local);
'wheelhouse doctor' lists the ones in this binary.
Every command that writes to the iPod asks you to type "yes" first, and
only one wheelhouse (GUI or command, any installation) may use the iPod at
a time.
'install' asks you to put the iPod into DFU (hold Menu+Select) when it is
ready for it; connected normally first, the iPod tells it its model, else
--fw does.
For 'update', 'flash-osos' and 'identify' the iPod must be in disk mode
(05ac:1261); they read its model first and refuse a --fw it can't run.
'restore' takes it in disk mode or in DFU (05ac:1223); in DFU the model is
read from Apple's recovery loader (05ac:1241 2007, 05ac:1245 2008,
05ac:1247 and 05ac:1250 late 2009).
@one-ipod@
@video-tail@`

// usage is usageTemplate with the iPod with video's parts where the build
// has it (device.VideoSupport).
var usage = strings.NewReplacer(map[bool][]string{
	false: {"@video-install@", "", "@video-restore@", "",
		"@one-ipod@", `One iPod at a time: while more than one iPod is connected (in disk mode or
DFU), every command that writes refuses, naming them; 'identify' reports
each. A run is bound to the iPod it starts with (its serial, the FireWire
GUID; in DFU, which has none, its USB port: plug it back into the same
port), checked again at every reconnect and before each write.`,
		"@video-tail@", ""},
	true: {"@video-install@", videoInstallUsage, "@video-restore@", videoRestoreUsage,
		"@one-ipod@", videoOneIPodUsage, "@video-tail@", videoTailUsage},
}[device.VideoSupport]...).Replace(strings.ReplaceAll(usageTemplate, "@default-profile@", defaultProfileHelp))

// defaultProfileHelp is the --profile flags' default, as the usage says it.
var defaultProfileHelp = map[bool]string{false: "the default preset",
	true: "the default preset, full on 1.3"}[device.VideoSupport]

const videoInstallUsage = `install on an iPod with video 5.5G (Linux, as root):
  --fw 1.3         custom firmware into its firmware partition: the recipe
                   (--profile, see 'wheelhouse profiles --fw 1.3') applied to
                   Apple's 1.3 osos and rsrc from the IPSW and checked against
                   its tested hashes, then written as 'restore --fw 1.3'
                   writes Apple's (the osos and rsrc images only, unmounted,
                   a backup of the whole partition, every sector read back)
  --disk <node>    the iPod's whole disk (default: the only one attached;
                   it must be the only iPod connected either way)
  --ipsw <path>    Apple's iPod_25.1.3.ipsw (default: download into the cache)
  --dry-run        build, check and show what would be written; write nothing
  'update --fw 1.3' is the same: the 5.5G has no bootloader patch.

`

const videoRestoreUsage = `restore on an iPod with video 5.5G (Linux, as root):
  --fw 1.3         restore Apple's firmware 1.3 into its firmware partition:
                   the osos and rsrc images only, written over the disk with
                   usb-storage bound (unmount, don't eject); every byte is
                   checked against pins first, a backup of the whole
                   partition is kept and every sector is read back
  --disk <node>    the iPod's whole disk (default: the only one attached;
                   it must be the only iPod connected either way)
  --dry-run        check everything and show what would be written

`

const videoOneIPodUsage = `One iPod at a time: while more than one iPod is connected (an iPod classic in
disk mode or DFU, an iPod with video), every command that writes refuses,
naming them, '--fw 1.3 --dry-run' included; 'identify' reports each. A run
is bound to the iPod it starts with (its serial, the FireWire GUID; in DFU,
which has none, its USB port: plug it back into the same port), checked
again at every reconnect and before each write.`

const videoTailUsage = `An iPod with video (05ac:1209) is recognised and refused by the iPod classic's
install, update and flash-osos; 'identify' reports it. On a 5.5G,
'install --fw 1.3' installs custom firmware and 'restore --fw 1.3' puts
Apple's back (command line, Linux, as root; the GUIs don't offer it yet).
`

func main() {
	if len(os.Args) < 2 || os.Args[1] == "gui" {
		os.Exit(runGUI())
	}
	switch os.Args[1] {
	case "install":
		fs := flag.NewFlagSet("install", flag.ExitOnError)
		recipe := fs.String("recipe", "", "development override: bluewheel --emit-recipe dir")
		profile := fs.String("profile", "", "what to install (default: "+defaultProfileHelp+"; see 'wheelhouse profiles')")
		fw := fs.String("fw", "", "iPod firmware version (default: detected, else $WHEELHOUSE_FW or 2.0.4)")
		yes := fs.Bool("yes", false, "don't ask for confirmation")
		jsonOut := fs.Bool("json", false, "report as JSON events on stdout (for front ends)")
		erase := eraseFlags(fs)
		v := videoFlags(fs)
		if err := fs.Parse(os.Args[2:]); err != nil {
			os.Exit(2)
		}
		erase.check("install")
		v.check("install", *fw)
		elevate(*jsonOut)
		mustBeOnlyInstance()
		v.confirm(*yes, "install", *fw)
		runFlow("install", *jsonOut, func(ui flow.UI) error {
			return flow.Run(ui, flow.Options{RecipeDir: *recipe, Firmware: *fw, Profile: *profile,
				Disk: *v.disk, IPSW: *v.ipsw, DryRun: *v.dryRun, Erase: erase.get()})
		})
	case "restore":
		fs := flag.NewFlagSet("restore", flag.ExitOnError)
		fw := fs.String("fw", "", "iPod firmware version to restore (default: detected)")
		ipsw := fs.String("ipsw", "", "local IPSW path (default: download into cache)")
		pins := fs.String("pins", "", "development override: a bluewheel firmware.json (default: built-in pins)")
		fromDFU := fs.Bool("dfu", false, "restore through DFU mode, as iTunes does, also for an iPod in disk mode")
		disk, dryRun := new(string), new(bool)
		if device.VideoSupport {
			disk = fs.String("disk", "", "--fw 1.3: the iPod's whole-disk node, e.g. /dev/sdb (default: the only one)")
			dryRun = fs.Bool("dry-run", false, "--fw 1.3: check everything and show what would be written; write nothing")
		}
		yes := fs.Bool("yes", false, "don't ask for confirmation")
		jsonOut := fs.Bool("json", false, "report as JSON events on stdout (for front ends)")
		erase := eraseFlags(fs)
		if err := fs.Parse(os.Args[2:]); err != nil {
			os.Exit(2)
		}
		erase.check("restore")
		if (*disk != "" || *dryRun) && *fw != device.VideoFirmware {
			// Before any prompt or USB: these never apply to a Classic.
			fmt.Fprintf(os.Stderr, "restore: --disk and --dry-run are for --fw %s (the 5.5G)\n",
				device.VideoFirmware)
			os.Exit(2)
		}
		if *fromDFU && *fw == device.VideoFirmware {
			fmt.Fprintf(os.Stderr, "restore: the 5.5G has no DFU mode (--dfu is for the iPod classic)\n")
			os.Exit(2)
		}
		elevate(*jsonOut)
		mustBeOnlyInstance()
		// A 5.5G dry run writes nothing, so there is nothing to confirm.
		if !*dryRun {
			what := "restore"
			switch {
			case *fw == device.VideoFirmware:
				what = "restore --fw 1.3 (Apple's 1.3 into the 5.5G's firmware partition)"
			case *fromDFU || flow.RestoresFromDFU():
				what = "restore from DFU mode (Apple's recovery loader, then Apple's firmware; " +
					"the music on the iPod stays, unless the firmware doesn't fit its firmware " +
					"partition: then you are asked)"
			}
			mustConfirm(*yes, what)
		}
		runFlow("restore", *jsonOut, func(ui flow.UI) error {
			return flow.Restore(ui, flow.RestoreOptions{Firmware: *fw, IPSW: *ipsw, PinsFile: *pins,
				FromDFU: *fromDFU, Disk: *disk, DryRun: *dryRun, Erase: erase.get()})
		})
	case "partition":
		fs := flag.NewFlagSet("partition", flag.ExitOnError)
		jsonOut := fs.Bool("json", false, "report as JSON events on stdout (for front ends)")
		erase := eraseFlags(fs)
		if err := fs.Parse(os.Args[2:]); err != nil {
			os.Exit(2)
		}
		erase.check("partition")
		elevate(*jsonOut)
		mustBeOnlyInstance()
		// Nothing to confirm up front: every write it offers is asked for.
		runFlow("partition", *jsonOut, func(ui flow.UI) error {
			return flow.CheckPartition(ui, flow.PartitionOptions{Erase: erase.get()})
		})
	case "update":
		fs := flag.NewFlagSet("update", flag.ExitOnError)
		recipe := fs.String("recipe", "", "development override: bluewheel --emit-recipe dir")
		profile := fs.String("profile", "", "features to install (default: "+defaultProfileHelp+"; see 'wheelhouse profiles')")
		fw := fs.String("fw", "", "iPod firmware version (default: detected)")
		freebooted := fs.Bool("freebooted", false, "the iPod has the patched bootloader from elsewhere")
		yes := fs.Bool("yes", false, "don't ask for confirmation")
		jsonOut := fs.Bool("json", false, "report as JSON events on stdout (for front ends)")
		erase := eraseFlags(fs)
		v := videoFlags(fs)
		if err := fs.Parse(os.Args[2:]); err != nil {
			os.Exit(2)
		}
		erase.check("update")
		v.check("update", *fw)
		elevate(*jsonOut)
		mustBeOnlyInstance()
		v.confirm(*yes, "update", *fw)
		runFlow("update", *jsonOut, func(ui flow.UI) error {
			return flow.Update(ui, flow.UpdateOptions{RecipeDir: *recipe, Firmware: *fw,
				Profile: *profile, Freebooted: *freebooted, Disk: *v.disk, IPSW: *v.ipsw,
				DryRun: *v.dryRun, Erase: erase.get()})
		})
	case "flash-osos":
		fs := flag.NewFlagSet("flash-osos", flag.ExitOnError)
		recipe := fs.String("recipe", "", "development override: bluewheel --emit-recipe dir")
		profile := fs.String("profile", "", "what to install (default: "+defaultProfileHelp+"; see 'wheelhouse profiles')")
		fw := fs.String("fw", "", "iPod firmware version (default: detected)")
		yes := fs.Bool("yes", false, "don't ask for confirmation")
		jsonOut := fs.Bool("json", false, "report as JSON events on stdout (for front ends)")
		erase := eraseFlags(fs)
		if err := fs.Parse(os.Args[2:]); err != nil {
			os.Exit(2)
		}
		erase.check("flash-osos")
		elevate(*jsonOut)
		mustBeOnlyInstance()
		mustConfirm(*yes, "flash-osos")
		runFlow("flash-osos", *jsonOut, func(ui flow.UI) error {
			return flow.FlashOSOS(ui, flow.FlashOSOSOptions{RecipeDir: *recipe, Firmware: *fw,
				Profile: *profile, Erase: erase.get()})
		})
	case "profiles":
		fs := flag.NewFlagSet("profiles", flag.ExitOnError)
		fw := fs.String("fw", "", "only this firmware")
		jsonOut := fs.Bool("json", false, "print as a JSON array")
		if err := fs.Parse(os.Args[2:]); err != nil {
			os.Exit(2)
		}
		if *jsonOut {
			printJSON(flow.ProfilesJSON(*fw))
			return
		}
		if err := flow.Profiles(os.Stdout, *fw); err != nil {
			fmt.Fprintln(os.Stderr, "profiles:", err)
			os.Exit(1)
		}
	case "features":
		printJSON(flow.Features())
	case "identify":
		fs := flag.NewFlagSet("identify", flag.ExitOnError)
		raw := fs.Bool("raw", false, "also print the iPod's whole SysInfoExtended plist")
		jsonOut := fs.Bool("json", false, "print the iPod as a JSON object; never takes over USB")
		if err := fs.Parse(os.Args[2:]); err != nil {
			os.Exit(2)
		}
		if *jsonOut {
			// One iPod: its details; several: each one's, and the refusal.
			v, err := flow.IdentifyJSON()
			printJSON(v)
			if err != nil {
				os.Exit(1)
			}
			return
		}
		elevate(false)
		mustBeOnlyInstance() // it may take over the iPod's USB connection
		if err := flow.Identify(os.Stdout, *raw); err != nil {
			fmt.Fprintln(os.Stderr, "identify:", err)
			os.Exit(1)
		}
	case "sync-clock":
		fs := flag.NewFlagSet("sync-clock", flag.ExitOnError)
		if err := fs.Parse(os.Args[2:]); err != nil {
			os.Exit(2)
		}
		elevate(false)
		mustBeOnlyInstance() // it takes over the iPod's USB connection
		if err := flow.SyncClockCLI(os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "sync-clock:", err)
			os.Exit(1)
		}
	case "remote":
		if err := runRemote(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "remote:", err)
			os.Exit(1)
		}
	case "web", "--serve":
		if err := runWeb(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "web:", err)
			os.Exit(1)
		}
	case "status":
		// For front ends: is an iPod connected, in which mode, and can
		// this user reach it (a quick check, nothing is claimed). ipods
		// lists every iPod connected; ipods_error is the refusal while
		// there is more than one ("" otherwise).
		printJSON(statusJSON())
	case "setup-usb":
		fs := flag.NewFlagSet("setup-usb", flag.ExitOnError)
		remove := fs.Bool("remove", false, "remove the udev rule instead")
		if err := fs.Parse(os.Args[2:]); err != nil {
			os.Exit(2)
		}
		if *remove {
			if err := platform.RemoveUSBRuleWithPrompt(); err != nil {
				fmt.Fprintln(os.Stderr, "setup-usb --remove:", err)
				os.Exit(1)
			}
			fmt.Println("setup-usb: the udev rule is removed.")
			return
		}
		if err := platform.InstallUSBRuleWithPrompt(); err != nil {
			fmt.Fprintln(os.Stderr, "setup-usb:", err)
			os.Exit(1)
		}
		fmt.Println("setup-usb: done; reconnect the iPod if it is plugged in.")
	case "uninstall":
		fs := flag.NewFlagSet("uninstall", flag.ExitOnError)
		yes := fs.Bool("yes", false, "don't ask for confirmation")
		keep := fs.Bool("keep-program", false, "remove wheelhouse's files but keep this program")
		if err := fs.Parse(os.Args[2:]); err != nil {
			os.Exit(2)
		}
		if err := uninstall(os.Stdin, os.Stdout, stdinIsTerminal(), *yes, *keep); err != nil {
			fmt.Fprintln(os.Stderr, "uninstall:", err)
			os.Exit(1)
		}
	case "helper":
		// Started by the GUI through pkexec (internal/helper); not for
		// people.
		fs := flag.NewFlagSet("helper", flag.ExitOnError)
		cacheDir := fs.String("cache-dir", "", "the invoking user's cache dir")
		if err := fs.Parse(os.Args[2:]); err != nil {
			os.Exit(2)
		}
		if err := runHelper(*cacheDir); err != nil {
			fmt.Fprintln(os.Stderr, "helper:", err)
			os.Exit(1)
		}
	case "serve":
		// The snap's root service (internal/helper); not for people.
		fs := flag.NewFlagSet("serve", flag.ExitOnError)
		socket := fs.String("socket", "", "listen here when not socket-activated (development)")
		if err := fs.Parse(os.Args[2:]); err != nil {
			os.Exit(2)
		}
		if err := runService(*socket); err != nil {
			fmt.Fprintln(os.Stderr, "serve:", err)
			os.Exit(1)
		}
	case "doctor":
		if err := flow.Doctor(os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "doctor:", err)
			os.Exit(1)
		}
		if r, ok := update.Check(context.Background(), version.String()); ok {
			fmt.Printf("Update: wheelhouse %s is available: %s\n", r.Version, r.URL)
		}
	case "check-update":
		// For people, and (--json) for the macOS app: {} when there is
		// nothing newer, or nothing could be learned.
		r, ok := update.Check(context.Background(), version.String())
		if len(os.Args) > 2 && os.Args[2] == "--json" {
			if !ok {
				printJSON(map[string]any{})
				return
			}
			printJSON(r)
			return
		}
		if ok {
			fmt.Printf("wheelhouse %s is available: %s\n", r.Version, r.URL)
		} else {
			fmt.Printf("wheelhouse %s: no newer release found\n", version.String())
		}
	case "version":
		// For people, and (--json) for the GUIs' About.
		recipes, n := bundle.RecipesVersion()
		if len(os.Args) > 2 && os.Args[2] == "--json" {
			printJSON(map[string]any{"version": version.String(), "recipes_version": recipes, "recipes": n,
				"recipes_summary": bundle.RecipesSummary()})
			return
		}
		fmt.Println("wheelhouse", version.String())
		if n > 0 {
			fmt.Printf("recipes: %d, built with bluewheel %s\n", n, recipes)
			for _, line := range bundle.RecipesSummary() {
				fmt.Printf("  %s\n", line)
			}
		} else {
			fmt.Println("recipes: none embedded")
		}
		switch err := device.CheckInstallDFU(); {
		case err == nil:
			fmt.Printf("installer: install.dfu %s\n", device.InstallDFUPin[:12])
		case errors.Is(err, device.ErrNoInstaller):
			fmt.Println("installer: none embedded")
		default:
			fmt.Println("installer: not the pinned build")
		}
	case "help", "-h", "--help":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", os.Args[1], usage)
		os.Exit(2)
	}
}

// statusJSON is `wheelhouse status`.
func statusJSON() map[string]any {
	diskMode, dfu := device.Present()
	access := platform.CheckUSBAccess()
	ipods, several := flow.Attached()
	usbMode := ""
	if !diskMode && !dfu {
		usbMode = device.USBDeviceMode() // a plugin's USB device: Screen Sharing, the USB DAC
	}
	status := map[string]any{"disk_mode": diskMode, "dfu": dfu, "usb_mode": usbMode,
		"ipods": ipods, "ipods_error": several,
		"usb_access": access.OK, "usb_access_note": access.Reason,
		"sandbox": platform.Sandbox()}
	if device.VideoSupport {
		video := false
		for _, p := range ipods {
			video = video || p.Kind == device.KindVideo
		}
		// An iPod with video (5G/5.5G) is connected.
		status["ipod_video"] = video
	}
	return status
}

// videoOpts are install's and update's options for the 5.5G (--fw 1.3).
type videoOpts struct {
	disk, ipsw *string
	dryRun     *bool
}

func videoFlags(fs *flag.FlagSet) videoOpts {
	if !device.VideoSupport {
		return videoOpts{disk: new(string), ipsw: new(string), dryRun: new(bool)}
	}
	return videoOpts{
		disk:   fs.String("disk", "", "--fw 1.3: the iPod's whole-disk node, e.g. /dev/sdb (default: the only one)"),
		ipsw:   fs.String("ipsw", "", "--fw 1.3: Apple's iPod_25.1.3.ipsw (default: download into the cache)"),
		dryRun: fs.Bool("dry-run", false, "--fw 1.3: build, check and show what would be written; write nothing"),
	}
}

// check exits with status 2, before any prompt or USB, when the 5.5G's
// options are given for another firmware.
func (v videoOpts) check(cmd, fw string) {
	if (*v.disk != "" || *v.ipsw != "" || *v.dryRun) && fw != device.VideoFirmware {
		fmt.Fprintf(os.Stderr, "%s: --disk, --ipsw and --dry-run are for --fw %s (the 5.5G)\n",
			cmd, device.VideoFirmware)
		os.Exit(2)
	}
}

// confirm asks before a write; a 5.5G dry run writes nothing, so there is
// nothing to confirm.
func (v videoOpts) confirm(yes bool, cmd, fw string) {
	if *v.dryRun {
		return
	}
	if fw == device.VideoFirmware {
		cmd += " --fw 1.3 (custom firmware into the 5.5G's firmware partition)"
	}
	mustConfirm(yes, cmd)
}

// mustBeOnlyInstance exits with status 1 if another wheelhouse (the GUI,
// another command, a copy in a Flatpak) is using the iPod.
func mustBeOnlyInstance() {
	if err := platform.HoldInstanceLock(); err != nil {
		fmt.Fprintln(os.Stderr, "wheelhouse:", err)
		os.Exit(1)
	}
}

// eraseOpts are the flags about the music partition, for every command that
// flashes an iPod classic: see flow.Erase.
type eraseOpts struct {
	allowed *bool
	format  *string
}

func eraseFlags(fs *flag.FlagSet) eraseOpts {
	return eraseOpts{
		allowed: fs.Bool("erase-data", false, "erase the music partition without asking, if the firmware doesn't fit the firmware partition"),
		format:  fs.String("format", "", "the filesystem for an erased music partition: fat32 or hfsplus"),
	}
}

func (e eraseOpts) get() flow.Erase { return flow.Erase{Allowed: *e.allowed, Format: *e.format} }

// check exits with status 2 on a --format this system doesn't offer.
func (e eraseOpts) check(cmd string) {
	if err := flow.CheckErase(e.get()); err != nil {
		fmt.Fprintf(os.Stderr, "%s: --format: %v\n", cmd, err)
		os.Exit(2)
	}
}

// mustConfirm exits with status 1 unless the user approves a command
// that writes to the iPod (see confirmFlash).
func mustConfirm(yes bool, what string) {
	if err := confirmFlash(os.Stdin, os.Stderr, stdinIsTerminal(), yes, what); err != nil {
		fmt.Fprintln(os.Stderr, "wheelhouse:", err)
		os.Exit(1)
	}
}

// runFlow runs a flashing flow with the text UI, or with JSON events
// (--json) closed by a done/error event, and exits 1 on failure.
func runFlow(name string, jsonOut bool, run func(flow.UI) error) {
	if jsonOut {
		keepRunningWithoutReader()
		ui := flow.NewJSONUI(os.Stdout)
		listenForStop(ui, ui.Info)
		err := run(ui)
		// Run as root with sudo: what the flow downloaded goes back to the user.
		platform.GiveCacheToInvoker()
		ui.Finish(err)
		if err != nil {
			os.Exit(1)
		}
		return
	}
	ui := flow.NewTextUI(os.Stdout)
	listenForStop(nil, func(msg string) { fmt.Fprintln(os.Stderr, "\nwheelhouse:", msg) })
	err := run(promptUI{ui, os.Stdin, os.Stdout, stdinIsTerminal()})
	platform.GiveCacheToInvoker()
	ui.Close()
	if err != nil {
		fmt.Fprintln(os.Stderr, name+" failed:", err)
		if note := flow.OutcomeNote(err); note != "" && !flow.Written(err) {
			fmt.Fprintln(os.Stderr, note) // a stop's message says it itself
		}
		os.Exit(1)
	}
}

func printJSON(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}
