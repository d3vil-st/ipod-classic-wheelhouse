// SPDX-License-Identifier: GPL-3.0-or-later

package web

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"testing"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/flow"
)

var updateDemo = flag.Bool("update-demo", false, "write assets/demo.json")

// The demo offers what this build does on firmware 2.0.4
// (go test ./internal/web -run TestDemoData -update-demo writes it).
func TestDemoData(t *testing.T) {
	const fw, file = "2.0.4", "assets/demo.json"
	f := flow.Features()
	if len(f.Offers[fw]) == 0 {
		t.Skip("no recipes embedded")
	}
	v := map[string]any{
		"offers": map[string]any{fw: f.Offers[fw]}, "demo": f.Demo, "demos": []string{fw}, "stages": f.Stages,
		"manifest": map[string]any{
			"presets":  map[string]any{"default": map[string]any{fw: f.Manifest.Presets["default"][fw]}},
			"variants": map[string]any{"demo": map[string]any{"needs_any": f.Manifest.Variants["demo"].NeedsAny}},
		},
	}
	var want bytes.Buffer
	enc := json.NewEncoder(&want)
	enc.SetIndent("", " ")
	if err := enc.Encode(v); err != nil {
		t.Fatal(err)
	}
	if *updateDemo {
		if err := os.WriteFile(file, want.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	got, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want.Bytes()) {
		t.Errorf("%s is not what this build offers: run this test with -update-demo", file)
	}
}

// The page's icon is the app's.
func TestIcon(t *testing.T) {
	got, err := os.ReadFile("assets/icon.svg")
	want, err2 := os.ReadFile("../../packaging/linux/io.github.d3vil_st.wheelhouse.svg")
	if err != nil || err2 != nil || !bytes.Equal(got, want) {
		t.Errorf("assets/icon.svg is not packaging/linux's icon (%v, %v)", err, err2)
	}
}
