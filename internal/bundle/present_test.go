// SPDX-License-Identifier: GPL-3.0-or-later

package bundle

import "testing"

// Every feature a build offers is on the page exactly once.
func TestOfferGroups(t *testing.T) {
	for _, fw := range []string{"1.1.2", "2.0.2", "2.0.3", "2.0.4", "2.0.5"} {
		seen := map[string]int{}
		for i, g := range OfferGroups(fw) {
			if len(g.Features) == 0 || g.Title == "" {
				t.Errorf("%s: group %d (%q) has no rows or no title", fw, i, g.Title)
			}
			for _, o := range g.Features {
				seen[o.Name]++
				if o.Title == "" || o.Line == "" {
					t.Errorf("%s: %s has no title or line", fw, o.Name)
				}
			}
		}
		for _, f := range InstallFeatures(fw) {
			if seen[f.Name] != 1 {
				t.Errorf("%s: %s is offered %d times", fw, f.Name, seen[f.Name])
			}
		}
	}
	if got := OfferTitle("ble"); got != "Bluetooth audio and phone companion" {
		t.Errorf("ble: %q", got)
	}
}
