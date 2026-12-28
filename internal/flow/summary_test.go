// SPDX-License-Identifier: GPL-3.0-or-later

package flow

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/bundle"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
)

// TestSummarize: the welcome page's two rows, in each state, as agreed
// with the maintainer.
func TestSummarize(t *testing.T) {
	stock := device.DeviceInfo{UpdaterFamilyID: 35, Model: device.FamilyFirmware[35].Model, Firmware: "2.0.4",
		VisibleBuildID: "2.0.4", VolumeFormat: "HFSPLUS", SerialNumber: "8K1234", RAMMB: 64, DiskBytes: 160e9}
	check := func(name string, info device.DeviceInfo, title, subtitle, status, note string) {
		t.Helper()
		s := Summarize(info)
		if got := []string{s.Title, s.Subtitle, s.Status, s.StatusNote}; !slices.Equal(got,
			[]string{title, subtitle, status, note}) {
			t.Errorf("%s:\n got %q\nwant %q", name, got, []string{title, subtitle, status, note})
		}
	}
	if len(bundle.EmbeddedProfiles("2.0.4")) == 0 {
		t.Skip("no embedded 2.0.4 recipes in this build")
	}
	check("Apple's firmware", stock, "iPod classic (late 2009)", "Apple's firmware 2.0.4",
		"Ready for custom firmware", "Add Bluetooth audio, FLAC, Opus, Vorbis, Album Year and more")

	s := Summarize(stock)
	if !slices.Equal(s.Details, []string{"8K1234", "160 GB", "Mac", "—", "—", "64 MB", "—"}) ||
		len(s.Details) != len(DetailLabels) || len(DetailCopyable) != len(DetailLabels) {
		t.Errorf("details %q", s.Details)
	}

	corrupt := stock
	corrupt.CorruptData = true
	if s := Summarize(corrupt); s.Status != "This iPod reports errors in its storage" ||
		s.StatusNote != "Restore it before installing anything" || !s.Warning {
		t.Errorf("corrupt: %+v", s)
	}

	y2008 := device.DeviceInfo{UpdaterFamilyID: 33, Model: device.FamilyFirmware[33].Model, Firmware: "2.0.1",
		VisibleBuildID: "2.0.1"}
	supported := "WheelHouse supports the iPod classic and the iPod with video"
	unknown := y2008
	unknown.UpdaterFamilyID, unknown.Model, unknown.Firmware = 99, "", ""
	if s := Summarize(unknown); s.Status != "Custom firmware isn't available for this iPod yet" || s.StatusNote != supported {
		t.Errorf("an unknown model: %+v", s)
	}
	if s := Summarize(y2008); s.Title != "iPod classic (2008)" || s.Subtitle != "Apple's firmware 2.0.1" ||
		s.Status == "Custom firmware isn't available for this iPod yet" {
		t.Errorf("the 2008 model: %+v", s)
	}

	video := device.DeviceInfo{UpdaterFamilyID: 25, Model: device.FamilyFirmware[25].Model, Firmware: "1.3",
		VisibleBuildID: "1.3"}
	switch {
	case len(bundle.EmbeddedProfiles("1.3")) == 0:
		check("the 5.5G", video, device.FamilyFirmware[25].Model, "Apple's firmware 1.3",
			"Custom firmware isn't available in this build",
			"This build of WheelHouse has nothing to install on firmware 1.3")
	default:
		check("the 5.5G", video, device.FamilyFirmware[25].Model, "Apple's firmware 1.3",
			"Ready for custom firmware", "Add Bluetooth audio, FLAC, Opus, Vorbis, Album Year and more")
	}
	if lr, err := bundle.LoadEmbedded("1.3", "full"); err == nil && bundle.IsRelease(lr.Version) {
		running := video
		running.BluewheelProfile, running.BluewheelVersion = lr.InstallName(), lr.Version
		running.BluewheelPlugins = lr.Plugins != nil
		check("the 5.5G, up to date", running, device.FamilyFirmware[25].Model,
			"Custom firmware, bluewheel "+strings.TrimPrefix(lr.Version, "v"), "Up to date",
			RunningFeatures(running.BluewheelProfile))
	}
	// The 5G's families take firmware 1.3 too.
	for _, fam := range []int{13, 20} {
		g5 := device.DeviceInfo{UpdaterFamilyID: fam, Model: device.FamilyFirmware[fam].Model, Firmware: "1.3",
			VisibleBuildID: "1.3"}
		if s := Summarize(g5); s.Status == "Custom firmware isn't available for this iPod yet" {
			t.Errorf("family %d: %+v", fam, s)
		}
	}

	lr, err := bundle.LoadEmbedded("2.0.4", "full")
	if err != nil || !bundle.IsRelease(lr.Version) {
		t.Skip("no embedded 2.0.4 release recipes in this build")
	}
	v := strings.TrimPrefix(lr.Version, "v")
	// An iPod with the plugins' base names its install (DecodeBase), the
	// recipe and the plugins: "base+albumyear+ble+…".
	running := stock
	running.BluewheelProfile, running.BluewheelVersion = lr.InstallName(), lr.Version
	running.BluewheelPlugins = lr.Plugins != nil
	features := RunningFeatures(running.BluewheelProfile)
	if strings.Contains(features, "sysinfo") || !strings.HasPrefix(features, "Bluetooth audio") {
		t.Errorf("features %q", features)
	}
	check("up to date", running, "iPod classic (late 2009)", "Custom firmware, bluewheel "+v, "Up to date", features)

	older := running
	older.BluewheelVersion = "v0.0.1"
	check("an update", older, "iPod classic (late 2009)", "Custom firmware, bluewheel 0.0.1",
		"An update is available", "bluewheel "+v+": your features stay as they are")

	newer := running
	newer.BluewheelVersion = "v99.0.0"
	check("newer", newer, "iPod classic (late 2009)", "Custom firmware, bluewheel 99.0.0",
		"Newer than this WheelHouse", "bluewheel 99.0.0 on the iPod, this WheelHouse has "+v)

	dev := running
	dev.BluewheelVersion, dev.BluewheelCommit = "v0.1.2+dev-1b4e264", "1b4e264"
	check("a development build", dev, "iPod classic (late 2009)",
		"Custom firmware, bluewheel 0.1.2, a development build", "A different build", features)
}

