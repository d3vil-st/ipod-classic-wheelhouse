# ipod-classic-wheelhouse

**One-click custom firmware for the iPod Classic.** A single guided binary
that takes a stock iPod to custom firmware: put it in DFU, follow the
wizard, done. No Python, no cross-toolchain, no manual decrypt/patch/flash
steps.

> Status: **early releases** for Linux (the GTK app and the command line,
> a Flatpak, a snap), Windows and macOS.

## What it does

The user puts the device into DFU once; WheelHouse does the rest:

1. **Read the iPod** — its model, in disk mode, before DFU hides it: keep
   it connected as it is (the apps have read it on their start page
   already). An iPod put into DFU meanwhile is fine: the install goes on.
2. **DFU** — user holds Menu+Select about 8 seconds, until the screen goes
   blank.
3. **Extract & decrypt** — enter recovery via the DFU `haxdfu` payload,
   download Apple's firmware, decrypt the OSOS with the device's own AES
   engine (about 5 minutes, once; then cached), and put the iPod back into
   Apple's plain DFU in its memory, so step 4 follows without the user.
   Nothing Apple ships with the binary; it is all reconstructed from
   *your* device.
4. **Install ONB** — patch the NOR bootloader in place so it will boot a
   plaintext OSOS (the stock encrypted boot still works).
5. **Reboot** into the original OSOS; the model is checked again.
6. **Flash** the patched, decrypted OSOS over the OSOS's own USB updater.
7. **Reboot** again.
8. **Profit** — custom firmware boots.

Steps 1-3 write nothing. An install that fails or is stopped there says
"Nothing was written to the iPod; it's as it was." and offers to try
again; Restore is offered only once something was written.

### iPod with video (5G / 5.5G)

A different platform (PortalPlayer, no DFU, firmware in a disk partition),
so none of the Classic's steps apply. On a 5.5G, WheelHouse installs
custom firmware built from bluewheel's 1.3 recipes (Apple's own 1.3 osos
and rsrc from the IPSW, the recipe applied and checked against its tested
hashes, then written into the firmware partition) and puts Apple's
firmware 1.3 back. In every app (Linux, Windows, macOS) the iPod's
details, the features, a check that writes nothing and then the write are
on the same pages as the Classic's, and the iPod is ejected at the end so
it restarts:
- Linux (GTK, the Flatpak included): its disk through the system's disk
  service (UDisks2), which asks for the administrator password and
  unmounts the music volume for the write;
- Windows: the app (elevated) writes the iPod's drive directly; the music
  volume stays mounted;
