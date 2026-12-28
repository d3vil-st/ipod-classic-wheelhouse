// SPDX-License-Identifier: GPL-3.0-or-later

package bundle

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
)

// RecipeSchemaV1 is the current recipe.json schema tag. Bump this (and
// LoadRecipeDir's dispatch) when the layout changes. The tag keeps the
// project's old name: it is the wire format bluewheel --emit-recipe writes.
const RecipeSchemaV1 = "freewheel-osos-recipe-v1"

// RecipeSchemaV2 (bluewheel v0.7.2) is v1 with the bundle's golden as
// bundle_sha512_256: the bundle's SHA-512/256 before its stamp, whose first
// 16 hex digits are the stamp (StampBundle). One pass over the ~95 MB
// bundle, where v1 hashed it twice with SHA-256 (StampHash, then
// firmware_mse_sha256 over the stamped bundle).
const RecipeSchemaV2 = "freewheel-osos-recipe-v2"

// recipeFile is the JSON shape emitted by bluewheel's build.py --emit-recipe.
// It intentionally mirrors the Recipe applier's inputs — every field is
// either structural (offsets, sizes) or our-own bytes (payload / high
// blobs on disk, hook data). Apple bytes never land in the recipe: `before`
// hex strings are re-checked against the user's stock image at apply time
// and then discarded.
type recipeFile struct {
	Schema       string `json:"schema"`
	Firmware     string `json:"firmware"`
	Profile      string `json:"profile"`
	Description  string `json:"description"`
	Generator    string `json:"generator"`
	Version      string `json:"bluewheel_version"`
	LoadOffset   uint32 `json:"load_offset"`
	RuntimeBase  uint32 `json:"runtime_base"`
	BSSEnd       uint32 `json:"bss_end"`
	RelocatorTail struct {
		Offset uint32    `json:"offset"`
		Words  [3]uint32 `json:"words"`
	} `json:"relocator_tail"`
	Payload struct {
		Blob        string `json:"blob"`
		Size        uint32 `json:"size"`
		SHA256      string `json:"sha256"`
		FileOffset  uint32 `json:"file_offset"`
		Reservation uint32 `json:"reservation"`
		Start       uint32 `json:"start"`
		End         uint32 `json:"end"`
	} `json:"payload"`
	High *struct {
		Blob   string `json:"blob"`
		Size   uint32 `json:"size"`
		SHA256 string `json:"sha256"`
		Base   uint32 `json:"base"`
		End    uint32 `json:"end"`
	} `json:"high,omitempty"`
	Hooks []recipeHook  `json:"hooks"`
	LBA48 *recipeLBA48  `json:"lba48,omitempty"`
	MSE   recipeMSE     `json:"mse"`
	Inputs struct {
		OsosSHA256 string `json:"osos_sha256"`
		MSESHA256  string `json:"mse_sha256"`
	} `json:"inputs"`
	Plugins *pluginsFile `json:"plugins,omitempty"`
	Goldens struct {
		PatchedOsosSHA256 string `json:"patched_osos_sha256"`
		FirmwareMseSHA256 string `json:"firmware_mse_sha256"`
		BundleSHA512256   string `json:"bundle_sha512_256"`
		BundleStamp       string `json:"bundle_stamp"`
	} `json:"goldens"`
}

type recipeHook struct {
	Kind      string `json:"kind"`                 // "word" | "pointer" | "call" | "jump" | "branch"
	Address   uint32 `json:"address"`
	BeforeHex string `json:"before_hex"`           // 4 or 8 bytes, lowercase hex
	TargetHex string `json:"target_hex,omitempty"` // 4 bytes, for symbolic kinds
	ValueHex  string `json:"value_hex,omitempty"`  // 4 bytes, for Word
}

// recipeMSE describes the MSE-level transform wheelhouse runs after
// PatchOSOS. Every field is optional except `stamp_hash` (always true in
// v1).
type recipeSlice struct {
	Source uint32 `json:"source"`
	Size   uint32 `json:"size"`
	SHA256 string `json:"sha256"`
}

