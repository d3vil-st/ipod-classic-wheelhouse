// SPDX-License-Identifier: GPL-3.0-or-later

package bundle

import "testing"

func TestCompareVersions(t *testing.T) {
	for _, c := range []struct {
		a, b  string
		order int
		ok    bool
	}{
		{"v0.2.0", "v0.2.1", -1, true},
		{"v0.2.1", "v0.2.0", 1, true},
		{"v0.2.0", "v0.2.0", 0, true},
		{"v0.9.0", "v0.10.0", -1, true}, // semver, not text
		{"v1.0.0", "v0.99.99", 1, true},
		// A development build is never ordered: it is "different".
		{"v0.2.1+dev-1a2b3c4", "v0.2.0", 0, false},
		{"v0.2.0", "v0.2.1+dev-1a2b3c4", 0, false},
		{"v0.2.1+dev-1a2b3c4", "v0.2.1+dev-1a2b3c4", 0, false},
		{"v0.2.1+dev-1a2b3c4-dirty", "v0.3.0", 0, false},
		// Older development forms.
		{"v0.2.1-dev+1a2b3c4", "v0.2.0", 0, false},
		{"v0.1.1-58-g200348d", "v0.2.0", 0, false},
		{"v0.1.1", "v0.2.0", -1, true},
		{"0.2.0", "v0.2.0", 0, false},
		{"v0.2", "v0.2.0", 0, false},
		{"v0.2.0-rc1", "v0.2.0", 0, false},
		{"1683abb4", "1683abb4", 0, false},
		{"unversioned", "v0.1.1", 0, false},
		{"", "", 0, false},
	} {
		order, ok := CompareVersions(c.a, c.b)
		if order != c.order || ok != c.ok {
			t.Errorf("CompareVersions(%q, %q) = %d, %v; want %d, %v", c.a, c.b, order, ok, c.order, c.ok)
		}
	}
	if !IsRelease("v0.2.0") || IsRelease("v0.2.1+dev-1a2b3c4") || IsRelease("v99999999999999999999.0.0") {
		t.Error("IsRelease")
	}
}

func TestDevelopmentBuilds(t *testing.T) {
	for _, c := range []struct{ v, commit string }{
		{"v0.1.2+dev-1b4e264", "1b4e264"},
		{"v0.1.2+dev-1b4e264-dirty", "1b4e264-dirty"},
		{"v0.2.0", ""},
		{"v0.2.1-dev+1a2b3c4", ""}, // the form before: not recognised
		{"v0.1.1-58-g200348d", ""},
		{"v0.1.2+dev-", ""},
		{"v0.1.2+dev-XYZ1234", ""},
		{"v0.1.2+dev-1b4e264-clean", ""},
		{"unversioned", ""},
	} {
		commit, ok := DevCommit(c.v)
		if commit != c.commit || ok != (c.commit != "") || IsDevelopment(c.v) != ok {
			t.Errorf("DevCommit(%q) = %q, %v; want %q", c.v, commit, ok, c.commit)
		}
	}
}

func TestParseSysInfoKey(t *testing.T) {
	for _, c := range []struct {
		value, version string
		mask           uint64
		hasMask, ok    bool
	}{
		{"v0.2.0+318", "v0.2.0", 318, true, true},
		{"v0.1.2+272+dev-1b4e264", "v0.1.2+dev-1b4e264", 272, true, true},
		{"v0.1.2+272+dev-1b4e264-dirty", "v0.1.2+dev-1b4e264-dirty", 272, true, true},
		{"v0.2.0+0", "v0.2.0", 0, true, true},
		{"v0.2.0", "v0.2.0", 0, false, true}, // the version alone: features unknown
		// Malformed: a custom build of unknown features.
		{"", "", 0, false, false},
		{"0.2.0+318", "", 0, false, false},
		{"v0.2+318", "", 0, false, false},
		{"v0.2.0-rc1+318", "", 0, false, false},
		{"v0.2.0+", "", 0, false, false},
		{"v0.2.0+-1", "", 0, false, false},
		{"v0.2.0+0x13e", "", 0, false, false},
		{"v0.2.0+99999999999", "", 0, false, false},
		{"v0.2.0+318+rc1", "", 0, false, false},
		{"v0.2.0+318+dev-", "", 0, false, false},
		{"v0.2.0+318+dev-1b4e264+x", "", 0, false, false},
		{"v0.2.1-dev+1a2b3c4", "", 0, false, false},
		{"unversioned+272", "", 0, false, false},
	} {
		version, mask, hasMask, ok := ParseSysInfoKey(c.value)
		if version != c.version || mask != c.mask || hasMask != c.hasMask || ok != c.ok {
			t.Errorf("ParseSysInfoKey(%q) = %q, %d, %v, %v; want %q, %d, %v, %v", c.value,
				version, mask, hasMask, ok, c.version, c.mask, c.hasMask, c.ok)
		}
	}
}

func TestAlwaysOn(t *testing.T) {
	m := Features()
	for _, c := range []struct{ fw, spec, want string }{
		{"2.0.4", "bt+formats", "bt+formats+sysinfo"},
		{"2.0.4", "core", "sysinfo"},
		{"2.0.4", "full", "albumyear+ble+clicker+clock24+formats+simpleiap+sysinfo+usbdac+waveform"},
		{"2.0.4", "bt+demo", "bt+sysinfo+demo"},
		{"1.1.2", "full", "albumyear+ble+clicker+clock24+formats+lba48+simpleiap+sysinfo+usbdac+waveform"},
	} {
		if got, err := m.Resolve(c.fw, c.spec); err != nil || got != c.want {
			t.Errorf("Resolve(%s, %q) = %q, %v; want %q", c.fw, c.spec, got, err, c.want)
		}
	}
	for _, f := range m.Choosable("2.0.4") {
		if f.Name == "sysinfo" {
			t.Fatal("sysinfo is offered as a choice")
		}
	}
}
