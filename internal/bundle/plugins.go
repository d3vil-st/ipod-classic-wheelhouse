// SPDX-License-Identifier: GPL-3.0-or-later

package bundle

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"slices"
	"sort"
	"strings"
)

// PluginsSchemaV1 is the schema of a base recipe's `plugins` entry
// (bluewheel build.py plugins_manifest).
const PluginsSchemaV1 = "bluewheel-plugins-v1"

// BaseProfile is the profile of the plugins' base: one firmware per iPod
// firmware that loads the features from files (plugins) on its rsrc volume.
// Its recipes are "base" and "base+<addon>" ("base+lba48" on 1.1.2 and 2.0.1).
const BaseProfile = "base"

// pluginsFile is the JSON shape of a base recipe's `plugins`.
type pluginsFile struct {
	Schema    string `json:"schema"`
	Directory string `json:"directory"`
	Suffix    string `json:"suffix"`
	Store     struct {
		Offset  uint32 `json:"offset"`
		Version int    `json:"version"`
	} `json:"store"`
	SafeFile string           `json:"safe_file"`
	Files    []pluginFileJSON `json:"files"`
}

type pluginBlobJSON struct {
	Blob   string `json:"blob"`
	Size   int    `json:"size"`
	SHA256 string `json:"sha256"`
	RAM    int    `json:"ram"`
}

type pluginFileJSON struct {
	Name        string           `json:"name"`
	Bit         int              `json:"bit"`
	Title       string           `json:"title"`
	Description string           `json:"description"`
	Always      bool             `json:"always"`
	Debug       bool             `json:"debug"`
	Shared      bool             `json:"shared"`
	Requires    []string         `json:"requires"`
	InsteadOf   string           `json:"instead_of"`
	CJKGlyphs   *recipeCJKGlyphs `json:"cjk_glyphs"`
	pluginBlobJSON
	Sidecar *pluginBlobJSON `json:"sidecar"`
}

// Plugins is a base recipe's plugins, their files loaded and checked.
type Plugins struct {
	Directory   string // on the rsrc volume: "plugins"
	Suffix      string // ".bwp"
	StoreOffset uint32 // where in the bundle the store's record goes
	SafeFile    string // the music partition's file that starts the iPod with no plugin
	Files       []Plugin
}

// Plugin is one plugin of a base recipe, in load order.
type Plugin struct {
	Name        string
	Bit         int // its bit in sysinfo's Bluewheel and BluewheelInstalled masks
	Title       string
	Description string
	Always      bool     // a system plugin: on the iPod with every base install
	Debug       bool     // the debug switch: the sidecars go with it
	Shared      bool     // there for the plugins that require it, no choice of its own
	Requires    []string // put on the iPod with it
	InsteadOf   string   // the plugin it stands in for: one of the two
	CJKGlyphs   *MSECJKGlyphs
	Data        []byte
	RAM         int    // what it takes of OSOS's heap while loaded
	Sidecar     []byte // its debug file, nil without one
	SidecarRAM  int
}

// Plugin returns the plugin called name.
func (p *Plugins) Plugin(name string) (Plugin, bool) {
	for _, f := range p.Files {
		if f.Name == name {
			return f, true
		}
	}
	return Plugin{}, false
}

// Choosable is what an install offers: every plugin but the system ones and
// those only there for others.
func (p *Plugins) Choosable() []Plugin {
	var out []Plugin
	for _, f := range p.Files {
		if (!f.Always || slices.Contains(OptInPlugins, f.Name)) && !f.Shared {
			out = append(out, f)
		}
	}
	return out
}

