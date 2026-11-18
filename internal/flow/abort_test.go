// SPDX-License-Identifier: GPL-3.0-or-later

package flow

import (
	"bytes"
	"errors"
	"testing"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
)

type abortRecorder struct {
	TextUI
	states []bool
}

func (a *abortRecorder) Abortable(ok bool) { a.states = append(a.states, ok) }

func TestAbortOnlyOutsideWrites(t *testing.T) {
	ui := &abortRecorder{TextUI: *NewTextUI(&bytes.Buffer{})}
	startFlow(ui)
	defer endFlow(ui)
	if err := beginWrite(ui); err != nil {
		t.Fatal(err)
	}
	if err := Abort(); !errors.Is(err, ErrWriting) {
		t.Fatalf("Abort while writing = %v", err)
	}
	if device.AbortRequested() {
		t.Fatal("a refused stop was recorded")
	}
	endWrite(ui)
	if err := Abort(); err != nil {
		t.Fatalf("Abort outside a write = %v", err)
	}
	if err := checkAbort(); !errors.Is(err, ErrAborted) {
		t.Fatalf("checkAbort = %v", err)
	}
	// A stop asked for before a write keeps it from starting.
	if err := beginWrite(ui); !errors.Is(err, ErrAborted) {
		t.Fatalf("beginWrite after a stop = %v", err)
	}
	// A new flow starts clean.
	startFlow(ui)
	if checkAbort() != nil {
		t.Fatal("a new flow inherited the old stop")
	}
	want := []bool{true, false, true, true}
	if len(ui.states) != len(want) {
		t.Fatalf("abortable states %v, want %v", ui.states, want)
	}
	for i := range want {
		if ui.states[i] != want[i] {
			t.Fatalf("abortable states %v, want %v", ui.states, want)
		}
	}
}

func TestStoppedMessage(t *testing.T) {
	err := stopped(stoppedNothing)
	if !errors.Is(err, ErrAborted) || err.Error() != "stopped: nothing was written to the iPod; it's as it was" {
		t.Fatalf("stopped = %v", err)
	}
}
