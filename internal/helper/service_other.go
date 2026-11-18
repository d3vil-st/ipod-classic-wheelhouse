// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !linux

package helper

import "errors"

// ErrNoService: the socket service is the Linux snap's.
var ErrNoService = errors.New("wheelhouse's service is not reachable")

// Dial: the snap's service is Linux-only.
func Dial(string) (*Client, error) { return nil, ErrNoService }

// SocketPath: no snap service here.
func SocketPath() string { return "" }
