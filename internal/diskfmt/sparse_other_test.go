// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows

package diskfmt

import "os"

// makeSparse: a file extended with Truncate is sparse already here.
func makeSparse(*os.File) error { return nil }
