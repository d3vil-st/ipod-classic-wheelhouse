// SPDX-License-Identifier: GPL-3.0-or-later

package bundle

import (
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

// optIn are the features never in full on the Classic (bluewheel build.py
// FEATURE_OPT_IN, but for sysinfo, which every install carries: AlwaysOn).
// (simpleiap is in full since bluewheel v0.7.0.)
var optIn = []string{"rating"}

func TestManifestPresetsAreValid(t *testing.T) {
	m := Features()
	for fw, features := range m.Presets[DefaultProfile] {
		if err := m.Check(fw, features, nil); err != nil {
			t.Errorf("default on %s: %v", fw, err)
		}
	}
	// default is the Classic's (bluewheel v0.7.0); 1.3's default is full.
	for _, fw := range []string{"2.0.4", "2.0.5", "2.0.1", "1.1.2", "1.3"} {
		want := DefaultProfile
		if fw == "1.3" {
			want = FullProfile
		}
		if got := m.DefaultFor(fw); got != want {
			t.Errorf("DefaultFor(%s) = %q, want %q", fw, got, want)
		}
	}
	for fw := range m.Presets[FullProfile] {
		features := m.Preset(FullProfile, fw) // the preset as Resolve takes it
		if err := m.Check(fw, features, nil); err != nil {
			t.Errorf("full on %s: %v", fw, err)
		}
		// full is everything the firmware has, but for the alternatives
		// a group or an exclusion rules out, and the opt-in features
		// (bluewheel build.py FEATURE_OPT_IN) outside 1.3.
		choosable := len(m.Choosable(fw))
		for _, f := range m.Choosable(fw) {
			if fw != "1.3" && slices.Contains(optIn, f.Name) {
				choosable--
			}
		}
		if len(features) < choosable-2 {
			t.Errorf("full on %s has only %v", fw, features)
		}
	}
}

func TestResolve(t *testing.T) {
	m := Features()
	for _, c := range []struct{ fw, spec, want string }{
		// Every install carries sysinfo (AlwaysOn).
		// Nothing named: the default preset (bluewheel v0.7.0; without simpleiap since v0.7.1).
		{"2.0.4", "", "bt+clicker+clock24+sysinfo"},
		{"2.0.4", "default", "bt+clicker+clock24+sysinfo"},
		{"2.0.5", "", "bt+clicker+clock24+sysinfo"},
		{"1.1.2", "", "bt+clicker+clock24+lba48+sysinfo"},
		{"2.0.1", "", "bt+clicker+clock24+lba48+sysinfo"}, // bluewheel v1.3.0
		{"2.0.1", "full", "albumyear+ble+clicker+clock24+formats+lba48+simpleiap+sysinfo+usbdac+waveform"},
		{"2.0.4", "default+demo", "bt+clicker+clock24+sysinfo+demo"},
		{"1.3", "", "albumyear+bt+clicker+formats+nowplaying+rating+sysinfo"},
		{"2.0.4", "full", "albumyear+ble+clicker+clock24+formats+simpleiap+sysinfo+usbdac+waveform"},
		{"2.0.4", "full+demo", "albumyear+ble+clicker+clock24+formats+simpleiap+sysinfo+usbdac+waveform+demo"},
		{"1.1.2", "full", "albumyear+ble+clicker+clock24+formats+lba48+simpleiap+sysinfo+usbdac+waveform"},
		{"1.1.2", "usbdac", "sysinfo+usbdac"}, // Settings > USB Mode, bluewheel v0.5.0
		// 2.0.5 since bluewheel v0.6.0: 2.0.4's features.
		{"2.0.5", "full", "albumyear+ble+clicker+clock24+formats+simpleiap+sysinfo+usbdac+waveform"},
		{"2.0.5", "full+demo", "albumyear+ble+clicker+clock24+formats+simpleiap+sysinfo+usbdac+waveform+demo"},
		// Simple iAP (bluewheel v0.6.0; in full and default since v0.7.0).
		{"2.0.4", "simpleiap", "simpleiap+sysinfo"},
		{"2.0.5", "full+simpleiap", "albumyear+ble+clicker+clock24+formats+simpleiap+sysinfo+usbdac+waveform"},
		{"1.1.2", "bt+simpleiap", "bt+simpleiap+sysinfo"},
		{"1.1.2", "clock24", "clock24+sysinfo"}, // on 1.1.2 too since bluewheel v0.4.0
		{"2.0.4", "formats+bt+clicker", "bt+clicker+formats+sysinfo"},
		{"2.0.4", "clicker+clicker+sysinfo", "clicker+sysinfo"},
		{"2.0.4", "core", "sysinfo"},
		{"2.0.4", "bt+demo", "bt+sysinfo+demo"},
		{"2.0.4", "lab-build", "lab-build"}, // not features: a dev name, as is
		// The 5.5G's 1.3 (bluewheel's 1.3 port): Album Year, Bluetooth,
		// Clicker, FLAC, the simpler Now Playing, the rating, sysinfo; full =
		// all of them (bluewheel v0.4.0).
		{"1.3", "", "albumyear+bt+clicker+formats+nowplaying+rating+sysinfo"},
		{"1.3", "full", "albumyear+bt+clicker+formats+nowplaying+rating+sysinfo"},
		{"1.3", "nowplaying", "nowplaying+sysinfo"},
		{"1.3", "formats", "formats+sysinfo"},
		{"1.3", "rating+clicker", "clicker+rating+sysinfo"},
		{"1.3", "clicker", "clicker+sysinfo"},
		{"1.3", "bt", "bt+sysinfo"},
		{"1.3", "bt+demo", "bt+sysinfo+demo"},
		{"1.3", "core", "sysinfo"},
	} {
		got, err := m.Resolve(c.fw, c.spec)
		if err != nil || got != c.want {
			t.Errorf("Resolve(%s, %q) = %q, %v; want %q", c.fw, c.spec, got, err, c.want)
		}
	}
	for _, c := range []struct{ fw, spec, want string }{
		{"2.0.4", "bt+ble", "one of"},
		{"2.0.4", "bt+resampler", "comes with"},
		{"2.0.4", "formats+demo", "needs one of"},
		{"1.1.2", "rating", "not available"},
		{"2.0.4", "lba48", "not available"},
		{"1.3", "ble", "not available"},
		{"1.3", "clock24", "not available"},
		{"1.3", "usbdac", "not available"},
		{"1.3", "simpleiap", "not available"},
		{"1.3", "default", `no "default" preset`},
		{"2.0.5", "lba48", "not available"},
		{"1.3", "clicker+demo", "needs one of"},
	} {
		if _, err := m.Resolve(c.fw, c.spec); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("Resolve(%s, %q) error = %v; want %q", c.fw, c.spec, err, c.want)
		}
	}
	features, variants := m.Split("bt+formats+demo")
	if !slices.Equal(features, []string{"bt", "formats"}) || !slices.Equal(variants, []string{"demo"}) {
		t.Errorf("Split = %v %v", features, variants)
	}
}

