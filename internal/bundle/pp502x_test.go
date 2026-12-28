// SPDX-License-Identifier: GPL-3.0-or-later

package bundle

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

// The synthetic iPod with video fixture: an osos image with a dead zone at
// its end, hook sites and a resource block holding a Settings Menu, and an
// rsrc image holding a small FAT12 volume. No Apple bytes: everything is
// made up here, laid out as bluewheel's toolkit/pp502x.py reads 1.3's.
const (
	synOsosSize   = 0xf800
	synDeadZone   = 0xf000 // ..synOsosSize, zero; the payload goes here
	synLimit      = 0x10800
	synBlock      = 0x8000 // the resource block
	synMenu       = 24598
	synPayloadLen = 0x780
	synRsrcSize   = 0x10000
	synBoot       = 0x600 // the FAT boot sector, a little into rsrc as on 1.3
)

// The synthetic recipe's results, computed by bluewheel's own replay
// (toolkit/recipe.py apply_pp at bluewheel 3209f58) on the fixture this
// file writes: WHEELHOUSE_TEST_WRITE_PP_FIXTURE=<dir> go test ./internal/bundle
// -run TestPPSynthetic, then in bluewheel
//
//	python3 -c 'import sys,hashlib; sys.path.insert(0, "."); from toolkit import recipe
//	d = sys.argv[1]; o, r = recipe.apply_pp(d, open(d + "/osos", "rb").read(),
//	open(d + "/rsrc", "rb").read()); print(hashlib.sha256(o).hexdigest(),
//	hashlib.sha256(r).hexdigest())' <dir>
//
// so the Go applier is checked against the Python one byte for byte.
const (
	synGoldenOsos = "f4a1d40e15d9c5b246b2fff9dc0c89ddc7d780398df4b4fe8506fc98b6ea091a"
	synGoldenRsrc = "f6980a8aa476c9185ad12e8b90d607d4d579fd0bc0dcecc0303ec82197cb066e"
)

func synFill(b []byte, seed uint32) {
	x := seed
	for i := range b {
		x = x*1103515245 + 12345
		b[i] = byte(x >> 16)
	}
}

func put32(b []byte, at int, v uint32) { binary.LittleEndian.PutUint32(b[at:], v) }

// synRow is a 40-byte Menu row with its label (u16 at 0x18 and 0x20) and
// key (u32 at 0x1c).
func synRow(seed uint32, label uint16, key uint32) []byte {
	row := make([]byte, ppMenuItemSize)
	synFill(row, seed)
	put32(row, 0x18, uint32(label))
	put32(row, 0x1c, key)
	put32(row, 0x20, uint32(label))
	return row
}

// synOsos is the synthetic osos image.
func synOsos() []byte {
	o := make([]byte, synOsosSize)
	synFill(o[:synDeadZone], 1)
	// Hook sites: the words the hooks expect.
	put32(o, 0x1000, 0x1b000123) // a conditional bl (cond 1): call keeps it
	put32(o, 0x2000, 0x00012345) // a pointer
	put32(o, 0x2004, 0x00054321) // a word
	put32(o, 0x3000, 0xe92d40f8) // push: branch
	put32(o, 0x4000, 0xe3a00000) // jump: 8 bytes
	put32(o, 0x4004, 0xe12fff1e)
	// The resource block: 'Str ' (one) and 'Menu' (two: 100, the Settings menu).
	b := synBlock
	const tables = 12 + 16*2 + 12*3
	put32(o, b, 3)
	put32(o, b+4, tables)
	put32(o, b+8, 2)
	section := func(k int, kind string, count, start uint32) {
		at := b + 12 + 16*k
		copy(o[at:], []byte{kind[3], kind[2], kind[1], kind[0]})
		put32(o, at+4, count)
		put32(o, at+8, 0)
		put32(o, at+12, start)
	}
	section(0, "Str ", 1, 12+16*2)
	section(1, "Menu", 2, 12+16*2+12)
	entry := func(at int, id int16, offset, size uint32) {
		binary.LittleEndian.PutUint16(o[at:], uint16(id))
		binary.LittleEndian.PutUint16(o[at+2:], 0)
		put32(o, at+4, offset)
		put32(o, at+8, size)
	}
	data := b + tables
	entry(b+12+16*2, 7, 0, 16)
	entry(b+12+16*2+12, 100, 16, 4+ppMenuItemSize)
	rows := [][]byte{synRow(10, 0x6001, 0x60006001), synRow(11, 0x6002, 0x60006002),
		synRow(12, 0x6003, 0x60006003)}
	menuAt := 16 + 4 + ppMenuItemSize
	entry(b+12+16*2+24, synMenu, uint32(menuAt), uint32(4+ppMenuItemSize*len(rows)))
	copy(o[data:], "a stock string!!")
	put32(o, data+16, 1)
	copy(o[data+20:], synRow(9, 0x5001, 0x50005001))
	put32(o, data+menuAt, uint32(len(rows)))
	for i, r := range rows {
		copy(o[data+menuAt+4+ppMenuItemSize*i:], r)
	}
	return o
}

