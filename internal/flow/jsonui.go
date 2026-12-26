// SPDX-License-Identifier: GPL-3.0-or-later

package flow

import (
	"encoding/json"
	"errors"
	"io"
	"sync"
	"time"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/bundle"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/diskfmt"
)

// JSONUI reports a flow as newline-delimited JSON events, one object per
// line, for front ends that run wheelhouse as a subprocess (the macOS app;
// any other native UI). Every object has "event":
//
//	{"event":"step","n":1,"total":8,"title":"...","stage":"..."}  (stage: StageOf)
//	{"event":"info","text":"..."}
//	{"event":"log","text":"..."}          (for the log only, not the step's status)
//	{"event":"instruct","text":"..."}
//	{"event":"progress","label":"Flashing","fraction":0.42}
//	{"event":"detected","ipod":{...DeviceJSON...}}
//	{"event":"abortable","value":true}    (stopping is possible now, or not)
//	{"event":"confirm","kind":"erase-data","text":"...","choices":["fat32","hfsplus"]}
//	    (ConfirmErase: the flow waits, with nothing written, for the front
//	    end's answer, which the program reading it hands to Answer; kind:
//	    "erase-data" (may the music partition be erased; a no stops the
//	    flow) or "format" (format a disk that has no filesystem; a no goes
//	    on without) or "fix-table" (shorten the partition table's entry;
//	    nothing is lost); choices: the filesystems to offer, the default first)
//	{"event":"done"}                      (Finish(nil))
//	{"event":"error","message":"...","aborted":true,"written":false,"note":"..."}
//	    (Finish(err); aborted: stopped by the user; written: something was
//	    written to the iPod, so Restore is worth offering (Written); note:
//	    what to say after the message (OutcomeNote), "" for a stop)
type JSONUI struct {
	mu  sync.Mutex
	enc *json.Encoder

	amu      sync.Mutex
	pending  chan eraseAnswer // the question waiting for Answer, if any
	noAnswer bool             // NoAnswers: nobody is there to answer
}

type eraseAnswer struct {
	ok bool
	fs string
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
	Stage string `json:"stage"`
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
	Written *bool  `json:"written,omitempty"` // error events only, always there
	Note    string `json:"note,omitempty"`
}

type jsonAbortable struct {
	Event string `json:"event"`
	Value bool   `json:"value"`
}

type jsonConfirm struct {
	Event   string   `json:"event"`
	Kind    string   `json:"kind"`
	Text    string   `json:"text"`
	Choices []string `json:"choices"`
}

// ConfirmErase implements ErasePrompter: a confirm event, then the wait
// for Answer. A stop (Abort) or NoAnswers ends the wait with a no.
func (j *JSONUI) ConfirmErase(req EraseRequest) (bool, diskfmt.FS) {
	j.amu.Lock()
	if j.noAnswer {
		j.amu.Unlock()
		return false, ""
	}
	ch := make(chan eraseAnswer, 1)
	j.pending = ch
	j.amu.Unlock()
	choices := make([]string, len(req.Choices))
	for i, c := range req.Choices {
		choices[i] = string(c)
	}
	j.emit(jsonConfirm{"confirm", req.Kind, req.Text, choices})
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case a := <-ch:
			if !a.ok {
				return false, ""
			}
			if a.fs == "" {
				return true, req.Choices[0]
			}
			fs, err := diskfmt.ParseFS(a.fs)
			if err != nil {
				return false, ""
			}
			return true, fs
		case <-tick.C:
			if device.AbortRequested() {
				j.Answer(false, "")
			}
		}
	}
}

// Answer is the front end's answer to the confirm event: ok to erase, and
// the filesystem chosen ("": the first offered). Without a question
// waiting it does nothing.
func (j *JSONUI) Answer(ok bool, fs string) {
	j.amu.Lock()
	defer j.amu.Unlock()
	if j.pending != nil {
		j.pending <- eraseAnswer{ok, fs}
		j.pending = nil
	}
}

// NoAnswers: the front end is gone (its end of the pipe closed), so a
// question waiting, and any later one, is answered no.
func (j *JSONUI) NoAnswers() {
	j.Answer(false, "")
	j.amu.Lock()
	j.noAnswer = true
	j.amu.Unlock()
}

// Abortable implements AbortableUI.
func (j *JSONUI) Abortable(ok bool) { j.emit(jsonAbortable{"abortable", ok}) }

