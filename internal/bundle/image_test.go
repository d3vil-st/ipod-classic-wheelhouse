// SPDX-License-Identifier: GPL-3.0-or-later

package bundle

import (
	"bytes"
	"crypto/sha256"
	"debug/elf"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// Golden-test env gates. See the Makefile's bundle-golden-test target
// for the expected layout.
const (
	envStockOsos204  = "WHEELHOUSE_TEST_STOCK_OSOS_204_DEC"
	envBluewheelRoot = "WHEELHOUSE_TEST_BLUEWHEEL_ROOT"

	stockOsos204DecSHA   = "f4368251a58b2fdc7b46acf3178dae1d24bc1e029736240741015851256c65c4"
	patchedAlbumyear204  = "cce7f921c20874623a5cab46e125feffaec10014347170c4ad1d8cb61bd58de3"
	patchedFull204       = "874234ecbe37c6c6971a9ff87c0311bb50218a801cc6fd456fc098f744c0c332"
)

// TestPatchOSOSAlbumyear2_0_4Golden proves PatchOSOS() is byte-identical with
// bluewheel/toolkit/image.py on a real albumyear/2.0.4 build — the place_payload
// + apply_hooks path, no .high.
func TestPatchOSOSAlbumyear2_0_4Golden(t *testing.T) {
	runOSOSGolden(t, "albumyear", patchedAlbumyear204)
}

// TestPatchOSOSFull2_0_4Golden also exercises place_high + the relocator
// length edit.
func TestPatchOSOSFull2_0_4Golden(t *testing.T) {
	runOSOSGolden(t, "full", patchedFull204)
}

func runOSOSGolden(t *testing.T, profile, wantSHA string) {
	t.Helper()
	stockPath := os.Getenv(envStockOsos204)
	bwRoot := os.Getenv(envBluewheelRoot)
	if stockPath == "" || bwRoot == "" {
		t.Skipf("set %s and %s to run the %s/2.0.4 oracle (reconstructable from "+
			"the user's device + bluewheel's build)", envStockOsos204, envBluewheelRoot, profile)
	}

	stock := mustRead(t, stockPath)
	if got := sha256Hex(stock); got != stockOsos204DecSHA {
		t.Fatalf("%s: stock osos sha256 = %s; want %s (wrong input?)", stockPath, got, stockOsos204DecSHA)
	}

	recipe := loadRecipe(t, bwRoot, "2.0.4", profile)

	got, err := PatchOSOS(stock, recipe)
	if err != nil {
		t.Fatalf("PatchOSOS: %v", err)
	}

	goldenPath := filepath.Join(bwRoot, "build/2.0.4", profile, "osos.bin")
	want := mustRead(t, goldenPath)
	if gotSHA, wantActualSHA := sha256Hex(got), sha256Hex(want); gotSHA != wantActualSHA {
		t.Fatalf("output sha256 = %s; golden file %s has %s", gotSHA, goldenPath, wantActualSHA)
	}
	if sha256Hex(got) != wantSHA {
		t.Fatalf("output sha256 = %s; pinned-expected %s", sha256Hex(got), wantSHA)
	}
	if !bytes.Equal(got, want) {
		// Find the first diff for a useful error.
		for i := range want {
			if i >= len(got) || got[i] != want[i] {
				t.Fatalf("mismatch at offset %#x", i)
			}
		}
		t.Fatalf("length mismatch: got %d, want %d", len(got), len(want))
	}
}

// --- fixture loading ---------------------------------------------------------

type firmwareJSON struct {
	LoadOffset     uint32 `json:"load_offset"`
	BSSEnd         uint32 `json:"bss_end"`
	RelocatorTail  struct {
		Offset uint32    `json:"offset"`
		Words  [3]uint32 `json:"words"`
	} `json:"relocator_tail"`
}

func loadRecipe(t *testing.T, bwRoot, fw, profile string) Recipe {
	t.Helper()
	fwFile := filepath.Join(bwRoot, "firmware", fw, "firmware.json")
	raw := mustRead(t, fwFile)
	var fj firmwareJSON
	if err := json.Unmarshal(raw, &fj); err != nil {
		t.Fatalf("parse %s: %v", fwFile, err)
	}

	workDir := filepath.Join(bwRoot, ".work", fw, profile, "payload")
	payload := mustRead(t, filepath.Join(workDir, "payload.bin"))

	high, err := os.ReadFile(filepath.Join(workDir, "payload.high.bin"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("read payload.high.bin: %v", err)
	}

	symbols, cFiles := readELFSymbolsAndFiles(t, filepath.Join(workDir, "payload.elf"))
	hooks := readHookRecords(t, workDir, cFiles)

	return Recipe{
		LoadOffset: fj.LoadOffset,
		Payload:    payload,
		Symbols:    symbols,
		Hooks:      hooks,
		High:       high,
		RelocatorTail: RelocatorTail{
			Offset: fj.RelocatorTail.Offset,
			Words:  fj.RelocatorTail.Words,
		},
		StockBSSEnd: fj.BSSEnd,
	}
}

// readELFSymbolsAndFiles returns the payload's linked symbols and the list of
// C source files whose objects actually contributed to the link. bluewheel's
// .work directory can hold stale .o/.hooks files from earlier builds of other
// profiles, so we only trust what the ELF's FILE entries confirm.
func readELFSymbolsAndFiles(t *testing.T, path string) (map[string]uint32, []string) {
	t.Helper()
	f, err := elf.Open(path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer f.Close()
	syms, err := f.Symbols()
	if err != nil {
		t.Fatalf("read symbols from %s: %v", path, err)
	}
	out := make(map[string]uint32, len(syms))
	var cFiles []string
	for _, s := range syms {
		if elf.ST_TYPE(s.Info) == elf.STT_FILE {
			// FILE entries carry the ABS section and the source filename.
			if strings.HasSuffix(s.Name, ".c") {
				cFiles = append(cFiles, s.Name)
			}
			continue
		}
		// Mirror bluewheel's readelf-based loader: skip UND symbols; keep
		// bit 0 on Thumb functions (that's how the linker records them).
		if s.Section == elf.SHN_UNDEF || s.Name == "" {
			continue
		}
		out[s.Name] = uint32(s.Value)
	}
	return out, cFiles
}

// readHookRecords reads the .cfw.hook sections of the C objects that linked
// into this payload (as named by the ELF's FILE entries), and returns every
// hook image.py handles (everything except SettingsItem). The file order
// matches bluewheel's compile.hooks, which iterates blob.objects in build
// order; cFiles arrives in the ELF's FILE-symbol order, which is the link
// order and matches build order for the C sources.
func readHookRecords(t *testing.T, workDir string, cFiles []string) []Hook {
	t.Helper()
	// Keep a sorted de-duplicated view so the test output is deterministic
	// even if the ELF repeats a FILE symbol (gcc occasionally does).
	seen := make(map[string]bool, len(cFiles))
	var names []string
	for _, src := range cFiles {
		if seen[src] {
			continue
		}
		seen[src] = true
		names = append(names, src+".o.hooks")
	}
	sort.Strings(names)

	const (
		recordSize    = 64
		kindSettings  = 6
		nameBytes     = 44
	)

	var hooks []Hook
	for _, name := range names {
		path := filepath.Join(workDir, name)
		data, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			// libgcc.a's sources get pulled in by name but have no .o in
			// our work tree (and no .cfw.hook either). Nothing to read.
			continue
		}
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		if len(data) == 0 {
			continue
		}
		if len(data)%recordSize != 0 {
			t.Fatalf("%s: truncated hook records (%d bytes)", path, len(data))
		}
		for off := 0; off < len(data); off += recordSize {
			r := data[off : off+recordSize]
			kind := binary.LittleEndian.Uint32(r[0:4])
			address := binary.LittleEndian.Uint32(r[4:8])
			first := binary.LittleEndian.Uint32(r[8:12])
			second := binary.LittleEndian.Uint32(r[12:16])
			value := binary.LittleEndian.Uint32(r[16:20])
			nameRaw := r[20 : 20+nameBytes]
			zero := bytes.IndexByte(nameRaw, 0)
			if zero < 0 {
				zero = len(nameRaw)
			}
			symbol := string(nameRaw[:zero])
			if kind == kindSettings {
				continue // handled by bluewheel's menus pass, not the image writer.
			}
			before := make([]byte, 4)
			binary.LittleEndian.PutUint32(before, first)
			if kind == uint32(HookJump) {
				more := make([]byte, 4)
				binary.LittleEndian.PutUint32(more, second)
				before = append(before, more...)
			}
			hooks = append(hooks, Hook{
				Kind:    HookKind(kind),
				Address: address,
				Before:  before,
				Value:   value,
				Symbol:  symbol,
			})
		}
	}
	return hooks
}

// --- helpers -----------------------------------------------------------------

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// Unused-import guard until someone drops %x formatting.
var _ = fmt.Sprintf

// TestPlaceHighTrailer: the stock body may end a short trailer past the
// relocator's copy (12 bytes on 2.0.4, 0x24 on 2.0.5), below 0x40 as
// bluewheel's place_high bounds it; a longer one means the tail is wrong.
func TestPlaceHighTrailer(t *testing.T) {
	const loadOffset, source, length = 0x800, 0x1000, 0x4000
	dest := RuntimeBaseClassic + source
	tail := RelocatorTail{Offset: 0x900, Words: [3]uint32{source, dest, length}}
	bssEnd := dest + length + 0x100
	high := bytes.Repeat([]byte{0x5a}, 0x40)
	symbols := map[string]uint32{"__high_start": bssEnd, "__high_end": bssEnd + uint32(len(high))}
	for _, c := range []struct {
		trailer int
		ok      bool
	}{{12, true}, {0x24, true}, {0x3f, true}, {0x40, false}} {
		osos := make([]byte, loadOffset+source+length+c.trailer)
		for i, w := range tail.Words {
			binary.LittleEndian.PutUint32(osos[int(tail.Offset)+4*i:], w)
		}
		img := NewImage(osos, loadOffset)
		_, err := PlaceHigh(img, high, symbols, tail, bssEnd)
		if (err == nil) != c.ok {
			t.Errorf("trailer %#x: %v", c.trailer, err)
		}
		if c.ok && err == nil {
			got := binary.LittleEndian.Uint32(img.Data[int(tail.Offset)+8:])
			if want := bssEnd + uint32(len(high)) - dest; got != want {
				t.Errorf("trailer %#x: copy length %#x, want %#x", c.trailer, got, want)
			}
		}
	}
}
