# WheelHouse

**[Homepage and downloads](https://d3vil-st.github.io/ipod-classic-wheelhouse/)**

**Custom firmware for the iPod classic and the iPod with video, in one guided app.** Connect your
iPod, pick the features you want, follow the steps. WheelHouse installs
[bluewheel](https://github.com/d3vil-st/ipod-classic-bluewheel), a set of
add-ons for the iPod's own firmware, so the iPod keeps its familiar menus
and gains new features.

> **Status:** early releases for Linux, Windows and macOS. Installing custom
> firmware always carries some risk: back up your music first.

## Features

- **Native Bluetooth:** a module inside the iPod takes the digital sound from
  its I2S line, and *Settings › Bluetooth* on the iPod does the rest.
- **FLAC, Opus and Vorbis** where the iPod decodes its own formats (the iPod
  classic's audio DSP, the iPod with video's second core), with a badge that
  says what is playing.
- **Your firmware version stays:** 1.1.2, 2.0.1, 2.0.4 or 2.0.5 on the iPod
  classic, 1.3 on the iPod with video, each patched as it is.

Choose any combination in the app:

- **Bluetooth audio** to headphones and speakers (needs the Bluetooth
  hardware mod described in bluewheel's
  [wiring guide](https://github.com/d3vil-st/ipod-classic-bluewheel/blob/main/hardware/WIRING.md),
  which is for the iPod classic)
- **FLAC, Ogg Opus and Ogg Vorbis** playback
- **USB Mode › Audio** (iPod classic): the iPod becomes a USB sound card for
  your computer
- **Album Year** in the album list
- **Waveform seek bar**: Now Playing's position bar shows the track's
  waveform
- **Clicker** settings; on the iPod classic also a **24-hour clock** on the
  idle screen, and a **resampler lock** for bit-perfect 44.1 kHz output
  (it comes with Bluetooth audio)
- **Disks above 128 GB** on the 2007 and 2008 models, in the firmware and
  in button Disk Mode
- **Simple iAP** (iPod classic): the iPod answers library and Now Playing requests from
  any accessory or USB host (a car stereo, a computer), not only ones that
  complete Apple's identification handshake
- **Format badge**: Now Playing names the track's format and its bit rate,
  or its bits and sample rate
- **Battery percent**: the status bar's battery shows its percentage, with
  a bolt on external power
- **Rating** and a **simpler Now Playing** (iPod with video): the track's
  stars under the album, and Select switching between seeking and the
  rating
- **Screen sharing**: with **USB Mode › Screen Sharing** the
  iPod's screen and click wheel are in WheelHouse's **iPod Screen** window
  (on the app's start page), drawn as an iPod you work with the mouse, the
  keyboard or a touchpad

Unless you choose otherwise, the iPod classic gets the **default** set:
Bluetooth audio, Clicker and the 24-hour clock (and big disks on the 2007
and 2008 models), the iPod with video Bluetooth audio and Clicker. **full**
is everything the iPod can have, Simple iAP on the iPod classic included.

Each feature is a plugin: one base firmware, and a file for each feature
you chose, which it loads at start. Choose the **Plugins menu** too (it is
in **full**, as Battery percent is) to switch them on and off on the iPod,
in **Settings › Plugins**; a change takes effect when the iPod restarts.
What you switched off there stays off when you install again with the
Plugins menu.

## Screenshots

<details>
<summary>From an iPod classic running WheelHouse 1.x, taken over Screen Sharing
(<code>wheelhouse remote shot</code>)</summary>
<br>

<table>
<tr>
<td><img src="docs/screenshots/waveform.png" width="320" alt="Now Playing: the waveform seek bar, played up to the playhead in blue; Album Year after the album; the battery percent in the status bar"></td>
<td><img src="docs/screenshots/waveform-learning.png" width="320" alt="Now Playing: a track without a waveform learning it as it plays"></td>
</tr>
<tr>
<td>Waveform seek bar, Album Year in Now Playing, Battery percent</td>
<td>The waveform seek bar learns a track from its playback</td>
</tr>
<tr>
<td><img src="docs/screenshots/album-year.png" width="320" alt="An artist's albums, each with its year"></td>
<td><img src="docs/screenshots/flac.png" width="320" alt="Now Playing: a FLAC track from Bloc Party's Silent Alarm"></td>
</tr>
<tr>
<td>Album Year in the album lists</td>
<td>FLAC, Opus and Vorbis play as the iPod's own formats do</td>
</tr>
<tr>
<td><img src="docs/screenshots/plugins.png" width="320" alt="Settings › Plugins: a check mark for each plugin on the iPod"></td>
<td><img src="docs/screenshots/usb-mode.png" width="320" alt="Settings › USB Mode on Screen Sharing"></td>
</tr>
<tr>
<td>Settings › Plugins: switch each one on or off</td>
<td>USB Mode: Disk, Audio (the USB DAC) or Screen Sharing</td>
</tr>
<tr>
<td><img src="docs/screenshots/bluetooth.png" width="320" alt="Settings with Bluetooth, the last device in the panel"></td>
<td><img src="docs/screenshots/clicker.png" width="320" alt="Settings › Clicker on the headphones"></td>
</tr>
<tr>
<td>Bluetooth audio</td>
<td>Clicker: the click wheel's sound on the speaker, the headphones or both</td>
</tr>
<tr>
<td colspan="2"><img src="docs/screenshots/format-badge.png" width="660" alt="Now Playing's format badge for FLAC, ALAC, AAC, MP3, Opus and Vorbis tracks"></td>
</tr>
<tr>
<td colspan="2">Format badge: Now Playing names the track's format, with its bit rate, or its bits and sample rate</td>
</tr>
<tr>
<td colspan="2" align="center"><img src="docs/screenshots/ipod-screen.png" width="220" alt="WheelHouse's iPod Screen window: the iPod drawn around its screen, shared over USB"></td>
</tr>
<tr>
<td colspan="2" align="center">Screen sharing: the iPod in WheelHouse's iPod Screen window</td>
</tr>
</table>

</details>

<details>
<summary>From an iPod with video (5.5G)</summary>
<br>

<table>
<tr>
<td><img src="docs/screenshots/video-flac.png" width="320" alt="Now Playing on the iPod with video: a FLAC track with its cover, stars, format badge and waveform"></td>
<td><img src="docs/screenshots/video-rating.png" width="320" alt="Now Playing: setting the track's rating, five large stars"></td>
</tr>
<tr>
<td>FLAC on Now Playing, with the rating, the format badge and the waveform seek bar</td>
<td>Rating: Select switches between seeking and the stars</td>
</tr>
<tr>
<td><img src="docs/screenshots/video-albums.png" width="320" alt="An artist's albums, each with its year"></td>
<td><img src="docs/screenshots/video-plugins.png" width="320" alt="Settings › Plugins: each plugin on or off"></td>
</tr>
<tr>
<td>Album Year in the album lists</td>
<td>Settings › Plugins: switch each one on or off</td>
</tr>
<tr>
<td><img src="docs/screenshots/video-usb-mode.png" width="320" alt="Settings › USB Mode on Screen"></td>
<td align="center"><img src="docs/screenshots/video-ipod-screen.png" width="160" alt="WheelHouse's iPod Screen window with the iPod with video's screen"></td>
</tr>
<tr>
<td>USB Mode: Disk or Screen (Screen Sharing)</td>
<td>Screen sharing: the iPod in WheelHouse's iPod Screen window</td>
</tr>
<tr>
<td colspan="2"><img src="docs/screenshots/video-format-badge.png" width="660" alt="Now Playing's format badge for FLAC, ALAC, AAC, MP3, Opus and Vorbis tracks on the iPod with video"></td>
</tr>
<tr>
<td colspan="2">Format badge: FLAC, ALAC, AAC, MP3, Opus and Vorbis</td>
</tr>
</table>

</details>

## In a browser

`wheelhouse web` (or `wheelhouse --serve`) is WheelHouse as a web page: the
iPod is connected to the computer it runs on, a home server say, and you
install, restore and use the iPod Screen from a browser. An iPod
with video is installed and restored from an app or the command line; its iPod
Screen works in the browser too.
[Try it with a pretend iPod.](https://d3vil-st.github.io/ipod-classic-wheelhouse/try/)

```sh
wheelhouse web                          # this computer only
wheelhouse web --listen 0.0.0.0:8470    # your network, too
```

It prints the address to open. The address has a key in it, new at every
start, and without it the page answers nobody. The connection isn't
encrypted: use it on a network you trust, not on the internet. On Linux the
computer needs access to the iPod: `wheelhouse setup-usb` once, or run it with
`sudo`. On Windows it is in the command-line download.

## Supported iPods

| iPod | Firmware | Install | Restore |
|---|---|---|---|
| iPod classic (2007) | 1.1.2 | yes | yes |
| iPod classic (2008, 120 GB) | 2.0.1 | yes | yes |
| iPod classic (late 2009) | 2.0.4 | yes | yes |
| iPod classic (late 2009, later units that came with 2.0.5) | 2.0.5 | yes | yes |
| iPod with video (5G, 2005) | 1.3 | yes | yes |
| iPod with video (5.5G, late 2006) | 1.3 | yes | yes |

## Download

Get the latest build from the
[Releases](https://github.com/d3vil-st/ipod-classic-wheelhouse/releases)
page:

- **Linux:** a `.tar.gz` (app and command line), a Flatpak or a snap
- **Windows:** `wheelhouse-…-windows-x64-app.exe` (the app) or the
  `…-cli-only.exe` command line
- **macOS (Apple Silicon):** a `.dmg`

Each download is a single program; nothing else needs to be installed.

The apps aren't signed with a paid developer certificate, so the first start
needs a confirmation:

- **macOS** says it can't check the app: open **System Settings › Privacy &
  Security** and choose **Open Anyway** (before macOS 15, right-click the app
  and choose **Open**).
- **Windows** may show SmartScreen's "Windows protected your PC": choose
  **More info › Run anyway**.

`SHA256SUMS` on the release page has every file's checksum.

## Installing custom firmware

1. **Connect the iPod** as it is (normally on). The app reads its model and
   shows the features you can choose.
2. **Put the iPod in DFU mode** when asked: hold **Menu + Select** for about
   8 seconds until the screen goes blank.
3. **Wait.** WheelHouse downloads Apple's firmware for your model, prepares
   it using your own iPod (about 5 minutes the first time, cached after
   that), installs the bootloader patch and flashes the custom firmware.
   The iPod restarts a couple of times along the way.
4. **Done.** The iPod starts with the new features.

Nothing is written to the iPod until the preparation is finished. If you
stop before that, or something fails, the iPod is left exactly as it was.

Your music stays on the iPod. The only exception is an iPod whose firmware
partition is too small for the firmware (common after fitting a new SD or
flash card): WheelHouse then has to recreate the partitions, which erases
the music. It always asks first, and you can say no.

After the new firmware starts (install, update or restore), WheelHouse
checks the music partition against the disk the iPod now shows. On a 2007 or
2008 iPod with a disk above 128 GB, firmware with the large-disk fix sees the
whole disk. Apple's firmware, and custom firmware without the fix, see it as
128 GB.
So a music partition formatted under one doesn't match under the other:
- If it is smaller than the disk, WheelHouse offers to format it at full
  size.
- If it is larger, WheelHouse offers to format it to fit. As it is, the iPod
  may report a storage problem, and filling it past 128 GB can damage it.
Formatting erases what is on the music partition, so WheelHouse always asks
first, and you can say no. A partition table that only runs past the end of
the disk is fixed without losing anything, also after asking.

### Changing features or updating

To change features or move to a newer build, install again: on an iPod
that runs custom firmware the app starts with **Update only** (macOS:
**Just update the firmware**; `wheelhouse update` on the command line).
This skips the bootloader step, and DFU mode too once your iPod's firmware is
cached.

## iPod with video

The app works the same way: it shows the iPod's details and the features,
runs a check that writes nothing, then installs. The iPod needs no
bootloader patch and has no DFU mode: its firmware is in a partition of its
disk, set up by Windows (FAT32) or by a Mac (HFS+), and WheelHouse writes
only that, after a backup of it. The iPod is ejected at the end so it
restarts. On Linux use the Flatpak or the archive: the snap's app can't
reach that partition. From the command line (as root or administrator):

```sh
sudo wheelhouse install --fw 1.3 --dry-run   # check everything, write nothing
sudo wheelhouse install --fw 1.3             # install (keeps a backup)
sudo wheelhouse restore --fw 1.3             # put Apple's firmware 1.3 back
```

## Restoring Apple's firmware

**Restore** puts Apple's original firmware back, from either mode:

- **Normal / disk mode:** the iPod starts or shows the disk-mode screen.
- **DFU mode:** for an iPod that no longer starts. Hold **Menu + Select**
  until the screen goes blank, then run Restore. WheelHouse takes the same
  route iTunes would.

Unlike iTunes or Finder, WheelHouse keeps your music when it can; it only
reformats when the firmware doesn't fit, and asks before doing so. On the
iPod with video, Restore writes Apple's firmware 1.3 back into its firmware
partition, and the music stays.

Put an iPod's own SysCfg back after its model was changed (for example a
2008 iPod made to run 2.0.4)? See
[docs/ORIGINAL-SYSCFG.md](docs/ORIGINAL-SYSCFG.md): restoring Apple's
firmware for the real model and keeping the music, a disk above 128 GiB
included.

## Command line

Every app also works as a command-line tool. The common commands:

| Command | What it does |
|---|---|
| `wheelhouse install` | Install custom firmware (`--profile formats+bt+clicker` picks features, `--profile full` everything; the default is the default set) |
| `wheelhouse update` | Replace the custom firmware only |
| `wheelhouse restore` | Put Apple's firmware back (`--dfu` forces the DFU route) |
| `wheelhouse partition` | Check the music partition against the disk, fix it, or erase and format it (asks first) |
| `wheelhouse profiles` | List the features and how they combine |
| `wheelhouse status` | Show the connected iPod |
| `wheelhouse sync-clock` | Set the iPod's clock to the computer's time |
| `wheelhouse remote` | The iPod's screen and buttons over USB in Screen Sharing (`shot out.png`, `key menu`, `wheel 4`) |
| `wheelhouse uninstall` | Remove WheelHouse's files from this computer |

Run `wheelhouse --help` for everything else.

## Good to know

- **One iPod at a time.** With more than one iPod connected, WheelHouse
  refuses to start. During an install, keep the iPod on the same USB port:
  in DFU mode that is the only way to tell it is still the same iPod.
- **If the iPod stops while it starts** and sits in disk mode: hold
  **Menu + Select** for about 8 seconds, before you flash anything. It then
  starts without its plugins, and WheelHouse names the one that stopped it.
  The iPod keeps a list too, in `iPod_Control/Device/Bluewheel.log`.
- **Linux USB access.** The standalone app asks for your password the first
  time it needs the iPod. To avoid that, choose *Always allow*
  (`wheelhouse setup-usb`). The snap needs its `raw-usb`,
  `hardware-observe`, `block-devices` and `polkit` interfaces connected
  once. The Flatpak can't ask for a password: install the USB rule on the
  host, or run it as root from a terminal
  (`sudo flatpak run --command=wheelhouse io.github.d3vil_st.wheelhouse install`).
- **Formatting the music partition yourself:** use FAT32 with 32 KiB
  clusters; larger clusters make the iPod show 0 songs.

  ```sh
  mkfs.fat -F 32 -S 4096 -s 8 -n IPOD /dev/sdX1
  ```

- **Multi-card adapters (iFlash Dual / Quad):** after changing cards, the
  iPod may stay in disk mode. Zero the first 256 MiB of the card and run
  Restore.
- **Updates:** the app tells you when a newer WheelHouse is out. Nothing is
  downloaded automatically (`WHEELHOUSE_NO_UPDATE_CHECK=1` turns the check off).

## Uninstalling

**Uninstall WheelHouse…** in the app's menu (or `wheelhouse uninstall`)
removes the cached firmware, the USB rule if you added one, and the program.
For the Flatpak or snap, remove the package as usual. Your iPod is not
touched: run Restore first if you want Apple's firmware back.

## How it works

WheelHouse brings together two projects, included as submodules:

- [freeboot](https://github.com/d3vil-st/ipod-classic-freeboot) patches the
  iPod classic's bootloader so it can start custom firmware, while Apple's
  firmware keeps working (the iPod with video needs no such patch);
- [bluewheel](https://github.com/d3vil-st/ipod-classic-bluewheel) builds the
  custom firmware from Apple's firmware plus its add-ons.

WheelHouse ships no Apple code or firmware. It downloads Apple's firmware
from Apple, prepares it on your computer with your own iPod, and checks
every result against a known hash before writing anything.

Building it yourself: see [docs/DEVELOPMENT.md](docs/DEVELOPMENT.md).

## Project scope

WheelHouse is a hobbyist project that combines freeboot and bluewheel, which
build on ideas and code from [Rockbox](https://www.rockbox.org/),
[freemyipod](https://freemyipod.org/),
[wInd3x](https://github.com/freemyipod/wInd3x) and
[osos-lab](https://github.com/lgreitis/osos-lab) / RepriseOS, to extend
what the iPod's own firmware can do on your own device.

## License

GPL-3.0-or-later; see [LICENSE](LICENSE).

- The iPod communication code in `internal/device` is a Go port of
  [wInd3x](https://github.com/freemyipod/wInd3x) (Serge "q3k" Bazanski,
  user890104, zizzy, d42; GPL-2.0-or-later); the ported files carry the
  full attribution.
- The firmware-partition disk handling in `internal/device` follows
  Rockbox's `ipodpatcher` (GPL-2.0-or-later).
- freeboot and bluewheel are GPL-3.0-or-later as well.
- What else the downloads contain, and its licenses:
  [licenses/README.md](licenses/README.md).

## Acknowledgements

- **wInd3x** and **freemyipod**: the iPod DFU tooling and years of public
  documentation.
- **Rockbox**: the bootloader installer freeboot builds on, and
  `ipodpatcher`.
- **osos-lab / RepriseOS**: the firmware framework bluewheel grew out of.
- **iPodFirm** (TheFauxDreamer): the iPod with video's firmware notes.

## AI disclosure

Parts of this project (code, scripts and documentation) were written with
the help of an AI coding assistant, Anthropic's Claude (Claude Code), under
the direction and review of the human maintainer. Commits with AI-assisted
work carry a `Co-Authored-By: Claude` trailer.

## Trademark notice

iPod, iPod classic and iPod with video are trademarks of Apple Inc., used
here only to describe the hardware this project works with. WheelHouse is
not affiliated with, endorsed by, or sponsored by Apple Inc.