// loadPlugins parses a base recipe's `plugins` and reads its blobs.
func loadPlugins(pf *pluginsFile, read func(string) ([]byte, error)) (*Plugins, error) {
	if pf.Schema != PluginsSchemaV1 {
		return nil, fmt.Errorf("plugins: schema %q not supported (want %q)", pf.Schema, PluginsSchemaV1)
	}
	if pf.Directory == "" || strings.ContainsAny(pf.Directory, "/\\") || pf.Suffix == "" {
		return nil, fmt.Errorf("plugins: directory %q, suffix %q", pf.Directory, pf.Suffix)
	}
	if pf.Store.Version != 1 {
		return nil, fmt.Errorf("plugins: store version %d not supported", pf.Store.Version)
	}
	blob := func(name string, b pluginBlobJSON) ([]byte, error) {
		data, err := read(b.Blob)
		if err != nil {
			return nil, fmt.Errorf("plugins: %s: %w", name, err)
		}
		if len(data) != b.Size {
			return nil, fmt.Errorf("plugins: %s is %d bytes; recipe says %d", name, len(data), b.Size)
		}
		if b.SHA256 == "" {
			return nil, fmt.Errorf("plugins: %s has no sha256", name)
		}
		if err := checkSHA("plugins: "+name, data, b.SHA256); err != nil {
			return nil, err
		}
		return data, nil
	}
	out := &Plugins{Directory: pf.Directory, Suffix: pf.Suffix, StoreOffset: pf.Store.Offset,
		SafeFile: pf.SafeFile}
	names, bits := map[string]bool{}, map[int]string{}
	for _, f := range pf.Files {
		if f.Name == "" || strings.ContainsAny(f.Name, "/\\.+") || names[f.Name] {
			return nil, fmt.Errorf("plugins: bad or repeated name %q", f.Name)
		}
		if other, ok := bits[f.Bit]; ok || f.Bit < 0 || f.Bit > 30 {
			return nil, fmt.Errorf("plugins: %s: bit %d (%s has it)", f.Name, f.Bit, other)
		}
		names[f.Name], bits[f.Bit] = true, f.Name
		p := Plugin{Name: f.Name, Bit: f.Bit, Title: f.Title, Description: f.Description,
			Always: f.Always, Debug: f.Debug, Shared: f.Shared,
			Requires: append([]string(nil), f.Requires...), InsteadOf: f.InsteadOf, RAM: f.RAM}
		if f.CJKGlyphs != nil {
			p.CJKGlyphs = &MSECJKGlyphs{FontTemplate: f.CJKGlyphs.Font,
				Ppems: append([]int(nil), f.CJKGlyphs.Ppems...)}
		}
		var err error
		if p.Data, err = blob(f.Name, f.pluginBlobJSON); err != nil {
			return nil, err
		}
		if f.Sidecar != nil {
			if p.Sidecar, err = blob(f.Name+"-debug", *f.Sidecar); err != nil {
				return nil, err
			}
			p.SidecarRAM = f.Sidecar.RAM
		}
		out.Files = append(out.Files, p)
	}
	for _, f := range out.Files {
		for _, r := range append(slices.Clone(f.Requires), f.InsteadOf) {
			if r != "" && !names[r] {
				return nil, fmt.Errorf("plugins: %s names %s, which the recipe does not have", f.Name, r)
			}
		}
	}
	return out, nil
}

// Select resolves what the user chose (plugin names) into what goes onto
// the iPod, in load order: the system plugins, the chosen ones and what
// they require. It refuses a name the recipe does not have, a shared or
// system plugin named on its own, and a plugin with the one it stands in
// for.
func (p *Plugins) Select(chosen []string) ([]string, error) {
	on := map[string]bool{}
	for _, f := range p.Files {
		if f.Always && !slices.Contains(OptInPlugins, f.Name) {
			on[f.Name] = true
		}
	}
	for _, name := range chosen {
		f, ok := p.Plugin(name)
		switch {
		case !ok:
			var names []string
			for _, c := range p.Choosable() {
				names = append(names, c.Name)
			}
			return nil, fmt.Errorf("no plugin %q (plugins: %s)", name, strings.Join(names, ", "))
		case f.Shared:
			return nil, fmt.Errorf("plugin %s goes onto the iPod with the plugins that need it", name)
		}
		on[name] = true
	}
	for _, f := range p.Files {
		if on[f.Name] {
			for _, r := range f.Requires {
				on[r] = true
			}
		}
	}
	var out []string
	for _, f := range p.Files {
		if on[f.Name] {
			if f.InsteadOf != "" && on[f.InsteadOf] {
				return nil, fmt.Errorf("%s is %s and more: an iPod gets one of the two", f.Name, f.InsteadOf)
			}
			out = append(out, f.Name)
		}
	}
	return out, nil
}

// PluginFile is one file a plugin install writes into the rsrc volume.
type PluginFile struct {
	Path string // on the rsrc volume: "plugins/bt.bwp"
	Data []byte
}

