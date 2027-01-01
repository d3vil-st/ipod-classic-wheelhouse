// SPDX-License-Identifier: GPL-3.0-or-later

package flow

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/bundle"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
)

func withRecords(t *testing.T) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ipods.json")
	prev := recordsFile
	recordsFile = func() (string, error) { return path, nil }
	t.Cleanup(func() { recordsFile = prev })
}

var anIPod = device.DeviceInfo{FireWireGUID: "000A2700AAAA0000", SerialNumber: "SER1", Model: "iPod classic"}

func TestBootloaderRecord(t *testing.T) {
	withRecords(t)
	ui := NewTextUI(&bytes.Buffer{})
	if _, ok := KnownBootloader(anIPod); ok {
		t.Fatal("known before any install")
	}
	recordPatched(ui, anIPod, "install", "2.0.4", "")
	recordPatched(ui, anIPod, "install", "2.0.4", "bt+formats")
	b, ok := KnownBootloader(anIPod)
	if !ok || b.How != "install" || b.Profile != "bt+formats" || b.Since.IsZero() {
		t.Fatalf("record = %+v, %v", b, ok)
	}
	other := anIPod
	other.FireWireGUID = "000A2700BBBB0000"
	if _, ok := KnownBootloader(other); ok {
		t.Fatal("another iPod counts as patched")
	}
	recordStock(ui, anIPod) // a restore puts Apple's bootloader back
	if _, ok := KnownBootloader(anIPod); ok {
		t.Fatal("still patched after a restore")
	}
	if _, ok := KnownBootloader(device.DeviceInfo{}); ok {
		t.Fatal("an iPod without GUID or serial matched")
	}
}

// TestAsRecorded: in the bootloader's own disk mode a late-2009 iPod has the
// firmware it was patched with, unless it names one itself.
func TestAsRecorded(t *testing.T) {
	withRecords(t)
	late := func(visible string, bootloader bool) device.DeviceInfo {
		info := anIPod
		info.UpdaterFamilyID, info.VisibleBuildID, info.BootloaderDisk = 35, visible, bootloader
		info.Model, info.Firmware = device.FamilyFirmware[35].Model, device.FamilyFirmware[35].Firmware
		info.RunsFirmware(visible)
		return info
	}
	if got := asRecorded(late("", true)).Firmware; got != "2.0.4" {
		t.Fatalf("no record: %s", got)
	}
	recordPatched(NewTextUI(&bytes.Buffer{}), anIPod, "install", "2.0.2", "")
	for _, c := range []struct {
		info device.DeviceInfo
		want string
	}{
		{late("", true), "2.0.2"},
		{late("2.0.3", true), "2.0.3"},
		{late("", false), "2.0.4"},
		{late("2.0.4", false), "2.0.4"},
	} {
		if got := asRecorded(c.info).Firmware; got != c.want {
			t.Errorf("%q, bootloader %v: %s, want %s", c.info.VisibleBuildID, c.info.BootloaderDisk, got, c.want)
		}
	}
}

func TestUpdateGate(t *testing.T) {
	withRecords(t)
	var out bytes.Buffer
	ui := NewTextUI(&out)
	if err := checkFreebooted(ui, anIPod, false, "2.0.4"); !errors.Is(err, ErrNotFreebooted) {
		t.Fatalf("unknown iPod: %v", err)
	}
	// The user says it has the patch: allowed, and remembered.
	if err := checkFreebooted(ui, anIPod, true, "2.0.4"); err != nil {
		t.Fatal(err)
	}
	if b, ok := KnownBootloader(anIPod); !ok || b.How != "user" {
		t.Fatalf("record = %+v, %v", b, ok)
	}
	out.Reset()
	if err := checkFreebooted(ui, anIPod, false, "2.0.4"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "present, as you said on") {
		t.Fatalf("output: %s", out.String())
	}
}

