# Developing WheelHouse

## Clone

```sh
git clone --recursive https://github.com/d3vil-st/ipod-classic-wheelhouse.git
# or, after a plain clone:
git submodule update --init --recursive
```

`third_party/freeboot` and `third_party/bluewheel` are submodules; Rockbox
comes in through freeboot.

## Build

The program embeds two payloads that are built, never committed:

```sh
make installer                      # freeboot's install.dfu (needs arm-none-eabi-gcc,
                                    # gcc, make, python3, libusb headers)
make recipes-fetch RECIPES=<dir, .tar.gz or URL>   # recipes from a CI artifact
# or build the recipes yourself with bluewheel (needs its toolchain and your
# own stock firmware): make recipes-local BLUEWHEEL_INPUTS=/path/to/inputs
make recipes-audit BLUEWHEEL_DEV=<bluewheel checkout>   # each recipe reproduces
                                    # its golden hash (from that checkout's inputs/)
make build
./wheelhouse profiles
```

A build without the payloads still compiles and passes its tests; `install`
then refuses (`wheelhouse version` shows what is embedded).

| Platform | Command | Output |
|---|---|---|
| Linux GUI (GTK4 + libadwaita) | `make gtk` (in a Docker container) | `./wheelhouse` |
| Windows | `scripts\windows-build.ps1 -Recipes <artifact>` | `dist\windows\wheelhouse.exe`, `wheelhouse-cli.exe` |
| macOS (Apple Silicon) | `scripts/macos-build.sh` | `dist/macos/Wheelhouse.app`, `.dmg` |
| Flatpak / snap | `make flatpak` / `make snap` | `dist/` |

`WHEELHOUSE_GUI_DEMO=1 ./wheelhouse` runs the GUI against a simulated iPod.
`scripts\windows-cleanup.ps1 -Tools` undoes what the Windows script installed.

## Pinned inputs

- **The bootloader installer is pinned by hash.** `InstallDFUPin` in
  `internal/device/install_dfu.go` is the sha256 of the `install.dfu` of
  the pinned freeboot release. `make installer` refuses any other build, and the
  program refuses to send one.
- **bluewheel is pinned only at release tags.** Recipes are imported only
  from a bluewheel release build (its committed `firmware/goldens.json`
  provides the hashes). For local experiments,
  `RECIPES_ALLOW_DEV_BLUEWHEEL=1` accepts a development build; CI refuses it.

### Moving to a new bluewheel release

```sh
git -C third_party/bluewheel fetch --tags origin
git -C third_party/bluewheel checkout vX.Y.Z
scripts/recipes.sh check
git add third_party/bluewheel && git commit -m "bluewheel vX.Y.Z"
```

A release with a new firmware also needs: `SupportedFirmwares`, Apple's IPSW
address (`ClassicIPSWURLs`) and the recovery firmware of its recovery mode
(`WTFModels`) in `internal/device`, the firmware choosers of the apps, and the
tables in `README.md` and `site/index.html`.

### Moving to a new freeboot release

```sh
git -C third_party/freeboot fetch --tags origin
git -C third_party/freeboot checkout vX.Y.Z
make installer        # refuses and prints the new sha256
```

Set `InstallDFUPin` to the new hash, test an install on a real iPod, then
commit the submodule and the pin together.

## Releases

Versions come from git tags (`scripts/version.sh`: tag `v1.2.0` → `1.2.0`).
Pushing a `v*` tag runs `ci`, `packages` and `macos` (on a `getmac` runner); when all three succeed, `release.yml`
publishes one GitHub release with every platform's files and `SHA256SUMS`.
The release notes are the tag's message (`git tag -a`): first line the
title, the rest the text.

The [homepage](https://d3vil-st.github.io/ipod-classic-wheelhouse/) is `site/`,
published by `pages.yml` when it changes and after each release. Preview it with
`scripts/site-build.sh --serve`; its screenshots of the apps are in `site/img`
(`screenshots.yml` says how to take them again).

Every download carries `LICENSE` and `licenses/`. A new dependency, or one that
changes its license, needs its text and a row in `licenses/README.md`.
