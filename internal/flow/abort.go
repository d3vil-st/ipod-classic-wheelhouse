// SPDX-License-Identifier: GPL-3.0-only

package flow

import (
	"errors"
	"fmt"
	"sync"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
)

// ErrAborted is a flow the user stopped (Abort), wrapped with what state
// the iPod is left in.
var ErrAborted = device.ErrAborted

// ErrWriting is Abort's answer while the flow writes to the iPod.
var ErrWriting = errors.New("wheelhouse is writing to the iPod and can't stop now; it carries on")

// AbortableUI is a UI told when stopping becomes possible or not (a
// front end enables its Cancel button by it).
type AbortableUI interface {
	Abortable(ok bool)
}

var (
	abortMu sync.Mutex
	writing bool
	// wrote: the running flow has begun a write to the iPod (beginWrite),
	// since beginRun.
	wrote bool
)

// Abort asks the running flow to stop. Stopping is possible wherever
// nothing is being written to the iPod (waits, downloads, the decrypt,
// building the bundle); while the bootloader patch is sent, or the
// firmware flashed and the iPod restarted, it returns ErrWriting and the
// flow carries on.
func Abort() error {
	abortMu.Lock()
	defer abortMu.Unlock()
	if writing {
		return ErrWriting
	}
	device.RequestAbort()
	return nil
}

func notifyAbortable(ui UI, ok bool) {
	if a, is := ui.(AbortableUI); is {
		a.Abortable(ok)
	}
}

// beginRun starts a flow's record of writes (Written): nothing yet.
func beginRun() {
	abortMu.Lock()
	wrote = false
	abortMu.Unlock()
}

// startFlow clears an old stop request; the flow starts stoppable.
func startFlow(ui UI) {
	abortMu.Lock()
	writing = false
	wrote = false
	device.ResetAbort()
	abortMu.Unlock()
	notifyAbortable(ui, true)
}

// endFlow: nothing left to stop.
func endFlow(ui UI) {
	abortMu.Lock()
	writing = false
	abortMu.Unlock()
	notifyAbortable(ui, false)
}

// beginWrite starts a stretch that writes to the iPod: a stop asked for
// before it keeps it from starting, and none is taken until endWrite.
func beginWrite(ui UI) error {
	abortMu.Lock()
	if device.AbortRequested() {
		abortMu.Unlock()
		return ErrAborted
	}
	writing = true
	wrote = true
	abortMu.Unlock()
	notifyAbortable(ui, false)
	return nil
}

func endWrite(ui UI) {
	abortMu.Lock()
	was := writing
	writing = false
	abortMu.Unlock()
	if was {
		notifyAbortable(ui, true)
	}
}

// checkAbort is the check between steps.
func checkAbort() error {
	if device.AbortRequested() {
		return ErrAborted
	}
	return nil
}

// stopped says where a stopped flow left the iPod.
func stopped(state string) error {
	return fmt.Errorf("%w: %s", ErrAborted, state)
}

const (
	stoppedNothing = "nothing was written to the iPod; it's as it was"
	stoppedInDFU   = "nothing was written to the iPod; it's as it was. If its screen is blank " +
		"(DFU mode), restart it: hold Menu+Select until the Apple logo appears"
	stoppedPatched = "the bootloader patch is installed and the iPod runs Apple's firmware; " +
		"Update installs the custom firmware later, without DFU"
	stoppedFlashed = "the custom firmware is flashed; wheelhouse stopped before checking that " +
		"the iPod started it"
)

// What a front end says after a flow that failed (OutcomeNote): nothing
// was written, or something was. Shared by the GUIs and the command line,
// so free of the product's name.
const (
	NothingWritten    = "Nothing was written to the iPod; it's as it was."
	nothingWrittenDFU = NothingWritten + " If its screen is blank (DFU mode), restart it: hold " +
		"Menu+Select until the Apple logo appears."
	WrittenNote = "Nothing more will be written to the iPod. If it doesn't start, Restore puts " +
		"Apple's firmware back."
)

// endError is a flow's error with how it left the iPod.
type endError struct {
	err     error
	written bool
	note    string
}

func (e *endError) Error() string { return e.err.Error() }
func (e *endError) Unwrap() error { return e.err }

// ended marks the error a flow returns with whether it had begun writing
// to the iPod (since beginRun); inDFU: the iPod may be left in DFU mode.
func ended(err error, inDFU bool) error {
	if err == nil {
		return nil
	}
	var e *endError
	if errors.As(err, &e) {
		return err
	}
	abortMu.Lock()
	w := wrote
	abortMu.Unlock()
	note := WrittenNote
	switch {
	case w:
	case inDFU:
		note = nothingWrittenDFU
	default:
		note = NothingWritten
	}
	return &endError{err: err, written: w, note: note}
}

// WithOutcome marks err as a flow's end that did (written) or didn't
// write to the iPod, with the note to show after it: for front ends that
// get a flow's end from elsewhere (the privileged helper's events), and
// simulations.
func WithOutcome(err error, written bool, note string) error {
	if err == nil {
		return nil
	}
	return &endError{err: err, written: written, note: note}
}

// Written reports whether the flow that returned err had begun writing to
// the iPod: only then is Restore worth offering. An error that doesn't say
// (not from a flow) counts as written. nil: false.
func Written(err error) bool {
	if err == nil {
		return false
	}
	var e *endError
	if errors.As(err, &e) {
		return e.written
	}
	return true
}

// OutcomeNote is what a front end says after a failed flow's error:
// NothingWritten (with how to restart an iPod left in DFU), or, after a
// write began, WrittenNote. "" for a stop (its message says where it left
// the iPod) or nil.
func OutcomeNote(err error) string {
	if err == nil || errors.Is(err, ErrAborted) {
		return ""
	}
	var e *endError
	if errors.As(err, &e) {
		return e.note
	}
	return WrittenNote
}

// plainError is an error worded for the person at the iPod: what happened
// and what to do. The error under it, in the USB layer's terms, went to the
// log (UI.Info) when it was made.
type plainError struct {
	text string
	err  error
}

func (e *plainError) Error() string { return e.text }
func (e *plainError) Unwrap() error { return e.err }

// plainTimeout words a wait for the iPod that ran out of time (device.
// ErrTimedOut) as text; other errors are returned as they are.
func plainTimeout(ui UI, err error, text string) error {
	if !errors.Is(err, device.ErrTimedOut) {
		return err
	}
	ui.Info(err.Error())
	return &plainError{text: text, err: err}
}
