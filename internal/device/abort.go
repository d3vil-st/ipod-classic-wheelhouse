// SPDX-License-Identifier: GPL-3.0-or-later

package device

import (
	"errors"
	"io"
	"sync/atomic"
	"time"
)

// ErrAborted is returned by a wait, a download or a decrypt the user
// stopped (RequestAbort). Nothing that writes to the iPod checks it: flow
// refuses a stop while it writes.
var ErrAborted = errors.New("stopped")

var abortRequested atomic.Bool

// RequestAbort makes the next abort check (the device layer's waits, its
// download and its decrypt) return ErrAborted. flow.Abort decides when
// stopping is allowed.
func RequestAbort() { abortRequested.Store(true) }

// ResetAbort clears a stop request (a new flow starts).
func ResetAbort() { abortRequested.Store(false) }

// AbortRequested reports whether a stop was asked for.
func AbortRequested() bool { return abortRequested.Load() }

func checkAbort() error {
	if abortRequested.Load() {
		return ErrAborted
	}
	return nil
}

// sleep is time.Sleep that a stop request cuts short.
func sleep(d time.Duration) error {
	deadline := time.Now().Add(d)
	for {
		if err := checkAbort(); err != nil {
			return err
		}
		left := time.Until(deadline)
		if left <= 0 {
			return nil
		}
		if left > 100*time.Millisecond {
			left = 100 * time.Millisecond
		}
		time.Sleep(left)
	}
}

// abortReader stops a copy (a download) on a stop request.
type abortReader struct{ r io.Reader }

func (a abortReader) Read(p []byte) (int, error) {
	if err := checkAbort(); err != nil {
		return 0, err
	}
	return a.r.Read(p)
}
