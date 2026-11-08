// SPDX-License-Identifier: GPL-3.0-only

package flow

import (
	"encoding/json"
	"errors"
	"io"
	"sync"
	"time"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/bundle"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
)

// JSONUI reports a flow as newline-delimited JSON events, one object per
// line, for front ends that run wheelhouse as a subprocess (the macOS app;
// any other native UI). Every object has "event":
//
//	{"event":"step","n":1,"total":7,"title":"..."}
//	{"event":"info","text":"..."}
//	{"event":"instruct","text":"..."}
//	{"event":"progress","label":"Flashing","fraction":0.42}
//	{"event":"detected","ipod":{...DeviceJSON...}}
//	{"event":"abortable","value":true}    (stopping is possible now, or not)
//	{"event":"done"}                      (Finish(nil))
//	{"event":"error","message":"...","aborted":true} (Finish(err); aborted: stopped by the user)
type JSONUI struct {
	mu  sync.Mutex
	enc *json.Encoder
}

// NewJSONUI returns a UI that writes events to w.
func NewJSONUI(w io.Writer) *JSONUI { return &JSONUI{enc: json.NewEncoder(w)} }

func (j *JSONUI) emit(v any) {
	j.mu.Lock()
	defer j.mu.Unlock()
	_ = j.enc.Encode(v)
}

type jsonStep struct {
	Event string `json:"event"`
	N     int    `json:"n"`
	Total int    `json:"total"`
	Title string `json:"title"`
}

type jsonText struct {
	Event string `json:"event"`
	Text  string `json:"text"`
}

type jsonProgress struct {
	Event    string  `json:"event"`
	Label    string  `json:"label"`
	Fraction float64 `json:"fraction"`
}

type jsonDetected struct {
	Event string     `json:"event"`
	IPod  DeviceJSON `json:"ipod"`
}

type jsonEnd struct {
	Event   string `json:"event"`
	Message string `json:"message,omitempty"`
	Aborted bool   `json:"aborted,omitempty"`
}

type jsonAbortable struct {
	Event string `json:"event"`
	Value bool   `json:"value"`
}

// Abortable implements AbortableUI.
func (j *JSONUI) Abortable(ok bool) { j.emit(jsonAbortable{"abortable", ok}) }

func (j *JSONUI) Step(n, total int, title string) {
	j.emit(jsonStep{"step", n, total, title})
}
func (j *JSONUI) Info(text string)     { j.emit(jsonText{"info", text}) }
func (j *JSONUI) Instruct(text string) { j.emit(jsonText{"instruct", text}) }
func (j *JSONUI) Progress(label string, fraction float64) {
	j.emit(jsonProgress{"progress", label, fraction})
}
func (j *JSONUI) Detected(info device.DeviceInfo) {
	j.emit(jsonDetected{"detected", DeviceToJSON(info)})
}

// Finish writes the closing event: done, or error with its message.
func (j *JSONUI) Finish(err error) {
	if err != nil {
		j.emit(jsonEnd{Event: "error", Message: err.Error(), Aborted: errors.Is(err, ErrAborted)})
		return
	}
	j.emit(jsonEnd{Event: "done"})
}

// DeviceJSON is an iPod's identity as front ends receive it.
type DeviceJSON struct {
	Model           string `json:"model"`
	Firmware        string `json:"firmware"`         // the firmware this hardware runs
	RunningFirmware string `json:"running_firmware"` // VisibleBuildID
	InternalBuild   string `json:"internal_build"`
	Serial          string `json:"serial"`
	FireWireGUID    string `json:"firewire_guid"`
	Language        string `json:"language"`
	DiskFormat      string `json:"disk_format"`
	VolumeFormat    string `json:"volume_format"` // as the iPod names it: HFSPLUS, FAT32
	DiskBytes       int64  `json:"disk_bytes"`
	RAMMB           int    `json:"ram_mb"`
	UpdaterFamilyID int    `json:"updater_family_id"`
	FamilyID        int    `json:"family_id"`
	// "classic", "pp502x" (an iPod with video: never installable, see
	// support_note) or "" for an unknown family. Derived from
	// updater_family_id, so DeviceFromJSON needs nothing back.
	Platform    string `json:"platform,omitempty"`
	CorruptData bool   `json:"corrupt_data"`
	Supported   bool   `json:"supported"`
	SupportNote string `json:"support_note,omitempty"`
	// What wheelhouse recorded about its bootloader (KnownBootloader): an
	// update can skip DFU and the bootloader patch when it is patched.
	BootloaderPatched bool   `json:"bootloader_patched"`
	BootloaderSince   string `json:"bootloader_since,omitempty"` // RFC 3339
	// The custom firmware the iPod runs, when it names itself (sysinfo's
	// Bluewheel key): its features ("clicker+sysinfo"; "unknown" when they
	// can't be read) and bluewheel version ("v0.2.0", a development build
	// "v0.1.2+dev-1b4e264"), running_development (and running_commit) for a
	// development build; and how it compares with what this wheelhouse
	// installs (CheckBuild): update is "current", "available",
	// "ipod-newer", "different" or "".
	RunningProfile     string `json:"running_profile,omitempty"`
	RunningVersion     string `json:"running_version,omitempty"`
	RunningDevelopment bool   `json:"running_development,omitempty"`
	RunningCommit      string `json:"running_commit,omitempty"`
	Update             string `json:"update,omitempty"`
	AvailableVersion   string `json:"available_version,omitempty"`
}

