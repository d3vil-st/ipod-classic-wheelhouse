// SPDX-License-Identifier: GPL-3.0-only

package device

import (
	"errors"
	"strings"
	"testing"
)

// TestIPodVideoIsRefused: a 5G/5.5G is recognised by its UpdaterFamilyID
// and refused by ResolveDetected whatever --fw says (a Classic image, the
// DFU and the 0xC6 updater must never reach it), with a message that says
// what it is and what wheelhouse can do with it.
func TestIPodVideoIsRefused(t *testing.T) {
	info := ParseSysInfo(sysInfo("<key>UpdaterFamilyID</key>\n\t<integer>25</integer>"))
	if info.Platform() != PlatformPP502x || info.Firmware != "1.3" || !strings.Contains(info.Model, "5.5") {
		t.Fatalf("got %+v (platform %q)", info, info.Platform())
	}
	for _, fam := range []int{13, 20, 25} {
		info := DeviceInfo{UpdaterFamilyID: fam, Model: FamilyFirmware[fam].Model, Firmware: "1.3"}
		for _, requested := range []string{"", "2.0.4", "1.1.2", "1.3"} {
			fw, err := ResolveDetected(requested, info)
			if err == nil || !errors.Is(err, ErrIPodVideo) {
				t.Fatalf("family %d, --fw %q: got %q, %v", fam, requested, fw, err)
			}
			if !strings.Contains(err.Error(), "restore --fw 1.3") {
				t.Fatalf("family %d: the refusal doesn't say what is possible: %v", fam, err)
			}
		}
	}
	for _, fam := range []int{24, 33, 35} {
		if p := (DeviceInfo{UpdaterFamilyID: fam}).Platform(); p != PlatformClassic {
			t.Fatalf("family %d: platform %q", fam, p)
		}
	}
	if p := (DeviceInfo{UpdaterFamilyID: 99}).Platform(); p != "" {
		t.Fatalf("unknown family: platform %q", p)
	}
	for _, fw := range SupportedFirmwares {
		if fw == VideoFirmware {
			t.Fatal("1.3 must not be an install firmware")
		}
	}
}

func sysInfo(family string) []byte {
	return []byte(`<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
	<key>BuildID</key>
	<string>0x02048000</string>
	<key>SerialNumber</key>
	<string>8K0000TEST</string>
	<key>SerialNumber</key>
	<string>duplicate keys happen</string>
	<key>VisibleBuildID</key>
	<string>2.0.4</string>
	<key>FireWireGUID</key>
	<string>000A27TEST</string>
	<key>FamilyID</key>
	<integer>11</integer>
	<key>RAM</key>
	<integer>64</integer>
	<key>Language</key>
	<string>en-US</string>
	<key>VolumeFormat</key>
	<string>HFSPLUS</string>
	<key>CorruptDataPartition</key>
	<false/>
	` + family + `
</dict></plist>`)
}

func TestParseSysInfo(t *testing.T) {
	info := ParseSysInfo(sysInfo("<key>UpdaterFamilyID</key>\n\t<integer>35</integer>"))
	if info.SerialNumber != "8K0000TEST" || info.BuildID != "0x02048000" ||
		info.UpdaterFamilyID != 35 || info.Firmware != "2.0.4" || info.Model == "" {
		t.Fatalf("got %+v", info)
	}
	if info.VisibleBuildID != "2.0.4" || info.FireWireGUID != "000A27TEST" || info.FamilyID != 11 ||
		info.RAMMB != 64 || info.Language != "en-US" || info.DiskFormat() != "Mac (HFS+)" ||
		info.CorruptData {
		t.Fatalf("extra fields: got %+v", info)
	}
	if bad := ParseSysInfo([]byte("<key>CorruptDataPartition</key>\n<true/>")); !bad.CorruptData {
		t.Fatal("CorruptDataPartition true not parsed")
	}
	for name, family := range map[string]string{
		"missing":     "",
		"not integer": "<key>UpdaterFamilyID</key><string>x</string>",
	} {
		if info := ParseSysInfo(sysInfo(family)); info.UpdaterFamilyID != -1 || info.Firmware != "" {
			t.Fatalf("%s: got %+v", name, info)
		}
	}
	if info := ParseSysInfo(sysInfo("<key>UpdaterFamilyID</key><integer>99</integer>")); info.UpdaterFamilyID != 99 || info.Firmware != "" {
		t.Fatalf("unknown family: got %+v", info)
	}
}