- macOS: as root (the app's password dialog); the music volume stays
  mounted. Its details come from the volume's SysInfoExtended, which
  Finder keeps, so after an install WheelHouse asks you to check the
  iPod's menu instead of reading which build started.

From the command line, as root (or administrator):

```sh
sudo wheelhouse install --fw 1.3 --dry-run   # everything (full): builds, checks, writes nothing
sudo wheelhouse install --fw 1.3             # keeps a backup, reads every sector back
sudo wheelhouse restore --fw 1.3 --dry-run   # checks everything, writes nothing
sudo wheelhouse restore --fw 1.3             # Apple's 1.3 back, same safety checks
```

On 1.3 the features are Album Year, Bluetooth (`bt`, with the 44.1 kHz
resampler lock while a headset is connected), Clicker, FLAC, the track's
rating on Now Playing (`rating`), a simpler Now Playing (`nowplaying`:
Select cycles scrubber, seeking and rating) and `sysinfo`; `full` there is
all of them
(`wheelhouse profiles --fw 1.3`). A build that outgrows the room before
the firmware's resources (rsrc) has rsrc moved, as bluewheel's `flash.py`
does it, and `restore --fw 1.3` puts it back.

### One iPod at a time

WheelHouse works on one iPod at a time. While more than one iPod is
connected, of any kind it knows (an iPod classic in disk mode, 05ac:1261,
or in DFU, 05ac:1223; an iPod with video, 05ac:1209), `install`, `update`,
`flash-osos` and `restore` refuse before touching any of them, the 5.5G's
`--fw 1.3` and its `--dry-run` included (`--disk` names the one 5.5G; it
no longer picks among several):

```
2 iPods are connected (iPod classic 000A270021414D71, iPod with video 000A2700150A0CFA): unplug all but the one to work on
```

The serial is the USB serial number, which in disk mode is the iPod's
FireWire GUID; an iPod in DFU shows as "iPod classic in DFU mode" (its
boot ROM gives no such serial).

Each run is bound to the iPod it starts with: its serial, and the USB port
it was last seen on (an install that starts in DFU learns the serial at its
first disk-mode stage). At every reconnect (entering DFU, standard DFU
again after the decrypt where it has to be entered by hand, the restart into Apple's firmware, disk mode, the
restart after the flash that "Check that it started" waits for, the 5.5G's
eject and return), and once more right before each write (the bootloader
patch, the flash, the 5.5G's sectors), WheelHouse checks that the iPod is
still the only one and the same one: in disk mode by its serial (and by the
FireWire GUID its SysInfoExtended reports over the connection just opened);
in DFU, where there is no serial, by its USB port, so plug it back into the
same port. Otherwise it stops, writing nothing more:

```
a different iPod (iPod classic 000A27001111AAAA) appeared: reconnect iPod classic 000A270021414D71
the iPod in DFU mode is on USB port 1-3, not on port 1-2, where iPod classic 000A270021414D71 was: in DFU mode wheelhouse can only tell an iPod by its port, so it stops rather than guess; plug the iPod into the port it was on and run again
```

The restart that finishes a flash (the updater's finalize and eject) goes
to the connection already open and verified; it is not stopped halfway.

For front ends: `status --json` lists every iPod connected (`ipods`: `kind`
"iPod classic" / "iPod with video", `mode` "disk" / "dfu" / "wtf" (Apple's recovery loader, during a restore from DFU), `serial` ("" in
DFU or where it can't be read), `port`) and, with more than one,
`ipods_error`, the message above (else ""). `identify` reports every iPod
connected; `identify --json` prints one iPod's details as before, and with
several `{"error": "<the message>", "ipods": [{"kind", "mode", "serial",
"port", "ipod": {<the one-iPod details>}} or, where they can't be read,
"error": "<why>" in place of "ipod"]}`, exiting 1 as its other errors do.
The GUIs show the message in place of the iPod's details and keep Install
and Restore disabled until one iPod is left.

Platforms: on Linux the iPods come from sysfs (serial and port, no access
to the devices needed). macOS and Windows use libusb's device list (port;
the serial where libusb can read it: on Windows the storage driver owns an
iPod in disk mode, so its serial isn't read there, and the iPod is told by
the FireWire GUID it reports once opened; without libusb, Windows counts
the iPod disks, of unknown kind). Where the system can't list iPods at
all, only the FireWire GUID check remains.

### Restoring Apple's firmware

`wheelhouse restore` (Restore in the GUIs) puts Apple's firmware for the
model back, from either of the iPod's USB modes, picked by what is
connected:

- **disk mode** (the iPod starts, or holds Select+Play): Apple's firmware
  from the IPSW is flashed through the iPod's own updater;
- **DFU mode** (a blank screen; an iPod whose boot flash no longer starts,
  or one held in DFU with Menu+Select): as iTunes does, through Apple's
  recovery mode. WheelHouse sends Apple's signed recovery loader (WTF) as a
  plain DFU download, reads the model from the product ID the loader comes
  up with, sends it Apple's recovery firmware for that model, and flashes
  Apple's firmware through the disk mode that firmware serves. On the next
  start Apple's bootloader updater in it rewrites the boot flash.
  `restore --dfu` takes this path for an iPod in disk mode too (it asks you
  to hold Menu+Select).

```sh
wheelhouse restore          # disk mode or DFU, whichever the iPod is in
wheelhouse restore --dfu    # through DFU even if it is in disk mode
```

Either way **only the firmware is written: the music and other files stay**,
as long as the iPod's firmware partition is big enough for Apple's firmware.
iTunes' and Finder's restore re-create the firmware partition and reformat
the disk every time, which erases them; WheelHouse does it only when it has
to:

- Before flashing (restore, install and update alike) it asks the iPod for
  the firmware partition's size. If the firmware doesn't fit, the partition
  has to be re-created (at 192 MiB, as iTunes does). That moves the music
  partition behind it, so **everything on the music partition is gone**.
- WheelHouse asks before it does that, with nothing written yet: back up
  the iPod's files first. On the command line the answer is the word `yes`
  (`--yes` doesn't give it; `--erase-data` does, for scripts); the apps
  show a dialog. Say no and the iPod is left as it was.
- In the same check it looks for a disk with no partition table and no
  filesystem (a new card, or a format that was cut short), whether or not
  the firmware fits. Such a disk has no files to lose, but the iPod can't
  keep music on it: WheelHouse asks whether to format it. Say no and the
  firmware is flashed and the disk left as it is (`--format <fs>` answers
  yes on the command line).
- After the flash and the restart WheelHouse formats the music partition
  itself, empty, ready to be set up and synced in iTunes: FAT32 (one DOS
  partition, 32 KiB clusters) or HFS+ (an Apple partition map, 16 KiB
  allocation blocks, not journaled), the two layouts of working iPods. On
  Linux you choose (`--format fat32`, the default, or `--format hfsplus`;
  the app's dialog has a button for each); on macOS it is HFS+, because
  iTunes, Music and Finder refuse a FAT32 iPod there; on Windows FAT32.
  The iPod is left in disk mode, as if just connected.
- That is the case on a new or wiped disk (an iFlash card, for one): the
  iPod gives a disk without a firmware partition a 64 MiB one by itself,
  and Apple's 2.0.4 firmware is 89.3 MiB. Flashed into it, the firmware's
  tail ran into the music partition and the iPod stayed in disk mode.
- The iPod's hidden partition map is written for the disk as it is then.
  After changing the cards in a multi-card adapter (iFlash Dual, Quad) the
  map no longer fits the disk and the iPod stays in disk mode: zero the
  start of the cards (the first 256 MiB) and restore. WheelHouse can't see
  the hidden map from disk mode, only the firmware partition's size.
- Formatting the music partition yourself (WheelHouse does it only in the
  two cases above): FAT32 with **32 KiB clusters**.
  The iPod's disk has 4 KiB sectors, and on a big disk `mkfs.fat` picks
  bigger clusters (128 KiB on 256 GB), which the iPod's firmware can't
  use: it mounts the volume but can't read the music library (0 songs) or
  keep its settings (it asks for the language at every start).

  ```sh
  mkfs.fat -F 32 -S 4096 -s 8 -n IPOD /dev/sdX1
  ```

Once an install or update has checked that the new firmware runs, WheelHouse
also sets the iPod's clock to this computer's time, as bluewheel's
`flash.py --sync-clock` does (SCSI WRITE BUFFER, the command libgpod's
`ipod-time-sync` sends), and writes what the iPod's clock read before and
after to the log. Never before the flash: an update with the clock set just
before it was ignored by the iPod. `wheelhouse sync-clock` does only that,
with the iPod in disk mode.

Apple's recovery images are not in WheelHouse: they are downloaded from
Apple (iTunes' recovery bundles, `x12230000_Recovery.ipsw` and the model's
`x12NN0000_Recovery.ipsw`, a few MB) and checked against hashes built into
WheelHouse, as the IPSW is. Both run from the iPod's memory: until the flash
starts, a stop or a failure leaves an iPod that Menu+Select resets back into
DFU, and Restore starts again from there (from the recovery loader too, if
it is still running). Restore from DFU covers the iPod classic of 2007
(1.1.2, recovery mode 05ac:1241) and of late 2009 (2.0.4, 05ac:1247); the
2008 120 GB model (05ac:1245) and the 2.0.5 models (05ac:1250) are refused
before anything is written. On Linux, if you installed the udev rule
(`setup-usb`) with an earlier version, install it again: it now covers the
recovery mode. On Windows, DFU and the recovery mode go through Apple's own
driver, which iTunes installs (as Rockbox's mks5lboot does), or through
libusb where WinUSB has the device. The sequence is wInd3x's `restore`.

Checked on a device (2026-11-08): an iPod classic (late 2009) running
WheelHouse's custom firmware, put into DFU, restored with `wheelhouse
restore`: the recovery loader came up as 05ac:1247, the recovery firmware's
disk mode answered with the iPod's SysInfo (same serial), the flash and the
restart went through, and the iPod came back on Apple's 2.0.4 with Apple's
bootloader, its 4,127 music files (30 GB) untouched.

## How it's built

WheelHouse is an orchestrator. The real work lives in two projects pulled
in as submodules under `third_party/`:

- [`freeboot`](third_party/freeboot) — the ONB patcher (one universal,
  Apple-byte-free `install.dfu`, self-patching on-device, built from
  source: Rockbox's mks5lboot with freeboot's patcher).
- [`bluewheel`](third_party/bluewheel) — the patched-OSOS firmware; also
  the reference for WheelHouse's Go port of the DFU + recovery payload + decrypt
  subset (see its `toolkit/wind3x.py`, device-tested).
- `rockbox` — pulled transitively via `freeboot` (`--recursive`).

The DFU protocol, `haxdfu` recovery payload and firmware-decrypt code
are not a submodule: they are ported directly into WheelHouse's Go
packages (mirroring bluewheel's Python port), with full attribution to
upstream [wInd3x](https://github.com/freemyipod/wInd3x), as is the
DFU → WTF → disk-mode sequence of its `restore` (restore from DFU).

The OSOS recipe (bluewheel's `--emit-recipe` output: payload blobs plus
pinned hashes) and the bootloader installer (freeboot's `install.dfu`) are
built from the submodules, embedded into the binary at build time and never
committed to this repository: it holds no binary of either. The user's machine
reconstructs every Apple-derived artifact from the user's own device,
checks it against a device-tested hash, and refuses to flash on a
mismatch.

## Clone

```sh
git clone --recursive https://github.com/d3vil-st/ipod-classic-wheelhouse.git
# or, after a plain clone:
git submodule update --init --recursive
```

## Build (developers)

Fill `assets/payloads` first: the bootloader installer, and the recipes
from either source:

```sh
# the bootloader installer, built from the freeboot submodule (needs
# arm-none-eabi-gcc and binutils, gcc, make, python3, libusb's headers;
# fetches Rockbox's pinned commit, or ROCKBOX=<a clone that has it>)
make installer

# a recipe artifact (directory, .tar.gz, or https URL; optional RECIPES_SHA256)
make recipes-fetch RECIPES=path/or/url
# or build them yourself with bluewheel: every feature set on both firmwares
# by default (672 recipes), or RECIPE_TARGETS="2.0.4/bt+flac
# 1.1.2/bt" (needs its ARM toolchain and your own stock firmware inputs;
# BLUEWHEEL=<checkout> overrides the submodule; it must be at a release tag,
# or RECIPES_ALLOW_DEV_BLUEWHEEL=1 for a local development build)
make recipes-local BLUEWHEEL_INPUTS=/path/to/inputs
make recipes-audit   # each recipe reproduces its golden; no stock bytes

make build
./wheelhouse profiles # the features this build can install, and how to combine them
```

**Releases build their recipes in CI.** On a `v*`
tag (or a manual run), `.github/workflows/recipes.yml` builds every set
with bluewheel's `build.py --without-firmware`. Each set takes its goldens
(the tested bundle's hashes) from bluewheel's committed
`firmware/goldens.json`, but only for the same version and byte-identical
output. The import refuses any recipe without them, and every platform
build embeds the result. `.github/workflows/installer.yml` builds the
bootloader installer the same way, with `scripts/installer.sh`.

**The bootloader installer is pinned by its hash.** `make installer` builds
freeboot's `install.dfu` from the submodule's commit in a temporary clone.
The build is reproducible (Fedora 45's `arm-none-eabi-gcc` 15.2.0, as in
CI), and `InstallDFUPin` (`internal/device/install_dfu.go`) is the sha256 of
the build that was checked on a device: the script refuses a build with
another hash, and WheelHouse refuses to send one. A build without
`assets/payloads/install.dfu` compiles and runs its tests, and `install`
refuses (`wheelhouse version` says `installer: none embedded`).

**WheelHouse pins bluewheel only at release tags.** bluewheel's version is
its release tag (`v0.2.0`) for a build at that tag, and a development
build's (`v0.2.1+dev-1a2b3c4`) for any other commit; its goldens are
recorded only by its `release.py`, in the release commit. So
`scripts/recipes.sh local` (`make recipes-local`, and CI's
`scripts/recipes.sh check`) refuses a bluewheel checkout that isn't
exactly at a `vMAJOR.MINOR.PATCH` tag, or has uncommitted changes to its
build inputs, and `tools/recipes import` refuses a development build's
recipes (told by the `+dev-` marker; a version that is neither is always
refused). For local development only, `RECIPES_ALLOW_DEV_BLUEWHEEL=1` takes
a development build anyway (with your own inputs; such recipes carry no
committed goldens, so `RECIPES_WITHOUT_FIRMWARE=1` still can't pin them).
`recipes.sh` refuses it where `CI` is set.

A build with bluewheel's sysinfo names itself in one plist key,
`Bluewheel`: `v0.2.0+318` (a release: the version and the features'
bitmask) or `v0.1.2+318+dev-1b4e264` (a development build, and its commit).
An iPod running a bluewheel release is compared with this WheelHouse's by
release (semver): up to date (the same release of the same features),
update available, or newer. One running a development build is "another
build", never up to date, and so is an embedded development build.

### Moving bluewheel to a release

After a bluewheel release (there: `python3 release.py v0.2.0`, then the
`git tag` / `git push` it prints, and its tag CI green):

```sh
git -C third_party/bluewheel fetch --tags origin
git -C third_party/bluewheel checkout v0.2.0
scripts/recipes.sh check                  # bluewheel v0.2.0: a release
git add third_party/bluewheel
git commit -m "bluewheel v0.2.0"
```

Then tag WheelHouse as usual; its CI builds the recipes at that release.

### Moving freeboot to a release

The submodule is at freeboot `v0.1.0`. After a freeboot release:

```sh
git -C third_party/freeboot fetch --tags origin
git -C third_party/freeboot checkout v0.2.0
make installer        # refuses: prints the new build's sha256
```

Set `InstallDFUPin` to that hash, `make installer` again, and check the
build on an iPod (an install from Apple's bootloader) before committing
the submodule and the pin together.

A release's notes on GitHub are its tag's message (`git tag -a vX.Y.Z`):
the first line is the release's title, the rest its text, written for
the people who install it. `release.yml` adds which file is for what and
GitHub's compare link.

Users combine features: Bluetooth (or Bluetooth with the phone companion),
FLAC, Album Year, Clicker, the 24-hour clock, the resampler lock, USB
Mode on the iPod classic (Settings > USB Mode > Audio: the iPod is a USB
sound card for a computer), disks above 128 GiB (1.1.2), and on the iPod
with video the rating and the simpler Now Playing. bluewheel defines them
and the rules for
combining them (`firmware/features.json` in the submodule).

Every valid combination is pre-built, 192 on 2.0.4, 384 on 1.1.2 and 96
on the 5.5G's 1.3, with the demo variants (bluewheel v0.5.0). They are embedded
as one zstd archive (`assets/payloads/recipes/recipes.tar.zst`) whose window
spans all of them, so their shared bytes are stored once: 69.0 MB of recipes
take 0.42 MB.

### Updating custom firmware

An iPod that already has the patched bootloader only needs its custom
firmware replaced. That covers changing features or a newer build.
`wheelhouse update`, or "Just update the firmware" in the GUI, skips the bootloader
install. It also skips DFU mode when Apple's firmware is already decrypted
on this computer; otherwise it uses DFU once to decrypt, then asks you to
restart the iPod normally.

The patched bootloader can't be read without DFU, so WheelHouse remembers
which iPods it patched (by FireWire GUID, in its cache):
- a full install records the iPod;
- a restore clears it, from disk mode or from DFU: Apple's bundle carries
  the bootloader updater (`aupd`), which puts the stock bootloader back.

An iPod running custom firmware that names itself (bluewheel's sysinfo)
says it has the patch, and the GUI's switch starts on. A record alone
doesn't turn it on: each installation of WheelHouse (the command line, the
Flatpak, the snap) keeps its own, and a restore by another one, or by any
other tool, leaves it behind. The switch then says when the patch was
recorded; `wheelhouse update` still goes by the record.

For an iPod patched elsewhere (bluewheel, another computer), say so with
`--freebooted` or the GUI's switch. Custom firmware on a stock bootloader
doesn't start until a full install or a restore fixes it.

The GUI shows a switch per feature. The command line takes any spelling,
for example `wheelhouse install --profile flac+bt+clicker`. `full` (every
feature, with the fullest Bluetooth the firmware has) is the default, and
`core` means none.

Without recipes the binary still builds; `install` then needs
`--recipe <dir>` (a development override).

### GUI (Linux, GTK4 + libadwaita)

```sh
make gtk           # builds ./wheelhouse with the GUI inside a Docker container
./wheelhouse       # no arguments: the graphical installer; every CLI command still works
WHEELHOUSE_GUI_DEMO=1 ./wheelhouse   # a simulated iPod: try the whole wizard safely
```

The container is the host's Fedora release, so the GTK, libadwaita and
libusb development packages stay off the host while the binary links
against the host's own runtime libraries. A build from scratch takes under
a minute: the GUI binds only the GTK and libadwaita calls it makes
(`internal/gui/gtk/ui`), so nothing large is compiled (caches in
`~/.cache/wheelhouse-gtk-build`).

On Windows, `scripts\windows-build.ps1` installs what's missing (Git, Go,
MSYS2 with gcc/libusb/pkg-config — via winget, recorded so cleanup can
undo exactly that) and builds `dist\windows\wheelhouse.exe`, the app (a
native Win32 window, `-tags wingui`; it asks for administrator rights,
which reading and flashing the iPod need), and `wheelhouse-cli.exe`, the
command line. Each is one file that runs where it is: libusb and the GCC
runtime are linked in, nothing is unpacked or installed, and the only
thing either leaves behind is WheelHouse's cache (Apple's firmware as
downloaded and decrypted), which "Remove WheelHouse's files" in the app,
or `wheelhouse-cli uninstall`, deletes. `scripts\windows-cleanup.ps1`
removes outputs and caches, and with `-Tools` the tools it installed
(`-WhatIf` previews):

```powershell
powershell -ExecutionPolicy Bypass -File scripts\windows-build.ps1 -Recipes C:\path\to\recipes.tar.gz
powershell -ExecutionPolicy Bypass -File scripts\windows-cleanup.ps1 -Tools
```

Packages: `make flatpak` builds `dist/wheelhouse.flatpak` (GNOME 51
runtime; Flathub's builder and SDK, ~4 GB the first time) and `make snap`
the Ubuntu snap (core26 + gnome extension; needs snapcraft). CI builds both
on `v*` tags (`.github/workflows/packages.yml`).

Versions come from git tags: `scripts/version.sh` gives `1.2.0` for the
tag `v1.2.0` (`1.2.0-3-gabc1234` past it, `0.0.0-dev+<commit>` with no
tag; `WHEELHOUSE_VERSION=` overrides). Every build stamps it: `wheelhouse
version`, the snap's version, the Flatpak's metainfo release, and the
Windows exes' file and product version.

Releases: pushing a `v*` tag runs `ci`, `packages` and `macos` for it,
and once all three succeed `.github/workflows/release.yml` publishes one
GitHub release with the Linux tarball (GTK GUI and CLI), the Windows app
and CLI (an exe each), the macOS app (a .dmg), the Flatpak, the snap and
`SHA256SUMS`, all at the tag's version. A tag that already has a release
isn't published again.

New releases: the apps ask GitHub once at start whether a newer
WheelHouse is out, and if so show it with a link to its release page
(`wheelhouse check-update` does the same on the command line, and
`doctor` mentions it). Nothing is downloaded or replaced, and a check
that can't get an answer (offline, or the repository not public) says
nothing. `WHEELHOUSE_NO_UPDATE_CHECK=1` turns it off.

### macOS (SwiftUI)

On a Mac (Apple Silicon; Xcode's command-line tools and Homebrew):

```sh
scripts/macos-build.sh    # dist/macos/Wheelhouse.app and dist/wheelhouse-macos-arm64.dmg
```

The script installs what's missing of go, libusb and pkg-config with brew.
It builds the Go core and the SwiftUI app (`gui/macos/Wheelhouse`), puts
the core and libusb inside the app, makes the icon from
`packaging/macos/AppIcon.svg`, and signs the app ad hoc.

The recipe archive isn't committed: copy
`assets/payloads/recipes/recipes.tar.zst` from where you built it, or set
`RECIPES=<artifact>`.

The app drives the core through its JSON events.
macOS lets only root take over the iPod's USB connection from its storage
driver, so the core reruns itself with `sudo`:
- from the app, macOS shows a password dialog (askpass), once per flash;
- in a terminal, `sudo` prompts there.

The iPod's details come from its mounted volume
(`iPod_Control/Device/SysInfoExtended`), with no password.

CI builds it on the `getmac` runner (`.github/workflows/macos.yml`), on
request (Actions > macos > Run workflow) and on release tags.

### USB access and uninstalling (Linux)

The iPod's USB device is root-only on many systems. WheelHouse doesn't
change that behind your back, and its window never runs as root:

- **Standalone binary:** where your user can't reach the iPod, the GUI
  starts its privileged part (`pkexec wheelhouse helper`) the first time it
  needs the iPod. That asks for the administrator password once per
  session, and the helper exits with the window. Nothing on the system
  changes. On the command line, use `sudo wheelhouse install`; downloads
  still go to your own cache. Optionally, "Always allow…"
  (`wheelhouse setup-usb`) installs a udev rule (`TAG+="uaccess"` for the
  iPod's two USB IDs) so it stops asking; `setup-usb --remove` takes the
  rule out. Where the system already tags iPods as media players, there is
  nothing to do.
- **Snap:** the snap's own root service (`wheelhouse serve`) reaches the
  iPod. It starts when the GUI connects, asks polkit (the same password
  prompt) before serving it, and exits when idle. Connect `raw-usb`,
  `hardware-observe`, `block-devices` and `polkit` once. `sudo snap remove
  --purge wheelhouse` removes the service, its socket and its polkit
  policy with it.
- **Flatpak:** a sandbox can't ask for the password, so the GUI shows the
  choices. Either install the udev rule on the host, or run it as root
  without the window, changing nothing:
  `sudo flatpak run --command=wheelhouse io.github.d3vil_st.wheelhouse install`.

`wheelhouse uninstall` (or **Uninstall WheelHouse…** in the GUI's menu)
lists and removes what WheelHouse put on the computer:
- its cache: Apple's firmware as downloaded, and the firmware your iPod
  decrypted;
- the udev rule, if you chose "Always allow";
- the program itself (`--keep-program` keeps it).

In a Flatpak or snap it shows the command that removes the package
instead. The iPod is not touched: run Restore first to put Apple's
firmware back.

## Project scope

WheelHouse is a guided installer that brings together the work of
[freeboot](https://github.com/d3vil-st/ipod-classic-freeboot) (the
bootloader installer) and
[bluewheel](https://github.com/d3vil-st/ipod-classic-bluewheel) (the
firmware add-on with Bluetooth, FLAC and more), which in turn build on
ideas and code from [Rockbox](https://www.rockbox.org/),
[freemyipod](https://freemyipod.org/),
[wInd3x](https://github.com/freemyipod/wInd3x) and
[osos-lab](https://github.com/lgreitis/osos-lab) / RepriseOS. Its purpose
is to extend what the iPod's own firmware can do, on the user's own device.
It is a hobbyist project: it ships no Apple code, firmware or keys, and
every Apple-derived file it needs is produced on the user's machine from
their own iPod or Apple's public update server.

## License

GPL-3.0-only; see [LICENSE](LICENSE).

- `internal/device` ports the DFU, recovery and firmware-decrypt routines of
  [wInd3x](https://github.com/freemyipod/wInd3x) (Serge "q3k" Bazanski,
  user890104, zizzy, d42; GPL-2.0-or-later) to Go; the files that host the
  port carry the full attribution. Its own device-side payloads are
  assembled from `tools/payloads/*.asm`.
- `internal/device` reads iPod Video (5G/5.5G) partition formats after
  Rockbox's `ipodpatcher` (GPL-2.0-or-later) and bluewheel's port of it.
- The submodules keep their own licences: freeboot is GPL-2.0-or-later
  (with Rockbox's `mks5lboot`, GPL-2.0-or-later, and the EDK II Tiano codec,
  BSD/MIT); bluewheel is GPL-3.0-only (see its README for its third-party
  code).

## Acknowledgements

- **wInd3x** and **freemyipod** — the DFU tooling and the public
  documentation of the iPod's boot ROM, images and NOR.
- **Rockbox** — `mks5lboot`, which freeboot's installer is built from, and
  `ipodpatcher`.
- **osos-lab / RepriseOS** — the OSOS framework bluewheel grew out of.

## AI disclosure

Parts of this project (code, scripts and documentation) were written with
the help of an AI coding assistant, Anthropic's Claude (Claude Code), under
the direction and review of the human maintainer; installs are tested on
real iPods before release. Commits with AI-assisted work carry a
`Co-Authored-By: Claude` trailer.

## Trademark notice

iPod, iPod Classic and iPod Video are trademarks of Apple Inc., used here
only to describe the hardware this project targets. Not affiliated with,
endorsed by, or sponsored by Apple Inc.
