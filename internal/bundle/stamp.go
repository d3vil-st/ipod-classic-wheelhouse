// SPDX-License-Identifier: GPL-3.0-or-later
//
// BUILD_HASH placeholder stamping — a Go port of bluewheel's
// `toolkit/bundle.py:stamp_hash()` with the placeholder constant from
// `toolkit/menus.py` (both GPL-3.0-or-later).

package bundle

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
)

// buildHashPlaceholder is the 16-byte marker bluewheel compiles into
// the CFW Info page so the finished MSE can be identified by its own
// hash. Builds without CFW Info (such as `albumyear` and `full`) do
// not contain it, in which case StampHash is a no-op.
const buildHashPlaceholder = "@@BUILD-HASH-16@"

// StampHash writes the first 16 hex characters of sha256(mse) over
// every occurrence of the BUILD_HASH placeholder in mse (in place),
// and returns that 16-char digest plus the number of replacements.
// Direct port of `stamp_hash()`.
//
// The hash is computed before the replacement, exactly as bluewheel
// does: the stamped value names the as-built bundle. StampHash does
// not know about MSE structure; it simply does a bytes-level replace.
func StampHash(mse []byte) (string, int, error) {
	sum := sha256.Sum256(mse)
	digest := hex.EncodeToString(sum[:])[:16]
	marker := []byte(buildHashPlaceholder)
	if len(marker) != len(digest) {
		// Would only trip if someone edited the placeholder; guard so
		// an unequal-length replace cannot resize mse.
		return "", 0, fmt.Errorf("stamp: placeholder (%d B) and digest "+
			"(%d B) must be the same length", len(marker), len(digest))
	}
	replaced := 0
	for i := 0; i+len(marker) <= len(mse); {
		match := true
		for j := 0; j < len(marker); j++ {
			if mse[i+j] != marker[j] {
				match = false
				break
			}
		}
		if match {
			copy(mse[i:i+len(marker)], digest)
			replaced++
			i += len(marker)
		} else {
			i++
		}
	}
	return digest, replaced, nil
}
