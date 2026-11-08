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

// startFlow clears an old stop request; the flow starts stoppable.
func startFlow(ui UI) {
	abortMu.Lock()
	writing = false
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
	stoppedNothing = "nothing was written to the iPod"
	stoppedInDFU   = "nothing was written to the iPod. If it is in DFU mode (a blank screen), " +
		"restart it: hold Menu+Select until the Apple logo appears"
	stoppedPatched = "the bootloader patch is installed and the iPod runs Apple's firmware; " +
		"Update installs the custom firmware later, without DFU"
	stoppedFlashed = "the custom firmware is flashed; wheelhouse stopped before checking that " +
		"the iPod started it"
)
