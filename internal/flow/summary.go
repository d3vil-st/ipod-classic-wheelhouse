// SPDX-License-Identifier: GPL-3.0-or-later

package flow

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/bundle"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
)

// Summary is the welcome page's "This iPod" group in people's words, the
// same in every front end (GTK and Win32 call Summarize; the macOS app
// reads it from identify --json): two rows, then More details.
type Summary struct {
	// Row 1: the model, and the firmware it runs ("Apple's firmware
	// 2.0.4", "Custom firmware, bluewheel 0.2.0").
	Title, Subtitle string
	// Row 2: what wheelhouse can do with it ("Ready for custom firmware",
	// "An update is available", ...); Warning when it is a problem to
	// deal with first (the iPod reports errors in its storage).
	Status, StatusNote string
	Warning            bool
	// More details, in DetailLabels' order ("—" for what isn't known).
	Details []string
}

// DetailLabels are More details' rows; DetailCopyable says which of them
// people may want to copy (identifiers).
var (
	DetailLabels   = []string{"Serial number", "Capacity", "Format", "FireWire ID", "Language", "Memory", "Firmware build"}
	DetailCopyable = []bool{true, false, false, true, false, false, true}
)

// Summarize describes an iPod read in disk mode for the welcome page.
func Summarize(info device.DeviceInfo) Summary {
	s := Summary{Title: info.Model}
	if s.Title == "" {
		s.Title = "Unknown iPod"
	}
	switch fw := orFirmware(info); {
	case info.BluewheelProfile != "":
		s.Subtitle = "Custom firmware, " + BluewheelName(info.BluewheelVersion)
	case info.BootloaderDisk && fw != "": // whose it is, Apple's or custom, can't be told there
		s.Subtitle = "Firmware " + fw
	case fw != "":
		s.Subtitle = "Apple's firmware " + fw
	default:
		s.Subtitle = "Firmware unknown"
	}
	s.Status, s.StatusNote, s.Warning = status(info)

	dash := func(v string) string {
		if v == "" {
			return "—"
		}
		return v
	}
	ram := ""
	if info.RAMMB > 0 {
		ram = fmt.Sprintf("%d MB", info.RAMMB)
	}
	s.Details = []string{dash(info.SerialNumber), dash(Capacity(info.DiskBytes)), dash(FormatName(info.VolumeFormat)),
		dash(info.FireWireGUID), dash(info.Language), dash(ram), dash(info.BuildID)}
	return s
}

// orFirmware is the firmware the iPod runs as Apple shows it, else the one
// its hardware runs.
func orFirmware(info device.DeviceInfo) string {
	if info.VisibleBuildID != "" {
		return info.VisibleBuildID
	}
	return info.Firmware
}

// status is Summary's row 2.
func status(info device.DeviceInfo) (title, note string, warning bool) {
	fw := device.VideoFirmware // the 5.5G: bluewheel's 1.3 port
	if !device.VideoSupport || info.Platform() != device.PlatformPP502x ||
		info.UpdaterFamilyID != device.Video13.UpdaterFamilyID {
		var err error
		if fw, err = device.ResolveDetected("", info); err != nil {
			// device.SupportedFirmwares' models (1.1.2, 2.0.4, 2.0.5) and the 5.5G:
			// keep in step.
			note := "WheelHouse supports the iPod classic 2007 and late 2009"
			if device.VideoSupport {
				note += ", and the iPod with video 5.5G"
			}
			return "Custom firmware isn't available for this iPod yet", note, false
		}
	}
	if len(bundle.EmbeddedProfiles(fw)) == 0 {
		return "Custom firmware isn't available in this build",
			"This build of WheelHouse has nothing to install on firmware " + fw, false
	}
	if info.CorruptData {
		return "This iPod reports errors in its storage", "Restore it before installing anything", true
	}
	if info.BootloaderDisk {
		return "In the bootloader's disk mode", "If it stopped while starting, hold Menu + Select for 8 seconds " +
			"and connect it again: WheelHouse may then say why", false
	}
	if title, note := failed(info, fw); title != "" {
		return title, note, true
	}
	if info.BluewheelProfile == "" {
		return "Ready for custom firmware", "Add " + someFeatures(fw), false
	}
	features := RunningFeatures(info.BluewheelProfile)
	bs := CheckBuild(info, fw)
	available := BluewheelName(bs.Available)
	switch bs.Update {
	case "current":
		return "Up to date", features, false
	case "available":
		return "An update is available", available + ": your features stay as they are", false
	case "ipod-newer":
		return "Newer than this WheelHouse", BluewheelName(info.BluewheelVersion) + " on the iPod, this WheelHouse has " +
			strings.TrimPrefix(available, "bluewheel "), false
	case "different":
		return "A different build", features, false
	}
	return "Features", features, false
}

