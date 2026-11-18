// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows

package platform

import (
	"os"
	"syscall"
)

func lchownIfRoot(path string, inv Invoker) {
	fi, err := os.Lstat(path)
	if err != nil {
		return
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && st.Uid == 0 {
		_ = os.Lchown(path, inv.UID, inv.GID)
	}
}