// synRsrc is the synthetic rsrc image: a FAT12 volume (labelled FAT16, as
// 1.3's is) of 2 KiB clusters with one file in its root.
func synRsrc() []byte {
	r := make([]byte, synRsrcSize)
	synFill(r[:synBoot], 2)
	bs := r[synBoot:]
	bs[0], bs[1], bs[2] = 0xeb, 0x3c, 0x90
	copy(bs[3:], "SYNTHFAT")
	binary.LittleEndian.PutUint16(bs[11:], 512) // bytes per sector
	bs[13] = 4                                  // sectors per cluster
	binary.LittleEndian.PutUint16(bs[14:], 1)   // reserved
	bs[16] = 2                                  // FATs
	binary.LittleEndian.PutUint16(bs[17:], 32)  // root entries
	binary.LittleEndian.PutUint16(bs[19:], uint16((synRsrcSize-synBoot)/512))
	bs[21] = 0xf8
	binary.LittleEndian.PutUint16(bs[22:], 1) // sectors per FAT
	copy(bs[54:], "FAT16   ")
	bs[510], bs[511] = 0x55, 0xaa
	fat1, fat2 := 512, 1024
	for _, f := range []int{fat1, fat2} {
		// Media byte, reserved entry, then a file in clusters 2-3.
		copy(bs[f:], []byte{0xf8, 0xff, 0xff, 0x03, 0xf0, 0xff})
	}
	root := 1536
	copy(bs[root:], "STOCK   BIN")
	bs[root+11] = 0x20
	binary.LittleEndian.PutUint16(bs[root+26:], 2)
	put32(bs, root+28, 3000)
	synFill(bs[root+32*32:root+32*32+4096], 3) // the file's clusters
	return r
}

// synRecipe is the synthetic recipe (recipe.json and its blobs), pinned to
// the synthetic inputs and, when golden, to bluewheel's results.
func synRecipe(t *testing.T, golden bool) fstest.MapFS {
	t.Helper()
	osos, rsrc := synOsos(), synRsrc()
	payload := make([]byte, synPayloadLen)
	synFill(payload, 4)
	copy(payload[0x100:], buildHashPlaceholder)
	extra := make([]byte, 5000)
	synFill(extra, 5)
	upto := uint32(synDeadZone + synPayloadLen)
	hooks := []map[string]any{
		{"kind": "call", "address": 0x1000, "before_hex": "2301001b", "target_hex": "00f00000"},
		{"kind": "pointer", "address": 0x2000, "before_hex": "45230100", "target_hex": "10f00000"},
		{"kind": "word", "address": 0x2004, "before_hex": "21430500", "value_hex": "78563412"},
		{"kind": "branch", "address": 0x3000, "before_hex": "f8402de9", "target_hex": "20f00000"},
		{"kind": "jump", "address": 0x4000, "before_hex": "0000a0e31eff2fe1", "target_hex": "40f00000"},
	}
	goldens := map[string]string{"patched_osos_sha256": "", "patched_rsrc_sha256": ""}
	if golden {
		goldens = map[string]string{"patched_osos_sha256": synGoldenOsos,
			"patched_rsrc_sha256": synGoldenRsrc}
	}
	doc := map[string]any{
		"schema": PPRecipeSchemaV1, "firmware": "1.3", "profile": "synthetic",
		"description": "synthetic", "generator": "pp502x_test.go", "bluewheel_version": "test",
		"family": "pp502x", "load_offset": 0, "runtime_base": 0,
		"image_limit": synLimit, "image_step": 0x800,
		"payload": map[string]any{"blob": "payload.bin", "size": len(payload),
			"sha256": sha256Hex(payload), "file_offset": synDeadZone, "reservation": synLimit - synDeadZone,
			"start": synDeadZone, "end": synDeadZone + synPayloadLen, "upto": upto},
		"hooks":      hooks,
		"stamp_hash": true,
		"inputs":     map[string]string{"osos_sha256": sha256Hex(osos), "rsrc_sha256": sha256Hex(rsrc)},
		"goldens":    goldens,
		"settings_menu": map[string]any{"resource_block": synBlock, "menu": synMenu, "at": upto,
			"items": []map[string]uint32{
				// Key 0: the template's; a copy of the row labelled 0x6002, after row 0x60006003.
				{"key": 0, "label": 0x7eb0, "template": 0x80000000 | 0x6002, "after": 0x60006003},
				// Its own key, a copy of row 0x60006001, at the end (no row 0xdead).
				{"key": 0x60007e01, "label": 0x7e02, "template": 0x60006001, "after": 0xdead},
			}},
		"rsrc_add": map[string]string{"name": "CFW_EXTRA.BIN", "blob": "CFW_EXTRA.BIN"},
	}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return fstest.MapFS{
		"recipe.json":   {Data: raw},
		"payload.bin":   {Data: payload},
		"CFW_EXTRA.BIN": {Data: extra},
	}
}