func TestUpdateFailsBeforeUSB(t *testing.T) {
	for _, c := range []struct {
		opts UpdateOptions
		want string
	}{
		{UpdateOptions{Firmware: "9.9.9"}, "unsupported firmware"},
		{UpdateOptions{RecipeDir: "/nonexistent"}, "recipe"},
		{UpdateOptions{Firmware: "2.0.4", Profile: "bt+ble"}, "one of"},
	} {
		err := Update(NewTextUI(&bytes.Buffer{}), c.opts)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%+v: %v; want %q", c.opts, err, c.want)
		}
	}
}

func TestRunningCustomFirmwareIsPatched(t *testing.T) {
	withRecords(t) // nothing recorded
	running := anIPod
	running.BluewheelProfile = "bt+clicker+sysinfo"
	running.BluewheelVersion = "v0.2.0"
	b, ok := KnownBootloader(running)
	if !ok || b.How != "running" {
		t.Fatalf("an iPod running custom firmware: %+v, %v", b, ok)
	}
	var out bytes.Buffer
	if err := checkFreebooted(NewTextUI(&out), running, false, "2.0.4"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "runs custom firmware") {
		t.Fatalf("output: %s", out.String())
	}
	if _, ok := KnownBootloader(anIPod); ok {
		t.Fatal("Apple's firmware (no sysinfo keys) counted as patched")
	}
}

func TestCheckBuild(t *testing.T) {
	if st := CheckBuild(anIPod, "2.0.4"); st.Profile != "" || st.Update != "" {
		t.Fatalf("Apple's firmware: %+v", st)
	}
	// Against the recipes this build embeds, when there are any.
	lr, err := bundle.LoadEmbedded("2.0.4", "full")
	if err != nil {
		t.Skip("no embedded 2.0.4 recipes in this build")
	}
	ipod := anIPod
	ipod.BluewheelProfile = lr.Profile
	ipod.BluewheelVersion = lr.Version
	ipod.BluewheelCommit, _ = bundle.DevCommit(lr.Version)
	want := "current"
	if !bundle.IsRelease(lr.Version) {
		want = "different" // a development build is never current
	}
	if st := CheckBuild(ipod, "2.0.4"); st.Update != want {
		t.Fatalf("the same build: %+v", st)
	}
	ipod.BluewheelVersion, ipod.BluewheelCommit = "v0.0.1+dev-aaaaaaa", "aaaaaaa"
	if st := CheckBuild(ipod, "2.0.4"); st.Update != "different" || st.Available != lr.Version {
		t.Fatalf("a development build: %+v", st)
	}
	ipod.BluewheelCommit = ""
	if !bundle.IsRelease(lr.Version) {
		t.Skipf("the embedded recipes are a development build (%s): built with RECIPES_ALLOW_DEV_BLUEWHEEL", lr.Version)
	}
	ipod.BluewheelVersion = "v0.0.0"
	if st := CheckBuild(ipod, "2.0.4"); st.Update != "available" || st.Available != lr.Version {
		t.Fatalf("an older build: %+v", st)
	}
	ipod.BluewheelVersion = "v99.0.0"
	if st := CheckBuild(ipod, "2.0.4"); st.Update != "ipod-newer" {
		t.Fatalf("a newer build: %+v", st)
	}
	ipod.BluewheelVersion = "v0.0.0"
	ipod.BluewheelProfile = "bt+sysinfo+debug" // not a recipe here: compared by version
	if st := CheckBuild(ipod, "2.0.4"); st.Update != "available" {
		t.Fatalf("an older debug build: %+v", st)
	}
}

