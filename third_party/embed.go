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

// FreebootDiskLBA48 has freeboot's disk_lba48*.json (tools/flsh_patch): the
// Disk Mode lba48 patches of 1.1.2 and 2.0.1 by addresses and hashes, which
// wheelhouse turns into the blob in install.dfu's flsh patch slot
// (bundle.DiskPatchFor).
//
//go:embed freeboot/tools/flsh_patch/disk_lba48.json freeboot/tools/flsh_patch/disk_lba48_201.json
var FreebootDiskLBA48 embed.FS