func loadSyn(t *testing.T, golden bool, edit func(map[string]any)) *LoadedRecipe {
	t.Helper()
	tree := synRecipe(t, golden)
	if edit != nil {
		var doc map[string]any
		if err := json.Unmarshal(tree["recipe.json"].Data, &doc); err != nil {
			t.Fatal(err)
		}
		edit(doc)
		raw, _ := json.Marshal(doc)
		tree["recipe.json"] = &fstest.MapFile{Data: raw}
	}
	lr, err := LoadRecipeFS(tree, ".")
	if err != nil {
		t.Fatal(err)
	}
	return lr
}

// TestPPSynthetic applies the synthetic recipe and checks every step's
// effect, then the result against bluewheel's replay of the same recipe.
func TestPPSynthetic(t *testing.T) {
	if dir := os.Getenv("WHEELHOUSE_TEST_WRITE_PP_FIXTURE"); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for name, f := range synRecipe(t, false) {
			if err := os.WriteFile(filepath.Join(dir, name), f.Data, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		os.WriteFile(filepath.Join(dir, "osos"), synOsos(), 0o644)
		os.WriteFile(filepath.Join(dir, "rsrc"), synRsrc(), 0o644)
		t.Logf("wrote the fixture to %s", dir)
	}
	lr := loadSyn(t, false, nil)
	if !lr.IsPP() || lr.Family != FamilyPP502x || lr.FullyPinned() {
		t.Fatalf("loaded: pp %v, family %q, fully pinned %v", lr.IsPP(), lr.Family, lr.FullyPinned())
	}
	if strings.Join(lr.Files, ",") != "recipe.json,payload.bin,CFW_EXTRA.BIN" {
		t.Fatalf("files %v", lr.Files)
	}
	osos, rsrc := synOsos(), synRsrc()
	keepOsos, keepRsrc := bytes.Clone(osos), bytes.Clone(rsrc)
	res, err := ApplyPP(lr, osos, rsrc)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(osos, keepOsos) || !bytes.Equal(rsrc, keepRsrc) {
		t.Fatal("ApplyPP changed its inputs")
	}
	o := res.Osos
	// The menu copy ends past the stock image: one more 0x800 step.
	if len(o) != 0x10000 {
		t.Fatalf("osos is %#x bytes, want 0x10000", len(o))
	}
	want := func(at int, v uint32, what string) {
		t.Helper()
		if got := binary.LittleEndian.Uint32(o[at:]); got != v {
			t.Errorf("%s at %#x: %#08x, want %#08x", what, at, got, v)
		}
	}
	// bl 0xf000 from 0x1000, cond 1: (0xf000-0x1000-8)/4 = 0x37fe.
	want(0x1000, 0x1b0037fe, "call")
	want(0x2000, 0xf010, "pointer")
	want(0x2004, 0x12345678, "word")
	want(0x3000, 0xea003006, "branch") // b 0xf020 from 0x3000
	want(0x4000, 0xe51ff004, "jump")
	want(0x4004, 0xf040, "jump target")
	// The payload, stamped: the placeholder became the osos's own hash.
	if bytes.Contains(o, []byte(buildHashPlaceholder)) || res.Stamp == "" ||
		!bytes.Equal(o[synDeadZone+0x100:synDeadZone+0x110], []byte(res.Stamp)) {
		t.Errorf("stamp %q not in place", res.Stamp)
	}
	// The Settings menu: its entry points at the copy, which has five rows.
	data := synBlock + 12 + 16*2 + 12*3
	ent := synBlock + 12 + 16*2 + 24
	at := synDeadZone + synPayloadLen
	want(ent+4, uint32(at-data), "Menu offset")
	want(ent+8, 4+ppMenuItemSize*5, "Menu size")
	want(at, 5, "row count")
	row := func(i int) []byte { return o[at+4+ppMenuItemSize*i : at+4+ppMenuItemSize*(i+1)] }
	keys := []uint32{}
	for i := 0; i < 5; i++ {
		keys = append(keys, binary.LittleEndian.Uint32(row(i)[0x1c:]))
	}
	if got := keys; got[0] != 0x60006001 || got[1] != 0x60006002 || got[2] != 0x60006003 ||
		got[3] != 0x60006002 || got[4] != 0x60007e01 {
		t.Errorf("row keys %#x", got)
	}
	if !bytes.Equal(row(3)[:0x18], synRow(11, 0, 0)[:0x18]) || binary.LittleEndian.Uint16(row(3)[0x18:]) != 0x7eb0 {
		t.Error("row 3 is not a relabelled copy of row 1")
	}
	// The stock menu stays where it was, unchanged.
	if !bytes.Equal(o[data+16+4+ppMenuItemSize:data+16+4+ppMenuItemSize+4+3*ppMenuItemSize],
		keepOsos[data+16+4+ppMenuItemSize:data+16+4+ppMenuItemSize+4+3*ppMenuItemSize]) {
		t.Error("the stock Settings menu changed")
	}
	// rsrc: the stock file stays, CFW_EXTRA.BIN reads back.
	v, err := openFatVolume(res.Rsrc, 0, len(res.Rsrc))
	if err != nil || !v.fat12 {
		t.Fatalf("rsrc volume: %v (fat12 %v)", err, v != nil && v.fat12)
	}
	slot := v.find(-1, "CFW_EXTRA.BIN")
	if slot < 0 {
		t.Fatal("CFW_EXTRA.BIN not in rsrc's root")
	}
	if v.find(-1, "STOCK.BIN") < 0 {
		t.Fatal("the stock file is gone")
	}
	if sha256Hex(res.Osos) != synGoldenOsos || sha256Hex(res.Rsrc) != synGoldenRsrc {
		t.Errorf("results %s / %s differ from bluewheel's replay %s / %s", sha256Hex(res.Osos),
			sha256Hex(res.Rsrc), synGoldenOsos, synGoldenRsrc)
	}
	// Pinned, the goldens pass.
	pinned := loadSyn(t, true, nil)
	if _, err := ApplyPP(pinned, synOsos(), synRsrc()); err != nil {
		t.Errorf("pinned: %v", err)
	}
}

// TestPPRefusals: every gate refuses before anything is returned.
func TestPPRefusals(t *testing.T) {
	cases := map[string]struct {
		edit       func(map[string]any)
		osos, rsrc func([]byte)
		want       string
	}{
		"other osos":   {osos: func(b []byte) { b[5] ^= 1 }, want: "Apple's osos"},
		"other rsrc":   {rsrc: func(b []byte) { b[5] ^= 1 }, want: "Apple's rsrc"},
		"wrong golden": {edit: func(d map[string]any) { d["goldens"].(map[string]any)["patched_osos_sha256"] = strings.Repeat("0", 64) }, want: "custom osos"},
		"wrong rsrc golden": {edit: func(d map[string]any) {
			d["goldens"].(map[string]any)["patched_rsrc_sha256"] = strings.Repeat("0", 64)
		}, want: "custom rsrc"},
		"wrong stamp": {edit: func(d map[string]any) { d["goldens"].(map[string]any)["bundle_stamp"] = "0123456789abcdef" }, want: "stamp"},
		"hook site": {edit: func(d map[string]any) {
			d["hooks"].([]any)[1].(map[string]any)["before_hex"] = "00000000"
		}, want: "expected"},
		"dead zone not zero": {osos: func(b []byte) { b[synDeadZone+0x10] = 1 }, want: "not all zero",
			edit: func(d map[string]any) { d["inputs"].(map[string]any)["osos_sha256"] = "" }},
		"no template": {edit: func(d map[string]any) {
			d["settings_menu"].(map[string]any)["items"].([]any)[0].(map[string]any)["template"] = 0x1234
		}, want: "no item"},
		"duplicate key": {edit: func(d map[string]any) {
			d["settings_menu"].(map[string]any)["items"].([]any)[1].(map[string]any)["key"] = 0x60006002
		}, want: "already has an item with key"},
		"no menu": {edit: func(d map[string]any) { d["settings_menu"].(map[string]any)["menu"] = 99 }, want: "no Menu 99"},
		"no resource block": {edit: func(d map[string]any) {
			d["settings_menu"].(map[string]any)["resource_block"] = 0x100
		}, want: "no resource block"},
		"copy past the limit": {edit: func(d map[string]any) { d["image_limit"] = 0xf800 }, want: "does not fit"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			lr := loadSyn(t, false, c.edit)
			osos, rsrc := synOsos(), synRsrc()
			if c.osos != nil {
				c.osos(osos)
			}
			if c.rsrc != nil {
				c.rsrc(rsrc)
			}
			_, err := ApplyPP(lr, osos, rsrc)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("want an error containing %q, got %v", c.want, err)
			}
		})
	}
}

