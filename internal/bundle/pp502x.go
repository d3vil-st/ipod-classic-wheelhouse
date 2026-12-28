// SPDX-License-Identifier: GPL-3.0-or-later

// The iPod with video (5.5G, PortalPlayer PP502x, firmware 1.3) recipe
// applier: a Go port of bluewheel's toolkit/recipe.py apply_pp, which
// replays build.py build_pp (toolkit/image.py, pp502x.py
// splice_settings_items, bundle.py add_rsrc_file / stamp_hash; all
// GPL-3.0-or-later) on Apple's own plaintext osos and rsrc images.
//
// Apple's 1.3 IPSW holds both images in the clear (no DFU, no decrypt):
// the device layer reads them out of the pinned firmware file, and this
// turns them into the build's osos and rsrc, gated by the recipe's input
// pins and goldens. Nothing here knows about partitions or devices.

package bundle

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
)

// PPRecipeSchemaV1 is the schema tag of bluewheel's iPod with video recipes
// (toolkit/recipe.py emit_pp).
const PPRecipeSchemaV1 = "bluewheel-pp502x-recipe-v1"

// PPRecipeSchemaV2 is v1 plus now_playing_rating (the rating feature's
// Now Playing View copies); only recipes with that key are v2, so an
// installer that does not know it refuses them.
const PPRecipeSchemaV2 = "bluewheel-pp502x-recipe-v2"

// FamilyPP502x names the iPod with video's recipes (LoadedRecipe.Family).
const FamilyPP502x = "pp502x"

// ErrPPRecipe is the refusal of a Classic path given an iPod with video
// recipe.
var ErrPPRecipe = errors.New("this is an iPod with video (pp502x) recipe, not an iPod classic one")

// ppRecipeFile is recipe.json as emit_pp writes it.
type ppRecipeFile struct {
	Schema      string `json:"schema"`
	Firmware    string `json:"firmware"`
	Profile     string `json:"profile"`
	Description string `json:"description"`
	Generator   string `json:"generator"`
	Version     string `json:"bluewheel_version"`
	Family      string `json:"family"`
	LoadOffset  uint32 `json:"load_offset"`
	RuntimeBase uint32 `json:"runtime_base"`
	ImageLimit  uint32 `json:"image_limit"`
	ImageStep   uint32 `json:"image_step"`
	Payload     struct {
		Blob        string `json:"blob"`
		Size        uint32 `json:"size"`
		SHA256      string `json:"sha256"`
		FileOffset  uint32 `json:"file_offset"`
		Reservation uint32 `json:"reservation"`
		Start       uint32 `json:"start"`
		End         uint32 `json:"end"`
		Upto        uint32 `json:"upto"`
	} `json:"payload"`
	Hooks        []recipeHook `json:"hooks"`
	SettingsMenu *struct {
		ResourceBlock uint32       `json:"resource_block"`
		Menu          int16        `json:"menu"`
		At            uint32       `json:"at"`
		Items         []PPMenuItem `json:"items"`
	} `json:"settings_menu,omitempty"`
	NowPlayingRating *struct {
		ResourceBlock uint32     `json:"resource_block"`
		SlotIDs       [][]uint16 `json:"slot_ids"`
		Star          []uint32   `json:"star"`
	} `json:"now_playing_rating,omitempty"`
	StampHash bool           `json:"stamp_hash"`
	RsrcAdd   *recipeRsrcAdd `json:"rsrc_add,omitempty"`
	Plugins   *pluginsFile   `json:"plugins,omitempty"`
	Inputs    struct {
		OsosSHA256 string `json:"osos_sha256"`
		RsrcSHA256 string `json:"rsrc_sha256"`
		// Same: the images of Apple's files for disks of 512-byte sectors
		// (iPod_13.1.3, iPod_20.1.3), which are the ones above without
		// Zeros[0] zeros before them and Zeros[1] after (pp502x.with_zeros).
		Same map[string]struct {
			SHA256 string `json:"sha256"`
			Zeros  [2]int `json:"zeros"`
		} `json:"same"`
	} `json:"inputs"`
	Goldens struct {
		PatchedOsosSHA256 string `json:"patched_osos_sha256"`
		PatchedRsrcSHA256 string `json:"patched_rsrc_sha256"`
		BundleStamp       string `json:"bundle_stamp"`
	} `json:"goldens"`
}

