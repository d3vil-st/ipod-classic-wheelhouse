// SPDX-License-Identifier: GPL-3.0-or-later

package bundle

import (
	"encoding/json"
	"fmt"
	"maps"
	"math/bits"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/video"
	thirdparty "github.com/d3vil-st/ipod-classic-wheelhouse/third_party"
)

// Feature is one thing an install can add (bluewheel's FEATURES).
type Feature struct {
	Name        string   `json:"name"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Firmwares   []string `json:"firmwares"`
	Bit         int      `json:"bit"` // its bit in the bitmask of sysinfo's Bluewheel key (DecodeProfile)
}

// Variant is a build variant an install can ask for (demo).
type Variant struct {
	Description string   `json:"description"`
	NeedsAny    []string `json:"needs_any"`
	Bit         int      `json:"bit"`
}

// Flag is a part of a development build's name that is neither a feature
// nor a variant (bluewheel's --high, --debug, --bt-log): not offered, only
// decoded.
type Flag struct {
	Description string `json:"description"`
	Bit         int    `json:"bit"`
}

// Manifest is bluewheel's firmware/features.json: the features, and the
// rules any combination of them follows. Every valid combination is a
// recipe, named by its features in alphabetical order joined by "+"
// (none: "core"), plus "+demo" for the demo variant.
type Manifest struct {
	Schema   string                         `json:"schema"`
	Features []Feature                      `json:"features"`
	Groups   map[string][]string            `json:"groups"`   // at most one of each
	Excludes map[string][]string            `json:"excludes"` // left out with any of these
	Variants map[string]Variant             `json:"variants"`
	Flags    map[string]Flag                `json:"flags"`
	Presets  map[string]map[string][]string `json:"presets"` // name -> firmware -> features
}

var manifest = sync.OnceValues(func() (*Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(thirdparty.BluewheelFeatures, &m); err != nil {
		return nil, fmt.Errorf("bluewheel features.json: %w", err)
	}
	if m.Schema != "bluewheel-features-v1" {
		return nil, fmt.Errorf("bluewheel features.json: schema %q", m.Schema)
	}
	if err := m.checkBits(); err != nil {
		return nil, fmt.Errorf("bluewheel features.json: %w", err)
	}
	if !video.Support {
		m.withoutVideo()
	}
	for name, byFirmware := range ownPresets {
		if m.Presets[name] == nil {
			m.Presets[name] = map[string][]string{}
		}
		for fw, features := range byFirmware {
			m.Presets[name][fw] = features
		}
	}
	return &m, nil
})

// ownPresets are wheelhouse's presets where bluewheel's are those of
// builds it no longer makes: bluewheel v1.4.0 has the iPod with video's
// feature sets' "full" (seven features) and no "default" for 1.3. On 1.3
// "full" is every plugin of its base but the developers' (the Plugins
// menu included, so ResolveBase adds no FullPlugins there), "default"
// the Classic's without the 24-hour clock 1.3 doesn't have.
var ownPresets = map[string]map[string][]string{
	DefaultProfile: {"1.3": {"bt", "clicker"}},
	FullProfile: {"1.3": {"albumyear", "badge", "battery", "bt", "clicker", "formats",
		"nowplaying", "plugins", "rating", "waveform"}},
}

// withoutVideo takes what bluewheel says of the iPod Video out of the
// descriptions, for a build without it (package video): "… decoded on its
// audio DSP. On the iPod Video: FLAC." loses its last sentence.
func (m *Manifest) withoutVideo() {
	for i := range m.Features {
		m.Features[i].Description = withoutVideo(m.Features[i].Description)
	}
	for name, v := range m.Variants {
		v.Description = withoutVideo(v.Description)
		m.Variants[name] = v
	}
	for name, f := range m.Flags {
		f.Description = withoutVideo(f.Description)
		m.Flags[name] = f
	}
}

// withoutVideo is s without its sentences that name the iPod Video, and
// without a "(iPod Video)" aside.
func withoutVideo(s string) string {
	s = strings.ReplaceAll(s, " (iPod Video)", "")
	var keep []string
	for _, sentence := range strings.SplitAfter(s, ". ") {
		if !strings.Contains(sentence, "iPod Video") {
			keep = append(keep, sentence)
		}
	}
	return strings.TrimSpace(strings.Join(keep, ""))
}

// checkBits: every feature, variant and flag has its own bit, one of 0..30
// (the firmware writes the mask with a signed 32-bit %d).
func (m *Manifest) checkBits() error {
	seen := map[int]string{}
	add := func(name string, bit int) error {
		if bit < 0 || bit > 30 {
			return fmt.Errorf("%s: bit %d", name, bit)
		}
		if other, ok := seen[bit]; ok {
			return fmt.Errorf("%s and %s share bit %d", other, name, bit)
		}
		seen[bit] = name
		return nil
	}
	for _, f := range m.Features {
		if err := add(f.Name, f.Bit); err != nil {
			return err
		}
	}
	for _, names := range []map[string]int{variantBits(m.Variants), flagBits(m.Flags)} {
		for _, name := range slices.Sorted(maps.Keys(names)) {
			if err := add(name, names[name]); err != nil {
				return err
			}
		}
	}
	return nil
}

func variantBits(vs map[string]Variant) map[string]int {
	out := map[string]int{}
	for name, v := range vs {
		out[name] = v.Bit
	}
	return out
}

func flagBits(fs map[string]Flag) map[string]int {
	out := map[string]int{}
	for name, f := range fs {
		out[name] = f.Bit
	}
	return out
}

// DecodeProfile turns the bitmask in sysinfo's Bluewheel key, the second
// field (ParseSysInfoKey; one bit per feature, variant and flag, as
// features.json lists them), into the build's name: the features
// in alphabetical order joined by "+", then the variants and flags in bit
// order ("core" for no feature), as bluewheel names its builds. A bit this
// manifest doesn't list (a newer bluewheel's feature) becomes "bit<n>", so
// the name matches no recipe here and the build counts as one wheelhouse
// doesn't have (compared by version), never as Apple's firmware.
func (m *Manifest) DecodeProfile(mask uint64) string {
	byBit := map[int]string{}
	for _, f := range m.Features {
		byBit[f.Bit] = f.Name
	}
	rest := map[int]string{}
	for name, bit := range variantBits(m.Variants) {
		rest[bit] = name
	}
	for name, bit := range flagBits(m.Flags) {
		rest[bit] = name
	}
	var features, tail []string
	for mask != 0 {
		bit := bits.TrailingZeros64(mask)
		mask &^= 1 << bit
		switch {
		case byBit[bit] != "":
			features = append(features, byBit[bit])
		case rest[bit] != "":
			tail = append(tail, rest[bit])
		default:
			tail = append(tail, "bit"+strconv.Itoa(bit))
		}
	}
	sort.Strings(features)
	if len(features) == 0 {
		features = []string{"core"}
	}
	return strings.Join(append(features, tail...), "+")
}

// ProfileMask is DecodeProfile's inverse: a build's name as the bitmask
// bluewheel reports; false when a part has no bit here.
func (m *Manifest) ProfileMask(name string) (uint64, bool) {
	var mask uint64
	for _, part := range strings.Split(name, "+") {
		var bit int
		if f, ok := m.Feature(part); ok {
			bit = f.Bit
		} else if v, ok := m.Variants[part]; ok {
			bit = v.Bit
		} else if f, ok := m.Flags[part]; ok {
			bit = f.Bit
		} else if part == "core" {
			continue
		} else {
			return 0, false
		}
		mask |= 1 << bit
	}
	return mask, true
}

// AlwaysOn are features every wheelhouse install carries, where the
// firmware has them, without offering a choice: sysinfo, so the iPod names
// its build to a connected computer, the install can check it started that
// build, and the next run can tell the bootloader is patched (the Classic)
// and whether an update is available. The Classic firmwares and the 5.5G's
// 1.3 have it (bluewheel's features.json).
var AlwaysOn = []string{"sysinfo"}

// Features returns the manifest (embedded from the bluewheel submodule).
func Features() *Manifest {
	m, err := manifest()
	if err != nil {
		panic(err) // a build input, checked by the tests
	}
	return m
}

// For lists the features available on fw, in the manifest's order.
func (m *Manifest) For(fw string) []Feature {
	var out []Feature
	for _, f := range m.Features {
		if slices.Contains(f.Firmwares, fw) {
			out = append(out, f)
		}
	}
	return out
}

// Choosable lists the features of fw a user chooses from: For without
// AlwaysOn.
func (m *Manifest) Choosable(fw string) []Feature {
	var out []Feature
	for _, f := range m.For(fw) {
		if !slices.Contains(AlwaysOn, f.Name) {
			out = append(out, f)
		}
	}
	return out
}

// withAlwaysOn adds AlwaysOn's features fw has.
func (m *Manifest) withAlwaysOn(fw string, features []string) []string {
	for _, f := range m.For(fw) {
		if slices.Contains(AlwaysOn, f.Name) && !slices.Contains(features, f.Name) {
			features = append(features, f.Name)
		}
	}
	return features
}

// Feature finds a feature by name.
func (m *Manifest) Feature(name string) (Feature, bool) {
	for _, f := range m.Features {
		if f.Name == name {
			return f, true
		}
	}
	return Feature{}, false
}

// Check says why a set of features (and variants) can't be installed on
// fw, or nil.
func (m *Manifest) Check(fw string, features, variants []string) error {
	for _, name := range features {
		f, ok := m.Feature(name)
		if !ok {
			return fmt.Errorf("unknown feature %q", name)
		}
		if !slices.Contains(f.Firmwares, fw) {
			return fmt.Errorf("%s is not available on firmware %s", name, fw)
		}
	}
	for _, members := range m.Groups {
		n := 0
		for _, f := range members {
			if slices.Contains(features, f) {
				n++
			}
		}
		if n > 1 {
			return fmt.Errorf("choose one of %s", strings.Join(members, ", "))
		}
	}
	for f, others := range m.Excludes {
		if slices.Contains(features, f) {
			for _, o := range others {
				if slices.Contains(features, o) {
					return fmt.Errorf("%s comes with %s already", f, o)
				}
			}
		}
	}
	for _, v := range variants {
		spec, ok := m.Variants[v]
		if !ok {
			return fmt.Errorf("unknown variant %q", v)
		}
		if !slices.ContainsFunc(spec.NeedsAny, func(f string) bool { return slices.Contains(features, f) }) {
			return fmt.Errorf("%s needs one of %s", v, strings.Join(spec.NeedsAny, ", "))
		}
	}
	return nil
}

// Name is the recipe name for features and variants (checked with Check).
func Name(features, variants []string) string {
	fs := slices.Clone(features)
	sort.Strings(fs)
	name := strings.Join(fs, "+")
	if name == "" {
		name = "core"
	}
	for _, v := range variants {
		name += "+" + v
	}
	return name
}

// DefaultFor is the preset an install on fw applies when nothing is named:
// DefaultProfile where the manifest has it for fw, else FullProfile.
func (m *Manifest) DefaultFor(fw string) string {
	if _, ok := m.Presets[DefaultProfile][fw]; ok {
		return DefaultProfile
	}
	return FullProfile
}

// Preset lists the features of the named preset on fw (nil if none).
func (m *Manifest) Preset(name, fw string) []string {
	return m.Presets[name][fw]
}

// Resolve turns what a user names into the recipe for fw: features in any
// order joined by "+", "core" for none, a preset ("full": everything this
// firmware has; "default": DefaultProfile; "" is DefaultFor), and variants ("+demo"); AlwaysOn's features are added. A
// name that is not made of features (a recipe dir name, as in development)
// is returned as is.
func (m *Manifest) Resolve(fw, spec string) (string, error) {
	if spec == "" {
		spec = m.DefaultFor(fw)
	}
	var features, variants []string
	for _, tok := range strings.Split(spec, "+") {
		switch {
		case tok == "core":
		case m.Presets[tok] != nil:
			preset := m.Preset(tok, fw)
			if preset == nil {
				return "", fmt.Errorf("%s: no %q preset for firmware %s", spec, tok, fw)
			}
			features = append(features, preset...)
		case m.Variants[tok].NeedsAny != nil:
			variants = append(variants, tok)
		default:
			if _, ok := m.Feature(tok); !ok {
				return spec, nil
			}
			features = append(features, tok)
		}
	}
	features = m.withAlwaysOn(fw, features)
	slices.Sort(features)
	features = slices.Compact(features)
	if err := m.Check(fw, features, variants); err != nil {
		return "", fmt.Errorf("%s: %w", spec, err)
	}
	return Name(features, variants), nil
}

// Split is Name's inverse: the features and variants of a recipe name.
func (m *Manifest) Split(name string) (features, variants []string) {
	for _, tok := range strings.Split(name, "+") {
		switch {
		case tok == "core":
		case m.Variants[tok].NeedsAny != nil:
			variants = append(variants, tok)
		default:
			features = append(features, tok)
		}
	}
	return features, variants
}
