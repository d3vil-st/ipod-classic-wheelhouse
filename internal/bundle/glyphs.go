// SPDX-License-Identifier: GPL-3.0-or-later
//
// Signal-strength glyphs drawn into the CJK<ppem>.ttf bitmap strikes
// on the rsrc volume — a Go port of bluewheel/toolkit/glyphs.py (GPL-
// 3.0-only). Needed to reach byte-identity on `full`/2.0.4 and any
// other build that bakes the Bluetooth signal meter: the CJK fonts
// are the Helvetica fallback OSOS draws for symbols U+2673..U+2677
// (plastics 1..5), which bluewheel repurposes as a phone-style meter.
//
// EBDT index format 1, image format 1: `smallGlyphMetrics` (height,
// width, bearingX, bearingY, advance) then byte-aligned 4-bit rows,
// most significant nibble first. Every rewritten image stays in its
// existing EBDT slot and keeps the strike's size and layout.

package bundle

import (
	"encoding/binary"
	"fmt"
)

// signalDesign is one strike's layout: bar width, gap between bars,
// per-bar heights (tallest about the text's cap height) and the
// horizontal advance (one CJK cell).
type signalDesign struct {
	barWidth int
	gap      int
	heights  [5]int
	advance  int
}

// signalDesigns is DESIGNS from glyphs.py. 11 ppem is 14 px wide —
// within the strike's 12 px widthMax but with the two right bars
// hatched when drawn (checked on-device 2026-11-04).
var signalDesigns = map[int]signalDesign{
	16: {barWidth: 2, gap: 1, heights: [5]int{4, 6, 8, 10, 12}, advance: 16},
	11: {barWidth: 1, gap: 1, heights: [5]int{2, 4, 5, 7, 9}, advance: 11},
}

const (
	signalFirst   = 0x2673 // U+2673 is level 1
	signalLit     = 15
	signalUnlit   = 4 // keep unlit bars faintly visible
)

// signalGlyph returns the rows of 4-bit coverage values for the meter
// with `level` bars lit at `ppem`, top row first.
func signalGlyph(level, ppem int) (width, height int, rows [][]int, err error) {
	d, ok := signalDesigns[ppem]
	if !ok {
		return 0, 0, nil, fmt.Errorf("glyphs: no design for ppem %d", ppem)
	}
	n := len(d.heights)
	width = n*d.barWidth + (n-1)*d.gap
	height = d.heights[0]
	for _, h := range d.heights {
		if h > height {
			height = h
		}
	}
	rows = make([][]int, height)
	for y := range rows {
		rows[y] = make([]int, width)
	}
	for bar, barHeight := range d.heights {
		v := signalUnlit
		if bar < level {
			v = signalLit
		}
		left := bar * (d.barWidth + d.gap)
		for y := height - barHeight; y < height; y++ {
			for x := left; x < left+d.barWidth; x++ {
				rows[y][x] = v
			}
		}
	}
	return width, height, rows, nil
}

// signalImage packs one EBDT image-format-1 record: smallGlyphMetrics
// then 4-bit rows (two pixels per byte, MSB first). The bearingX is
// (advance - width) / 2 with Python's floor-division semantics; width
// is always even here so the two halves are equal.
func signalImage(width, height int, rows [][]int, advance int) []byte {
	buf := make([]byte, 0, 5+height*((width+1)/2))
	// smallGlyphMetrics: >BBbbB = height, width, bearingX, bearingY, advance.
	bearingX := int8((advance - width) / 2)
	bearingY := int8(height)
	buf = append(buf, byte(height), byte(width), byte(bearingX), byte(bearingY), byte(advance))
	for _, row := range rows {
		// Pad odd-width rows with a trailing zero nibble (matches
		// Python's `row + [0] * (len(row) % 2)`).
		padded := row
		if len(row)%2 != 0 {
			padded = append(append([]int{}, row...), 0)
		}
		for i := 0; i < len(padded); i += 2 {
			buf = append(buf, byte((padded[i]<<4)|padded[i+1]))
		}
	}
	return buf
}

// ttfTables returns the top-level table directory of a TrueType font
// as {tag: offset}. Matches `_tables()`.
func ttfTables(font []byte) map[string]uint32 {
	count := int(binary.BigEndian.Uint16(font[4:6]))
	out := make(map[string]uint32, count)
	for i := 0; i < count; i++ {
		tag := string(font[12+16*i : 16+16*i])
		off := binary.BigEndian.Uint32(font[20+16*i : 24+16*i])
		out[tag] = off
	}
	return out
}

