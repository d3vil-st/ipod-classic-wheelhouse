// SPDX-License-Identifier: GPL-3.0-or-later

package bundle

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/d3vil-st/ipod-classic-wheelhouse/assets"
)

// embeddedRecipes, when set, is the tree EmbeddedRecipes / LoadEmbedded
// read (tests set a fixture); otherwise recipeFS unpacks the embedded
// archive once.
var embeddedRecipes fs.FS

var unpacked = sync.OnceValues(func() (fs.FS, error) { return openRecipes(assets.Recipes) })

func recipeFS() fs.FS {
	if embeddedRecipes != nil {
		return embeddedRecipes
	}
	fsys, err := unpacked()
	if err != nil {
		panic(err) // a build input, checked when it is packed
	}
	return fsys
}

// DefaultProfile is what an install applies when nothing is named, where
// the firmware has it: bluewheel's "default" preset (the Classic's, since
// bluewheel v0.7.0: Bluetooth, Clicker, the 24-hour clock, and
// lba48 on 1.1.2 and 2.0.1). Elsewhere (1.3) it is FullProfile (DefaultProfileFor).
const DefaultProfile = "default"

// FullProfile is the "full" preset: every feature the firmware has.
const FullProfile = "full"

// DefaultProfileFor is the profile an install on fw applies when nothing
// is named (Manifest.DefaultFor).
func DefaultProfileFor(fw string) string {
	return Features().DefaultFor(fw)
}

// ErrNoEmbeddedRecipe means this binary was built without a recipe for the
// requested firmware and profile.
var ErrNoEmbeddedRecipe = errors.New("no embedded recipe")

// RecipeID names one embedded recipe.
type RecipeID struct{ Firmware, Profile string }

func (id RecipeID) String() string { return id.Firmware + "/" + id.Profile }

// EmbeddedRecipes lists the recipes compiled into this binary, sorted.
func EmbeddedRecipes() []RecipeID {
	var ids []RecipeID
	embeddedRecipes := recipeFS()
	firmwares, _ := fs.ReadDir(embeddedRecipes, ".")
	for _, f := range firmwares {
		if !f.IsDir() {
			continue
		}
		profiles, _ := fs.ReadDir(embeddedRecipes, f.Name())
		for _, p := range profiles {
			if _, err := fs.Stat(embeddedRecipes, path.Join(f.Name(), p.Name(), "recipe.json")); err == nil {
				ids = append(ids, RecipeID{f.Name(), p.Name()})
			}
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i].String() < ids[j].String() })
	return ids
}

// ProfileInfo describes one installable choice: its name as a user types
// it (Profile: "full", "bt", "core") and what it gives them.
type ProfileInfo struct {
	RecipeID
	Description string
}

// EmbeddedProfiles lists the named choices for firmware fw (all firmwares
// when fw is ""): "full", "full+demo", "core" and each feature alone,
// where this build embeds them. Any other combination of features is
// installable too (Features, Resolve); this is the short list.
func EmbeddedProfiles(fw string) []ProfileInfo {
	m := Features()
	firmwares := map[string]bool{}
	for _, id := range EmbeddedRecipes() {
		firmwares[id.Firmware] = true
	}
	var fws []string
	for f := range firmwares {
		if fw == "" || f == fw {
			fws = append(fws, f)
		}
	}
	sort.Strings(fws)
	var out []ProfileInfo
	for _, f := range fws {
		var names []string
		for _, n := range []string{DefaultProfileFor(f), FullProfile, "core"} {
			if !slices.Contains(names, n) { // 1.3: the default is full
				names = append(names, n)
				if n != "core" {
					names = append(names, n+"+demo")
				}
			}
		}
		for _, feat := range m.For(f) {
			names = append(names, feat.Name)
		}
		for _, name := range names {
			if lr, err := LoadEmbedded(f, name); err == nil {
				out = append(out, ProfileInfo{RecipeID: RecipeID{f, name}, Description: lr.Description})
			}
		}
	}
	return out
}

// RecipesVersion is the bluewheel version the embedded recipes were built
// at ("v0.1.1-63-gca36f28"; several joined by ", " if they differ; "" with
// none), and how many there are.
func RecipesVersion() (string, int) {
	var versions []string
	ids := EmbeddedRecipes()
	for _, id := range ids {
		lr, err := LoadEmbedded(id.Firmware, id.Profile)
		if err == nil && lr.Version != "" && !slices.Contains(versions, lr.Version) {
			versions = append(versions, lr.Version)
		}
	}
	sort.Strings(versions)
	return strings.Join(versions, ", "), len(ids)
}

