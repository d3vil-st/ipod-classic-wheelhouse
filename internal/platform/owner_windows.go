// SPDX-License-Identifier: GPL-3.0-or-later

package platform

// Windows has no root-for-someone runs (no PKEXEC_UID/SUDO_UID).
func lchownIfRoot(string, Invoker) {}