func TestLoadEmbeddedResolvesNames(t *testing.T) {
	withEmbedded(t, fstest.MapFS{"2.0.4/bt+clicker+sysinfo/recipe.json": {Data: []byte("{}")}})
	if !Embedded("2.0.4", "clicker+bt") {
		t.Fatal("clicker+bt is the bt+clicker recipe")
	}
	if Embedded("2.0.4", "bt") || Embedded("2.0.4", "bt+ble") {
		t.Fatal("found a recipe that isn't there")
	}
}

// TestProfileBits: the bitmask in sysinfo's Bluewheel key decodes to the
// build's name with bluewheel's bits (features.json), and every recipe name
// wheelhouse can install round-trips.
func TestProfileBits(t *testing.T) {
	m := Features()
	for _, c := range []struct {
		mask uint64
		want string
	}{
		{0x100, "sysinfo"},
		{0x110, "clicker+sysinfo"},
		{0x111, "bt+clicker+sysinfo"},
		// 1.3's full since bluewheel v0.4.0: nowplaying is bit 14, rating 13.
		{0x611d, "albumyear+bt+clicker+formats+nowplaying+rating+sysinfo"},
		{0x113e, "albumyear+ble+clicker+clock24+formats+sysinfo+demo"},
		{0x19d, "albumyear+bt+clicker+formats+lba48+sysinfo"},
		// The Classics' full since bluewheel v0.5.0: usbdac is bit 15.
		{0x813e, "albumyear+ble+clicker+clock24+formats+sysinfo+usbdac"},
		// Simple iAP since bluewheel v0.6.0: bit 16.
		{0x1813e, "albumyear+ble+clicker+clock24+formats+simpleiap+sysinfo+usbdac"},
		{0x10100, "simpleiap+sysinfo"},
		{0x1d01, "bt+sysinfo+debug+btlog+demo"},
		{0x700, "sysinfo+high+debug"},
		{0, "core"},
		// A newer bluewheel's bit: a name no recipe has, never "".
		{0x110 | 1<<29, "clicker+sysinfo+bit29"},
		{1 << 30, "core+bit30"},
	} {
		if got := m.DecodeProfile(c.mask); got != c.want {
			t.Errorf("DecodeProfile(%#x) = %q; want %q", c.mask, got, c.want)
		}
	}
	for _, fw := range []string{"2.0.4", "2.0.5", "2.0.1", "1.1.2", "1.3"} {
		for _, spec := range []string{"", "core", "clicker", "bt+demo", "formats+albumyear", "simpleiap"} {
			name, err := m.Resolve(fw, spec)
			if err != nil {
				continue // not on this firmware
			}
			mask, ok := m.ProfileMask(name)
			if !ok || m.DecodeProfile(mask) != name {
				t.Errorf("%s: %q -> %#x, %v -> %q", fw, name, mask, ok, m.DecodeProfile(mask))
			}
		}
	}
	if _, ok := m.ProfileMask("clicker+lab"); ok {
		t.Error("a name part with no bit has a mask")
	}
	// The bits are bluewheel's contract (append-only): these never change.
	for name, bit := range map[string]int{"bt": 0, "ble": 1, "formats": 2, "albumyear": 3,
		"clicker": 4, "clock24": 5, "resampler": 6, "lba48": 7, "sysinfo": 8} {
		if f, ok := m.Feature(name); !ok || f.Bit != bit {
			t.Errorf("%s: bit %d, want %d", name, f.Bit, bit)
		}
	}
	if m.Variants["demo"].Bit != 12 || m.Flags["high"].Bit != 9 || m.Flags["debug"].Bit != 10 ||
		m.Flags["btlog"].Bit != 11 {
		t.Errorf("variant / flag bits: %+v %+v", m.Variants, m.Flags)
	}
}

func TestManifestBitsMustBeDistinct(t *testing.T) {
	m := Manifest{Features: []Feature{{Name: "a", Bit: 1}, {Name: "b", Bit: 1}}}
	if err := m.checkBits(); err == nil {
		t.Fatal("two features on one bit")
	}
	m = Manifest{Features: []Feature{{Name: "a", Bit: 0}}, Flags: map[string]Flag{"x": {Bit: 31}}}
	if err := m.checkBits(); err == nil {
		t.Fatal("bit 31: the firmware writes the mask signed")
	}
}