// failed is Summary's row 2 for an iPod that reports a plugin that failed
// (bundle.ParseFailures), "" when it reports none. The one that stopped the
// last start comes first: its start left every feature out.
func failed(info device.DeviceInfo, fw string) (title, note string) {
	failures := bundle.ParseFailures(info.BluewheelFailed)
	if len(failures) == 0 {
		return "", ""
	}
	names, _ := bundle.Features().Split(info.BluewheelProfile)
	switchOff := "Install without it" // Settings › Plugins is there only when it was chosen
	if slices.Contains(names, "plugins") {
		switchOff = "Switch it off in Settings › Plugins, or install without it"
	}
	if first := failures[0]; !first.Refused {
		if first.Plugin == "" {
			return "The iPod's last start failed", "Its features are off for now. Restart it to try them again; " +
				"if that fails too, update the firmware with fewer of them"
		}
		title = bundle.PluginTitle(fw, first.Plugin) + " stopped the iPod's last start"
		if first.Debug {
			title = bundle.PluginTitle(fw, first.Plugin) + " (its debug part) stopped the iPod's last start"
		}
		return title, "All features are off for now. " + switchOff
	}
	var titles []string
	for _, f := range failures {
		if t := bundle.PluginTitle(fw, f.Plugin); f.Refused && !slices.Contains(titles, t) {
			titles = append(titles, t)
		}
	}
	return "Not started: " + strings.Join(titles, ", "),
		"The iPod's other features work. Try updating the firmware"
}

// someFeatures names the first three of fw's features people choose from,
// one per group (Bluetooth audio, not also its phone companion variant):
// "Bluetooth audio, Additional formats, Album Year and more".
func someFeatures(fw string) string {
	m := bundle.Features()
	group := map[string]string{}
	for g, members := range m.Groups {
		for _, f := range members {
			group[f] = g
		}
	}
	var titles []string
	n := 0
	named := map[string]bool{} // groups
	for _, f := range bundle.InstallFeatures(fw) {
		if g := group[f.Name]; g != "" {
			if named[g] {
				continue // another choice of a group already named
			}
			named[g] = true
		}
		n++
		if len(titles) < 3 {
			titles = append(titles, f.Title)
		}
	}
	switch {
	case n == 0:
		return "the custom-firmware framework"
	case n > len(titles):
		return strings.Join(titles, ", ") + " and more"
	case n == 1:
		return titles[0]
	}
	return strings.Join(titles[:n-1], ", ") + " and " + titles[n-1]
}

// RunningFeatures names the features of a build the iPod reports
// (BluewheelProfile) by their titles, not the always-on ones: "Bluetooth
// audio, Additional formats, Album Year".
func RunningFeatures(profile string) string {
	if profile == "unknown" {
		return "Its features can't be read"
	}
	names, _ := bundle.Features().Split(profile)
	var titles []string
	for _, f := range bundle.Features().Features {
		if slices.Contains(names, f.Name) && !slices.Contains(bundle.AlwaysOn, f.Name) {
			titles = append(titles, f.Title)
		}
	}
	if len(titles) == 0 {
		return "No features: the custom-firmware framework alone"
	}
	return strings.Join(titles, ", ")
}

// BluewheelName names a bluewheel version for people: "bluewheel 0.2.0",
// "bluewheel 0.1.2, a development build" (v0.1.2+dev-1b4e264).
func BluewheelName(version string) string {
	if version == "" {
		return "bluewheel (version unknown)"
	}
	v, _, _ := strings.Cut(strings.TrimPrefix(version, "v"), "+")
	s := "bluewheel " + v
	if bundle.IsDevelopment(version) {
		s += ", a development build"
	}
	return s
}

// FormatName names the iPod's format (its VolumeFormat) as people know
// it: the computer it was set up on.
func FormatName(volumeFormat string) string {
	switch volumeFormat {
	case "HFSPLUS":
		return "Mac"
	case "FAT32":
		return "Windows"
	}
	return volumeFormat
}

// Capacity shows a capacity the way iPods are sold (decimal GB; TB for a
// large card); "" when not known.
func Capacity(n int64) string {
	switch {
	case n <= 0:
		return ""
	case n >= 1e12:
		return fmt.Sprintf("%.1f TB", float64(n)/1e12)
	default:
		return fmt.Sprintf("%.0f GB", float64(n)/1e9)
	}
}

// BootloaderNote is what the "Just update the firmware" switch says of an
// iPod whose bootloader patch only wheelhouse's record vouches for: the
// switch starts off then, as a restore by any other tool (or by another
// installation of wheelhouse, which keeps its own record) leaves the
// record behind.
func BootloaderNote(b Bootloader) string {
	when := ""
	if !b.Since.IsZero() {
		when = " on " + RecordDate(b.Since)
	}
	said := "WheelHouse installed the bootloader patch here" + when
	if b.How == "user" {
		said = "You told WheelHouse" + when + " that this iPod has the bootloader patch"
	}
	return said + "; if the iPod was restored since, with any tool, it's gone. " +
		"Turn this on only if you know it's still there."
}

// RecordDate is a record's date for people: "7 November", with the year
// when it isn't this one.
func RecordDate(t time.Time) string {
	t = t.Local()
	if t.Year() == timeNow().Year() {
		return t.Format("2 January")
	}
	return t.Format("2 January 2006")
}
