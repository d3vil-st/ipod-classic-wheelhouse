// SPDX-License-Identifier: GPL-3.0-or-later

package bundle

import (
	"strings"
	"testing"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/video"
)

func TestWithoutVideo(t *testing.T) {
	for in, want := range map[string]string{
		"FLAC, Ogg Opus and Ogg Vorbis tracks play, decoded on its audio DSP. On the iPod Video: FLAC.": "FLAC, Ogg Opus and Ogg Vorbis tracks play, decoded on its audio DSP.",
		"On the iPod Video: FLAC. Then more.":                                "Then more.",
		"Now Playing shows the rating, as on the iPod Classic (iPod Video).": "Now Playing shows the rating, as on the iPod Classic.",
		"Nothing to drop.": "Nothing to drop.",
	} {
		if got := withoutVideo(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

// TestManifestNamesNoVideo: without the build tag video, no description an
// app shows names the iPod Video.
func TestManifestNamesNoVideo(t *testing.T) {
	m := Features()
	if m == nil {
		t.Fatal("no feature manifest")
	}
	var texts []string
	for _, f := range m.Features {
		texts = append(texts, f.Description)
	}
	for _, v := range m.Variants {
		texts = append(texts, v.Description)
	}
	for _, f := range m.Flags {
		texts = append(texts, f.Description)
	}
	video13 := false
	for _, s := range texts {
		video13 = video13 || strings.Contains(s, "iPod Video")
	}
	if video13 != video.Support {
		t.Fatalf("a description names the iPod Video: %v (want %v)", video13, video.Support)
	}
}
