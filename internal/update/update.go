// SPDX-License-Identifier: GPL-3.0-or-later

// Package update asks GitHub whether a newer wheelhouse has been released.
// It only tells: the apps show the new version with a link to its release
// page, and nothing is downloaded or replaced.
//
// The check is quiet. Offline, rate-limited, or while the repository is
// private (GitHub answers 404 to anonymous requests), it reports nothing.
// A development build (0.0.0-dev+...) isn't compared, and
// WHEELHOUSE_NO_UPDATE_CHECK=1 turns the check off.
package update

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Repo is where releases are published.
const Repo = "d3vil-st/ipod-classic-wheelhouse"

// api is GitHub's latest-release endpoint (tests point it elsewhere).
var api = "https://api.github.com/repos/" + Repo + "/releases/latest"

// Release is a newer wheelhouse.
type Release struct {
	Version string `json:"version"` // without the "v": "0.2.0"
	URL     string `json:"url"`     // its release page
}

// Check returns the latest release if it is newer than current (a
// version.String()), and false otherwise, including on any error. It
// waits at most 5 seconds.
func Check(ctx context.Context, current string) (Release, bool) {
	if os.Getenv("WHEELHOUSE_NO_UPDATE_CHECK") != "" {
		return Release{}, false
	}
	if _, ok := parse(current); !ok {
		return Release{}, false // a development build
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, api, nil)
	if err != nil {
		return Release{}, false
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "wheelhouse/"+current)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return Release{}, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Release{}, false
	}
	var r struct {
		Tag        string `json:"tag_name"`
		URL        string `json:"html_url"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil || r.Draft || r.Prerelease {
		return Release{}, false
	}
	if !strings.HasPrefix(r.URL, "https://github.com/") || !Newer(r.Tag, current) {
		return Release{}, false
	}
	return Release{Version: strings.TrimPrefix(r.Tag, "v"), URL: r.URL}, true
}

// Newer reports whether the release tag (v1.2.3) is newer than the
// running version: a release (1.2.3), a build past one (1.2.3-4-gabcdef,
// git describe: not newer than 1.2.3), or a pre-release (1.3.0-rc1:
// older than 1.3.0).
func Newer(tag, current string) bool {
	rel, ok := parse(tag)
	if !ok || rel.pre != "" {
		return false
	}
	cur, ok := parse(current)
	if !ok {
		return false
	}
	for i := range rel.n {
		if rel.n[i] != cur.n[i] {
			return rel.n[i] > cur.n[i]
		}
	}
	return cur.pre != ""
}

type semver struct {
	n   [3]int
	pre string // "rc1"; "" for a release
}

var (
	semverRE   = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z.-]+))?$`)
	describeRE = regexp.MustCompile(`-\d+-g[0-9a-f]+$`) // git describe, past a tag
)

// parse reads 1.2.3, v1.2.3, 1.2.3-rc1 and git describe's
// 1.2.3[-rc1]-4-gabcdef[-dirty]; 0.0.0-dev+... (no tag) is no version.
func parse(v string) (semver, bool) {
	if strings.HasPrefix(v, "0.0.0-dev") {
		return semver{}, false
	}
	v = strings.TrimSuffix(v, "-dirty")
	v = describeRE.ReplaceAllString(v, "")
	m := semverRE.FindStringSubmatch(v)
	if m == nil {
		return semver{}, false
	}
	var s semver
	for i := range s.n {
		s.n[i], _ = strconv.Atoi(m[i+1])
	}
	s.pre = m[4]
	return s, true
}
