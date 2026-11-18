// SPDX-License-Identifier: GPL-3.0-or-later

package bundle

import (
	"io/fs"
	"os"
	"path"
	"strings"
	"testing"
)

// auditWindow is the shortest run of shared bytes that counts as copied.
// Clean blobs share only short coincidental runs with the firmware (zero
// fill, small counters, "0123456789ABCDEF"); copied code or resources run
// far longer.
const auditWindow = 64

// interesting says whether a window is content worth auditing:
//   - not mostly fill: a copy of real code or data has many distinct bytes;
//   - not event-script vocabulary: the menu generator writes OSOS's event
//     scripts itself (length-prefixed "button.menu.pressandhold",
//     "navigator.PopToMainScreen", ...), which can coincide with one of
//     Apple's screens byte for byte. Such a window holds only identifier
//     characters and small values (< 0x40). Copied code, IDs (0x0DAD...)
//     or pixel data always carry higher bytes. (bluewheel's
//     tests/test_resources.py separately proves by provenance that no
//     stock byte is emitted literally.)
func interesting(w []byte) bool {
	var seen [256]bool
	n, vocabulary := 0, true
	for _, b := range w {
		if !seen[b] {
			seen[b] = true
			n++
		}
		if !(b < 0x40 || b == '_' || (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')) {
			vocabulary = false
		}
	}
	return n >= 16 && !vocabulary
}

// sharedWindows returns the offsets in blob of every interesting
// auditWindow-byte window that also occurs in stock (Rabin-Karp: hash the
// blob's windows, roll over stock, confirm byte-for-byte).
func sharedWindows(blob, stock []byte) []int {
	return sharedWindowsMany([][]byte{blob}, stock)[0]
}

// sharedWindowsMany is sharedWindows for many blobs in one pass over the
// stock image (the 160 feature sets' blobs share an index): the offsets
// in blobs[i] of its interesting windows that occur in stock, per blob.
func sharedWindowsMany(blobs [][]byte, stock []byte) map[int][]int {
	out := map[int][]int{}
	if len(stock) < auditWindow {
		return out
	}
	const base = 1000003
	var pow uint64 = 1
	for i := 0; i < auditWindow-1; i++ {
		pow *= base
	}
	hash := func(w []byte) uint64 {
		var h uint64
		for _, b := range w {
			h = h*base + uint64(b)
		}
		return h
	}
	type at struct{ blob, off int }
	want := map[uint64][]at{}
	for bi, blob := range blobs {
		for i := 0; i+auditWindow <= len(blob); i++ {
			if w := blob[i : i+auditWindow]; interesting(w) {
				h := hash(w)
				want[h] = append(want[h], at{bi, i})
			}
		}
	}
	hits := map[at]bool{}
	h := hash(stock[:auditWindow])
	for i := 0; ; i++ {
		for _, a := range want[h] {
			if string(blobs[a.blob][a.off:a.off+auditWindow]) == string(stock[i:i+auditWindow]) {
				hits[a] = true
			}
		}
		if i+auditWindow >= len(stock) {
			break
		}
		h = (h-uint64(stock[i])*pow)*base + uint64(stock[i+auditWindow])
	}
	for a := range hits {
		out[a.blob] = append(out[a.blob], a.off)
	}
	return out
}

func TestSharedWindows(t *testing.T) {
	stock := make([]byte, 4096)
	for i := range stock {
		stock[i] = byte(i*7 + i/256)
	}
	blob := append(append(make([]byte, 100), stock[1000:1000+auditWindow]...), make([]byte, 100)...)
	if got := sharedWindows(blob, stock); len(got) != 1 || got[0] != 100 {
		t.Fatalf("copied window: got %v, want [100]", got)
	}
	if got := sharedWindows(make([]byte, 1000), make([]byte, 5000)); len(got) != 0 {
		t.Fatalf("zero fill counted: %v", got)
	}
	script := []byte("\x18\x00\x00\x00button.menu.pressandhold1\x00\x00\x00\x00\x01\x00\x00\x00" +
		"\x19\x00\x00\x00navigator.PopToMainScreen\x00\x00\x00\x00")
	if got := sharedWindows(script, append(append(make([]byte, 50), script...), 9)); len(got) != 0 {
		t.Fatalf("event-script vocabulary counted: %v", got)
	}
}

// TestEmbeddedRecipesHaveNoStockBytes: no blob of any embedded recipe may
// share a 64-byte run of real content with the stock osos or MSE of its
// firmware (the "no Apple bytes" rule, checked from the bytes alone).
// Stock inputs: WHEELHOUSE_TEST_STOCK_{OSOS,MSE}_<fw without dots>, and for
// the iPod with video's 1.3 WHEELHOUSE_TEST_STOCK_{OSOS,RSRC}_13 (Apple's
// osos and rsrc images, as its IPSW's firmware file holds them).
func TestEmbeddedRecipesHaveNoStockBytes(t *testing.T) {
	// Every distinct blob per firmware, once: the feature sets share most.
	blobs := map[string][][]byte{}
	refs := map[string][]string{}
	seen := map[string]map[string]int{}
	for _, id := range EmbeddedRecipes() {
		lr, err := LoadEmbedded(id.Firmware, id.Profile)
		if err != nil {
			t.Fatal(err)
		}
		if seen[id.Firmware] == nil {
			seen[id.Firmware] = map[string]int{}
		}
		for _, name := range lr.Files {
			blob, err := fs.ReadFile(recipeFS(), path.Join(id.Firmware, id.Profile, name))
			if err != nil {
				t.Fatal(err)
			}
			if _, dup := seen[id.Firmware][string(blob)]; dup {
				continue
			}
			seen[id.Firmware][string(blob)] = len(blobs[id.Firmware])
			blobs[id.Firmware] = append(blobs[id.Firmware], blob)
			refs[id.Firmware] = append(refs[id.Firmware], id.String()+" "+name)
		}
	}
	ran := 0
	for fw, list := range blobs {
		suffix := strings.ReplaceAll(fw, ".", "")
		for _, env := range []string{"WHEELHOUSE_TEST_STOCK_OSOS_", "WHEELHOUSE_TEST_STOCK_MSE_",
			"WHEELHOUSE_TEST_STOCK_RSRC_"} {
			p := os.Getenv(env + suffix)
			if p == "" {
				continue
			}
			stock, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			for i, hits := range sharedWindowsMany(list, stock) {
				if len(hits) > 0 {
					t.Errorf("%s: %d windows of %d bytes copied from the stock firmware (first at %#x)",
						refs[fw][i], len(hits), auditWindow, hits[0])
				}
			}
			ran++
		}
		t.Logf("%s: %d distinct blobs audited", fw, len(list))
	}
	if ran == 0 {
		t.Skip("set WHEELHOUSE_TEST_STOCK_{OSOS,MSE,RSRC}_<fw> for an embedded firmware")
	}
}

// TestAuditCatchesStockViews: the audit flags a blob known to carry stock
// bytes -- full/2.0.4's payload.high.bin from before bluewheel 805dfd2,
// which embedded Apple's status-bar and Legal View resources whole. Set
// WHEELHOUSE_TEST_PRE_B1_HIGH_204 to that file (bluewheel's device-tested
// build/2.0.4/full/payload.high.bin) and WHEELHOUSE_TEST_STOCK_OSOS_204.
func TestAuditCatchesStockViews(t *testing.T) {
	blobPath, ososPath := os.Getenv("WHEELHOUSE_TEST_PRE_B1_HIGH_204"), os.Getenv("WHEELHOUSE_TEST_STOCK_OSOS_204")
	if blobPath == "" || ososPath == "" {
		t.Skip("set WHEELHOUSE_TEST_PRE_B1_HIGH_204 and WHEELHOUSE_TEST_STOCK_OSOS_204")
	}
	blob, err := os.ReadFile(blobPath)
	if err != nil {
		t.Fatal(err)
	}
	osos, err := os.ReadFile(ososPath)
	if err != nil {
		t.Fatal(err)
	}
	hits := sharedWindows(blob, osos)
	if len(hits) == 0 {
		t.Fatal("the audit misses the stock View bytes of the pre-B1 payload")
	}
	t.Logf("%d windows flagged", len(hits))
}
