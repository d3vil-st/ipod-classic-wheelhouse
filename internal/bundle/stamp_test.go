// SPDX-License-Identifier: GPL-3.0-or-later

package bundle

import (
	"bytes"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"testing"
)

// TestStampBundle: schema v2's one pass. The full hash is the bundle's
// SHA-512/256 before stamping (its golden), the stamp its first 16 hex
// digits, written over every placeholder and nowhere else.
func TestStampBundle(t *testing.T) {
	mse := bytes.Repeat([]byte{0x5a}, 4096)
	copy(mse[100:], buildHashPlaceholder)
	copy(mse[3000:], buildHashPlaceholder)
	before := sha512.Sum512_256(mse)
	want := hex.EncodeToString(before[:])
	orig := append([]byte(nil), mse...)

	digest, n, full, err := StampBundle(mse)
	if err != nil || n != 2 || full != want || digest != want[:16] {
		t.Fatalf("StampBundle = %q, %d, %q, %v; want %q, 2, %q", digest, n, full, err, want[:16], want)
	}
	for _, at := range []int{100, 3000} {
		if string(mse[at:at+16]) != digest {
			t.Fatalf("placeholder at %d not stamped: %q", at, mse[at:at+16])
		}
		copy(orig[at:], digest)
	}
	if !bytes.Equal(mse, orig) {
		t.Fatal("StampBundle changed bytes besides the placeholders")
	}

	// Schema v1's stamp is unchanged: SHA-256.
	plain := bytes.Repeat([]byte{1}, 64)
	copy(plain[8:], buildHashPlaceholder)
	sum := sha256.Sum256(plain)
	if d, n, err := StampHash(plain); err != nil || n != 1 || d != hex.EncodeToString(sum[:])[:16] {
		t.Fatalf("StampHash = %q, %d, %v", d, n, err)
	}
}