// PPMenuItem is one Settings row the splice adds (src/pp/pp.h
// PATCH_SETTINGS_ITEM): a copy of the stock row Template (a key, or
// 0x80000000 | a label), given Label and Key (0: the template's), after the
// row After (else at the end).
type PPMenuItem struct {
	Key      uint32 `json:"key"`
	Label    uint32 `json:"label"`
	Template uint32 `json:"template"`
	After    uint32 `json:"after"`
}

// PPMenuSplice copies the stock Menu resource Menu of the resource block at
// file offset ResourceBlock to runtime address At with Items added, and
// points the resource entry there. The rows' bytes come from the user's
// osos; the recipe has only these numbers.
type PPMenuSplice struct {
	ResourceBlock uint32
	Menu          int16
	At            uint32
	Items         []PPMenuItem
}

// PPRatingSplice copies Now Playing's two song-line Views of the resource
// block at file offset ResourceBlock with five star slots under the album
// (pp502x.splice_rating_views): SlotIDs[view] are the slots' 'BMap' IDs
// (no cover, cover), Star is width, height, gap, top. The Views' bytes
// come from the user's osos.
type PPRatingSplice struct {
	ResourceBlock uint32
	SlotIDs       [2][]uint16
	Star          [4]uint32
}

// PPRecipe is an iPod with video recipe, ready to apply (ApplyPP).
type PPRecipe struct {
	LoadOffset, RuntimeBase uint32
	ImageLimit, ImageStep   uint32
	Payload                 []byte
	PayloadStart            uint32 // runtime address
	PayloadEnd              uint32
	PayloadLimit            uint32 // start + reservation
	PayloadFileOffset       uint32
	PayloadUpto             uint32 // the stock bytes start..upto must be zero
	Hooks                   []Hook // targets resolved (Symbol empty)
	Menu                    *PPMenuSplice
	Rating                  *PPRatingSplice // schema v2 only
	StampHash               bool
	RsrcAdd                 *MSERsrcAdd
	// Same: Apple's images for 512-byte sectors, by name ("osos",
	// "rsrc"): their SHA-256 and the zeros that make them the inputs'.
	Same map[string]PPSameImage
}

// PPSameImage is an image of Apple's 1.3 for disks of 512-byte sectors:
// the recipe's input without Zeros[0] zero bytes before it and Zeros[1]
// after.
type PPSameImage struct {
	SHA256 string
	Zeros  [2]int
}

