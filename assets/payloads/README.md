# Embedded payloads (build inputs: never committed)

`go build` embeds what is in this directory into the wheelhouse binary
(package `assets`). Everything but the READMEs is filled before the build,
by a script or by CI, and is ignored by git:

- `install.dfu`: the bootloader installer, built from source with freeboot
  (`third_party/freeboot`: Rockbox's mks5lboot with freeboot's ONB patcher,
  no Apple inputs). `make installer` (`scripts/installer.sh`) builds it and
  refuses a build that isn't the pinned one (`InstallDFUPin`,
  `internal/device/install_dfu.go`); CI's `installer.yml` does the same.
- `recipes/recipes.tar.zst`: the bluewheel recipes; see
  [recipes/README.md](recipes/README.md).

A build without them compiles, runs its tests, and has nothing to install.

**Nothing here may contain Apple code or data.**
