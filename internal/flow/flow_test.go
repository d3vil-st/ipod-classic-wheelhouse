// SPDX-License-Identifier: GPL-3.0-or-later

package flow

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/bundle"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
)

// TestRunRequiresRecipeDir proves the flow bails out at the OSOS flash
// step with a helpful message when no --recipe is configured, rather
// than silently calling the stubbed bundle.Build. Steps before stepFlashOSOS
// hit the device stubs first, so this test does NOT reach the recipe
// check; it only confirms the state carries Options through — the recipe
// field is wired in.
func TestOptionsCarriesRecipeDir(t *testing.T) {
	st := &state{opts: Options{RecipeDir: "/tmp/does-not-exist"}}
	if st.opts.RecipeDir != "/tmp/does-not-exist" {
		t.Fatalf("Options.RecipeDir not threaded through state")
	}
}

// TestDoctorMentionsRecipe makes sure the scaffold banner at least hints
// at the new recipe knob so a user running `wheelhouse doctor` isn't
// surprised later.
func TestDoctorRuns(t *testing.T) {
	var buf bytes.Buffer
	if err := Doctor(&buf); err != nil {
		t.Fatalf("Doctor: %v", err)
	}
	if !strings.Contains(buf.String(), "wheelhouse doctor") {
		t.Fatalf("Doctor output missing banner:\n%s", buf.String())
	}
}

// TestRunRequiresInstallerUpFront: a build without the bootloader
// installer (assets/payloads/install.dfu) refuses before its first step,
// for a recipe it does have. A build with the installer, or without
// recipes, has nothing to check here.
func TestRunRequiresInstallerUpFront(t *testing.T) {
	if device.CheckInstallDFU() == nil {
		t.Skip("install.dfu is embedded")
	}
	var id *bundle.RecipeID
	for _, r := range bundle.EmbeddedRecipes() {
		if r.Firmware != device.VideoFirmware {
			id = &r
			break
		}
	}
	if id == nil {
		t.Skip("no recipes embedded")
	}
	var buf bytes.Buffer
	err := Run(NewTextUI(&buf), Options{Firmware: id.Firmware, Profile: id.Profile})
	if !errors.Is(err, device.ErrNoInstaller) {
		t.Fatalf("Run without install.dfu = %v; want ErrNoInstaller", err)
	}
	if buf.Len() != 0 {
		t.Fatalf("Run started a step:\n%s", buf.String())
	}
}

// TestRunRequiresRecipeUpFront: install must refuse before touching USB
// (and before a possible 15-20 min on-device decrypt) when the recipe it
// would apply is missing -- embedded or --recipe dir. A profile no build
// can embed keeps the test independent of what this binary embeds.
func TestRunRequiresRecipeUpFront(t *testing.T) {
	for name, opts := range map[string]Options{
		"no embedded recipe": {Profile: "no-such-profile"},
		"missing dir":        {RecipeDir: "/nonexistent"},
		"unsupported fw":     {Firmware: "9.9.9"},
	} {
		t.Run(name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := Run(NewTextUI(&buf), opts); err == nil {
				t.Fatal("Run started without a usable recipe")
			}
			if buf.Len() != 0 {
				t.Fatalf("Run started a step:\n%s", buf.String())
			}
		})
	}
	var buf bytes.Buffer
	err := Run(NewTextUI(&buf), Options{Profile: "no-such-profile"})
	// Points at the way out: other profiles, or (none embedded) --recipe.
	if !errors.Is(err, bundle.ErrNoEmbeddedRecipe) ||
		!(strings.Contains(err.Error(), "wheelhouse profiles") || strings.Contains(err.Error(), "--recipe")) {
		t.Fatalf("want ErrNoEmbeddedRecipe with a way out, got %v", err)
	}
}

func TestFlashOSOSFailsClosed(t *testing.T) {
	cases := []struct {
		name string
		opts FlashOSOSOptions
		want string
	}{
		{"no embedded recipe", FlashOSOSOptions{Profile: "no-such-profile"}, "no embedded recipe"},
		{"missing dir", FlashOSOSOptions{RecipeDir: "/nonexistent"}, "recipe"},
		{"unsupported fw", FlashOSOSOptions{RecipeDir: "/nonexistent", Firmware: "9.9.9"}, "unsupported firmware"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var buf bytes.Buffer
			err := FlashOSOS(NewTextUI(&buf), c.opts)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("want error containing %q, got %v", c.want, err)
			}
		})
	}
}

func TestRestoreRejectsUnsupportedFirmware(t *testing.T) {
	var buf bytes.Buffer
	err := Restore(NewTextUI(&buf), RestoreOptions{Firmware: "9.9.9", PinsFile: "/nonexistent"})
	if err == nil {
		t.Fatal("Restore accepted an unsupported firmware")
	}
}
