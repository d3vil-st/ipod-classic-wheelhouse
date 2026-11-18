// SPDX-License-Identifier: GPL-3.0-or-later

package device

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"testing"
)

const stockOsos204DecSHA = "f4368251a58b2fdc7b46acf3178dae1d24bc1e029736240741015851256c65c4"

// TestMakeUnsignedIMG1N3GRoundtrip proves MakeUnsignedIMG1N3G rebuilds
// the exact bytes the device-tested stock plaintext carries, when fed
// its own parsed entrypoint and body. If this passes, the IMG1 wrapper
// matches wInd3x byte-for-byte — no device needed.
func TestMakeUnsignedIMG1N3GRoundtrip(t *testing.T) {
	path := os.Getenv("WHEELHOUSE_TEST_STOCK_OSOS_204_DEC")
	if path == "" {
		t.Skip("set WHEELHOUSE_TEST_STOCK_OSOS_204_DEC to run the IMG1 roundtrip")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != stockOsos204DecSHA {
		t.Fatalf("stock osos sha256 = %x; want %s", sum, stockOsos204DecSHA)
	}

	hdr, body, err := ParseIMG1(data)
	if err != nil {
		t.Fatalf("ParseIMG1: %v", err)
	}
	if int(hdr.BodyLength) != len(body) {
		t.Fatalf("parsed bodyLength %#x != body slice %#x", hdr.BodyLength, len(body))
	}

	rebuilt := MakeUnsignedIMG1N3G(hdr.Entrypoint, body)
	if !bytes.Equal(rebuilt, data) {
		// Find the first diff to make a 10 MB mismatch tractable.
		for i := range rebuilt {
			if i >= len(data) || rebuilt[i] != data[i] {
				t.Fatalf("first diff at %#x: got %#x, want %#x", i, rebuilt[i], data[i])
			}
		}
		t.Fatalf("length mismatch: rebuilt %d, stock %d", len(rebuilt), len(data))
	}
}

// TestMakeUnsignedIMG1N3GHeaderShape covers the small bits parsing
// can't — version string, format byte, trailing zero section — on a
// short fixed body, so the shape stays locked even when the stock
// plaintext isn't on hand.
func TestMakeUnsignedIMG1N3GHeaderShape(t *testing.T) {
	body := []byte("hello world!!!!!") // 16 bytes, no padding needed
	got := MakeUnsignedIMG1N3G(0x08000800, body)
	if len(got) != IMG1HeaderSize+len(body) {
		t.Fatalf("output len = %d; want %d", len(got), IMG1HeaderSize+len(body))
	}
	if string(got[0:4]) != "8702" {
		t.Errorf("magic = %q; want 8702", string(got[0:4]))
	}
	if string(got[4:7]) != "1.0" {
		t.Errorf("version = %q; want 1.0", string(got[4:7]))
	}
	if got[7] != IMG1FormatSigned {
		t.Errorf("format = %#x; want %#x", got[7], IMG1FormatSigned)
	}
	// Every byte from offset 28 to 0x800 must be zero in an unsigned IMG1.
	for i := 28; i < IMG1HeaderSize; i++ {
		if got[i] != 0 {
			t.Fatalf("non-zero byte in header at %#x: %#x", i, got[i])
			break
		}
	}
}

// TestParseIMG1RejectsBadMagic locks the simple negative path.
func TestParseIMG1RejectsBadMagic(t *testing.T) {
	buf := make([]byte, IMG1HeaderSize+16)
	copy(buf, "nope")
	if _, _, err := ParseIMG1(buf); err == nil {
		t.Fatalf("ParseIMG1 accepted bad magic")
	}
}