// loadPPRecipe is LoadRecipeFS for schema PPRecipeSchemaV1; read reads a
// blob next to recipe.json (and records it in the file list).
func loadPPRecipe(raw []byte, read func(string) ([]byte, error), files func() []string) (*LoadedRecipe, error) {
	var rf ppRecipeFile
	if err := json.Unmarshal(raw, &rf); err != nil {
		return nil, fmt.Errorf("recipe: parse: %w", err)
	}
	if rf.Family != FamilyPP502x {
		return nil, fmt.Errorf("recipe: family %q, not %q", rf.Family, FamilyPP502x)
	}
	if (rf.NowPlayingRating != nil) != (rf.Schema == PPRecipeSchemaV2) {
		return nil, errors.New("recipe: now_playing_rating goes with schema v2, and only it")
	}
	if rf.ImageStep == 0 || rf.ImageLimit%rf.ImageStep != 0 {
		return nil, fmt.Errorf("recipe: image_limit %#x is not whole %#x-byte steps", rf.ImageLimit, rf.ImageStep)
	}
	p := rf.Payload
	if p.End < p.Start || p.Upto < p.End || p.Start+p.Reservation < p.Upto ||
		p.FileOffset != p.Start-rf.RuntimeBase+rf.LoadOffset {
		return nil, fmt.Errorf("recipe: payload %#x..%#x (upto %#x, reservation %#x, file offset %#x) "+
			"does not add up", p.Start, p.End, p.Upto, p.Reservation, p.FileOffset)
	}
	payload, err := read(p.Blob)
	if err != nil {
		return nil, fmt.Errorf("recipe: payload blob: %w", err)
	}
	if uint32(len(payload)) != p.Size {
		return nil, fmt.Errorf("recipe: payload blob is %d bytes; recipe says %d", len(payload), p.Size)
	}
	if err := checkSHA("recipe: payload blob", payload, p.SHA256); err != nil {
		return nil, err
	}
	hooks, err := parseHooks(rf.Hooks)
	if err != nil {
		return nil, err
	}
	rec := &PPRecipe{
		LoadOffset: rf.LoadOffset, RuntimeBase: rf.RuntimeBase,
		ImageLimit: rf.ImageLimit, ImageStep: rf.ImageStep,
		Payload: payload, PayloadStart: p.Start, PayloadEnd: p.End,
		PayloadLimit: p.Start + p.Reservation, PayloadFileOffset: p.FileOffset, PayloadUpto: p.Upto,
		Hooks: hooks, StampHash: rf.StampHash,
	}
	if m := rf.SettingsMenu; m != nil {
		if len(m.Items) == 0 {
			return nil, errors.New("recipe: settings_menu without items")
		}
		rec.Menu = &PPMenuSplice{ResourceBlock: m.ResourceBlock, Menu: m.Menu, At: m.At,
			Items: append([]PPMenuItem(nil), m.Items...)}
	}
	if n := rf.NowPlayingRating; n != nil {
		if len(n.SlotIDs) != 2 || len(n.SlotIDs[0]) == 0 || len(n.SlotIDs[1]) == 0 || len(n.Star) != 4 {
			return nil, errors.New("recipe: now_playing_rating needs slot_ids for 2 Views and " +
				"star = width, height, gap, top")
		}
		rec.Rating = &PPRatingSplice{ResourceBlock: n.ResourceBlock,
			SlotIDs: [2][]uint16{append([]uint16(nil), n.SlotIDs[0]...), append([]uint16(nil), n.SlotIDs[1]...)},
			Star:    [4]uint32(n.Star)}
	}
	if rf.RsrcAdd != nil {
		blob, err := read(rf.RsrcAdd.Blob)
		if err != nil {
			return nil, fmt.Errorf("recipe: rsrc_add blob %q: %w", rf.RsrcAdd.Blob, err)
		}
		rec.RsrcAdd = &MSERsrcAdd{Name: rf.RsrcAdd.Name, Blob: blob}
	}
	for name, same := range rf.Inputs.Same {
		if name != "osos" && name != "rsrc" || same.SHA256 == "" || same.Zeros[0] < 0 || same.Zeros[1] < 0 {
			return nil, fmt.Errorf("recipe: inputs.same %q is not an osos or rsrc image with its zeros", name)
		}
		if rec.Same == nil {
			rec.Same = map[string]PPSameImage{}
		}
		rec.Same[name] = PPSameImage{SHA256: same.SHA256, Zeros: same.Zeros}
	}
	var plugins *Plugins
	if rf.Plugins != nil {
		if plugins, err = loadPlugins(rf.Plugins, read); err != nil {
			return nil, fmt.Errorf("recipe: %w", err)
		}
	}
	return &LoadedRecipe{
		Plugins:           plugins,
		Family:            FamilyPP502x,
		PP:                rec,
		Firmware:          rf.Firmware,
		Profile:           rf.Profile,
		Description:       rf.Description,
		Generator:         rf.Generator,
		Version:           rf.Version,
		InputsOsosSHA256:  rf.Inputs.OsosSHA256,
		InputsRsrcSHA256:  rf.Inputs.RsrcSHA256,
		PatchedOsosSHA256: rf.Goldens.PatchedOsosSHA256,
		PatchedRsrcSHA256: rf.Goldens.PatchedRsrcSHA256,
		BundleStamp:       rf.Goldens.BundleStamp,
		Files:             files(),
	}, nil
}

