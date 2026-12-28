// SPDX-License-Identifier: GPL-3.0-or-later

package flow

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/bundle"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/platform"
)

// What wheelhouse knows about the bootloaders of the iPods it has worked
// on. The patched bootloader (freeboot's ONB) can only be read in DFU,
// which an update is meant to skip, and the custom firmware doesn't name
// itself over USB; so wheelhouse remembers:
//
//   - a full install patches the bootloader: recorded once the patched
//     bootloader has started the iPod (step 5);
//   - a restore flashes Apple's whole bundle, whose bootloader updater
//     (aupd) puts the stock bootloader back on the next start: cleared;
//   - wheelhouse's own bundles leave aupd out, so an update keeps it.
//
// An iPod patched elsewhere (bluewheel, another computer) isn't in the
// record: the user says so (--freebooted), and it is recorded then.

// Bootloader is what wheelhouse knows about one iPod.
type Bootloader struct {
	Patched  bool      `json:"patched"`
	Since    time.Time `json:"since"`
	How      string    `json:"how"` // "install", or "user" (said so)
	Firmware string    `json:"firmware,omitempty"`
	Profile  string    `json:"profile,omitempty"` // the last custom firmware flashed
	Model    string    `json:"model,omitempty"`
	Serial   string    `json:"serial,omitempty"`
}

// ErrNotFreebooted is returned by Update for an iPod not known to have the
// patched bootloader.
var ErrNotFreebooted = errors.New("wheelhouse hasn't installed the bootloader patch on this iPod; " +
	"run a full install, or, if it has the patch (from bluewheel or wheelhouse on another " +
	"computer), say so (--freebooted, or the GUI's switch). Custom firmware on a stock " +
	"bootloader doesn't start: the iPod would need a full install or a restore")

// recordsFile is where the records live: wheelhouse's cache dir (the
// invoking user's, also under pkexec or sudo). Losing it only means the
// user is asked again.
var recordsFile = func() (string, error) {
	dir, err := platform.AppCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "ipods.json"), nil
}

func ipodKey(info device.DeviceInfo) string {
	if info.FireWireGUID != "" {
		return "guid:" + info.FireWireGUID
	}
	if info.SerialNumber != "" {
		return "serial:" + info.SerialNumber
	}
	return ""
}

func readRecords() map[string]Bootloader {
	out := map[string]Bootloader{}
	path, err := recordsFile()
	if err != nil {
		return out
	}
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &out)
	}
	return out
}