type recipeLBA48 struct {
	Donor struct {
		Firmware   string `json:"firmware"`
		OsosSHA256 string `json:"osos_sha256"`
		Load       uint32 `json:"load"`
	} `json:"donor"`
	Bodies []struct {
		recipeSlice
		Slot uint32 `json:"slot"`
	} `json:"bodies"`
	Calls []struct {
		Site      uint32 `json:"site"`
		Condition uint32 `json:"condition"`
		Target    uint32 `json:"target"`
	} `json:"calls"`
	IdentifyLoad uint32      `json:"identify_load"`
	Fallback     recipeSlice `json:"fallback"`
	Thunk        uint32      `json:"thunk"`
	BXLR         uint32      `json:"bx_lr"`
}

type recipeMSE struct {
	Drop       []string         `json:"drop"`         // component names to drop; today just ["aupd"]
	OsosFormat int              `json:"osos_format"`  // IMG1 format byte (4 = freeboot plaintext)
	RsrcAdd    *recipeRsrcAdd   `json:"rsrc_add,omitempty"`
	CJKGlyphs  *recipeCJKGlyphs `json:"cjk_glyphs,omitempty"`
	StampHash  bool             `json:"stamp_hash"`
}

type recipeRsrcAdd struct {
	Name string `json:"name"` // in-FAT filename, e.g. "CFW_EXTRA.BIN"
	Blob string `json:"blob"` // on-disk blob in the recipe dir
}

type recipeCJKGlyphs struct {
	Font  string `json:"font"`  // path template with {ppem}, e.g. "Resources/Fonts/CJK{ppem}.ttf"
	Ppems []int  `json:"ppems"` // typically [16, 11]
}

// MSERecipe captures the MSE-level transform wheelhouse runs after
// PatchOSOS: drop list, IMG1 format byte, optional rsrc_add (with the
// blob bytes already loaded from the recipe dir), optional CJK glyph
// patch (one TTF per ppem), and whether to stamp the bundle hash.
type MSERecipe struct {
	Drop       []string
	OsosFormat int
	RsrcAdd    *MSERsrcAdd  // nil if not configured
	CJKGlyphs  *MSECJKGlyphs // nil if not configured
	StampHash  bool
}

// MSERsrcAdd is the resolved rsrc_add op: the filename to inject into
// the rsrc FAT and the bytes to inject.
type MSERsrcAdd struct {
	Name string
	Blob []byte
}

// MSECJKGlyphs is the resolved CJK-glyph patch. The template carries a
// literal "{ppem}" that LoadRecipeDir expands per ppem into a concrete
// in-FAT path at apply time.
type MSECJKGlyphs struct {
	FontTemplate string
	Ppems        []int
}

// LoadedRecipe is Recipe plus the recipe-level metadata (inputs/goldens/...)
// callers need to hash-gate their inputs and verify their output.
type LoadedRecipe struct {
	Recipe            Recipe
	MSE               MSERecipe
	Firmware          string
	Profile           string
	Description       string // what the profile gives the user (may be empty)
	Generator         string
	Version           string // bluewheel's version: a release, "v0.2.0" (embedded recipes are), or a development build; "" from older recipes
	InputsOsosSHA256  string
	InputsMSESHA256   string
	PatchedOsosSHA256 string
	FirmwareMseSHA256 string // schema v1: the stamped bundle's SHA-256
	// BundleSHA512256 (schema v2, BundleHashV2): the bundle's SHA-512/256
	// before its stamp, which is its first 16 hex digits (StampBundle).
	BundleSHA512256 string
	BundleHashV2    bool
	// BundleStamp is the hash stamped into the bundle (CFW Info's Hash, on
	// a --debug build): a check of the bundle built. "" for builds that
	// stamp nothing, older recipes.
	BundleStamp string

	// Plugins is a base recipe's plugins (nil for any other recipe), and
	// Selected what an install puts onto the iPod (Plugins.Select), in
	// load order: LoadEmbedded sets it from the profile ("base+bt+clicker");
	// nil installs the system plugins alone. The bundle golden is the
	// base's before any plugin goes in; each plugin answers for itself
	// with its sha256.
	Plugins  *Plugins
	Selected []string
	// Off is the bits of the selected plugins the install puts on the iPod
	// switched off (KeepOff), 0 for all of them on.
	Off uint64

	// Files lists every file the recipe consists of (recipe.json first,
	// then each blob it references), relative to its directory.
	Files []string

	// Family is FamilyPP502x for an iPod with video recipe (PP is set, and
	// Recipe / MSE are empty: ApplyPP applies it), "" for the Classic's.
	Family string
	PP     *PPRecipe
	// The iPod with video's rsrc image: Apple's (input) and the build's
	// (golden; Apple's when the build adds nothing to it).
	InputsRsrcSHA256  string
	PatchedRsrcSHA256 string
}

