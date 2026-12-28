// SPDX-License-Identifier: GPL-3.0-or-later

package flow

import (
	"bytes"
	"strings"
	"testing"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/bundle"
	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
)

// TestKeepOffClassic: an update keeps what the iPod reports installed but
// not loaded switched off, with the Plugins menu, unless its last start
// failed.
func TestKeepOffClassic(t *testing.T) {
	if !bundle.UsesPlugins("2.0.4") {
		t.Skip("no embedded 2.0.4 base")
	}
	clicker := uint64(1) << 4
	for _, c := range []struct {
		name, profile string
		info          device.DeviceInfo
		want          uint64
		says          string
	}{
		{"switched off", "full", device.DeviceInfo{BluewheelOff: clicker}, clicker, "kept so: clicker"},
		{"no Plugins menu", "default", device.DeviceInfo{BluewheelOff: clicker}, 0, ""},
		{"a failed start", "full", device.DeviceInfo{BluewheelOff: clicker, BluewheelFailed: "4:init"}, 0,
			"every plugin goes on"},
		{"none off", "full", device.DeviceInfo{}, 0, ""},
	} {
		var out bytes.Buffer
		src := newRecipeSource("", "2.0.4", c.profile)
		keepOff(NewTextUI(&out), &src, c.info)
		lr, err := src.load()
		if err != nil {
			t.Fatal(err)
		}
		said := out.String()
		if lr.Off != c.want || (c.says == "" && said != "") || !strings.Contains(said, c.says) {
			t.Errorf("%s: off %#x, said %q", c.name, lr.Off, out.String())
		}
	}
}
