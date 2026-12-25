// SPDX-License-Identifier: GPL-3.0-or-later

package bundle

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Failure is one entry of sysinfo's BluewheelFailed key: a plugin that
// stopped the iPod's last start, or one this start didn't load.
type Failure struct {
	Plugin  string // its name; "bit<n>" for one this build doesn't know; "" when the iPod can't tell
	Refused bool   // this start left it out, the others run; else it stopped the last start
	Debug   bool   // it was the plugin's debug file
}

var failureRE = regexp.MustCompile(`^(\d{1,2})(d?):(init|load|hooks|ready|refused-\d{1,2})$`)

// ParseFailures reads BluewheelFailed ("4:init", "9:refused-12,…",
// "unknown"; bluewheel's flash.py failures): entries split on commas, the
// failed start first. An entry of another form is a newer bluewheel's and
// is left out.
func ParseFailures(value string) []Failure {
	var out []Failure
	for _, entry := range strings.Split(value, ",") {
		if entry == "unknown" {
			out = append(out, Failure{})
			continue
		}
		m := failureRE.FindStringSubmatch(entry)
		if m == nil {
			continue
		}
		bit, _ := strconv.Atoi(m[1])
		if bit > 31 {
			continue
		}
		// (DecodeProfile names a flag alone "core+badge")
		name := strings.TrimPrefix(Features().DecodeProfile(1<<bit), "core+")
		out = append(out, Failure{Plugin: name, Debug: m[2] != "",
			Refused: strings.HasPrefix(m[3], "refused-")})
	}
	return out
}

// PluginTitle names a plugin for people ("Clicker"): as fw's embedded
// recipe has it, else bluewheel's feature manifest, else its own name.
func PluginTitle(fw, name string) string {
	for _, features := range [][]Feature{InstallFeatures(fw), Features().Features} {
		if i := slices.IndexFunc(features, func(f Feature) bool { return f.Name == name }); i >= 0 && features[i].Title != "" {
			return features[i].Title
		}
	}
	return name
}