// parseHooks turns recipe.json's hooks into the applier's, as LoadRecipeFS
// does for the Classic.
func parseHooks(in []recipeHook) ([]Hook, error) {
	hooks := make([]Hook, 0, len(in))
	for i, rh := range in {
		kind, err := parseHookKind(rh.Kind)
		if err != nil {
			return nil, fmt.Errorf("recipe: hook %d: %w", i, err)
		}
		before, err := hex.DecodeString(rh.BeforeHex)
		if err != nil {
			return nil, fmt.Errorf("recipe: hook %d: before_hex: %w", i, err)
		}
		want := 4
		if kind == HookJump {
			want = 8
		}
		if len(before) != want {
			return nil, fmt.Errorf("recipe: hook %d (%s): before must be %d bytes, got %d",
				i, rh.Kind, want, len(before))
		}
		valueHex := rh.TargetHex
		if kind == HookWord {
			valueHex = rh.ValueHex
		}
		if valueHex == "" {
			return nil, fmt.Errorf("recipe: hook %d (%s): no value_hex / target_hex", i, rh.Kind)
		}
		value, err := parseLEUint32(valueHex)
		if err != nil {
			return nil, fmt.Errorf("recipe: hook %d: %w", i, err)
		}
		hooks = append(hooks, Hook{Kind: kind, Address: rh.Address, Before: before, Value: value})
	}
	return hooks, nil
}

// PPResult is what ApplyPP builds: the osos and rsrc images of the custom
// firmware, and the CFW Info stamp (empty in builds without one).
type PPResult struct {
	Osos, Rsrc []byte
	Stamp      string
}

// ApplyPP applies an iPod with video recipe to Apple's osos and rsrc
// images (as Apple's firmware file holds them; never mutated). It refuses,
// before building, inputs that are not the recipe's, and, after, a result
// whose hashes are not the recipe's goldens (when pinned: an embedded
// recipe always is).
//
// The steps are bluewheel's build_pp's, in its order: the image grows with
// zeros to ImageLimit; the payload goes at its file offset after checking
// the stock bytes to PayloadUpto are zero; the hooks, each checking its
// stock word; the Settings-menu splice; the image is cut to whole
// ImageSteps past the payload or the menu copy and the CFW Info placeholder
// stamped; CFW_EXTRA.BIN into rsrc's FAT volume. A schema v2 recipe also
// copies the Now Playing Views after the menu copy or the payload.
func ApplyPP(lr *LoadedRecipe, osos, rsrc []byte) (*PPResult, error) {
	if lr == nil || lr.PP == nil {
		return nil, errors.New("ApplyPP: not an iPod with video recipe")
	}
	r := lr.PP
	osos, rsrc = r.withZeros("osos", osos), r.withZeros("rsrc", rsrc)
	if err := checkSHA("Apple's osos", osos, lr.InputsOsosSHA256); err != nil {
		return nil, err
	}
	if err := checkSHA("Apple's rsrc", rsrc, lr.InputsRsrcSHA256); err != nil {
		return nil, err
	}
	if uint32(len(osos)) > r.ImageLimit {
		return nil, fmt.Errorf("the osos image is %#x bytes, past the recipe's limit %#x", len(osos), r.ImageLimit)
	}
	img := NewImage(osos, r.LoadOffset)
	img.RuntimeBase = r.RuntimeBase
	img.Data = append(img.Data, make([]byte, int(r.ImageLimit)-len(img.Data))...)

	symbols := map[string]uint32{
		"__payload_start":       r.PayloadStart,
		"__payload_end":         r.PayloadEnd,
		"__payload_limit":       r.PayloadLimit,
		"__payload_file_offset": r.PayloadFileOffset,
		"__osos_load_offset":    r.LoadOffset,
	}
	upto := r.PayloadUpto
	if _, _, err := PlacePayload(img, r.Payload, symbols, &upto); err != nil {
		return nil, fmt.Errorf("payload: %w", err)
	}
	if err := ApplyHooks(img, r.Hooks, symbols); err != nil {
		return nil, fmt.Errorf("hooks: %w", err)
	}
	end := upto
	if r.Menu != nil {
		var err error
		if end, err = spliceSettingsItems(img, r.Menu, r.ImageLimit); err != nil {
			return nil, fmt.Errorf("Settings menu: %w", err)
		}
	}
	if r.Rating != nil {
		var err error
		if end, err = spliceRatingViews(img, r.Rating, (end+3)&^3, r.ImageLimit); err != nil {
			return nil, fmt.Errorf("Now Playing rating: %w", err)
		}
	}
	step := int(r.ImageStep)
	if n := (img.Offset(end) + step - 1) / step * step; n < len(img.Data) {
		img.Data = img.Data[:n]
	}
	res := &PPResult{Osos: img.Data}
	if r.StampHash {
		digest, n, err := StampHash(res.Osos)
		if err != nil {
			return nil, err
		}
		if n > 0 {
			res.Stamp = digest
		}
	}
	res.Rsrc = append([]byte(nil), rsrc...)
	if r.RsrcAdd != nil {
		if err := AddRsrcFileInSpan(res.Rsrc, r.RsrcAdd.Name, r.RsrcAdd.Blob, 0, len(res.Rsrc)); err != nil {
			return nil, fmt.Errorf("rsrc: %s: %w", r.RsrcAdd.Name, err)
		}
	}
	if err := checkSHA("custom osos", res.Osos, lr.PatchedOsosSHA256); err != nil {
		return nil, err
	}
	if err := checkSHA("custom rsrc", res.Rsrc, lr.PatchedRsrcSHA256); err != nil {
		return nil, err
	}
	if lr.BundleStamp != "" && res.Stamp != lr.BundleStamp {
		return nil, fmt.Errorf("custom osos stamp %q; recipe pins %q", res.Stamp, lr.BundleStamp)
	}
	if lr.Plugins != nil { // the base's goldens checked: now the plugins chosen
		selected, err := lr.selection()
		if err != nil {
			return nil, err
		}
		if err := lr.Plugins.CheckRAM(selected, PPPluginRAM); err != nil {
			return nil, err
		}
		if err := lr.Plugins.addToRsrc(res.Rsrc, selected); err != nil {
			return nil, err
		}
	}
	return res, nil
}