func writeRecords(r map[string]Bootloader) error {
	path, err := recordsFile()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// KnownBootloader says whether this iPod has the patched bootloader: it
// runs custom firmware that names itself (sysinfo: only the patched
// bootloader starts it), or wheelhouse recorded patching it. An iPod with
// video has no bootloader patch (its bootloader starts any osos with a
// good checksum), so never on one, custom firmware or not.
func KnownBootloader(info device.DeviceInfo) (Bootloader, bool) {
	if info.Platform() == device.PlatformPP502x {
		return Bootloader{}, false
	}
	if info.BluewheelProfile != "" {
		return Bootloader{Patched: true, How: "running", Profile: info.BluewheelProfile,
			Model: info.Model, Serial: info.SerialNumber}, true
	}
	key := ipodKey(info)
	if key == "" {
		return Bootloader{}, false
	}
	b, ok := readRecords()[key]
	return b, ok && b.Patched
}

// recordPatched notes that this iPod has the patched bootloader.
func recordPatched(ui UI, info device.DeviceInfo, how, fw, profile string) {
	key := ipodKey(info)
	if key == "" {
		return
	}
	r := readRecords()
	b := r[key]
	if !b.Patched {
		b = Bootloader{Patched: true, Since: timeNow().UTC().Truncate(time.Second), How: how}
	}
	b.Firmware, b.Model, b.Serial = fw, info.Model, info.SerialNumber
	if profile != "" {
		b.Profile = profile
	}
	r[key] = b
	if err := writeRecords(r); err != nil {
		ui.Info("Note: this install couldn't be recorded on this computer; the next update will ask " +
			"whether this iPod has the bootloader patch.")
	}
}

// recordStock notes that this iPod has Apple's bootloader again: every
// record of it goes, by its FireWire GUID (as its SysInfo or its USB serial
// gives it) or its serial number.
func recordStock(ui UI, info device.DeviceInfo) {
	r := readRecords()
	gone := false
	for key := range r {
		guid, byGUID := strings.CutPrefix(key, "guid:")
		serial, bySerial := strings.CutPrefix(key, "serial:")
		if (byGUID && info.FireWireGUID != "" && device.SameSerial(guid, info.FireWireGUID)) ||
			(bySerial && info.SerialNumber != "" && serial == info.SerialNumber) {
			delete(r, key)
			gone = true
		}
	}
	if !gone {
		return
	}
	if err := writeRecords(r); err != nil {
		ui.Info("Note: this computer's record of the iPod couldn't be updated.")
	}
}

// recordSays is what a record says, for the command line: "installed by
// wheelhouse on 7 Nov 2026", "present, as you said on 7 Nov 2026".
func recordSays(b Bootloader) string {
	date := b.Since.Local().Format("2 Jan 2006")
	if b.How == "user" {
		return "present, as you said on " + date
	}
	return "installed by wheelhouse on " + date
}

// checkFreebooted is Update's gate: the iPod is recorded as patched, or
// the user says it is (then it is recorded).
func checkFreebooted(ui UI, info device.DeviceInfo, userSays bool, fw string) error {
	if b, ok := KnownBootloader(info); ok {
		if b.How == "running" {
			ui.Info("Bootloader patch: there (the iPod runs custom firmware).")
		} else {
			ui.Info("bootloader patch: " + recordSays(b))
		}
		return nil
	}
	if !userSays {
		return ErrNotFreebooted
	}
	ui.Info("Bootloader patch: going ahead, as you said the iPod has it.")
	recordPatched(ui, info, "user", fw, "")
	return nil
}

// BuildStatus is what an iPod says it runs (bluewheel's sysinfo key) and
// how that compares with what this wheelhouse would install.
type BuildStatus struct {
	Profile, Version string // the iPod's; Profile "" = not a build that names itself
	// Update: "current" (the iPod runs this wheelhouse's build of its
	// firmware and features: the same release), "available" (this
	// wheelhouse has a newer release), "ipod-newer" (the iPod runs a newer
	// release), or "different" (another build that can't be ordered: a
	// development build on either side, the same release with other
	// features); "" when not known.
	Update    string
	Available string // the bluewheel version this wheelhouse would install
}

// CheckBuild compares the iPod's build with this wheelhouse's recipes for
// firmware fw (the iPod's): the recipe of the same features, else any
// recipe's version (buildUpdate).
func CheckBuild(info device.DeviceInfo, fw string) BuildStatus {
	st := BuildStatus{Profile: info.BluewheelProfile, Version: info.BluewheelVersion}
	if st.Profile == "" || fw == "" {
		return st
	}
	lr, err := bundle.LoadEmbedded(fw, st.Profile)
	same := err == nil
	if !same { // features this wheelhouse doesn't have (a debug build): any recipe's version
		for _, id := range bundle.EmbeddedRecipes() {
			if id.Firmware == fw {
				if lr, err = bundle.LoadEmbedded(id.Firmware, id.Profile); err == nil {
					break
				}
			}
		}
	}
	if err != nil || lr == nil {
		return st
	}
	st.Available = lr.Version
	st.Update = buildUpdate(st.Version, lr.Version, same)
	return st
}

// buildUpdate is BuildStatus.Update for an iPod running version against a
// recipe of recipeVersion, of the same features when same. Only releases
// are compared (semver): the same release of the same features is current;
// a development build on either side (or anything else) is "different",
// never current and never ordered.
func buildUpdate(version, recipeVersion string, same bool) string {
	order, ok := bundle.CompareVersions(version, recipeVersion)
	switch {
	case !ok:
		return "different"
	case order < 0:
		return "available"
	case order > 0:
		return "ipod-newer"
	case same:
		return "current"
	}
	return "different"
}

// notOnVideo is why a tool of the front ends is off while an iPod with
// video is connected.
const notOnVideo = "Not available on the iPod with video"

// ScreenNote is why the iPod Screen can't be opened now, or "": an iPod
// with video is connected (video) and its firmware has no Screen Sharing
// (the remote plugin of its base). An iPod already in Screen Sharing can
// always be shown.
func ScreenNote(video bool) string {
	if !video || device.USBDeviceMode() == "screen" {
		return ""
	}
	if p := bundle.EmbeddedPlugins(device.VideoFirmware, bundle.BaseProfile); p != nil {
		if _, ok := p.Plugin("remote"); ok {
			return ""
		}
	}
	return notOnVideo
}

// PartitionNote is why the music partition can't be checked now, or "":
// the check is the iPod classic's.
func PartitionNote(video bool) string {
	if video {
		return notOnVideo
	}
	return ""
}

// AdvancedLine says what is under Advanced on the page that chooses the
// features for fw.
func AdvancedLine(fw string) string {
	if fw == device.VideoFirmware {
		return bundle.DemoOffer.Title
	}
	return "Update only, accessories, demo Bluetooth module"
}