// DeviceToJSON converts an identity, adding whether this build can install
// on it.
func DeviceToJSON(info device.DeviceInfo) DeviceJSON {
	d := DeviceJSON{
		Model: info.Model, Firmware: info.Firmware, RunningFirmware: info.VisibleBuildID,
		InternalBuild: info.BuildID, Serial: info.SerialNumber, FireWireGUID: info.FireWireGUID,
		Language: info.Language, DiskFormat: info.DiskFormat(), VolumeFormat: info.VolumeFormat,
		DiskBytes: info.DiskBytes, RAMMB: info.RAMMB, UpdaterFamilyID: info.UpdaterFamilyID, FamilyID: info.FamilyID,
		CorruptData: info.CorruptData, Platform: string(info.Platform()),
	}
	if _, _, err := ProfilesFor(info); err != nil {
		d.SupportNote = err.Error()
	} else {
		d.Supported = true
	}
	if b, ok := KnownBootloader(info); ok {
		d.BootloaderPatched = true
		if !b.Since.IsZero() {
			d.BootloaderSince = b.Since.Format(time.RFC3339)
		}
	}
	bs := CheckBuild(info, info.Firmware)
	d.RunningProfile, d.RunningVersion = bs.Profile, bs.Version
	d.RunningDevelopment, d.RunningCommit = info.BluewheelDevelopment(), info.BluewheelCommit
	d.Update, d.AvailableVersion = bs.Update, bs.Available
	return d
}

// DeviceFromJSON is DeviceToJSON's inverse, for front ends that get the
// iPod from a wheelhouse process (the privileged helper).
func DeviceFromJSON(d DeviceJSON) device.DeviceInfo {
	return device.DeviceInfo{
		SerialNumber: d.Serial, BuildID: d.InternalBuild, VisibleBuildID: d.RunningFirmware,
		FireWireGUID: d.FireWireGUID, Language: d.Language, VolumeFormat: d.VolumeFormat,
		FamilyID: d.FamilyID, UpdaterFamilyID: d.UpdaterFamilyID, RAMMB: d.RAMMB,
		CorruptData: d.CorruptData, DiskBytes: d.DiskBytes, Model: d.Model, Firmware: d.Firmware,
	}
}

// ProfileJSON is one embedded profile as front ends receive it.
type ProfileJSON struct {
	Firmware    string `json:"firmware"`
	Profile     string `json:"profile"`
	Description string `json:"description"`
	Default     bool   `json:"default"`
}

// ProfilesJSON lists the embedded profiles for fw ("" = all).
func ProfilesJSON(fw string) []ProfileJSON {
	out := []ProfileJSON{}
	for _, p := range bundle.EmbeddedProfiles(fw) {
		out = append(out, ProfileJSON{p.Firmware, p.Profile, p.Description,
			p.Profile == bundle.DefaultProfile})
	}
	return out
}

// FeaturesJSON is `wheelhouse features --json`: bluewheel's feature
// manifest (the features, their rules, the presets) and the recipes this
// build embeds per firmware, by name (bundle.Name: features in
// alphabetical order joined by "+", "core" for none, "+demo"). A front
// end offers the features, names the selection the same way and installs
// it with --profile <name> when that name is embedded.
type FeaturesJSON struct {
	Manifest *bundle.Manifest    `json:"manifest"`
	Embedded map[string][]string `json:"embedded"`
	// AlwaysOn: features every install carries (where the firmware has
	// them), not offered as a choice; a front end adds them to the name.
	AlwaysOn []string `json:"always_on"`
}

// Features returns FeaturesJSON for this build.
func Features() FeaturesJSON {
	out := FeaturesJSON{Manifest: bundle.Features(), Embedded: map[string][]string{},
		AlwaysOn: bundle.AlwaysOn}
	for _, id := range bundle.EmbeddedRecipes() {
		out.Embedded[id.Firmware] = append(out.Embedded[id.Firmware], id.Profile)
	}
	return out
}
