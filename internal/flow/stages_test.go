// SPDX-License-Identifier: GPL-3.0-or-later

package flow

import (
	"slices"
	"testing"
)

// The steps of each flow run through its stages in order, and reach all.
func TestStages(t *testing.T) {
	names := func(steps []Step) (out []string) {
		for _, s := range steps {
			out = append(out, s.Name)
		}
		return out
	}
	for flow, steps := range map[string][]string{
		"install": names(Steps), "update": names(UpdateSteps), "partition": names(PartitionSteps),
		"restore": {"Get Apple's firmware 2.0.4", "Flash Apple's firmware", "Restart"},
	} {
		var got []string
		for _, s := range steps {
			if st := StageOf(s); len(got) == 0 || got[len(got)-1] != st {
				got = append(got, st)
			}
		}
		if !slices.Equal(got, Stages[flow]) {
			t.Errorf("%s: stages %q, want %q", flow, got, Stages[flow])
		}
	}
}
