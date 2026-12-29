// SPDX-License-Identifier: GPL-3.0-or-later

package bundle

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// fatImage is a 16 MiB FAT16 volume made by mkfs.fat (2 KiB clusters, as
// bluewheel's tests/test_rsrc_volume.py makes it), or a skip without the
// FAT tools.
func fatImage(t *testing.T) (string, []byte) {
	t.Helper()
	for _, tool := range []string{"mkfs.fat", "fsck.fat", "mtype", "mdir"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s missing", tool)
		}
	}
	path := filepath.Join(t.TempDir(), "rsrc.fat")
	if err := os.WriteFile(path, make([]byte, 16<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("mkfs.fat", "-F", "16", "-s", "4", path).CombinedOutput(); err != nil {
		t.Fatalf("mkfs.fat: %v\n%s", err, out)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return path, data
}

// checkVolume writes volume back to path, has fsck.fat check it and
// mtype read each file back.
func checkVolume(t *testing.T, path string, volume []byte, files map[string][]byte) {
	t.Helper()
	if err := os.WriteFile(path, volume, 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("fsck.fat", "-n", path).CombinedOutput(); err != nil {
		t.Fatalf("fsck.fat: %v\n%s", err, out)
	}
	for name, want := range files {
		got, err := exec.Command("mtype", "-i", path, "::"+name).Output()
		if err != nil {
			t.Fatalf("mtype %s: %v", name, err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("%s reads back %d bytes, want %d", name, len(got), len(want))
		}
		back, err := ReadRsrcPathInSpan(volume, name, 0, len(volume))
		if err != nil || !bytes.Equal(back, want) {
			t.Fatalf("ReadRsrcPath %s: %v (%d bytes, want %d)", name, err, len(back), len(want))
		}
	}
}

func freeBytes(t *testing.T, volume []byte) int {
	v, err := openFatVolume(volume, 0, len(volume))
	if err != nil {
		t.Fatal(err)
	}
	free := 0
	for n := 2; n < v.clusters+2; n++ {
		if v.fatGet(n) == 0 {
			free += v.cluster
		}
	}
	return free
}

func TestAddRsrcPathDirectories(t *testing.T) {
	path, volume := fatImage(t)
	files := map[string][]byte{
		"plugins/simpleiap.bwp":               bytes.Repeat([]byte{7}, 200),
		"plugins/sysinfo.bwp":                 bytes.Repeat([]byte{0x5a}, 5000), // three clusters
		"plugins_of_another_kind/formats.bwp": []byte("off"),
		"plugins/empty.bwp":                   {},
	}
	for _, name := range slices.Sorted(func(yield func(string) bool) {
		for k := range files {
			if !yield(k) {
				return
			}
		}
	}) {
		if err := AddRsrcPathInSpan(volume, name, files[name], 0, len(volume)); err != nil {
			t.Fatal(err)
		}
	}
	checkVolume(t, path, volume, files)
	listing, err := exec.Command("mdir", "-i", path, "::").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, alias := range []string{"PLUGIN~1", "PLUGIN~2"} {
		if !strings.Contains(string(listing), alias) {
			t.Errorf("no %s in\n%s", alias, listing)
		}
	}
}

func TestAddRsrcPathReplaceFrees(t *testing.T) {
	path, volume := fatImage(t)
	one := bytes.Repeat([]byte{1}, 9000)
	if err := AddRsrcPathInSpan(volume, "plugins/a.bwp", one, 0, len(volume)); err != nil {
		t.Fatal(err)
	}
	checkVolume(t, path, volume, map[string][]byte{"plugins/a.bwp": one})
	free := freeBytes(t, volume)
	two := bytes.Repeat([]byte{2}, 100)
	if err := AddRsrcPathInSpan(volume, "plugins/a.bwp", two, 0, len(volume)); err != nil {
		t.Fatal(err)
	}
	checkVolume(t, path, volume, map[string][]byte{"plugins/a.bwp": two})
	if got := freeBytes(t, volume); got != free+4*2048 { // five clusters, now one
		t.Fatalf("free %d, want %d", got, free+4*2048)
	}
}

func TestAddRsrcPathDirectoryGrows(t *testing.T) {
	path, volume := fatImage(t)
	files := map[string][]byte{}
	for i := range 40 { // three entries each: more than a cluster's 64
		name := "plugins/plugin_number_" + string(rune('0'+i/10)) + string(rune('0'+i%10)) + ".bwp"
		files[name] = bytes.Repeat([]byte{byte(i)}, i+1)
		if err := AddRsrcPathInSpan(volume, name, files[name], 0, len(volume)); err != nil {
			t.Fatal(err)
		}
	}
	checkVolume(t, path, volume, files)
}

func TestAddRsrcPathRefusesAFileAsDirectory(t *testing.T) {
	_, volume := fatImage(t)
	if err := AddRsrcPathInSpan(volume, "plugins", []byte("x"), 0, len(volume)); err != nil {
		t.Fatal(err)
	}
	if err := AddRsrcPathInSpan(volume, "plugins/a.bwp", []byte("y"), 0, len(volume)); err == nil {
		t.Fatal("wrote into a file as a directory")
	}
	if err := AddRsrcPathInSpan(volume, "a//b", []byte("y"), 0, len(volume)); err == nil {
		t.Fatal("took an empty path part")
	}
}

// testPlugins is a base recipe's plugins as bluewheel lists them, in load
// order.
func testPlugins() *Plugins {
	glyphs := &MSECJKGlyphs{FontTemplate: "Resources/Fonts/CJK{ppem}.ttf", Ppems: []int{16, 11}}
	data := func(s string) []byte { return []byte(s) }
	return &Plugins{Directory: "plugins", Suffix: ".bwp", StoreOffset: 0x2000, Files: []Plugin{
		{Name: "plugins", Bit: 18, Always: true, Data: data("P")},
		{Name: "debug", Bit: 10, Debug: true, Data: data("D")},
		{Name: "clicker", Bit: 4, Data: data("C"), Sidecar: data("c")},
		{Name: "bt", Bit: 0, CJKGlyphs: glyphs, Data: data("B"), Sidecar: data("b")},
		{Name: "ble", Bit: 1, InsteadOf: "bt", CJKGlyphs: glyphs, Data: data("L")},
		{Name: "usbmode", Bit: 20, Shared: true, Data: data("U")},
		{Name: "usbdac", Bit: 15, Requires: []string{"usbmode"}, Data: data("A")},
		{Name: "sysinfo", Bit: 8, Always: true, Data: data("S")},
	}}
}

func TestPluginsSelect(t *testing.T) {
	p := testPlugins()
	for _, c := range []struct {
		chosen []string
		want   string
		err    string
	}{
		{nil, "sysinfo", ""}, // the Plugins menu is opt-in
		{[]string{"usbdac", "clicker"}, "clicker+usbmode+usbdac+sysinfo", ""},
		{[]string{"bt", "bt"}, "bt+sysinfo", ""},
		{[]string{"bt", "plugins"}, "plugins+bt+sysinfo", ""},
		{[]string{"bt", "ble"}, "", "one of the two"},
		{[]string{"usbmode"}, "", "with the plugins that need it"},
		{[]string{"resampler"}, "", `no plugin "resampler"`},
	} {
		got, err := p.Select(c.chosen)
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("Select(%v) = %v, %v; want error %q", c.chosen, got, err, c.err)
			}
			continue
		}
		if err != nil || strings.Join(got, "+") != c.want {
			t.Errorf("Select(%v) = %v, %v; want %s", c.chosen, got, err, c.want)
		}
	}
}

func TestPluginsFilesFor(t *testing.T) {
	p := testPlugins()
	names := func(sel []string) string {
		var out []string
		for _, f := range p.FilesFor(sel) {
			out = append(out, f.Path)
		}
		return strings.Join(out, " ")
	}
	sel, _ := p.Select([]string{"bt", "clicker", "plugins"})
	if got := names(sel); got != "plugins/plugins.bwp plugins/clicker.bwp plugins/bt.bwp plugins/sysinfo.bwp" {
		t.Errorf("no debug: %s", got)
	}
	sel, _ = p.Select([]string{"bt", "clicker", "debug", "plugins"})
	if got := names(sel); got != "plugins/plugins.bwp plugins/debug.bwp plugins/clicker.bwp "+
		"plugins/clicker-debug.bwp plugins/bt.bwp plugins/bt-debug.bwp plugins/sysinfo.bwp" {
		t.Errorf("debug: %s", got)
	}
	if got := p.Mask(sel); got != 1<<18|1<<10|1<<4|1<<0|1<<8 {
		t.Errorf("Mask = %#x", got)
	}
}

func TestResolveBase(t *testing.T) {
	for _, c := range []struct{ fw, spec, recipe, chosen, err string }{
		{"2.0.4", "base", "base", "", ""},
		{"2.0.4", "base+clicker+bt", "base", "clicker+bt", ""},
		{"1.1.2", "base+bt+lba48", "base+lba48", "bt", ""},
		{"1.1.2", "base+default", "base+lba48", "bt+clicker+clock24", ""},
		{"2.0.4", "base+full", "base", "albumyear+ble+clicker+clock24+formats+simpleiap+usbdac+waveform+badge+battery+remote+plugins", ""},
		{"2.0.4", "base+default", "base", "bt+clicker+clock24", ""}, // no Plugins menu: opt-in
		{"2.0.4", "base+lba48", "", "", "not available on firmware 2.0.4"},
		{"2.0.4", "base++bt", "", "", "empty part"},
		// The Classic's feature-set names install as plugins.
		{"2.0.4", "bt+clicker+sysinfo", "base", "bt+clicker", ""},
		{"1.1.2", "bt+clicker+clock24+lba48+sysinfo", "base+lba48", "bt+clicker+clock24", ""},
		{"2.0.4", "", "base", "bt+clicker+clock24", ""},
		{"2.0.4", "core", "base", "", ""},
		{"2.0.4", "bt+resampler", "base", "bt", ""},
		{"2.0.4", "resampler", "base", "resampler", ""}, // Select refuses it
		{"2.0.4", "bt+demo", "base+demo", "bt", ""},
		{"1.1.2", "base+demo+lba48+ble", "base+lba48+demo", "ble", ""},
		{"2.0.4", "clicker+demo", "", "", "demo needs one of"},
		// The iPod with video's base (bluewheel v1.4.0), wheelhouse's presets.
		{"1.3", "", "base", "bt+clicker", ""},
		{"1.3", "default", "base", "bt+clicker", ""},
		{"1.3", "full", "base", "albumyear+badge+battery+bt+clicker+formats+nowplaying+plugins+rating+remote+waveform", ""},
		{"1.3", "full+demo", "base+demo", "albumyear+badge+battery+bt+clicker+formats+nowplaying+plugins+rating+remote+waveform", ""},
		{"1.3", "base+rating+nowplaying", "base", "rating+nowplaying", ""},
		{"1.3", "lba48", "", "", "not available on firmware 1.3"},
	} {
		recipe, chosen, err := ResolveBase(c.fw, c.spec)
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("ResolveBase(%s, %s) = %s, %v, %v; want error %q", c.fw, c.spec, recipe, chosen, err, c.err)
			}
			continue
		}
		if err != nil || recipe != c.recipe || strings.Join(chosen, "+") != c.chosen {
			t.Errorf("ResolveBase(%s, %s) = %s, %v, %v; want %s, %s", c.fw, c.spec, recipe, chosen, err,
				c.recipe, c.chosen)
		}
	}
}