// TestPPRecipeLoadRefusals: recipe.json that does not add up is refused.
func TestPPRecipeLoadRefusals(t *testing.T) {
	cases := map[string]func(map[string]any){
		"family":    func(d map[string]any) { d["family"] = "s5l8702" },
		"step":      func(d map[string]any) { d["image_step"] = 0x7ff },
		"upto":      func(d map[string]any) { d["payload"].(map[string]any)["upto"] = 1 },
		"blob hash": func(d map[string]any) { d["payload"].(map[string]any)["sha256"] = strings.Repeat("0", 64) },
		"hook":      func(d map[string]any) { d["hooks"].([]any)[0].(map[string]any)["before_hex"] = "00" },
		"no items":  func(d map[string]any) { d["settings_menu"].(map[string]any)["items"] = []any{} },
	}
	for name, edit := range cases {
		t.Run(name, func(t *testing.T) {
			tree := synRecipe(t, false)
			var doc map[string]any
			json.Unmarshal(tree["recipe.json"].Data, &doc)
			edit(doc)
			raw, _ := json.Marshal(doc)
			tree["recipe.json"] = &fstest.MapFile{Data: raw}
			if _, err := LoadRecipeFS(tree, "."); err == nil {
				t.Fatal("loaded")
			}
		})
	}
}

