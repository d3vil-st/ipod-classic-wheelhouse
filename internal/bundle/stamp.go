// SPDX-License-Identifier: GPL-3.0-or-later
//
// BUILD_HASH placeholder stamping — a Go port of bluewheel's
// `toolkit/bundle.py:stamp_hash()` with the placeholder constant from
// `toolkit/menus.py` (both GPL-3.0-or-later).

package bundle

import (
	"crypto/sha256"
	"crypto/sha512"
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
	replaced, err := stampWith(mse, digest)
	return digest, replaced, err
}

// StampBundle is the Classic bundle's stamp for recipe schema v2 (bluewheel
// toolkit/bundle.py stamp_bundle): the bundle's SHA-512/256 before stamping,
// its first 16 hex digits written over every placeholder in place. Returns
// that digest, the number of replacements and the full hash, which is the
// bundle's golden (bundle_sha512_256): one pass over the bundle.
func StampBundle(mse []byte) (digest string, replaced int, full string, err error) {
	sum := sha512.Sum512_256(mse)
	full = hex.EncodeToString(sum[:])
	digest = full[:16]
	replaced, err = stampWith(mse, digest)
	return digest, replaced, full, err
}

// stampWith writes digest over every placeholder in mse, in place.
func stampWith(mse []byte, digest string) (int, error) {
	marker := []byte(buildHashPlaceholder)
	if len(marker) != len(digest) {
		// Would only trip if someone edited the placeholder; guard so
		// an unequal-length replace cannot resize mse.
		return 0, fmt.Errorf("stamp: placeholder (%d B) and digest "+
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
	return replaced, nil
}
