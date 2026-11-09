// SPDX-License-Identifier: GPL-3.0-only

package device

import (
	"crypto/sha256"
	"encoding/hex"
	_ "embed"
	"errors"
)

// installDFU is the universal, Apple-byte-free freeboot ONB installer
// payload (approach B, device-verified on iPod Classic 2.0.4). Built by
// freeboot's scripts/build_inplace.sh with no Apple inputs. wheelhouse
// embeds the file so the installer needs nothing on disk.
//
// Source: github.com/d3vil-st/ipod-classic-freeboot, dist/install.dfu.
// Mirrored under assets/payloads/install.dfu (the canonical in-repo
// location) and copied here so
// go:embed can pick it up — embed paths can't climb out of the
// Go file's directory. Keep the two copies byte-identical (the init
// below asserts the pin either way).
//
//go:embed install.dfu
var installDFU []byte

// InstallDFUPin is the sha256 freeboot's current build publishes — the
// one bluewheel's install path has run against. If this doesn't match
// the embedded bytes at startup, something went wrong during vendoring
// and the installer refuses to send it.
const InstallDFUPin = "4a449d5909e36de964dd2a27d2cab120a937c00bde781b6142f34c87b727a946"

func init() {
	sum := sha256.Sum256(installDFU)
	if hex.EncodeToString(sum[:]) != InstallDFUPin {
		panic("device: embedded install.dfu sha256 does not match the pin — " +
			"re-vendor assets/payloads/install.dfu from freeboot's dist/install.dfu")
	}
}

// InstallDFUBytes returns a copy of the embedded install.dfu for
// callers that need to inspect it (tests, doctor). Exposed because
// go:embed variables are read-only but we want the slice to be
// defensively copyable — the installer trusts these bytes.
func InstallDFUBytes() []byte {
	out := make([]byte, len(installDFU))
	copy(out, installDFU)
	return out
}

// SendInstallDFU uploads the embedded universal freeboot install.dfu
// (a one-shot DFU RAM payload) and lets it run. The payload identifies
// the firmware on-device and patches the ONB in place on NOR — wheelhouse
// only sends it.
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

func (d *Device) SendInstallDFU() error {
	if d == nil || d.dev == nil {
		return errors.New("device.SendInstallDFU: device closed")
	}
	// Idempotent haxdfu — no-op if the device is already haxed from
	// an earlier step in the flow. The ONB installer needs regular
	// DFU though, not haxed DFU; so skip the haxdfu entry here.
	return SendDFUImage(d.dev, installDFU)
}
