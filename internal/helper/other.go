// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !linux && !darwin

package helper

import "errors"

var errNoHelper = errors.New("no privileged helper here (on Windows the app itself runs elevated)")

// ErrCancelled: see the Unix build.
var ErrCancelled = errors.New("the administrator password was not given")

// ErrNotAuthorized: see the Unix build.
var ErrNotAuthorized = errors.New("not authorized to manage the iPod")

// StartPkexec: Linux and macOS only.
func StartPkexec(string) (*Client, error) { return nil, errNoHelper }
