// SPDX-License-Identifier: GPL-3.0-or-later

package bundle

import (
	"slices"
	"strings"
)

// How the front ends offer the features: in groups, each with a short title
// and one line. bluewheel's own titles and descriptions, which explain a
// feature in full, are for `wheelhouse profiles` and the README.

// Offer is a feature as a front end's row shows it.
type Offer struct {
	Name  string `json:"name"`
	Title string `json:"title"`
	Line  string `json:"line"`
}

// OfferGroup is a titled group of rows. Choice: at most one of its features
// (the first row of the page: a menu with Off), Title being the choice's.
type OfferGroup struct {
	Title    string  `json:"title"`
	Line     string  `json:"line,omitempty"` // a choice's own line
	Choice   bool    `json:"choice,omitempty"`
	Advanced bool    `json:"advanced,omitempty"` // behind "Advanced"
	Features []Offer `json:"features"`
}

var offers = []OfferGroup{
	{Title: "Bluetooth", Line: "Needs an FSC-BT1036 module in the iPod", Choice: true, Features: []Offer{
		{"bt", "Audio", "Play to headphones and speakers"},
		{"ble", "Audio and phone companion", "A phone can also show and control what plays"},
	}},
	{Title: "Music", Features: []Offer{
		{"formats", "FLAC, Opus and Vorbis", "Play these formats without converting them"},
		{"albumyear", "Album year", "Shown in album lists and on Now Playing"},
		{"waveform", "Waveform seek bar", "The position bar shows the track's waveform"},
		{"badge", "Format badge", "Now Playing shows the track's format and quality"},
		{"rating", "Rating", "Now Playing shows the track's stars"},
	}},
	{Title: "With a computer", Features: []Offer{
		{"usbdac", "USB sound card", "Hear the computer through the iPod"},
		{"remote", "Screen sharing", "See and control the iPod on a computer"},
	}},
	{Title: "On the iPod", Features: []Offer{
		{"clicker", "Clicker", "Choose where the wheel's click plays"},
		{"clock24", "24-hour clock", "For the clock on Now Playing"},
		{"nowplaying", "Simpler Now Playing", "Select switches between seeking and the rating"},
		{"battery", "Battery percentage", "In the status bar"},
		{"plugins", "Plugins menu", "Switch features on and off on the iPod"},
		{"lba48", "Disks above 128 GB", "Use all of a larger disk"},
	}},
	{Title: "Advanced", Advanced: true, Features: []Offer{
		{"simpleiap", "Simple iAP", "Accessories can browse the library without authentication"},
	}},
}

// DemoOffer is the demo variant's row (Advanced), where the build has it.
var DemoOffer = Offer{"demo", "Demo Bluetooth module", "Try the Bluetooth menus with no module fitted"}

// OfferGroups is what the page that chooses features on fw shows: the
// groups with the features this build installs there. One without a row
// above (a newer bluewheel's) goes to More, with bluewheel's own title.
func OfferGroups(fw string) []OfferGroup {
	left := InstallFeatures(fw)
	var out []OfferGroup
	for _, g := range offers {
		var rows []Offer
		for _, o := range g.Features {
			if i := slices.IndexFunc(left, func(f Feature) bool { return f.Name == o.Name }); i >= 0 {
				rows = append(rows, o)
				left = slices.Delete(slices.Clone(left), i, i+1)
			}
		}
		if len(rows) > 0 {
			g.Features = rows
			out = append(out, g)
		}
	}
	if len(left) > 0 {
		more := OfferGroup{Title: "More"}
		for _, f := range left {
			line, _, _ := strings.Cut(f.Description, ". ")
			more.Features = append(more.Features, Offer{f.Name, f.Title, strings.TrimSuffix(line, ".")})
		}
		at := len(out)
		if at > 0 && out[at-1].Advanced {
			at--
		}
		out = slices.Insert(out, at, more)
	}
	return out
}

// OfferTitle is a feature's short title, for a summary of what is chosen.
func OfferTitle(name string) string {
	for _, g := range offers {
		for _, o := range g.Features {
			if o.Name != name {
				continue
			}
			if g.Choice {
				return g.Title + " " + strings.ToLower(o.Title[:1]) + o.Title[1:]
			}
			return o.Title
		}
	}
	if name == DemoOffer.Name {
		return DemoOffer.Title
	}
	if f, ok := Features().Feature(name); ok {
		return f.Title
	}
	return name
}