// withZeros is Apple's image `name` as the recipe's inputs have it: an
// image of the files for 512-byte sectors (Same) gets its zeros before
// and after (pp502x.with_zeros); any other is returned as it is.
func (r *PPRecipe) withZeros(name string, data []byte) []byte {
	same, ok := r.Same[name]
	if !ok || checkSHA("", data, same.SHA256) != nil {
		return data
	}
	out := make([]byte, same.Zeros[0]+len(data)+same.Zeros[1])
	copy(out[same.Zeros[0]:], data)
	return out
}

// PPPluginRAM is the RAM the iPod with video has for its plugins while
// loaded (bluewheel v1.4.0: from CFW_EXTRA's end to src/pp/plugin_host.h
// ARENA_END less a cache line, 791,648 bytes; the recipe does not name
// it). All twelve of v1.4.0 take 396,544.
const PPPluginRAM = 791_648

// ppMenuItemSize is a Menu resource row's size (pp502x.MENU_ITEM).
const ppMenuItemSize = 40

type resourceKey struct {
	kind string
	id   int16
}

// ppResources is pp502x.resources: the resource table of the block at
// block, {(type, id): file offset of its 12-byte entry (i16 id, u16, u32
// offset from the block data, u32 size)}, and where the block data starts.
func ppResources(data []byte, block int) (map[resourceKey]int, int, error) {
	u32 := func(at int) (uint32, error) {
		if at < 0 || at+4 > len(data) {
			return 0, fmt.Errorf("resource block at %#x runs past the image", block)
		}
		return binary.LittleEndian.Uint32(data[at:]), nil
	}
	one, err := u32(block)
	if err != nil {
		return nil, 0, err
	}
	tables, _ := u32(block + 4)
	sections, _ := u32(block + 8)
	if one != 3 || sections == 0 || sections >= 50 {
		return nil, 0, fmt.Errorf("no resource block at %#x", block)
	}
	table := map[resourceKey]int{}
	total := 0
	for k := 0; k < int(sections); k++ {
		at := block + 12 + 16*k
		if _, err := u32(at + 12); err != nil {
			return nil, 0, err
		}
		kind := string([]byte{data[at+3], data[at+2], data[at+1], data[at]})
		count := int(binary.LittleEndian.Uint32(data[at+4:]))
		start := int(binary.LittleEndian.Uint32(data[at+12:]))
		total += count
		if count > len(data)/12 {
			return nil, 0, fmt.Errorf("resource block at %#x does not add up", block)
		}
		for x := 0; x < count; x++ {
			position := block + start + 12*x
			if position < 0 || position+2 > len(data) {
				return nil, 0, fmt.Errorf("resource block at %#x runs past the image", block)
			}
			table[resourceKey{kind, int16(binary.LittleEndian.Uint16(data[position:]))}] = position
		}
	}
	if 12+16*int(sections)+12*total != int(tables) {
		return nil, 0, fmt.Errorf("resource block at %#x does not add up", block)
	}
	return table, block + int(tables), nil
}