func TestInstallName(t *testing.T) {
	lr := &LoadedRecipe{Firmware: "1.1.2", Profile: "base+lba48", Plugins: testPlugins()}
	if got := lr.InstallName(); got != "base+lba48" {
		t.Errorf("no selection: %s", got)
	}
	if err := lr.SelectSpec("base+lba48+usbdac+bt"); err != nil {
		t.Fatal(err)
	}
	if got := lr.InstallName(); got != "base+lba48+bt+usbdac" {
		t.Errorf("InstallName = %s", got)
	}
	if err := lr.SelectSpec("base+lba48+bt+plugins"); err != nil || lr.InstallName() != "base+lba48+bt+plugins" {
		t.Errorf("with the Plugins menu: %s, %v", lr.InstallName(), err)
	}
	if err := lr.SelectSpec("base+bt"); err == nil {
		t.Error("base+bt took the base+lba48 recipe")
	}
}

// TestOwnFullPresetIsEveryPlugin: wheelhouse's own full preset is every
// plugin its firmware's embedded base offers but the developers'.
func TestOwnFullPresetIsEveryPlugin(t *testing.T) {
	for fw, full := range ownPresets[FullProfile] {
		if !UsesPlugins(fw) {
			t.Logf("%s: no embedded base", fw)
			continue
		}
		var want []string
		for _, p := range EmbeddedPlugins(fw, BaseProfile).Choosable() {
			if !slices.Contains(DeveloperPlugins, p.Name) {
				want = append(want, p.Name)
			}
		}
		slices.Sort(want)
		if got := slices.Sorted(slices.Values(full)); !slices.Equal(got, want) {
			t.Errorf("full on %s = %v; its base offers %v", fw, got, want)
		}
		// What a front end offers there installs, all of it at once too.
		var offered []string
		for _, f := range InstallFeatures(fw) {
			offered = append(offered, f.Name)
		}
		if err := CheckInstall(fw, offered, []string{"demo"}); err != nil {
			t.Errorf("everything offered on %s (%v): %v", fw, offered, err)
		}
	}
}

