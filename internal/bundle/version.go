// SPDX-License-Identifier: GPL-3.0-or-later

package bundle

import (
	"regexp"
	"strconv"
	"strings"
)

// bluewheel's versions (its toolkit/version.py), as recipe.json carries
// them (bluewheel_version) and a build with sysinfo reports them in its
// Bluewheel key (ParseSysInfoKey):
//
//	v0.2.0                    a release build: made at the release tag
//	v0.2.1+dev-1a2b3c4        a development build: any other commit
//	v0.2.1+dev-1a2b3c4-dirty  the same with uncommitted changes
//
// wheelhouse embeds release builds only (tools/recipes refuses any other,
// a development build too unless told -allow-dev).

var (
	releaseRE = regexp.MustCompile(`^v(\d+)\.(\d+)\.(\d+)$`)
	// A development build's "+dev-<commit>[-dirty]" after its version.
	devRE = regexp.MustCompile(`^v\d+\.\d+\.\d+\+dev-([0-9a-f]{4,40}(?:-dirty)?)$`)
	// The Bluewheel key's third field.
	devFieldRE = regexp.MustCompile(`^dev-[0-9a-f]{4,40}(?:-dirty)?$`)
	maskRE     = regexp.MustCompile(`^[0-9]{1,10}$`)
)

// ParseRelease reads a release version, "v0.2.0"; ok is false for anything
// else (a development build, a bare commit hash, "unversioned").
func ParseRelease(s string) (v [3]int, ok bool) {
	m := releaseRE.FindStringSubmatch(s)
	if m == nil {
		return v, false
	}
	for i := range v {
		n, err := strconv.Atoi(m[1+i])
		if err != nil { // out of range
			return [3]int{}, false
		}
		v[i] = n
	}
	return v, true
}

// IsRelease reports whether s is a bluewheel release version.
func IsRelease(s string) bool {
	_, ok := ParseRelease(s)
	return ok
}

// DevCommit is a development build's commit, "1a2b3c4" or "1a2b3c4-dirty",
// from its version "v0.2.1+dev-1a2b3c4[-dirty]"; ok is false for anything
// else (a release, "unversioned", ...).
func DevCommit(v string) (commit string, ok bool) {
	m := devRE.FindStringSubmatch(v)
	if m == nil {
		return "", false
	}
	return m[1], true
}

// IsDevelopment reports whether v is a bluewheel development build's
// version, by its "+dev-" marker.
func IsDevelopment(v string) bool {
	_, ok := DevCommit(v)
	return ok
}

// ParseSysInfoKey reads the value of sysinfo's Bluewheel key, one string
// a build fixes at build time, its fields joined by "+":
//
//	v0.2.0+318               a release: the version and the features' bitmask
//	v0.1.2+318+dev-1b4e264   a development build: and its commit (-dirty)
//
// version is bluewheel's version as recipe.json carries it ("v0.2.0",
// "v0.1.2+dev-1b4e264"); hasMask is false when the key has no second field.
// ok is false for a malformed value: a custom build of unknown features
// and version.
func ParseSysInfoKey(value string) (version string, mask uint64, hasMask, ok bool) {
	fields := strings.Split(value, "+")
	if len(fields) > 3 || !IsRelease(fields[0]) {
		return "", 0, false, false
	}
	version = fields[0]
	if len(fields) > 1 {
		if !maskRE.MatchString(fields[1]) {
			return "", 0, false, false
		}
		n, err := strconv.ParseUint(fields[1], 10, 32)
		if err != nil {
			return "", 0, false, false
		}
		mask, hasMask = n, true
	}
	if len(fields) > 2 {
		if !devFieldRE.MatchString(fields[2]) {
			return "", 0, false, false
		}
		version += "+" + fields[2]
	}
	return version, mask, hasMask, true
}

// CompareVersions orders two bluewheel versions: -1 when a is an older
// release than b, 0 the same release, 1 a newer one (semver order). Only
// releases are ordered: ok is false when either is a development build
// (or not a version), which the caller treats as "different".
func CompareVersions(a, b string) (order int, ok bool) {
	va, okA := ParseRelease(a)
	vb, okB := ParseRelease(b)
	if !okA || !okB {
		return 0, false
	}
	for i := range va {
		if va[i] != vb[i] {
			return sign(va[i] - vb[i]), true
		}
	}
	return 0, true
}

func sign(n int) int {
	switch {
	case n < 0:
		return -1
	case n > 0:
		return 1
	}
	return 0
}