func TestFormatName(t *testing.T) {
	for in, want := range map[string]string{"HFSPLUS": "Mac", "FAT32": "Windows", "": "", "EXFAT": "EXFAT"} {
		if got := FormatName(in); got != want {
			t.Errorf("FormatName(%q) = %q", in, got)
		}
	}
}

// TestBootloaderNote: a record alone is said with its date, and why it
// may be stale.
func TestBootloaderNote(t *testing.T) {
	saved := timeNow
	t.Cleanup(func() { timeNow = saved })
	timeNow = func() time.Time { return time.Date(2026, 11, 8, 12, 0, 0, 0, time.Local) }
	b := Bootloader{Patched: true, How: "install", Since: time.Date(2026, 11, 7, 12, 0, 0, 0, time.Local)}
	want := "WheelHouse installed the bootloader patch here on 7 November; if the iPod was restored " +
		"since, with any tool, it's gone. Turn this on only if you know it's still there."
	if got := BootloaderNote(b); got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	b.How, b.Since = "user", time.Date(2025, 3, 1, 12, 0, 0, 0, time.Local)
	if got := BootloaderNote(b); !strings.HasPrefix(got, "You told WheelHouse on 1 March 2025 that this iPod has") {
		t.Errorf("user: %q", got)
	}
}

// TestSummarizeFailures: a plugin that failed, as sysinfo's BluewheelFailed
// has it, and the bootloader's disk mode, are what row 2 says first.
func TestSummarizeFailures(t *testing.T) {
	if len(bundle.EmbeddedProfiles("1.1.2")) == 0 {
		t.Skip("no embedded 1.1.2 recipes in this build")
	}
	running := device.DeviceInfo{UpdaterFamilyID: 24, Model: device.FamilyFirmware[24].Model, Firmware: "1.1.2",
		VisibleBuildID: "1.1.2", BluewheelProfile: "base+lba48+badge+clicker+plugins", BluewheelVersion: "v1.2.3"}
	without := running
	without.BluewheelProfile = "base+lba48+badge+clicker"
	for _, c := range []struct {
		info         device.DeviceInfo
		failed       string
		status, note string
	}{
		{running, "4:init", "Clicker stopped the iPod's last start",
			"All features are off for now. Switch it off in Settings › Plugins, or install without it"},
		{without, "4:ready", "Clicker stopped the iPod's last start", "All features are off for now. Install without it"},
		{running, "4d:ready", "Clicker (its debug part) stopped the iPod's last start",
			"All features are off for now. Switch it off in Settings › Plugins, or install without it"},
		{running, "23:refused-10,4:refused-6", "Not started: Format badge, Clicker",
			"The iPod's other features work. Try updating the firmware"},
		{running, "unknown", "The iPod's last start failed", "Its features are off for now. Restart it to try them " +
			"again; if that fails too, update the firmware with fewer of them"},
	} {
		c.info.BluewheelFailed = c.failed
		// also through the helper's JSON, as the apps get it
		for _, info := range []device.DeviceInfo{c.info, DeviceFromJSON(DeviceToJSON(c.info))} {
			if s := Summarize(info); s.Status != c.status || s.StatusNote != c.note || !s.Warning {
				t.Errorf("%s: %q %q %v", c.failed, s.Status, s.StatusNote, s.Warning)
			}
		}
	}
	if s := Summarize(running); s.Warning {
		t.Errorf("nothing failed: %+v", s)
	}
	onb := device.DeviceInfo{UpdaterFamilyID: 24, Firmware: "1.1.2", BootloaderDisk: true}
	if s := Summarize(DeviceFromJSON(DeviceToJSON(onb))); s.Status != "In the bootloader's disk mode" ||
		s.Subtitle != "Firmware 1.1.2" || s.Warning {
		t.Errorf("the bootloader's disk mode: %+v", s)
	}
	if err := checkStarted(onb, nil, ""); err == nil || !strings.Contains(err.Error(), "Menu + Select") {
		t.Errorf("after a flash, in the bootloader's disk mode: %v", err)
	}
}