func TestKeepOff(t *testing.T) {
	for _, c := range []struct {
		spec string
		off  uint64
		kept string
		mask uint64
	}{
		// With the Plugins menu: what was off and goes there again.
		{"base+plugins+clicker+bt", 1<<4 | 1<<15, "clicker", 1 << 4},
		{"base+plugins+clicker", 1 << 0, "", 0}, // bt left out: its bit goes
		{"base+plugins+clicker", 1<<18 | 1<<8, "", 0},
		// Without it every plugin is on.
		{"base+clicker+bt", 1 << 4, "", 0},
	} {
		lr := &LoadedRecipe{Firmware: "2.0.4", Profile: "base", Plugins: testPlugins()}
		if err := lr.SelectSpec(c.spec); err != nil {
			t.Fatal(err)
		}
		kept, err := lr.KeepOff(c.off)
		if err != nil || strings.Join(kept, "+") != c.kept || lr.Off != c.mask {
			t.Errorf("%s, off %#x: kept %v (%#x), %v; want %s (%#x)", c.spec, c.off, kept, lr.Off, err, c.kept, c.mask)
		}
	}
	if got := Features().IdleName(1<<4 | 1<<13); got != "clicker+rating" {
		t.Errorf("IdleName = %q", got)
	}
	if got := Features().IdleName(0); got != "" {
		t.Errorf("IdleName(0) = %q", got)
	}
}