// cmapGlyphIndex looks up `char` in the (platform 3, encoding 1)
// format-4 subtable at `cmap`; returns 0 on "not mapped" (Python's
// `None`).
func cmapGlyphIndex(font []byte, cmap uint32, char uint32) uint16 {
	subs := int(binary.BigEndian.Uint16(font[cmap+2 : cmap+4]))
	for i := 0; i < subs; i++ {
		base := int(cmap) + 4 + 8*i
		platform := binary.BigEndian.Uint16(font[base : base+2])
		encoding := binary.BigEndian.Uint16(font[base+2 : base+4])
		offset := binary.BigEndian.Uint32(font[base+4 : base+8])
		table := int(cmap) + int(offset)
		if platform != 3 || encoding != 1 ||
			binary.BigEndian.Uint16(font[table:table+2]) != 4 {
			continue
		}
		segments := int(binary.BigEndian.Uint16(font[table+6:table+8])) / 2
		ends := table + 14
		starts := table + 16 + 2*segments
		deltas := table + 16 + 4*segments
		rangeOffsets := table + 16 + 6*segments
		for s := 0; s < segments; s++ {
			start := binary.BigEndian.Uint16(font[starts+2*s:])
			end := binary.BigEndian.Uint16(font[ends+2*s:])
			if uint32(start) <= char && char <= uint32(end) {
				delta := int16(binary.BigEndian.Uint16(font[deltas+2*s:]))
				ro := binary.BigEndian.Uint16(font[rangeOffsets+2*s:])
				if ro == 0 {
					return uint16((char + uint32(int32(delta))) & 0xFFFF)
				}
				at := rangeOffsets + 2*s + int(ro) + 2*(int(char)-int(start))
				glyph := binary.BigEndian.Uint16(font[at:])
				if glyph == 0 {
					return 0
				}
				return uint16((uint32(glyph) + uint32(int32(delta))) & 0xFFFF)
			}
		}
	}
	return 0
}

// PatchCJK rewrites the CJK<ppem>.ttf bitmap strike in place: the
// recycling glyphs U+2673..U+2677 become the Bluetooth signal meter
// with 1..5 bars lit. Returns a new slice of the same length (the
// transform contract PatchRsrcFile expects). Direct port of
// `patch_cjk()`.
func PatchCJK(font []byte, ppem int) ([]byte, error) {
	name := fmt.Sprintf("CJK%d.ttf", ppem)
	out := make([]byte, len(font))
	copy(out, font)
	tables := ttfTables(font)
	eblc, okE := tables["EBLC"]
	ebdt, okB := tables["EBDT"]
	if !okE || !okB {
		return nil, fmt.Errorf("%s: missing EBLC or EBDT table", name)
	}
	if binary.BigEndian.Uint32(font[eblc+4:eblc+8]) != 1 {
		return nil, fmt.Errorf("%s: expected one bitmap strike", name)
	}
	subtablesOff := binary.BigEndian.Uint32(font[eblc+8 : eblc+12])
	// strike header is 48 bytes; +8 skips version+numSizes, +44 is
	// ppem.x, +46 is bitDepth.
	if binary.BigEndian.Uint32(font[eblc+8+8:eblc+8+12]) != 1 ||
		font[eblc+8+44] != byte(ppem) || font[eblc+8+46] != 4 {
		return nil, fmt.Errorf("%s: expected one %d ppem, 4-bit index subtable",
			name, ppem)
	}
	indexBase := int(eblc) + int(subtablesOff)
	first := binary.BigEndian.Uint16(font[indexBase : indexBase+2])
	last := binary.BigEndian.Uint16(font[indexBase+2 : indexBase+4])
	additional := binary.BigEndian.Uint32(font[indexBase+4 : indexBase+8])
	index := indexBase + int(additional)
	indexFormat := binary.BigEndian.Uint16(font[index : index+2])
	imageFormat := binary.BigEndian.Uint16(font[index+2 : index+4])
	imageData := binary.BigEndian.Uint32(font[index+4 : index+8])
	if indexFormat != 1 || imageFormat != 1 {
		return nil, fmt.Errorf("%s: expected index format 1, image format 1 "+
			"(got %d/%d)", name, indexFormat, imageFormat)
	}
	d, ok := signalDesigns[ppem]
	if !ok {
		return nil, fmt.Errorf("%s: no signal design for ppem %d", name, ppem)
	}
	widest := int(font[eblc+8+18]) // hori.widthMax
	w, _, _, err := signalGlyph(1, ppem)
	if err != nil {
		return nil, err
	}
	if w > widest {
		return nil, fmt.Errorf("%s: the meter is wider than the strike's "+
			"%d px", name, widest)
	}
	cmap, ok := tables["cmap"]
	if !ok {
		return nil, fmt.Errorf("%s: missing cmap table", name)
	}
	for level := 1; level <= len(d.heights); level++ {
		glyph := cmapGlyphIndex(font, cmap, uint32(signalFirst+level-1))
		if glyph == 0 || glyph < first || glyph > last {
			return nil, fmt.Errorf("%s: no bitmap for U+%04X",
				name, signalFirst+level-1)
		}
		// Index format 1: array of absolute offsets into EBDT, one per
		// mapped glyph + a sentinel, each 4 bytes. Entry i holds
		// (start_i, start_{i+1}) so (start, end) comes from pairs.
		entryOff := index + 8 + 4*int(glyph-first)
		start := binary.BigEndian.Uint32(font[entryOff : entryOff+4])
		end := binary.BigEndian.Uint32(font[entryOff+4 : entryOff+8])
		gw, gh, rows, err := signalGlyph(level, ppem)
		if err != nil {
			return nil, err
		}
		image := signalImage(gw, gh, rows, d.advance)
		if uint32(len(image)) > end-start {
			return nil, fmt.Errorf("%s: glyph %d slot too small "+
				"(%d > %d)", name, glyph, len(image), end-start)
		}
		at := int(ebdt) + int(imageData) + int(start)
		// Zero the whole slot then lay down the image (any trailing
		// bytes stay zero, matching `image + bytes(...)` in Python).
		for i := uint32(0); i < end-start; i++ {
			out[at+int(i)] = 0
		}
		copy(out[at:], image)
	}
	return out, nil
}
