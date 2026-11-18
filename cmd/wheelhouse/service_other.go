// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !linux

package main

import "errors"

func runService(string) error { return errors.New("the service is the snap's (Linux)") }