// IsPP reports whether lr is an iPod with video (pp502x) recipe.
func (lr *LoadedRecipe) IsPP() bool { return lr != nil && lr.PP != nil }

// OutputHash is the hash naming what the recipe builds, for listings: the
// Classic's bundle (schema v2: its SHA-512/256 before the stamp; v1: the
// stamped bundle's SHA-256), the iPod with video's osos image (SHA-256).
func (lr *LoadedRecipe) OutputHash() string {
	if lr.IsPP() {
		return lr.PatchedOsosSHA256
	}
	return lr.bundleGolden()
}

// bundleGolden is the Classic bundle's golden in the recipe's schema.
func (lr *LoadedRecipe) bundleGolden() string {
	if lr.BundleHashV2 {
		return lr.BundleSHA512256
	}
	return lr.FirmwareMseSHA256
}

// Donor names the other firmware the recipe takes code from and the
// pieces it needs, or ("", nil) when it needs none.
func (lr *LoadedRecipe) Donor() (firmware string, slices []DonorSlice, op *LBA48) {
	if lr == nil || lr.Recipe.LBA48 == nil {
		return "", nil, nil
	}
	return lr.Recipe.LBA48.DonorFirmware, lr.Recipe.LBA48.Slices(), lr.Recipe.LBA48
}

// FullyPinned reports whether every hash gate is set: both stock inputs,
// the patched osos and the final bundle (the iPod with video's: Apple's
// osos and rsrc, and the build's). BuildBundle skips an empty pin
// (development builds); an embedded recipe must have all four.
func (lr *LoadedRecipe) FullyPinned() bool {
	if lr.IsPP() {
		return lr.InputsOsosSHA256 != "" && lr.InputsRsrcSHA256 != "" &&
			lr.PatchedOsosSHA256 != "" && lr.PatchedRsrcSHA256 != ""
	}
	return lr.InputsOsosSHA256 != "" && lr.InputsMSESHA256 != "" &&
		lr.PatchedOsosSHA256 != "" && lr.bundleGolden() != ""
}

// LoadRecipeDir reads a recipe.json plus its referenced blobs from dir and
// returns the applier's Recipe along with the metadata hashes needed to
// gate inputs and verify outputs. dir is expected to be flat (recipe.json
// and payload.bin / payload.high.bin / CFW_EXTRA.BIN in the same folder).
func LoadRecipeDir(dir string) (*LoadedRecipe, error) {
	return LoadRecipeFS(os.DirFS(dir), ".")
}