// spliceSettingsItems is pp502x.splice_settings_items: it copies the Menu
// to m.At with one row per item and points its resource entry there (the
// stock menu stays as it was). Returns the copy's end (a runtime address).
func spliceSettingsItems(img *Image, m *PPMenuSplice, limit uint32) (uint32, error) {
	table, dataStart, err := ppResources(img.Data, int(m.ResourceBlock))
	if err != nil {
		return 0, err
	}
	position, ok := table[resourceKey{"Menu", m.Menu}]
	if !ok {
		return 0, fmt.Errorf("no Menu %d in the resource block", m.Menu)
	}
	if position+12 > len(img.Data) {
		return 0, fmt.Errorf("Menu %d's entry runs past the image", m.Menu)
	}
	stockEntry := append([]byte(nil), img.Data[position+4:position+12]...)
	offset := int(binary.LittleEndian.Uint32(stockEntry))
	size := int(binary.LittleEndian.Uint32(stockEntry[4:]))
	if size < 4 || dataStart+offset < 0 || dataStart+offset+size > len(img.Data) {
		return 0, fmt.Errorf("Menu %d (%d bytes at %#x) is outside the image", m.Menu, size, dataStart+offset)
	}
	menu := img.Data[dataStart+offset : dataStart+offset+size]
	count := int(binary.LittleEndian.Uint32(menu))
	if size != 4+ppMenuItemSize*count {
		return 0, fmt.Errorf("Menu %d is %d bytes for %d items", m.Menu, size, count)
	}
	rows := make([][]byte, count)
	for i := range rows {
		rows[i] = append([]byte(nil), menu[4+ppMenuItemSize*i:4+ppMenuItemSize*(i+1)]...)
	}
	// find: a row by key, or by label for 0x80000000 | label (CFW_ROW_LABEL).
	find := func(which uint32) int {
		for i, row := range rows {
			if which&0x80000000 != 0 {
				if uint32(binary.LittleEndian.Uint16(row[0x18:])) == which&0xffff {
					return i
				}
			} else if binary.LittleEndian.Uint32(row[0x1c:]) == which {
				return i
			}
		}
		return -1
	}
	for _, item := range m.Items {
		if item.Key != 0 && find(item.Key) >= 0 {
			return 0, fmt.Errorf("Menu %d already has an item with key %#x", m.Menu, item.Key)
		}
		t := find(item.Template)
		if t < 0 {
			return 0, fmt.Errorf("Menu %d has no item %#x to copy", m.Menu, item.Template)
		}
		if find(item.Label|0x80000000) >= 0 {
			return 0, fmt.Errorf("Menu %d already has an item labelled %#x", m.Menu, item.Label)
		}
		row := append([]byte(nil), rows[t]...)
		key := item.Key
		if key == 0 {
			key = binary.LittleEndian.Uint32(row[0x1c:])
		}
		binary.LittleEndian.PutUint32(row[0x18:], item.Label)
		binary.LittleEndian.PutUint32(row[0x1c:], key)
		binary.LittleEndian.PutUint32(row[0x20:], item.Label)
		index := len(rows)
		if a := find(item.After); a >= 0 {
			index = a + 1
		}
		rows = append(rows[:index], append([][]byte{row}, rows[index:]...)...)
	}
	cp := binary.LittleEndian.AppendUint32(nil, uint32(len(rows)))
	for _, row := range rows {
		cp = append(cp, row...)
	}
	if m.At%4 != 0 || uint64(m.At)+uint64(len(cp)) > uint64(limit) {
		return 0, fmt.Errorf("the Settings menu copy (%d bytes) does not fit at %#x", len(cp), m.At)
	}
	if err := img.Write(img.Offset(m.At), cp, nil, false); err != nil {
		return 0, err
	}
	entry := binary.LittleEndian.AppendUint32(nil, uint32(img.Offset(m.At)-dataStart))
	entry = binary.LittleEndian.AppendUint32(entry, uint32(len(cp)))
	if err := img.Write(position+4, entry, stockEntry, false); err != nil {
		return 0, err
	}
	return m.At + uint32(len(cp)), nil
}