// FilesFor is what the selection (Select's) writes into the rsrc volume,
// in order: each plugin's file, then its sidecar when the debug plugin is
// among them (bluewheel build.py's order).
func (p *Plugins) FilesFor(selected []string) []PluginFile {
	debug := false
	for _, f := range p.Files {
		if f.Debug && slices.Contains(selected, f.Name) {
			debug = true
		}
	}
	var out []PluginFile
	for _, f := range p.Files {
		if !slices.Contains(selected, f.Name) {
			continue
		}
		out = append(out, PluginFile{Path: p.Directory + "/" + f.Name + p.Suffix, Data: f.Data})
		if debug && f.Sidecar != nil {
			out = append(out, PluginFile{Path: p.Directory + "/" + f.Name + "-debug" + p.Suffix,
				Data: f.Sidecar})
		}
	}
	return out
}

// Mask is the bits of the selection, as sysinfo's BluewheelInstalled has
// them.
func (p *Plugins) Mask(selected []string) uint64 {
	var mask uint64
	for _, f := range p.Files {
		if slices.Contains(selected, f.Name) {
			mask |= 1 << f.Bit
		}
	}
	return mask
}

// The plugins' store record (bluewheel src/core/plugin.h, toolkit/plugin.py
// STORE and pack_store): 'BWST', its version and its size (two u16), the
// mask of the switched-off plugins' bits, the watchdog's flags and the
// CRC-32 (zlib's) of the 16 bytes before it, all little-endian. On the
// iPod with video it is in the firmware partition, at the recipe's
// store offset, and every flash writes it.
const (
	storeMagic   = 0x54535742 // 'BWST'
	storeVersion = 1
	// StoreRecordSize is the record's size in bytes.
	StoreRecordSize = 20
)

// PackStore is the store's record with the plugins of the bits in
// disabled switched off and the watchdog's flags clear.
func PackStore(disabled uint32) []byte {
	b := make([]byte, StoreRecordSize)
	binary.LittleEndian.PutUint32(b[0:], storeMagic)
	binary.LittleEndian.PutUint16(b[4:], storeVersion)
	binary.LittleEndian.PutUint16(b[6:], StoreRecordSize)
	binary.LittleEndian.PutUint32(b[8:], disabled)
	binary.LittleEndian.PutUint32(b[16:], crc32.ChecksumIEEE(b[:16]))
	return b
}

// IsStoreRecord reports whether b starts with a store record's magic:
// the store is ours (valid or not).
func IsStoreRecord(b []byte) bool {
	return len(b) >= 4 && binary.LittleEndian.Uint32(b) == storeMagic
}

// ParseStore reads the record at the start of b: the switched-off
// plugins' bits, and ok false unless it is a valid record of this
// version (the loader takes anything else as none switched off).
func ParseStore(b []byte) (disabled uint32, ok bool) {
	if len(b) < StoreRecordSize || !IsStoreRecord(b) ||
		binary.LittleEndian.Uint16(b[4:]) != storeVersion ||
		binary.LittleEndian.Uint16(b[6:]) != StoreRecordSize ||
		binary.LittleEndian.Uint32(b[16:]) != crc32.ChecksumIEEE(b[:16]) {
		return 0, false
	}
	return binary.LittleEndian.Uint32(b[8:]), true
}

// storeBytes is the span of the bundle the plugins' store owns (bluewheel
// toolkit/plugin.py STORE_BYTES): zero in a bundle, which means no plugin
// switched off; a record there when the install keeps some off
// (LoadedRecipe.Off; seed_store).
const storeBytes = 0x1000

// checkStore is bluewheel's seed_store with nothing switched off: the
// span is zero and the bundle's header covers it.
func (p *Plugins) checkStore(mse []byte) error {
	at := int(p.StoreOffset)
	if at <= 0 || at+storeBytes > len(mse) {
		return fmt.Errorf("plugins: store at %#x is outside the bundle", at)
	}
	if slices.ContainsFunc(mse[at:at+storeBytes], func(b byte) bool { return b != 0 }) {
		return fmt.Errorf("plugins: the bundle is not empty at %#x, where the plugins' store goes", at)
	}
	if !bytes.Equal(mse[0x100:0x104], []byte("]ih[")) ||
		int(binary.LittleEndian.Uint32(mse[0x104:0x108])) < at+storeBytes {
		return fmt.Errorf("plugins: the bundle's header is not the one the plugins' store was placed by")
	}
	return nil
}

