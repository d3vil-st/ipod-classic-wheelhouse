// SPDX-License-Identifier: GPL-3.0-only

//go:build !linux

package main

import "errors"

func runService(string) error { return errors.New("the service is the snap's (Linux)") }