// Embedded reports whether this build has the recipe for fw and a
// profile (any spelling Resolve takes).
func Embedded(fw, profile string) bool {
	if IsBaseSpec(profile) || UsesPlugins(fw) {
		return CheckBase(fw, profile) == nil
	}
	name, err := Features().Resolve(fw, profile)
	if err != nil {
		return false
	}
	_, err = fs.Stat(recipeFS(), path.Join(fw, name, "recipe.json"))
	return err == nil
}

// featureNames lists the features of fw, for error messages.
func featureNames(fw string) []string {
	var names []string
	for _, f := range Features().For(fw) {
		names = append(names, f.Name)
	}
	return names
}

// LoadEmbedded loads the embedded recipe for fw/profile. It fails closed
// on anything a development recipe dir may get away with: the recipe must
// name the same firmware and profile and pin all four hashes.
//
// profile is what the user named: features in any order joined by "+",
// "core", "full", "+demo" (Manifest.Resolve); the recipe is found under
// its canonical name.
func LoadEmbedded(fw, profile string) (*LoadedRecipe, error) {
	_, own := fs.Stat(recipeFS(), path.Join(fw, profile, "recipe.json"))
	if (IsBaseSpec(profile) || UsesPlugins(fw)) && (own != nil || IsBaseSpec(profile)) {
		return loadEmbeddedBase(fw, profile)
	}
	name, err := Features().Resolve(fw, profile)
	if _, serr := fs.Stat(recipeFS(), path.Join(fw, profile, "recipe.json")); serr == nil {
		name, err = profile, nil // a recipe's own name (EmbeddedRecipes)
	}
	if err != nil {
		return nil, fmt.Errorf("%w (features on %s: %s; `wheelhouse profiles` describes them)",
			err, fw, strings.Join(featureNames(fw), ", "))
	}
	id := RecipeID{fw, name}
	embeddedRecipes := recipeFS()
	if _, err := fs.Stat(embeddedRecipes, path.Join(fw, name, "recipe.json")); err != nil {
		if ids := EmbeddedRecipes(); len(ids) > 0 {
			return nil, fmt.Errorf("%w for %s (%s): this build has %d recipes; see `wheelhouse profiles`",
				ErrNoEmbeddedRecipe, id, profile, len(ids))
		}
		return nil, fmt.Errorf("%w for %s (this build has none; see `make recipes-fetch` / "+
			"`make recipes-local`, or pass --recipe <dir>)", ErrNoEmbeddedRecipe, id)
	}
	lr, err := LoadRecipeFS(embeddedRecipes, path.Join(fw, name))
	if err != nil {
		return nil, fmt.Errorf("embedded %s: %w", id, err)
	}
	if err := checkEmbeddable(lr, id); err != nil {
		return nil, err
	}
	return lr, nil
}

// UsesPlugins reports whether this build installs fw as the plugins' base
// (it embeds fw's base recipe; bluewheel builds one for the Classic's
// firmwares): then every profile for fw is a base install (ResolveBase:
// "bt+clicker" too), and fw has no feature-set recipe.
func UsesPlugins(fw string) bool {
	_, err := fs.Stat(recipeFS(), path.Join(fw, BaseProfile, "recipe.json"))
	return err == nil
}

// InstallFeatures lists the features a front end offers on fw: the
// manifest's (Choosable), and on a firmware this build installs as
// plugins (UsesPlugins) those that are a plugin of its base or an addon
// (lba48): not the resampler lock, which Bluetooth's plugins carry.
func InstallFeatures(fw string) []Feature {
	features := Features().Choosable(fw)
	if !UsesPlugins(fw) {
		return features
	}
	// The base's plugins are what it offers, whatever firmwares the
	// manifest gives their feature (bluewheel v1.4.0 lists waveform for
	// the Classic's alone, though 1.3's base has it).
	p := EmbeddedPlugins(fw, BaseProfile)
	var out []Feature
	for _, f := range Features().Features {
		if slices.Contains(AlwaysOn, f.Name) {
			continue
		}
		if _, ok := p.Plugin(f.Name); ok || slices.Contains(baseAddons, f.Name) && slices.Contains(f.Firmwares, fw) {
			f.Description = PluginDescription(fw, f)
			out = append(out, f)
		}
	}
	// The base's other plugins a user chooses, as the recipe has them: those
	// the manifest lists as flags, not features (Battery percent), then the
	// opt-in system ones (Settings › Plugins); not the developers'.
	var extra []Plugin
	for _, f := range p.Choosable() {
		if _, isFeature := Features().Feature(f.Name); !isFeature && !slices.Contains(DeveloperPlugins, f.Name) {
			extra = append(extra, f)
		}
	}
	slices.SortStableFunc(extra, func(a, b Plugin) int {
		return boolInt(slices.Contains(OptInPlugins, a.Name)) - boolInt(slices.Contains(OptInPlugins, b.Name))
	})
	for _, f := range extra {
		d := f.Description
		if words, ok := pluginDescriptions[f.Name]; ok {
			d = words
		}
		out = append(out, Feature{Name: f.Name, Title: f.Title, Description: d,
			Firmwares: []string{fw}, Bit: f.Bit})
	}
	return out
}