// applyPlugins writes the selection's files into the bundle's rsrc volume
// and reads each one back, writes the store's record when the plugins of
// the bits in off go there switched off (bluewheel seed_store), then
// returns the CJK glyph ops its plugins need.
func (p *Plugins) applyPlugins(mse []byte, selected []string, off uint64) ([]*MSECJKGlyphs, error) {
	if err := p.checkStore(mse); err != nil {
		return nil, err
	}
	for _, f := range p.FilesFor(selected) {
		if err := AddRsrcPath(mse, f.Path, f.Data); err != nil {
			return nil, fmt.Errorf("plugins: %s: %w", f.Path, err)
		}
	}
	for _, f := range p.FilesFor(selected) {
		back, err := ReadRsrcPath(mse, f.Path)
		if err != nil || !bytes.Equal(back, f.Data) {
			return nil, fmt.Errorf("plugins: %s does not read back from the rsrc volume (%v)", f.Path, err)
		}
	}
	if off != 0 {
		copy(mse[p.StoreOffset:], PackStore(uint32(off)))
	}
	var glyphs []*MSECJKGlyphs
	for _, f := range p.Files {
		if f.CJKGlyphs != nil && slices.Contains(selected, f.Name) {
			glyphs = append(glyphs, f.CJKGlyphs)
		}
	}
	return glyphs, nil
}

// selection is what an install of lr puts onto the iPod: Selected, or
// the system plugins alone.
func (lr *LoadedRecipe) selection() ([]string, error) {
	if lr.Selected != nil {
		return lr.Selected, nil
	}
	return lr.Plugins.Select(nil)
}

// RAM is what the selection takes of the iPod's RAM while loaded: each
// plugin's, and its sidecar's when the debug plugin is among them.
func (p *Plugins) RAM(selected []string) int {
	debug := slices.ContainsFunc(selected, func(name string) bool {
		f, ok := p.Plugin(name)
		return ok && f.Debug
	})
	total := 0
	for _, f := range p.Files {
		if slices.Contains(selected, f.Name) {
			total += f.RAM
			if debug && f.Sidecar != nil {
				total += f.SidecarRAM
			}
		}
	}
	return total
}

// CheckRAM refuses a selection that takes more than limit bytes of RAM
// (RAM); limit 0 is none (the Classic's plugins take OSOS's heap).
func (p *Plugins) CheckRAM(selected []string, limit int) error {
	if need := p.RAM(selected); limit > 0 && need > limit {
		return fmt.Errorf("the plugins chosen take %d KB of the iPod's RAM; it has %d KB for "+
			"them: choose fewer", (need+1023)/1024, limit/1024)
	}
	return nil
}

// addToRsrc writes the selection's files into a bare rsrc image (the iPod
// with video's) and reads each one back.
func (p *Plugins) addToRsrc(rsrc []byte, selected []string) error {
	for _, f := range p.FilesFor(selected) {
		if err := AddRsrcPathInSpan(rsrc, f.Path, f.Data, 0, len(rsrc)); err != nil {
			return fmt.Errorf("plugins: %s: %w", f.Path, err)
		}
	}
	for _, f := range p.FilesFor(selected) {
		back, err := ReadRsrcPathInSpan(rsrc, f.Path, 0, len(rsrc))
		if err != nil || !bytes.Equal(back, f.Data) {
			return fmt.Errorf("plugins: %s does not read back from the rsrc volume (%v)", f.Path, err)
		}
	}
	return nil
}

// KeepOff sets Off from off, the bits of the plugins switched off on the
// iPod (Settings › Plugins): those the install puts there again, when it
// puts the Plugins menu there too. Without the menu every plugin is on, as
// nothing on the iPod could switch one back on; a plugin new to the iPod
// is on, and one left out takes its bit with it. Returns the names kept
// off.
func (lr *LoadedRecipe) KeepOff(off uint64) ([]string, error) {
	lr.Off = 0
	if lr.Plugins == nil {
		return nil, nil
	}
	selected, err := lr.selection()
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(OptInPlugins, func(name string) bool { return slices.Contains(selected, name) }) {
		return nil, nil
	}
	var kept []string
	for _, f := range lr.Plugins.Files {
		if off&(1<<f.Bit) != 0 && slices.Contains(selected, f.Name) && !f.Always {
			lr.Off |= 1 << f.Bit
			kept = append(kept, f.Name)
		}
	}
	return kept, nil
}

// IdleName is what DecodeBase's idle says of an iPod whose plugins of the
// bits in off are on it but not loaded: their names joined by "+", "" for
// none.
func (m *Manifest) IdleName(off uint64) string {
	if off == 0 {
		return ""
	}
	var names []string
	for _, n := range strings.Split(m.DecodeProfile(off), "+") {
		if n != "core" {
			names = append(names, n)
		}
	}
	return strings.Join(names, "+")
}