func TestBuildUpdate(t *testing.T) {
	for _, c := range []struct {
		version, recipeVersion string
		same                   bool
		want                   string
	}{
		{"v0.2.0", "v0.2.0", true, "current"},
		{"v0.1.1", "v0.2.0", true, "available"},
		{"v0.3.0", "v0.2.0", true, "ipod-newer"},
		{"v0.9.0", "v0.10.0", true, "available"}, // semver, not text
		// The same release of other features (a debug build): not current.
		{"v0.2.0", "v0.2.0", false, "different"},
		{"v0.1.1", "v0.2.0", false, "available"},
		{"v0.3.0", "v0.2.0", false, "ipod-newer"},
		// A development build on either side is never current, never ordered.
		{"v0.2.1+dev-1a2b3c4", "v0.2.0", true, "different"},
		{"v0.2.1+dev-1a2b3c4-dirty", "v0.2.0", true, "different"},
		{"v0.2.0", "v0.2.1+dev-1a2b3c4", true, "different"},
		{"v0.2.1+dev-1a2b3c4", "v0.2.1+dev-1a2b3c4", true, "different"},
		{"v0.1.1-69-gabcdef0", "v0.2.0", true, "different"},
		{"", "v0.2.0", true, "different"}, // a key that didn't parse
	} {
		if got := buildUpdate(c.version, c.recipeVersion, c.same); got != c.want {
			t.Errorf("buildUpdate(%q, %q, %v) = %q; want %q",
				c.version, c.recipeVersion, c.same, got, c.want)
		}
	}
}

func TestCheckStarted(t *testing.T) {
	release := &bundle.LoadedRecipe{Profile: "bt+sysinfo", Version: "v0.2.0"}
	dev := &bundle.LoadedRecipe{Profile: "bt+sysinfo", Version: "v0.2.1+dev-1a2b3c4"}
	running := device.DeviceInfo{BluewheelProfile: "bt+sysinfo", BluewheelVersion: "v0.2.0"}
	if err := checkStarted(running, release, classicRestoreHint); err != nil {
		t.Fatalf("the flashed build: %v", err)
	}
	if err := checkStarted(device.DeviceInfo{}, release, classicRestoreHint); err == nil || !strings.Contains(err.Error(), "Apple's firmware") {
		t.Fatalf("back on Apple's firmware: %v", err)
	}
	for _, c := range []struct {
		profile, version, commit string
		lr                       *bundle.LoadedRecipe
		ok                       bool
	}{
		{"bt+sysinfo", "v0.2.1+dev-1a2b3c4", "1a2b3c4", dev, true},
		{"bt+sysinfo", "v0.2.1+dev-1a2b3c4-dirty", "1a2b3c4-dirty", dev, false},
		{"bt+sysinfo", "v0.2.1+dev-9999999", "9999999", dev, false},
		{"bt+sysinfo", "v0.2.0", "", dev, false}, // the release before
		{"bt+sysinfo", "v0.2.1+dev-1a2b3c4", "1a2b3c4", release, false},
		{"bt+sysinfo", "v0.1.9", "", release, false},
		{"bt+clicker+sysinfo", "v0.2.0", "", release, false}, // other features
		{"unknown", "", "", release, false},                  // a key that didn't parse
	} {
		info := device.DeviceInfo{BluewheelProfile: c.profile, BluewheelVersion: c.version,
			BluewheelCommit: c.commit}
		err := checkStarted(info, c.lr, classicRestoreHint)
		if (err == nil) != c.ok || (err != nil && !strings.Contains(err.Error(), "another build")) {
			t.Errorf("%s %s against %s %s: %v", c.profile, c.version, c.lr.Profile, c.lr.Version, err)
		}
	}
}

// TestCheckStartedKeptOff: a base's install that kept plugins switched off
// (LoadedRecipe.Off) started as flashed when exactly those are idle.
func TestCheckStartedKeptOff(t *testing.T) {
	if !bundle.UsesPlugins("2.0.4") {
		t.Skip("no embedded 2.0.4 base")
	}
	lr, err := bundle.LoadEmbedded("2.0.4", "base+bt+clicker+plugins")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lr.KeepOff(1 << 4); err != nil || lr.Off != 1<<4 {
		t.Fatalf("KeepOff: %#x, %v", lr.Off, err)
	}
	info := device.DeviceInfo{BluewheelProfile: lr.InstallName(), BluewheelVersion: lr.Version,
		BluewheelPlugins: true, BluewheelIdle: "clicker", BluewheelOff: 1 << 4}
	if err := checkStarted(info, lr, classicRestoreHint); err != nil {
		t.Fatalf("clicker kept off: %v", err)
	}
	info.BluewheelIdle = "bt+clicker"
	if err := checkStarted(info, lr, classicRestoreHint); err == nil || !strings.Contains(err.Error(), "without some of its plugins") {
		t.Fatalf("bt left out too: %v", err)
	}
}