func (j *JSONUI) Step(n, total int, title string) {
	j.emit(jsonStep{"step", n, total, title, StageOf(title)})
}
func (j *JSONUI) Info(text string)     { j.emit(jsonText{"info", text}) }
func (j *JSONUI) Log(text string)      { j.emit(jsonText{"log", text}) }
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
		written := Written(err)
		j.emit(jsonEnd{Event: "error", Message: err.Error(), Aborted: errors.Is(err, ErrAborted),
			Written: &written, Note: OutcomeNote(err)})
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
	// What wheelhouse knows about its bootloader (KnownBootloader): an
	// update can skip DFU and the bootloader patch when it is patched.
	// bootloader_how says how it is known: "running" (the iPod runs
	// custom firmware: certain), else only this installation's record,
	// "install" (wheelhouse patched it) or "user" (the user said so) --
	// which a restore by another tool leaves behind, so a front end
	// doesn't choose an update on it alone.
	BootloaderPatched bool   `json:"bootloader_patched"`
	BootloaderSince   string `json:"bootloader_since,omitempty"` // RFC 3339
	BootloaderHow     string `json:"bootloader_how,omitempty"`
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
	// running_failed: sysinfo's BluewheelFailed as the iPod sends it;
	// bootloader_disk: it is in its bootloader's own disk mode. Summary
	// says both in words.
	RunningFailed    string `json:"running_failed,omitempty"`
	BootloaderDisk   bool   `json:"bootloader_disk,omitempty"`
	Update           string `json:"update,omitempty"`
	AvailableVersion string `json:"available_version,omitempty"`
	// The welcome page's "This iPod" group, in people's words (Summarize).
	Summary *SummaryJSON `json:"summary,omitempty"`
}

// SummaryJSON is Summary as front ends receive it.
type SummaryJSON struct {
	Title      string       `json:"title"`
	Subtitle   string       `json:"subtitle"`
	Status     string       `json:"status"`
	StatusNote string       `json:"status_note"`
	Warning    bool         `json:"warning,omitempty"`
	Details    []DetailJSON `json:"details"`
}

// DetailJSON is one of More details' rows.
type DetailJSON struct {
	Label string `json:"label"`
	Value string `json:"value"`
	Copy  bool   `json:"copy,omitempty"` // an identifier people may copy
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
		d.BootloaderPatched, d.BootloaderHow = true, b.How
		if !b.Since.IsZero() {
			d.BootloaderSince = b.Since.Format(time.RFC3339)
		}
	}
	bs := CheckBuild(info, info.Firmware)
	d.RunningProfile, d.RunningVersion = bs.Profile, bs.Version
	d.RunningDevelopment, d.RunningCommit = info.BluewheelDevelopment(), info.BluewheelCommit
	d.RunningFailed, d.BootloaderDisk = info.BluewheelFailed, info.BootloaderDisk
	d.Update, d.AvailableVersion = bs.Update, bs.Available
	sum := Summarize(info)
	d.Summary = &SummaryJSON{Title: sum.Title, Subtitle: sum.Subtitle, Status: sum.Status,
		StatusNote: sum.StatusNote, Warning: sum.Warning}
	for i, v := range sum.Details {
		d.Summary.Details = append(d.Summary.Details, DetailJSON{DetailLabels[i], v, DetailCopyable[i]})
	}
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
		// The custom firmware the iPod says it runs: its own word on
		// its bootloader patch (KnownBootloader), and the update status.
		BluewheelProfile: d.RunningProfile, BluewheelVersion: d.RunningVersion, BluewheelCommit: d.RunningCommit,
		BluewheelFailed: d.RunningFailed, BootloaderDisk: d.BootloaderDisk,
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
			p.Profile == bundle.DefaultProfileFor(p.Firmware)})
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
	// Plugins: per firmware this build installs as the plugins' base, the
	// features a front end offers (bundle.InstallFeatures, in order; the
	// opt-in Plugins menu, which the manifest does not list, too): any
	// combination of them installs, named as a feature set is
	// ("bt+clicker+plugins"). A firmware not listed installs the feature
	// sets in Embedded.
	Plugins map[string][]bundle.Feature `json:"plugins"`
	// Offers: per firmware, the page that chooses features: its groups and
	// their rows' short texts (bundle.OfferGroups); Demo is the demo
	// variant's row, Demos the firmwares this build has it for.
	Offers map[string][]bundle.OfferGroup `json:"offers"`
	Demo   bundle.Offer                   `json:"demo"`
	Demos  []string                       `json:"demos"`
	// Stages: per flow (install, update, restore, partition) its stages.
	Stages map[string][]string `json:"stages"`
}

// Features returns FeaturesJSON for this build.
func Features() FeaturesJSON {
	out := FeaturesJSON{Manifest: bundle.Features(), Embedded: map[string][]string{},
		AlwaysOn: bundle.AlwaysOn, Plugins: map[string][]bundle.Feature{},
		Offers: map[string][]bundle.OfferGroup{}, Demo: bundle.DemoOffer, Demos: []string{}, Stages: Stages}
	for _, id := range bundle.EmbeddedRecipes() {
		out.Embedded[id.Firmware] = append(out.Embedded[id.Firmware], id.Profile)
		if id.Profile == bundle.BaseProfile {
			out.Plugins[id.Firmware] = bundle.InstallFeatures(id.Firmware)
			out.Offers[id.Firmware] = bundle.OfferGroups(id.Firmware)
			if _, ok := bundle.InstallVariants(id.Firmware)["demo"]; ok {
				out.Demos = append(out.Demos, id.Firmware)
			}
		}
	}
	return out
}
