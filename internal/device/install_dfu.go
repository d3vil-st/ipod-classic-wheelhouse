// SPDX-License-Identifier: GPL-3.0-or-later

package device

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/d3vil-st/ipod-classic-wheelhouse/assets"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/bundle"
)

// installDFU is the universal, Apple-byte-free freeboot ONB installer
// payload (approach B, device-verified on iPod Classic 2.0.4), built by
// freeboot's scripts/build_inplace.sh with no Apple inputs. It is a build
// input, never committed: scripts/installer.sh (make installer, and CI's
// installer.yml) builds it from the third_party/freeboot submodule into
// assets/payloads/install.dfu, which `go build` embeds. A build without
// it compiles and refuses to install (ErrNoInstaller).
//
// Source: github.com/d3vil-st/ipod-classic-freeboot, dist/install.dfu.
var installDFU = assets.InstallDFU()

// InstallDFUPin is the sha256 of the install.dfu wheelhouse sends: the
// build of freeboot at the submodule's commit (the ONB patch plus the NOR
// flsh patcher, whose slot carries the Disk Mode lba48 blob on 1.1.2),
// device-checked on 1.1.2 (2026-11-21). The build is reproducible, so
// scripts/installer.sh refuses a build with another hash, and so does
// the installer for whatever bytes were embedded (CheckInstallDFU).
// Moving the submodule means a new pin, checked on a device.
const InstallDFUPin = "5c70e646f703d2c3eb8e1712d2bb998202c4b15f26b8bbe7a6f74da17d618821"

// ErrNoInstaller is CheckInstallDFU's error in a build without install.dfu.
var ErrNoInstaller = errors.New("this build has no bootloader installer (install.dfu); " +
	"build it with `make installer`, then build wheelhouse again")

// CheckInstallDFU reports whether this build can install the bootloader
// patch: install.dfu is embedded (else ErrNoInstaller) and is the pinned
// build.
func CheckInstallDFU() error {
	return checkInstallDFU(installDFU)
}

func checkInstallDFU(img []byte) error {
	if len(img) == 0 {
		return ErrNoInstaller
	}
	sum := sha256.Sum256(img)
	if got := hex.EncodeToString(sum[:]); got != InstallDFUPin {
		return fmt.Errorf("the embedded bootloader installer (install.dfu) is not the pinned build: "+
			"sha256 %s, not %s; nothing is sent", got, InstallDFUPin)
	}
	return nil
}

// InstallDFUBytes returns a copy of the embedded install.dfu for
// callers that need to inspect it (tests, doctor): nil in a build
// without it.
func InstallDFUBytes() []byte {
	if len(installDFU) == 0 {
		return nil
	}
	out := make([]byte, len(installDFU))
	copy(out, installDFU)
	return out
}

// SendInstallDFU uploads the embedded universal freeboot install.dfu
// (a one-shot DFU RAM payload) and lets it run. The payload identifies
// the firmware on-device and patches the ONB in place on NOR — wheelhouse
// only sends it. With flshBlob (lba48 on 1.1.2: bundle.DiskLBA48Blob) the
// DFU carries that blob in its flsh patch slot, and on a stock 1.1.2 ONB
// the payload also patches the NOR `disk` image that button Disk Mode
// runs; the pinned bytes are checked before the slot is filled.
// Haxed reports whether the iPod is in haxed DFU: the mode the decryption
// exploit leaves it in (string descriptor 2 reads ProductStringHaxed),
// where the bootloader installer doesn't run.
func (d *Device) Haxed() bool {
	if d == nil || d.dev == nil {
		return false
	}
	s, err := GetStringDescriptor(d.dev, 2)
	return err == nil && s == ProductStringHaxed
}

func (d *Device) SendInstallDFU(flshBlob []byte) error {
	if d == nil || d.dev == nil {
		return errors.New("device.SendInstallDFU: device closed")
	}
	img, err := InstallDFUWith(flshBlob)
	if err != nil {
		return err
	}
	// Idempotent haxdfu — no-op if the device is already haxed from
	// an earlier step in the flow. The ONB installer needs regular
	// DFU though, not haxed DFU; so skip the haxdfu entry here.
	return SendDFUImage(d.dev, img)
}

// InstallDFUWith is the DFU SendInstallDFU sends: the pinned install.dfu,
// with flshBlob (if any) in its flsh patch slot.
func InstallDFUWith(flshBlob []byte) ([]byte, error) {
	if err := CheckInstallDFU(); err != nil {
		return nil, err
	}
	if flshBlob == nil {
		return installDFU, nil
	}
	img, err := bundle.FillFlshSlot(installDFU, flshBlob)
	if err != nil {
		return nil, fmt.Errorf("the bootloader installer with the Disk Mode patch: %w; nothing is sent", err)
	}
	return img, nil
}