// PluginDescription is feature f's description on fw: its plugin's in
// fw's base recipe, which is that firmware's own (the manifest's speaks
// of every firmware at once, and of 1.3's feature sets), else the
// manifest's.
func PluginDescription(fw string, f Feature) string {
	if UsesPlugins(fw) {
		if p, ok := EmbeddedPlugins(fw, BaseProfile).Plugin(f.Name); ok && p.Description != "" {
			return p.Description
		}
	}
	return f.Description
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// CheckInstall says why features and variants (as a front end names them,
// bundle.Name) can't be installed on fw with this build, or nil: on a
// firmware installed as plugins, against its base (CheckBase), else
// against the manifest (Manifest.Check).
func CheckInstall(fw string, features, variants []string) error {
	if UsesPlugins(fw) {
		return CheckBase(fw, Name(features, variants))
	}
	return Features().Check(fw, features, variants)
}

// InstallTitle is a feature's title on fw as a front end shows it, the
// opt-in system plugins' too; the name itself for one it doesn't know.
func InstallTitle(fw, name string) string {
	for _, f := range InstallFeatures(fw) {
		if f.Name == name {
			return f.Title
		}
	}
	if f, ok := Features().Feature(name); ok {
		return f.Title
	}
	return name
}

// InstallVariants lists the variants a front end offers on fw: the
// manifest's, and on a firmware installed as plugins those this build
// embeds the base of ("base+demo").
func InstallVariants(fw string) map[string]Variant {
	if !UsesPlugins(fw) {
		return Features().Variants
	}
	out := map[string]Variant{}
	for name, v := range Features().Variants {
		if _, err := fs.Stat(recipeFS(), path.Join(fw, BaseProfile+"+"+name, "recipe.json")); err == nil {
			out[name] = v
		}
	}
	return out
}

// loadEmbeddedBase is LoadEmbedded for a base install ("base+bt+clicker",
// or any profile for a firmware that UsesPlugins): the base's recipe, with
// the plugins the profile chooses selected.
func loadEmbeddedBase(fw, profile string) (*LoadedRecipe, error) {
	// A recipe's own name ("base+demo", as EmbeddedRecipes lists it): the
	// recipe as it is, with its system plugins.
	if _, err := fs.Stat(recipeFS(), path.Join(fw, profile, "recipe.json")); err == nil {
		lr, err := LoadRecipeFS(recipeFS(), path.Join(fw, profile))
		if err != nil {
			return nil, fmt.Errorf("embedded %s/%s: %w", fw, profile, err)
		}
		if err := checkEmbeddable(lr, RecipeID{fw, profile}); err != nil {
			return nil, err
		}
		if lr.Plugins == nil {
			return nil, fmt.Errorf("embedded %s/%s has no plugins", fw, profile)
		}
		lr.Selected, err = lr.Plugins.Select(nil)
		return lr, err
	}
	name, _, err := ResolveBase(fw, profile)
	if err != nil {
		return nil, fmt.Errorf("%w for %s/%s: %v; see `wheelhouse profiles`", ErrNoEmbeddedRecipe, fw, profile, err)
	}
	id := RecipeID{fw, name}
	if _, err := fs.Stat(recipeFS(), path.Join(fw, name, "recipe.json")); err != nil {
		return nil, fmt.Errorf("%w for %s (%s): this build installs no plugins on %s",
			ErrNoEmbeddedRecipe, id, profile, fw)
	}
	lr, err := LoadRecipeFS(recipeFS(), path.Join(fw, name))
	if err != nil {
		return nil, fmt.Errorf("embedded %s: %w", id, err)
	}
	if err := checkEmbeddable(lr, id); err != nil {
		return nil, err
	}
	if lr.Plugins == nil {
		return nil, fmt.Errorf("embedded %s has no plugins", id)
	}
	if err := lr.SelectSpec(profile); err != nil {
		return nil, fmt.Errorf("%w for %s/%s: %v; see `wheelhouse profiles`", ErrNoEmbeddedRecipe, fw, profile, err)
	}
	return lr, nil
}

// checkEmbeddable is the gate both the importer and LoadEmbedded apply.
func checkEmbeddable(lr *LoadedRecipe, id RecipeID) error {
	if lr.Firmware != id.Firmware || lr.Profile != id.Profile {
		return fmt.Errorf("recipe %s describes %s/%s", id, lr.Firmware, lr.Profile)
	}
	if !lr.FullyPinned() {
		return fmt.Errorf("recipe %s does not pin both inputs and both goldens "+
			"(build it with bluewheel --emit-recipe from the stock inputs)", id)
	}
	return nil
}

// CheckEmbeddable reports whether a loaded recipe may be embedded as
// <its firmware>/<its profile> (tools/recipes uses it before copying).
func CheckEmbeddable(lr *LoadedRecipe) error {
	return checkEmbeddable(lr, RecipeID{lr.Firmware, lr.Profile})
}

// Build applies the embedded fw/profile recipe to the user's stock osos and
// MSE (and any donor pieces it needs, see LoadedRecipe.Donor) and returns
// the flashable bundle, hash-gated end to end.
func Build(of, profile string, osos, mse []byte, donor DonorBytes) ([]byte, error) {
	lr, err := LoadEmbedded(of, profile)
	if err != nil {
		return nil, err
	}
	return BuildBundleDonor(lr, osos, mse, donor)
}

// BuildStock is Build on Apple's inputs hashed once (NewStock).
func BuildStock(of, profile string, stock *Stock, donor DonorBytes) ([]byte, error) {
	lr, err := LoadEmbedded(of, profile)
	if err != nil {
		return nil, err
	}
	return BuildBundleStock(lr, stock, donor)
}

// embeddedPlugins caches EmbeddedPlugins: a base's plugins as loaded.
var embeddedPlugins sync.Map // RecipeID -> *Plugins

// EmbeddedPlugins is the plugin list of the embedded base recipe for fw
// ("base", "base+lba48"), loaded once, or nil where this build has none:
// what a front end offers. Its Files are shared: read only.
func EmbeddedPlugins(fw, recipe string) *Plugins {
	id := RecipeID{fw, recipe}
	if p, ok := embeddedPlugins.Load(id); ok {
		return p.(*Plugins)
	}
	if _, err := fs.Stat(recipeFS(), path.Join(fw, recipe, "recipe.json")); err != nil {
		return nil
	}
	lr, err := LoadRecipeFS(recipeFS(), path.Join(fw, recipe))
	if err != nil || lr.Plugins == nil {
		return nil
	}
	embeddedPlugins.Store(id, lr.Plugins)
	return lr.Plugins
}

// CheckBase says why a base install's profile can't be installed on fw
// with this build ("base+bt+clicker"; ResolveBase), or nil: its recipe is
// embedded and has the plugins, one of bt and ble.
func CheckBase(fw, profile string) error {
	recipe, chosen, err := ResolveBase(fw, profile)
	if err != nil {
		return err
	}
	p := EmbeddedPlugins(fw, recipe)
	if p == nil {
		return fmt.Errorf("%w for %s/%s", ErrNoEmbeddedRecipe, fw, recipe)
	}
	_, err = p.Select(chosen)
	return err
}

// RecipesSummary says what the embedded recipes install, a line per
// family, for the About pages: "iPod classic (firmware 1.1.2, 2.0.1,
// 2.0.4, 2.0.5): a base firmware and 13 plugins", "iPod with video (firmware
// 1.3): 96 feature builds". Plugins are counted once however many bases
// carry them; nil with no recipe embedded.
func RecipesSummary() []string {
	var pluginFWs []string
	plugins := map[string]bool{}
	sets := map[string]int{} // firmware -> feature-set recipes
	var setFWs []string
	for _, id := range EmbeddedRecipes() {
		if UsesPlugins(id.Firmware) {
			if !slices.Contains(pluginFWs, id.Firmware) {
				pluginFWs = append(pluginFWs, id.Firmware)
			}
			if p := EmbeddedPlugins(id.Firmware, id.Profile); p != nil {
				for _, f := range p.Files {
					plugins[f.Name] = true
				}
			}
			continue
		}
		if sets[id.Firmware] == 0 {
			setFWs = append(setFWs, id.Firmware)
		}
		sets[id.Firmware]++
	}
	var out []string
	if len(pluginFWs) > 0 {
		out = append(out, fmt.Sprintf("iPod classic (firmware %s): a base firmware and %d plugins",
			strings.Join(pluginFWs, ", "), len(plugins)))
	}
	for _, fw := range setFWs {
		family := "firmware " + fw
		if lr, err := LoadRecipeFS(recipeFS(), path.Join(fw, firstRecipe(fw))); err == nil && lr.IsPP() {
			family = "iPod with video (firmware " + fw + ")"
		}
		out = append(out, fmt.Sprintf("%s: %d feature builds", family, sets[fw]))
	}
	return out
}

// firstRecipe is the name of one embedded recipe of fw ("" for none).
func firstRecipe(fw string) string {
	for _, id := range EmbeddedRecipes() {
		if id.Firmware == fw {
			return id.Profile
		}
	}
	return ""
}
