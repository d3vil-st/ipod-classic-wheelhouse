// SPDX-License-Identifier: GPL-3.0-or-later

package device

import build "github.com/d3vil-st/ipod-classic-wheelhouse/internal/video"

// VideoSupport is whether this build knows the iPod with video (package
// video: the build tag `video`).
const VideoSupport = build.Support

// Tagline is the apps' subtitle.
const Tagline = build.Tagline
