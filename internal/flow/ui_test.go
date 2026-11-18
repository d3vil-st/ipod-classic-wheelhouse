// SPDX-License-Identifier: GPL-3.0-or-later

package flow

import (
	"bytes"
	"strings"
	"testing"
)

func TestTextUI(t *testing.T) {
	var buf bytes.Buffer
	ui := NewTextUI(&buf)
	ui.Step(1, 7, "Identify the iPod")
	ui.Instruct("Hold Menu+Select.\nThen plug it in.")
	ui.Progress("Decrypting", 0.5)
	ui.Progress("Decrypting", 0.5) // same tick: no new output
	ui.Info("done")
	ui.Step(0, 0, "Unnumbered")
	ui.Progress("Flashing", 1)
	ui.Close()
	got := buf.String()
	for _, want := range []string{
		"==> 1. Identify the iPod\n",
		"  > Hold Menu+Select.\n  > Then plug it in.\n",
		"\r    Decrypting  50.0%",
		"      \n    done\n", // the bar is ended before the next line
		"==> Unnumbered\n",
		"Flashing 100.0%",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("output lacks %q:\n%q", want, got)
		}
	}
	if strings.Count(got, "Decrypting") != 1 {
		t.Fatalf("repeated tick printed twice:\n%q", got)
	}
	if !strings.HasSuffix(got, "\n") {
		t.Fatalf("Close left the progress line open:\n%q", got)
	}
}
