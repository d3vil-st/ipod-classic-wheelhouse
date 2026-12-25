// SPDX-License-Identifier: GPL-3.0-or-later

package bundle

import (
	"slices"
	"testing"
)

func TestParseFailures(t *testing.T) {
	for value, want := range map[string][]Failure{
		"":                    nil,
		"4:init":              {{Plugin: "clicker"}},
		"4d:ready":            {{Plugin: "clicker", Debug: true}},
		"4:refused-10":        {{Plugin: "clicker", Refused: true}},
		"unknown":             {{}},
		"4:load,2:refused-12": {{Plugin: "clicker"}, {Plugin: "formats", Refused: true}},
		"30:hooks":            {{Plugin: "bit30"}},
		// a newer bluewheel's words, and noise, are left out
		"4:melted,40:init,x,,2:refused-9": {{Plugin: "formats", Refused: true}},
	} {
		if got := ParseFailures(value); !slices.Equal(got, want) {
			t.Errorf("%q: %+v, want %+v", value, got, want)
		}
	}
	if got := PluginTitle("2.0.4", "clicker"); got != "Clicker" {
		t.Errorf("title %q", got)
	}
	if got := PluginTitle("2.0.4", "bit30"); got != "bit30" {
		t.Errorf("an unknown plugin's title %q", got)
	}
}