// SelectionName is a base install's profile name: "base" and its addons,
// then the chosen plugins (no system or shared one), sorted, joined by "+"
// ("base+lba48+bt+clicker" is base+lba48 with bt and clicker).
func SelectionName(recipe string, chosen []string) string {
	chosen = slices.Clone(chosen)
	sort.Strings(chosen)
	return strings.Join(append([]string{recipe}, chosen...), "+")
}

// baseAddons are what a base has built in rather than as a plugin, each a
// recipe of its own ("base+lba48"): bluewheel build.py ADDONS. A disk
// driver patch has to be there before any file is read.
var baseAddons = []string{"lba48"}

// IsBaseSpec reports whether a profile names a base install: "base", or
// "base+" and its addons and plugins ("base+lba48+bt+clicker").
func IsBaseSpec(profile string) bool {
	return profile == BaseProfile || strings.HasPrefix(profile, BaseProfile+"+")
}

// ResolveBase splits a profile for fw into the base recipe it takes
// ("base", "base+lba48") and the plugins chosen (unchecked: Select checks
// them against the recipe). It takes a base install's profile
// ("base+lba48+bt+clicker") and a feature set's as the Classic's builds
// before the plugins were named ("bt+clicker+lba48+sysinfo", "core",
// "default", "full"; "" is the default preset): a preset stands for its
// features; an addon (lba48) picks its recipe; sysinfo, a system plugin,
// goes with every base install; the resampler lock comes with Bluetooth's
// plugins (alone it is no plugin, which Select says). A variant (demo)
// picks the base built so, after the addons: "base+lba48+demo".
func ResolveBase(fw, spec string) (recipe string, chosen []string, err error) {
	m := Features()
	parts := strings.Split(spec, "+")
	switch {
	case spec == "":
		parts = []string{m.DefaultFor(fw)}
	case IsBaseSpec(spec):
		parts = parts[1:]
	}
	var addons, variants []string
	for _, part := range parts {
		names := []string{part}
		if _, ok := m.Presets[part]; ok {
			if names = PresetPlugins(part, fw); names == nil {
				return "", nil, fmt.Errorf("no %s preset on firmware %s", part, fw)
			}
		}
		for _, p := range names {
			switch {
			case p == "":
				return "", nil, fmt.Errorf("profile %q has an empty part", spec)
			case p == "core" || p == "sysinfo":
			case m.Variants[p].NeedsAny != nil:
				if !slices.Contains(variants, p) {
					variants = append(variants, p)
				}
			case slices.Contains(baseAddons, p):
				if f, ok := m.Feature(p); ok && !slices.Contains(f.Firmwares, fw) {
					return "", nil, fmt.Errorf("%s is not available on firmware %s", p, fw)
				}
				if !slices.Contains(addons, p) {
					addons = append(addons, p)
				}
			case !slices.Contains(chosen, p):
				chosen = append(chosen, p)
			}
		}
	}
	// The resampler lock is Bluetooth's plugins' (bluewheel builds' excludes).
	if i := slices.Index(chosen, "resampler"); i >= 0 &&
		slices.ContainsFunc(m.Excludes["resampler"], func(f string) bool { return slices.Contains(chosen, f) }) {
		chosen = slices.Delete(chosen, i, i+1)
	}
	for _, v := range variants {
		if needs := m.Variants[v].NeedsAny; !slices.ContainsFunc(needs, func(f string) bool {
			return slices.Contains(chosen, f)
		}) {
			return "", nil, fmt.Errorf("%s needs one of %s", v, strings.Join(needs, ", "))
		}
	}
	sort.Strings(addons)
	sort.Strings(variants)
	return strings.Join(append(append([]string{BaseProfile}, addons...), variants...), "+"), chosen, nil
}

// PresetPlugins is what preset name takes on fw in a base install: the
// manifest's, and for full also the plugins it lists as flags
// (FullPlugins), unless wheelhouse has fw's full preset itself
// (ownPresets: every plugin already). nil when fw has no such preset.
func PresetPlugins(name, fw string) []string {
	names := Features().Preset(name, fw)
	if name == FullProfile && names != nil && ownPresets[FullProfile][fw] == nil {
		names = append(slices.Clone(names), FullPlugins...)
	}
	return names
}