// TestPPRecipeIsNotClassic: the Classic's bundle builder refuses an iPod
// with video recipe, and the embedded gate pins its four hashes.
func TestPPRecipeIsNotClassic(t *testing.T) {
	lr := loadSyn(t, true, nil)
	if _, err := BuildBundle(lr, nil, nil); !errors.Is(err, ErrPPRecipe) {
		t.Fatalf("BuildBundle: %v", err)
	}
	tree := fstest.MapFS{}
	for name, f := range synRecipe(t, true) {
		tree["1.3/synthetic/"+name] = f
	}
	withEmbedded(t, tree)
	if _, err := LoadEmbedded("1.3", "synthetic"); err != nil {
		t.Fatalf("pinned synthetic recipe: %v", err)
	}
	tree = fstest.MapFS{}
	for name, f := range synRecipe(t, false) {
		tree["1.3/synthetic/"+name] = f
	}
	withEmbedded(t, tree)
	if _, err := LoadEmbedded("1.3", "synthetic"); err == nil || !strings.Contains(err.Error(), "does not pin") {
		t.Fatalf("unpinned synthetic recipe: %v", err)
	}
}

// TestPPRecipesMatchBluewheel (WHEELHOUSE_TEST_RECIPES_13=<dir>, with
// WHEELHOUSE_TEST_STOCK_OSOS_13 and WHEELHOUSE_TEST_STOCK_RSRC_13: Apple's
// 1.3 osos and rsrc images): every recipe under dir (bluewheel's build.py
// --fw 1.3 --emit-recipe output) applies, its goldens hold, and where the
// build left its osos.bin / rsrc.bin next to it, wheelhouse's result is
// byte for byte bluewheel's.
func TestPPRecipesMatchBluewheel(t *testing.T) {
	root := os.Getenv("WHEELHOUSE_TEST_RECIPES_13")
	osos, rsrc := stock13(t)
	if root == "" || osos == nil {
		t.Skip("set WHEELHOUSE_TEST_RECIPES_13, WHEELHOUSE_TEST_STOCK_OSOS_13 and WHEELHOUSE_TEST_STOCK_RSRC_13")
	}
	ran := 0
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.Name() != "recipe.json" {
			return err
		}
		dir := filepath.Dir(p)
		lr, err := LoadRecipeDir(dir)
		if err != nil {
			t.Errorf("%s: %v", dir, err)
			return nil
		}
		if !lr.IsPP() {
			return nil
		}
		ran++
		res, err := ApplyPP(lr, osos, rsrc)
		if err != nil {
			t.Errorf("%s: %v", dir, err)
			return nil
		}
		if lr.PatchedOsosSHA256 == "" || lr.PatchedRsrcSHA256 == "" {
			t.Errorf("%s: no goldens to check against", dir)
		}
		for name, got := range map[string][]byte{"osos.bin": res.Osos, "rsrc.bin": res.Rsrc} {
			if want, err := os.ReadFile(filepath.Join(dir, name)); err == nil && !bytes.Equal(got, want) {
				t.Errorf("%s: %s differs from bluewheel's", dir, name)
			}
		}
		t.Logf("%s/%s: osos %.16s… rsrc %.16s… stamp %q", lr.Firmware, lr.Profile,
			sha256Hex(res.Osos), sha256Hex(res.Rsrc), res.Stamp)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if ran == 0 {
		t.Fatalf("no 1.3 recipe under %s", root)
	}
}

