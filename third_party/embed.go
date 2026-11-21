// SPDX-License-Identifier: GPL-3.0-or-later

// Package thirdparty embeds build inputs straight from the submodules, so
// the binary carries them without a copy in this repository. Building
// needs the submodules checked out (git submodule update --init).
package thirdparty

import "embed"

// BluewheelFirmware holds bluewheel's per-firmware descriptors
// (bluewheel/firmware/<fw>/firmware.json): pinned sizes and hashes of
// the stock inputs plus layout offsets -- no Apple bytes.
//
//go:embed bluewheel/firmware/*/firmware.json
var BluewheelFirmware embed.FS

// BluewheelFeatures is bluewheel's feature manifest
// (bluewheel/firmware/features.json, build.py --features-json): the
// features installers combine, their titles and descriptions, and the
// rules for combining them.
//
//go:embed bluewheel/firmware/features.json
var BluewheelFeatures []byte

// FreebootDiskLBA48 is freeboot's disk_lba48.json (tools/flsh_patch): the
// 1.1.2 Disk Mode lba48 patch by addresses and hashes, which wheelhouse
// turns into the blob in install.dfu's flsh patch slot (bundle.DiskPatch).
//
//go:embed freeboot/tools/flsh_patch/disk_lba48.json
var FreebootDiskLBA48 []byte