// TestBluewheelFeaturesFromThePlist: the bitmask in the iPod's Bluewheel
// key reads as the build's name all the way to the front ends
// (running_profile), and a bit this wheelhouse doesn't know (a newer
// bluewheel) is a custom build of unknown features: the bootloader is
// patched, the update check goes by version, never "Apple's firmware".
func TestBluewheelFeaturesFromThePlist(t *testing.T) {
	withRecords(t)
	plist := func(features, version string) device.DeviceInfo {
		value, dev, _ := strings.Cut(version, "+")
		value += "+" + features
		if dev != "" {
			value += "+" + dev
		}
		return device.ParseSysInfo([]byte("<key>UpdaterFamilyID</key><integer>35</integer>" +
			"<key>SerialNumber</key><string>8K0000TEST</string>" +
			"<key>Bluewheel</key><string>" + value + "</string>"))
	}
	ipod := plist("273", "v0.2.0")
	if ipod.BluewheelProfile != "bt+clicker+sysinfo" || ipod.BluewheelVersion != "v0.2.0" {
		t.Fatalf("profile %q, version %q", ipod.BluewheelProfile, ipod.BluewheelVersion)
	}
	if d := DeviceToJSON(ipod); d.RunningProfile != "bt+clicker+sysinfo" || d.RunningVersion != "v0.2.0" ||
		d.RunningDevelopment || d.RunningCommit != "" {
		t.Fatalf("running: %+v", d)
	}
	devJSON := DeviceToJSON(plist("273", "v0.1.2+dev-1b4e264-dirty"))
	if devJSON.RunningProfile != "bt+clicker+sysinfo" || devJSON.RunningVersion != "v0.1.2+dev-1b4e264-dirty" ||
		!devJSON.RunningDevelopment || devJSON.RunningCommit != "1b4e264-dirty" {
		t.Fatalf("running a development build: %+v", devJSON)
	}
	if raw, err := json.Marshal(devJSON); err != nil || strings.Contains(string(raw), "running_build") {
		t.Fatalf("JSON: %s, %v", raw, err)
	}
	newer := plist(strconv.Itoa(0x111|1<<29), "v99.0.0")
	if newer.BluewheelProfile != "bt+clicker+sysinfo+bit29" {
		t.Fatalf("unknown bit: profile %q", newer.BluewheelProfile)
	}
	if b, ok := KnownBootloader(newer); !ok || b.How != "running" {
		t.Fatalf("a newer build counted as stock: %+v, %v", b, ok)
	}
	st := CheckBuild(newer, "2.0.4")
	if st.Profile == "" || st.Update == "current" {
		t.Fatalf("a newer build: %+v", st)
	}
	// By version, against embedded release recipes (a development build's
	// are never ordered).
	release := len(bundle.EmbeddedRecipes()) > 0 && bundle.IsRelease(st.Available)
	if release && st.Update != "ipod-newer" {
		t.Fatalf("a newer build of unknown features, by version: %+v", st)
	}
	older := plist(strconv.Itoa(0x111|1<<29), "v0.0.0")
	if st := CheckBuild(older, "2.0.4"); release && st.Update != "available" {
		t.Fatalf("an older build of unknown features: %+v", st)
	}
	dev := plist(strconv.Itoa(0x111|1<<29), "v0.0.1+dev-aaaaaaa")
	if st := CheckBuild(dev, "2.0.4"); len(bundle.EmbeddedRecipes()) > 0 && st.Update != "different" {
		t.Fatalf("a development build of unknown features: %+v", st)
	}
}