// TestParseSysInfoBluewheel: a bluewheel build with sysinfo names itself in
// one key, Bluewheel (version+mask[+dev-<commit>]): the mask reads as the
// build's name, the rest as its version and a development build's commit.
// A bit wheelhouse doesn't know (a newer bluewheel) and a value that doesn't
// parse still read as custom firmware, never as Apple's.
func TestParseSysInfoBluewheel(t *testing.T) {
	key := func(value string) []byte {
		return sysInfo("<key>UpdaterFamilyID</key>\n\t<integer>25</integer>\n" +
			"\t<key>Bluewheel</key>\n\t<string>" + value + "</string>")
	}
	for _, c := range []struct{ value, profile, version, commit string }{
		{"v0.2.0+272", "clicker+sysinfo", "v0.2.0", ""},
		{"v0.2.0+256", "sysinfo", "v0.2.0", ""},
		{"v0.2.0+318", "albumyear+ble+clicker+clock24+flac+sysinfo", "v0.2.0", ""},
		{"v0.1.2+272+dev-1b4e264", "clicker+sysinfo", "v0.1.2+dev-1b4e264", "1b4e264"},
		{"v0.1.2+4414+dev-1b4e264-dirty", "albumyear+ble+clicker+clock24+flac+sysinfo+demo",
			"v0.1.2+dev-1b4e264-dirty", "1b4e264-dirty"},
		{"v0.2.0+1048848", "clicker+sysinfo+bit20", "v0.2.0", ""}, // 0x110 | 1<<20
		{"v0.2.0", "unknown", "v0.2.0", ""},                       // no mask
		{"v0.2.0+-1", "unknown", "", ""},
		{"v0.2.0+272+rc1", "unknown", "", ""},
		{"clicker+sysinfo", "unknown", "", ""}, // not version+mask
		{"v0.1.2-dev+1b4e264", "unknown", "", ""},
		{"", "unknown", "", ""},
	} {
		info := ParseSysInfo(key(c.value))
		if info.BluewheelProfile != c.profile || info.BluewheelVersion != c.version ||
			info.BluewheelCommit != c.commit || info.BluewheelDevelopment() != (c.commit != "") {
			t.Errorf("Bluewheel %q: got %q %q %q; want %q %q %q", c.value, info.BluewheelProfile,
				info.BluewheelVersion, info.BluewheelCommit, c.profile, c.version, c.commit)
		}
	}
	if info := ParseSysInfo(sysInfo("")); info.BluewheelProfile != "" {
		t.Errorf("Apple's plist: profile %q", info.BluewheelProfile)
	}
	// The key is Bluewheel alone: the earlier keys are not read.
	for _, old := range []string{
		"<key>BluewheelProfile</key>\n\t<string>clicker+sysinfo</string>",
		"<key>BluewheelVersion</key>\n\t<string>v0.1.1-69-gabcdef0</string>\n" +
			"\t<key>BluewheelBuild</key>\n\t<string>59ca0d80963a8241</string>\n" +
			"\t<key>BluewheelFeatures</key>\n\t<integer>272</integer>",
	} {
		if info := ParseSysInfo(sysInfo(old)); info.BluewheelProfile != "" || info.BluewheelVersion != "" {
			t.Errorf("earlier keys read: %q %q", info.BluewheelProfile, info.BluewheelVersion)
		}
	}
}

func TestResolveDetected(t *testing.T) {
	classicB := DeviceInfo{UpdaterFamilyID: 35, Model: "ClassicB", Firmware: "2.0.4"}
	classic6G := DeviceInfo{UpdaterFamilyID: 24, Model: "6G", Firmware: "1.1.2"}
	future := DeviceInfo{UpdaterFamilyID: 36, Model: "future", Firmware: "2.0.5"}
	unknown := DeviceInfo{UpdaterFamilyID: 99}
	cases := []struct {
		name      string
		requested string
		info      DeviceInfo
		want      string // "" = error
		errHas    string
	}{
		{"autodetect", "", classicB, "2.0.4", ""},
		{"explicit match", "2.0.4", classicB, "2.0.4", ""},
		{"autodetect 6G", "", classic6G, "1.1.2", ""},
		{"detected but unsupported", "", future, "", "does not support"},
		{"explicit contradicts hardware", "2.0.4", classic6G, "", "would not boot"},
		{"unknown needs --fw", "", unknown, "", "pass --fw"},
		{"unknown with --fw", "2.0.4", unknown, "2.0.4", ""},
		{"explicit unsupported", "9.9", classicB, "", "unsupported firmware"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := ResolveDetected(c.requested, c.info)
			if c.want != "" {
				if err != nil || got != c.want {
					t.Fatalf("got %q, %v; want %q", got, err, c.want)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.errHas) {
				t.Fatalf("want error containing %q, got %q, %v", c.errHas, got, err)
			}
		})
	}
}
