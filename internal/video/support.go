// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !video

// Package video says whether this build knows the iPod with video (5.5G,
// firmware 1.3): only with the build tag `video`. Without it the 5.5G is
// no iPod wheelhouse knows (it is not listed, firmware 1.3 is not offered,
// and no text mentions it); its sources stay built and tested with
// -tags video. A video build embeds 1.3's recipes (RECIPES_VIDEO=1
// scripts/recipes.sh local), and its Flatpak needs
// --system-talk-name=org.freedesktop.UDisks2 (the GUI opens the 5.5G's
// disk through UDisks2: device.UseUDisksForVideo).
package video

// Support: see the package comment.
const Support = false

// Tagline is the apps' subtitle.
const Tagline = "Custom firmware for the iPod Classic"