// Now Playing's song lines (pp502x.py): Views 25529 (no cover) and 25530 (cover) end in Title, Artist
// and Album, three 'Str ' elements. Element words: [0] size - 4, [1] flags,
// [2] tag, [3] ID, then edges as (mode, value, 0) triples from word 8: top,
// left, height; the right edge / width pair at words 17..18.
var ppNowPlayingLines = [2]int16{25529, 25530}

const (
	ppPictureView         = -583       // its first element: the picture to copy (88 bytes, 'BMap')
	ppEdgeAfterPrevious   = 0x300      // top: below the element before, + value
	ppEdgeAligned         = 0x200      // left: where the element before starts
	ppEdgeTopOfPrevious   = 0x100      // top: where the element before starts
	ppEdgeRightOfPrevious = 0x400      // left: where the element before ends
	ppEdgeAbsolute        = 0x80000002 // from the View's own edge
	ppEdgeHeight          = 0x80000008
	ppEdgeWidth           = 0x80000004
	ppSongLinesTop        = 8   // the title's top (stock 15)
	ppSongLineHeight      = 24  // each text line (stock 28)
	ppSongAreaWidth       = 320 // the song lines' width: the screen's
)

// ppViewElements splits a View resource into its elements.
func ppViewElements(view []byte) ([][]byte, error) {
	if len(view) < 4 {
		return nil, fmt.Errorf("View of %d bytes", len(view))
	}
	count := int(binary.LittleEndian.Uint32(view))
	var elements [][]byte
	at := 4
	for i := 0; i < count; i++ {
		if at+4 > len(view) {
			return nil, fmt.Errorf("View of %d bytes does not add up", len(view))
		}
		size := int(binary.LittleEndian.Uint32(view[at:])) + 4
		if size < 12 || at+size > len(view) {
			return nil, fmt.Errorf("View of %d bytes does not add up", len(view))
		}
		elements = append(elements, append([]byte(nil), view[at:at+size]...))
		at += size
	}
	if at != len(view) {
		return nil, fmt.Errorf("View of %d bytes does not add up (%d)", len(view), at)
	}
	return elements, nil
}