// LoadRecipeFS is LoadRecipeDir over any file system (the embedded
// recipes, a test fixture): the recipe lives in dir inside fsys. Blob names
// must be plain file names in that directory.
func LoadRecipeFS(fsys fs.FS, dir string) (*LoadedRecipe, error) {
	var files []string
	read := func(name string) ([]byte, error) {
		if name == "" || name == "." || path.Base(name) != name || !fs.ValidPath(name) {
			return nil, fmt.Errorf("blob name %q is not a plain file name", name)
		}
		data, err := fs.ReadFile(fsys, path.Join(dir, name))
		if err == nil {
			files = append(files, name)
		}
		return data, err
	}
	raw, err := read("recipe.json")
	if err != nil {
		return nil, fmt.Errorf("recipe: %w", err)
	}
	var rf recipeFile
	if err := json.Unmarshal(raw, &rf); err != nil {
		return nil, fmt.Errorf("recipe: parse: %w", err)
	}
	if rf.Schema == PPRecipeSchemaV1 || rf.Schema == PPRecipeSchemaV2 {
		return loadPPRecipe(raw, read, func() []string { return files })
	}
	if rf.Schema != RecipeSchemaV1 && rf.Schema != RecipeSchemaV2 {
		return nil, fmt.Errorf("recipe: schema %q not supported (want %q, %q, %q or %q)",
			rf.Schema, RecipeSchemaV2, RecipeSchemaV1, PPRecipeSchemaV1, PPRecipeSchemaV2)
	}

	payload, err := read(rf.Payload.Blob)
	if err != nil {
		return nil, fmt.Errorf("recipe: payload blob: %w", err)
	}
	if uint32(len(payload)) != rf.Payload.Size {
		return nil, fmt.Errorf("recipe: payload blob is %d bytes; recipe says %d",
			len(payload), rf.Payload.Size)
	}
	if err := checkSHA("recipe: payload blob", payload, rf.Payload.SHA256); err != nil {
		return nil, err
	}

	var high []byte
	if rf.High != nil {
		high, err = read(rf.High.Blob)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("recipe: high blob %q missing", rf.High.Blob)
		}
		if err != nil {
			return nil, fmt.Errorf("recipe: high blob: %w", err)
		}
		if uint32(len(high)) != rf.High.Size {
			return nil, fmt.Errorf("recipe: high blob is %d bytes; recipe says %d",
				len(high), rf.High.Size)
		}
		if err := checkSHA("recipe: high blob", high, rf.High.SHA256); err != nil {
			return nil, err
		}
	}

	// Build the Symbols map ApplyHooks / PlacePayload / PlaceHigh look up.
	// Only the structural bits — the hooks themselves ride in with their
	// targets already resolved.
	symbols := map[string]uint32{
		"__payload_start":       rf.Payload.Start,
		"__payload_end":         rf.Payload.End,
		"__payload_limit":       rf.Payload.Start + rf.Payload.Reservation,
		"__payload_file_offset": rf.Payload.FileOffset,
		"__osos_load_offset":    rf.LoadOffset,
	}
	if rf.High != nil {
		symbols["__high_start"] = rf.High.Base
		symbols["__high_end"] = rf.High.End
	}

	hooks := make([]Hook, 0, len(rf.Hooks))
	for i, rh := range rf.Hooks {
		kind, err := parseHookKind(rh.Kind)
		if err != nil {
			return nil, fmt.Errorf("recipe: hook %d: %w", i, err)
		}
		before, err := hex.DecodeString(rh.BeforeHex)
		if err != nil {
			return nil, fmt.Errorf("recipe: hook %d: before_hex: %w", i, err)
		}
		switch kind {
		case HookJump:
			if len(before) != 8 {
				return nil, fmt.Errorf("recipe: hook %d (%s): before must be 8 bytes, got %d",
					i, rh.Kind, len(before))
			}
		default:
			if len(before) != 4 {
				return nil, fmt.Errorf("recipe: hook %d (%s): before must be 4 bytes, got %d",
					i, rh.Kind, len(before))
			}
		}
		var value uint32
		switch kind {
		case HookWord:
			if rh.ValueHex == "" {
				return nil, fmt.Errorf("recipe: hook %d: word hook needs value_hex", i)
			}
			value, err = parseLEUint32(rh.ValueHex)
			if err != nil {
				return nil, fmt.Errorf("recipe: hook %d: value_hex: %w", i, err)
			}
		default:
			if rh.TargetHex == "" {
				return nil, fmt.Errorf("recipe: hook %d (%s): symbolic hook needs target_hex",
					i, rh.Kind)
			}
			value, err = parseLEUint32(rh.TargetHex)
			if err != nil {
				return nil, fmt.Errorf("recipe: hook %d: target_hex: %w", i, err)
			}
		}
		hooks = append(hooks, Hook{
			Kind:    kind,
			Address: rh.Address,
			Before:  before,
			Value:   value,
			// Symbol left empty: ApplyHooks takes Value verbatim.
		})
	}

	rec := Recipe{
		LoadOffset: rf.LoadOffset,
		Payload:    payload,
		Symbols:    symbols,
		Hooks:      hooks,
		High:       high,
		RelocatorTail: RelocatorTail{
			Offset: rf.RelocatorTail.Offset,
			Words:  rf.RelocatorTail.Words,
		},
		StockBSSEnd: rf.BSSEnd,
	}
	if l := rf.LBA48; l != nil {
		if l.Donor.Firmware == "" || len(l.Bodies) == 0 || l.Fallback.SHA256 == "" {
			return nil, fmt.Errorf("recipe: lba48 op is incomplete")
		}
		op := &LBA48{
			DonorFirmware:   l.Donor.Firmware,
			DonorOsosSHA256: l.Donor.OsosSHA256,
			DonorLoad:       l.Donor.Load,
			IdentifyLoad:    l.IdentifyLoad,
			Fallback:        DonorSlice(l.Fallback),
			Thunk:           l.Thunk,
			BXLR:            l.BXLR,
		}
		for _, b := range l.Bodies {
			op.Bodies = append(op.Bodies, LBA48Body{DonorSlice: DonorSlice(b.recipeSlice), Slot: b.Slot})
		}
		for _, c := range l.Calls {
			op.Calls = append(op.Calls, LBA48Call{Site: c.Site, Condition: c.Condition, Target: c.Target})
		}
		rec.LBA48 = op
	}

	mse := MSERecipe{
		Drop:       append([]string(nil), rf.MSE.Drop...),
		OsosFormat: rf.MSE.OsosFormat,
		StampHash:  rf.MSE.StampHash,
	}
	if rf.MSE.RsrcAdd != nil {
		blob, err := read(rf.MSE.RsrcAdd.Blob)
		if err != nil {
			return nil, fmt.Errorf("recipe: rsrc_add blob %q: %w", rf.MSE.RsrcAdd.Blob, err)
		}
		mse.RsrcAdd = &MSERsrcAdd{Name: rf.MSE.RsrcAdd.Name, Blob: blob}
	}
	if rf.MSE.CJKGlyphs != nil {
		mse.CJKGlyphs = &MSECJKGlyphs{
			FontTemplate: rf.MSE.CJKGlyphs.Font,
			Ppems:        append([]int(nil), rf.MSE.CJKGlyphs.Ppems...),
		}
	}

	var plugins *Plugins
	if rf.Plugins != nil {
		if mse.CJKGlyphs != nil {
			return nil, fmt.Errorf("recipe: a base with plugins has no cjk_glyphs of its own")
		}
		if plugins, err = loadPlugins(rf.Plugins, read); err != nil {
			return nil, fmt.Errorf("recipe: %w", err)
		}
	}

	return &LoadedRecipe{
		Plugins:           plugins,
		Recipe:            rec,
		MSE:               mse,
		Firmware:          rf.Firmware,
		Profile:           rf.Profile,
		Description:       rf.Description,
		Generator:         rf.Generator,
		Version:           rf.Version,
		InputsOsosSHA256:  rf.Inputs.OsosSHA256,
		InputsMSESHA256:   rf.Inputs.MSESHA256,
		PatchedOsosSHA256: rf.Goldens.PatchedOsosSHA256,
		FirmwareMseSHA256: rf.Goldens.FirmwareMseSHA256,
		BundleSHA512256:   rf.Goldens.BundleSHA512256,
		BundleHashV2:      rf.Schema == RecipeSchemaV2,
		BundleStamp:       rf.Goldens.BundleStamp,
		Files:             files,
	}, nil
}

func parseHookKind(name string) (HookKind, error) {
	switch name {
	case "word":
		return HookWord, nil
	case "pointer":
		return HookPointer, nil
	case "call":
		return HookCall, nil
	case "jump":
		return HookJump, nil
	case "branch":
		return HookBranch, nil
	}
	return 0, fmt.Errorf("unknown hook kind %q", name)
}

// parseLEUint32 reads a 4-byte little-endian uint32 from lowercase hex, the
// same encoding `before_hex` uses.
func parseLEUint32(s string) (uint32, error) {
	b, err := hex.DecodeString(s)
	if err != nil {
		return 0, err
	}
	if len(b) != 4 {
		return 0, fmt.Errorf("want 4 bytes, got %d", len(b))
	}
	return uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24, nil
}
