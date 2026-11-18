// SPDX-License-Identifier: GPL-3.0-or-later

package diskfmt

import (
	"os"
	"syscall"
)

// fsctlSetSparse is FSCTL_SET_SPARSE (winioctl.h).
const fsctlSetSparse = 0x000900c4

// makeSparse marks f sparse, so extending it to a whole disk's size takes
// no space: NTFS allocates a plain file's length in full, and a test disk
// of 256 GB or more doesn't fit a CI runner.
func makeSparse(f *os.File) error {
	var n uint32
	return syscall.DeviceIoControl(syscall.Handle(f.Fd()), fsctlSetSparse, nil, 0, nil, 0, &n, nil)
}