// SelectSpec sets what a base recipe's install puts onto the iPod from a
// profile (ResolveBase), which must name this recipe.
func (lr *LoadedRecipe) SelectSpec(spec string) error {
	if lr.Plugins == nil {
		return fmt.Errorf("recipe %s/%s has no plugins", lr.Firmware, lr.Profile)
	}
	recipe, chosen, err := ResolveBase(lr.Firmware, spec)
	if err != nil {
		return err
	}
	if recipe != lr.Profile {
		return fmt.Errorf("%s is an install of %s, not of the recipe %s", spec, recipe, lr.Profile)
	}
	selected, err := lr.Plugins.Select(chosen)
	if err != nil {
		return err
	}
	if lr.IsPP() {
		if err := lr.Plugins.CheckRAM(selected, PPPluginRAM); err != nil {
			return err
		}
	}
	lr.Selected = selected
	return nil
}

// InstallName is what an install of lr is called: the recipe's profile,
// or for a base its recipe and the plugins chosen (SelectionName, no
// system or shared plugin).
func (lr *LoadedRecipe) InstallName() string {
	if lr.Plugins == nil {
		return lr.Profile
	}
	selected := lr.Selected
	if selected == nil {
		selected, _ = lr.Plugins.Select(nil)
	}
	var chosen []string
	for _, name := range selected {
		if f, ok := lr.Plugins.Plugin(name); ok && (!f.Always || slices.Contains(OptInPlugins, name)) && !f.Shared {
			chosen = append(chosen, name)
		}
	}
	return SelectionName(lr.Profile, chosen)
}

// basePluginsOnly are the plugins a base install puts on the iPod without
// being chosen: the system plugins but the opt-in ones, and what is only
// there for others (bluewheel PLUGINS' always and shared; the manifest
// names them as features and flags).
var basePluginsOnly = []string{"sysinfo", "usbmode", "statusbar"}

// DeveloperPlugins are the plugins of a base the command line offers, not
// the front ends: the debug pages.
var DeveloperPlugins = []string{"debug"}

// FullPlugins are what the full preset takes beyond the manifest's: the
// plugins it lists as flags (bluewheel's presets name features alone:
// Format badge, Battery percent, Screen sharing) and the opt-in system
// ones. Not in the default preset.
var FullPlugins = []string{"badge", "battery", "remote", "plugins"}

// pluginDescriptions are the front ends' words for a plugin where its
// recipe's speak of bluewheel's own tools.
var pluginDescriptions = map[string]string{
	"remote": "The iPod's screen and buttons in WheelHouse's iPod Screen window, over USB: " +
		"Settings › USB Mode › Screen Sharing (Screen on the iPod with video; the iPod is then no disk until it is set back to Disk).",
}

// OptInPlugins are the system plugins (bluewheel's always) an install puts
// on the iPod only when they are chosen: Settings › Plugins, which would
// otherwise add a row to every iPod's Settings. sysinfo, which the update
// check and the check after a flash read, always goes. The full preset
// takes them (ResolveBase); the default one does not.
var OptInPlugins = []string{"plugins"}

// DecodeBase names what an iPod with the plugins' base runs, from the
// sysinfo plugin's two keys: loaded, the Bluewheel key's mask (the loaded
// plugins and what the base has built in), and installed, BluewheelInstalled's
// (the plugins with a file on the iPod, loaded or not). The name is the
// base install's profile ("base+lba48+bt+clicker": the built-in addons from
// loaded, the chosen plugins from installed; ResolveBase takes it), and
// idle what is on the iPod but not loaded (switched off in Settings ›
// Plugins, or refused by the loader), "" for none. A bit this manifest
// doesn't name is "bit<n>", as DecodeProfile has it.
func (m *Manifest) DecodeBase(loaded, installed uint64) (name, idle string) {
	names := func(mask uint64) []string {
		if mask == 0 {
			return nil
		}
		return strings.Split(m.DecodeProfile(mask), "+")
	}
	var addons, variants, chosen []string
	for _, n := range names(loaded &^ installed) {
		switch {
		case slices.Contains(baseAddons, n):
			addons = append(addons, n)
		case m.Variants[n].NeedsAny != nil: // the base built so (base+demo)
			variants = append(variants, n)
		}
	}
	for _, n := range names(installed) {
		if n != "core" && !slices.Contains(basePluginsOnly, n) {
			chosen = append(chosen, n)
		}
	}
	sort.Strings(addons)
	sort.Strings(variants)
	sort.Strings(chosen)
	name = strings.Join(append(append(append([]string{BaseProfile}, addons...), variants...), chosen...), "+")
	return name, m.IdleName(installed &^ loaded)
}