// spliceRatingViews is pp502x.splice_rating_views: it copies Now Playing's
// two song-line Views to runtime address at, each with star slots under
// the album (copies of View -583's picture element, asking for
// r.SlotIDs[view]; the payload answers each with a star or a blank), the
// text lines tightened to make room, and points their resource entries at
// the copies. Beside the cover the row starts where the album does;
// without it the row is centred. Returns the copies' end.
func spliceRatingViews(img *Image, r *PPRatingSplice, at, limit uint32) (uint32, error) {
	table, dataStart, err := ppResources(img.Data, int(r.ResourceBlock))
	if err != nil {
		return 0, err
	}
	view := func(id int16) (position int, entry []byte, data []byte, err error) {
		position, ok := table[resourceKey{"View", id}]
		if !ok {
			return 0, nil, nil, fmt.Errorf("no View %d in the resource block", id)
		}
		if position+12 > len(img.Data) {
			return 0, nil, nil, fmt.Errorf("View %d's entry runs past the image", id)
		}
		entry = append([]byte(nil), img.Data[position+4:position+12]...)
		start := dataStart + int(binary.LittleEndian.Uint32(entry))
		end := start + int(binary.LittleEndian.Uint32(entry[4:]))
		if start < 0 || end > len(img.Data) || end < start {
			return 0, nil, nil, fmt.Errorf("View %d is outside the image", id)
		}
		return position, entry, img.Data[start:end], nil
	}
	u32 := func(e []byte, at int) uint32 { return binary.LittleEndian.Uint32(e[at:]) }
	put := func(e []byte, at int, words ...uint32) {
		for i, w := range words {
			binary.LittleEndian.PutUint32(e[at+4*i:], w)
		}
	}

	_, _, pv, err := view(ppPictureView)
	if err != nil {
		return 0, err
	}
	pictures, err := ppViewElements(pv)
	if err != nil {
		return 0, err
	}
	picture := pictures[0]
	if string(picture[8:12]) != "paMB" || len(picture) != 88 {
		return 0, fmt.Errorf("View %d does not start with a picture element", ppPictureView)
	}
	width, height, gap, top := r.Star[0], r.Star[1], r.Star[2], r.Star[3]
	for v, viewID := range ppNowPlayingLines {
		ids := r.SlotIDs[v]
		position, entry, stock, err := view(viewID)
		if err != nil {
			return 0, err
		}
		lines, err := ppViewElements(stock)
		if err != nil {
			return 0, err
		}
		if len(lines) < 3 {
			return 0, fmt.Errorf("View %d does not end in the stock three text lines", viewID)
		}
		title, artist, album := lines[len(lines)-3], lines[len(lines)-2], lines[len(lines)-1]
		stockLines := true
		for _, e := range [][]byte{title, artist, album} {
			if len(e) < 64 || string(e[8:12]) != " rtS" || u32(e, 60) != 28 {
				stockLines = false
			}
		}
		if stockLines {
			stockLines = u32(title, 36) == 15
			for _, e := range [][]byte{artist, album} {
				if u32(e, 32) != ppEdgeAfterPrevious || u32(e, 36) != 1 {
					stockLines = false
				}
			}
		}
		if !stockLines {
			return 0, fmt.Errorf("View %d does not end in the stock three text lines", viewID)
		}
		put(title, 36, ppSongLinesTop)
		for _, e := range [][]byte{title, artist, album} {
			put(e, 60, ppSongLineHeight)
		}
		for _, e := range [][]byte{artist, album} {
			put(e, 36, 0)
		}
		cp := binary.LittleEndian.AppendUint32(nil, uint32(len(lines)+len(ids)))
		for _, e := range lines {
			cp = append(cp, e...)
		}
		for k, slotID := range ids {
			e := append([]byte(nil), picture...)
			binary.LittleEndian.PutUint16(e[12:], slotID)
			if k == 0 {
				put(e, 32, ppEdgeAfterPrevious, top, 0)
				if v == 0 { // no cover: the row centred
					row := uint32(len(ids))*width + uint32(len(ids)-1)*gap
					put(e, 44, ppEdgeAbsolute, (ppSongAreaWidth-row)/2, 0)
				} else { // beside the cover: where the album starts
					put(e, 44, ppEdgeAligned, 0, 0)
				}
			} else {
				put(e, 32, ppEdgeTopOfPrevious, 0, 0)
				put(e, 44, ppEdgeRightOfPrevious, gap, 0)
			}
			put(e, 56, ppEdgeHeight, height, 0)
			put(e, 68, ppEdgeWidth, width)
			cp = append(cp, e...)
		}
		if at%4 != 0 || uint64(at)+uint64(len(cp)) > uint64(limit) {
			return 0, fmt.Errorf("the View %d copy (%d bytes) does not fit at %#x", viewID, len(cp), at)
		}
		if err := img.Write(img.Offset(at), cp, nil, false); err != nil {
			return 0, err
		}
		newEntry := binary.LittleEndian.AppendUint32(nil, uint32(img.Offset(at)-dataStart))
		newEntry = binary.LittleEndian.AppendUint32(newEntry, uint32(len(cp)))
		if err := img.Write(position+4, newEntry, entry, false); err != nil {
			return 0, err
		}
		at += uint32(len(cp))
	}
	return at, nil
}