// stock13 reads Apple's 1.3 osos and rsrc images from
// WHEELHOUSE_TEST_STOCK_{OSOS,RSRC}_13, or returns nils.
func stock13(t *testing.T) (osos, rsrc []byte) {
	t.Helper()
	op, rp := os.Getenv("WHEELHOUSE_TEST_STOCK_OSOS_13"), os.Getenv("WHEELHOUSE_TEST_STOCK_RSRC_13")
	if op == "" || rp == "" {
		return nil, nil
	}
	return mustRead(t, op), mustRead(t, rp)
}

// TestPPPluginsMatchBluewheel applies the embedded 1.3 base recipes with
// the plugins bluewheel's own builds put on the iPod (`build.py base --fw
// 1.3 --plugins ... [--plugins-off ...] --revision <its version>`, with the
// firmware: osos.bin, rsrc.bin, store.bin) and compares the three, byte
// for byte. The plugins chosen are read from bluewheel's rsrc.bin, the
// switched-off ones from its store.bin. WHEELHOUSE_TEST_PP_BUILDS is a
// directory of such builds (any depth); Apple's images come from
// WHEELHOUSE_TEST_STOCK_{OSOS,RSRC}_13.
func TestPPPluginsMatchBluewheel(t *testing.T) {
	root := os.Getenv("WHEELHOUSE_TEST_PP_BUILDS")
	osos, rsrc := stock13(t)
	if root == "" || osos == nil {
		t.Skip("set WHEELHOUSE_TEST_PP_BUILDS, WHEELHOUSE_TEST_STOCK_OSOS_13 and WHEELHOUSE_TEST_STOCK_RSRC_13")
	}
	ran := 0
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.Name() != "store.bin" {
			return err
		}
		dir := filepath.Dir(p)
		ran++
		lr, err := LoadEmbedded("1.3", filepath.Base(dir))
		if err != nil {
			t.Fatalf("%s: %v", dir, err)
		}
		want := map[string][]byte{}
		for _, name := range []string{"osos.bin", "rsrc.bin", "store.bin"} {
			want[name] = mustRead(t, filepath.Join(dir, name))
		}
		lr.Selected = nil
		for _, f := range lr.Plugins.Files {
			path := lr.Plugins.Directory + "/" + f.Name + lr.Plugins.Suffix
			if _, err := ReadRsrcPathInSpan(want["rsrc.bin"], path, 0, len(want["rsrc.bin"])); err == nil {
				lr.Selected = append(lr.Selected, f.Name)
			}
		}
		disabled, ok := ParseStore(want["store.bin"])
		if !ok {
			t.Fatalf("%s: store.bin is no store record", dir)
		}
		res, err := ApplyPP(lr, osos, rsrc)
		if err != nil {
			t.Fatalf("%s: %v", dir, err)
		}
		for name, got := range map[string][]byte{"osos.bin": res.Osos, "rsrc.bin": res.Rsrc,
			"store.bin": PackStore(disabled)} {
			if !bytes.Equal(got, want[name]) {
				t.Errorf("%s (%v): %s differs from bluewheel's", dir, lr.Selected, name)
			}
		}
		t.Logf("%s: %v, switched off %#x, %d bytes of RAM", lr.Profile, lr.Selected, disabled,
			lr.Plugins.RAM(lr.Selected))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if ran == 0 {
		t.Fatalf("no bluewheel build with a store.bin under %s", root)
	}
}

