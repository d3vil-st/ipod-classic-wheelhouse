// SPDX-License-Identifier: GPL-3.0-or-later

package device

import "errors"

// ErrUDisksDenied means the user did not allow the disk access (Linux,
// UDisks2: the password dialog was dismissed, or polkit refused).
var ErrUDisksDenied = errors.New("access to the iPod's disk was not allowed")

// Tagline is the apps' subtitle.
const Tagline = "Custom firmware for the iPod Classic and iPod with video"