// TestPPInputsWithoutZeros: Apple's images for 512-byte sectors (the
// recipe's inputs without the zeros around them, inputs.same) build what
// the inputs themselves build.
func TestPPInputsWithoutZeros(t *testing.T) {
	osos, rsrc := stock13(t)
	if osos == nil || !UsesPlugins("1.3") {
		t.Skip("set WHEELHOUSE_TEST_STOCK_OSOS_13 and WHEELHOUSE_TEST_STOCK_RSRC_13 (and embed 1.3's base)")
	}
	lr, err := LoadEmbedded("1.3", "base+bt+formats")
	if err != nil {
		t.Fatal(err)
	}
	so, sr := lr.PP.Same["osos"], lr.PP.Same["rsrc"]
	osos512 := osos[so.Zeros[0] : len(osos)-so.Zeros[1]]
	rsrc512 := rsrc[sr.Zeros[0] : len(rsrc)-sr.Zeros[1]]
	if checkSHA("osos", osos512, so.SHA256) != nil || checkSHA("rsrc", rsrc512, sr.SHA256) != nil {
		t.Fatal("the stock images without their zeros are not the recipe's inputs.same")
	}
	want, err := ApplyPP(lr, osos, rsrc)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ApplyPP(lr, osos512, rsrc512)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.Osos, want.Osos) || !bytes.Equal(got.Rsrc, want.Rsrc) {
		t.Error("the 512-byte inputs build something else")
	}
	if _, err := ApplyPP(lr, osos512[1:], rsrc512); err == nil {
		t.Error("an osos that is neither input applied")
	}
}

func TestStoreRecord(t *testing.T) {
	// bluewheel toolkit/plugin.py: pack_store(1 << 4 | 1 << 13).
	want := "42575354010014001020000000000000"
	rec := PackStore(1<<4 | 1<<13)
	if got := hex.EncodeToString(rec[:16]); got != want {
		t.Errorf("record %s, want %s", got, want)
	}
	if d, ok := ParseStore(rec); !ok || d != 1<<4|1<<13 {
		t.Errorf("ParseStore = %#x, %v", d, ok)
	}
	rec[8] ^= 1
	if _, ok := ParseStore(rec); ok || !IsStoreRecord(rec) {
		t.Error("a record with a bad CRC parsed")
	}
	if _, ok := ParseStore(make([]byte, StoreRecordSize)); ok {
		t.Error("zeros parsed as a record")
	}
}

func TestPluginsRAM(t *testing.T) {
	p := &Plugins{Files: []Plugin{{Name: "a", RAM: 100, Sidecar: []byte{1}, SidecarRAM: 10},
		{Name: "debug", Debug: true, RAM: 5}, {Name: "b", RAM: 1000}}}
	if got := p.RAM([]string{"a", "b"}); got != 1100 {
		t.Errorf("RAM = %d", got)
	}
	if got := p.RAM([]string{"a", "debug"}); got != 115 {
		t.Errorf("RAM with debug = %d", got)
	}
	if err := p.CheckRAM([]string{"a", "b"}, 1099); err == nil || !strings.Contains(err.Error(), "choose fewer") {
		t.Errorf("over the limit: %v", err)
	}
	if err := p.CheckRAM([]string{"a", "b"}, 0); err != nil {
		t.Errorf("no limit: %v", err)
	}
}
