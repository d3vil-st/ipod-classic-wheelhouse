// SPDX-License-Identifier: GPL-3.0-or-later
//
// FAT16/FAT12 reader and writer for the MSE's `rsrc` volume — a Go port
// of the `_Fat16` class, `add_rsrc_file`, `patch_rsrc_file` and their
// helpers in bluewheel/toolkit/bundle.py (GPL-3.0-or-later).
//
// The stock Classic MSE embeds an MS-DOS FAT16 volume as its `rsrc`
// component (OSOS mounts it as volume 4). The write side we need is
// narrow: add `CFW_EXTRA.BIN` to the root directory (with a VFAT long
// name entry), freeing an existing copy's cluster chain first; the
// read/patch side rewrites one same-size file in place (the CJK bitmap
// fonts). Everything else — fragmentation, directory growth, cluster
// size variation, subdirectories beyond chain walking — is out of
// scope because bluewheel's reference never needs it.
//
// The boot-sector heuristics and the FAT12 / FAT16 switch at 4085
// clusters are preserved from the Python verbatim.

package bundle

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strings"
)

// componentRange is one directory entry's (name, offset, length) tuple
// — mirrors bluewheel's `components(mse)`.
type componentRange struct {
	Name   string
	Offset uint32
	Length uint32
}

// Components returns each live directory entry's (name, offset, length)
// — a direct port of `components(mse)` in bluewheel's bundle.py. The
// offsets and lengths are the ones written in the entries, not the
// on-disk sizes (which carry an extra 0x1000 trailer).
func Components(mse []byte) ([]componentRange, error) {
	entries, err := parseEntries(mse)
	if err != nil {
		return nil, err
	}
	out := make([]componentRange, len(entries))
	for i := range entries {
		off, length := entries[i].offLen()
		out[i] = componentRange{Name: entries[i].name(), Offset: off, Length: length}
	}
	return out, nil
}

// fatVolume is one FAT12/FAT16 volume inside an MSE byte slice (or
// inside an explicit `span`, for a bare rsrc image). All offsets below
// are absolute into `mse`, matching bluewheel's `_Fat16`.
type fatVolume struct {
	mse         []byte
	spanStart   int
	spanEnd     int
	boot        int   // offset of the BPB inside mse
	sector      int   // bytes per sector, always 512 here
	cluster     int   // bytes per cluster = sector * per_cluster
	fatOffsets  []int // absolute offset of each FAT copy
	root        int   // absolute offset of the root directory
	rootEntries int   // BPB_RootEntCnt
	dataStart   int   // absolute offset of the data region
	clusters    int   // usable cluster count (bluewheel's own min of three bounds)
	fat12       bool  // 12-bit entries instead of 16-bit
	end         uint16 // first "end of chain" value (0xFF8 or 0xFFF8)
	last        uint16 // value to write for end of chain (0xFFF or 0xFFFF)
}

// locateRsrcSpan returns the rsrc component's absolute byte span in
// mse, mirroring bluewheel's `span = (start, start+length)`.
func locateRsrcSpan(mse []byte) (int, int, error) {
	comps, err := Components(mse)
	if err != nil {
		return 0, 0, err
	}
	for _, c := range comps {
		if c.Name == "rsrc" {
			return int(c.Offset), int(c.Offset) + int(c.Length), nil
		}
	}
	return 0, 0, fmt.Errorf("mse: no rsrc component")
}

// openFatVolume parses the FAT boot sector inside span. If spanStart ==
// spanEnd == 0, the span is taken from the MSE directory (the standard
// case; a bare rsrc image passes its own `span`).
func openFatVolume(mse []byte, spanStart, spanEnd int) (*fatVolume, error) {
	if spanStart == 0 && spanEnd == 0 {
		var err error
		spanStart, spanEnd, err = locateRsrcSpan(mse)
		if err != nil {
			return nil, err
		}
	}
	if spanStart < 0 || spanEnd > len(mse) || spanStart >= spanEnd {
		return nil, fmt.Errorf("fat: span [%d,%d) invalid for %d-byte buffer",
			spanStart, spanEnd, len(mse))
	}
	// Apple's rsrc volumes put the BPB a little into the span (0x1e00
	// on stock bundles), so scan on 512-byte boundaries for the first
	// sector that looks like a FAT16 boot sector.
	boot := -1
	for o := spanStart; o+62 <= spanEnd; o += 512 {
		if mse[o] == 0xEB && mse[o+510] == 0x55 && mse[o+511] == 0xAA &&
			bytes.Equal(mse[o+54:o+62], []byte("FAT16   ")) {
			boot = o
			break
		}
	}
	if boot < 0 {
		return nil, fmt.Errorf("fat: no FAT16 volume in rsrc span")
	}
	// BPB fields we actually need (struct '<HBHBH' @ boot+11, '<H' @
	// boot+22, '<H' @ boot+19, '<I' @ boot+32), identical to bluewheel.
	sector := int(binary.LittleEndian.Uint16(mse[boot+11 : boot+13]))
	perCluster := int(mse[boot+13])
	reserved := int(binary.LittleEndian.Uint16(mse[boot+14 : boot+16]))
	fats := int(mse[boot+16])
	rootEntries := int(binary.LittleEndian.Uint16(mse[boot+17 : boot+19]))
	fatSectors := int(binary.LittleEndian.Uint16(mse[boot+22 : boot+24]))
	sectors := int(binary.LittleEndian.Uint16(mse[boot+19 : boot+21]))
	if sectors == 0 {
		sectors = int(binary.LittleEndian.Uint32(mse[boot+32 : boot+36]))
	}
	if sector != 512 {
		return nil, fmt.Errorf("fat: unexpected sector size %d", sector)
	}
	v := &fatVolume{
		mse:         mse,
		spanStart:   spanStart,
		spanEnd:     spanEnd,
		boot:        boot,
		sector:      sector,
		cluster:     sector * perCluster,
		rootEntries: rootEntries,
	}
	v.fatOffsets = make([]int, fats)
	for i := 0; i < fats; i++ {
		v.fatOffsets[i] = boot + (reserved+i*fatSectors)*sector
	}
	v.root = boot + (reserved+fats*fatSectors)*sector
	v.dataStart = v.root + rootEntries*32

	// FAT width switches at 4085 clusters, following FAT's cluster-count
	// rule (not the BPB label — iPod Video's rsrc says "FAT16" but is
	// FAT12). Three independent bounds, min them exactly like bluewheel.
	listed := (boot + sectors*sector - v.dataStart) / v.cluster
	v.fat12 = listed < 4085
	if v.fat12 {
		v.end = 0xFF8
		v.last = 0xFFF
	} else {
		v.end = 0xFFF8
		v.last = 0xFFFF
	}
	byFat := fatSectors * sector / 2
	if v.fat12 {
		byFat = fatSectors * sector * 2 / 3
	}
	byFat -= 2
	bySpan := (spanEnd - v.dataStart) / v.cluster
	v.clusters = listed
	if bySpan < v.clusters {
		v.clusters = bySpan
	}
	if byFat < v.clusters {
		v.clusters = byFat
	}
	return v, nil
}

// fatGet returns FAT entry n. The FAT12 unpack reads a 16-bit word
// straddling two bytes and masks or shifts depending on the index's
// parity — the same two-in-three-bytes encoding Python handles.
func (v *fatVolume) fatGet(n int) uint16 {
	if v.fat12 {
		at := n + n/2
		word := binary.LittleEndian.Uint16(v.mse[v.fatOffsets[0]+at:])
		if n&1 != 0 {
			return word >> 4
		}
		return word & 0xFFF
	}
	return binary.LittleEndian.Uint16(v.mse[v.fatOffsets[0]+2*n:])
}

// fatSet writes value into FAT entry n of every FAT copy.
func (v *fatVolume) fatSet(n int, value uint16) {
	if v.fat12 {
		at := n + n/2
		for _, base := range v.fatOffsets {
			word := binary.LittleEndian.Uint16(v.mse[base+at:])
			if n&1 != 0 {
				word = (word & 0x000F) | (value << 4)
			} else {
				word = (word & 0xF000) | (value & 0x0FFF)
			}
			binary.LittleEndian.PutUint16(v.mse[base+at:], word)
		}
		return
	}
	for _, base := range v.fatOffsets {
		binary.LittleEndian.PutUint16(v.mse[base+2*n:], value)
	}
}

// at returns the absolute byte offset of cluster n (clusters are
// 2-indexed in FAT).
func (v *fatVolume) at(n int) int {
	return v.dataStart + (n-2)*v.cluster
}

// chain walks the FAT from cluster n and returns the chain, capped at
// the usable cluster count to catch loops (same guard Python keeps).
func (v *fatVolume) chain(n int) []int {
	var out []int
	for 2 <= n && uint16(n) < v.end && len(out) <= v.clusters {
		out = append(out, n)
		n = int(v.fatGet(n))
	}
	return out
}

// directorySlots returns the absolute offsets of each 32-byte slot in
// the root (dir < 0) or in the subdirectory whose first cluster is
// dir.
func (v *fatVolume) directorySlots(dir int) []int {
	if dir < 0 {
		out := make([]int, v.rootEntries)
		for i := 0; i < v.rootEntries; i++ {
			out[i] = v.root + i*32
		}
		return out
	}
	chain := v.chain(dir)
	slotsPerCluster := v.cluster / 32
	out := make([]int, 0, len(chain)*slotsPerCluster)
	for _, n := range chain {
		base := v.at(n)
		for i := 0; i < slotsPerCluster; i++ {
			out = append(out, base+i*32)
		}
	}
	return out
}

// find returns the absolute offset of the directory entry called
// `name` (match against either the 8.3 name or the long name, case
// insensitive). dir < 0 walks the root; otherwise it walks the
// subdirectory whose first cluster is dir. Returns -1 if not found.
func (v *fatVolume) find(dir int, name string) int {
	slots := v.directorySlots(dir)
	parts := map[int]string{}
	lowerName := strings.ToLower(name)
	for _, slot := range slots {
		entry := v.mse[slot : slot+32]
		if entry[0] == 0 {
			break
		}
		if entry[0] == 0xE5 {
			parts = map[int]string{}
			continue
		}
		if entry[11] == 0x0F {
			parts[int(entry[0]&0x1F)] = decodeLFNChars(entry)
			continue
		}
		longName := assembleLongName(parts)
		parts = map[int]string{}
		base := strings.TrimRight(string(entry[0:8]), " ")
		ext := strings.TrimRight(string(entry[8:11]), " ")
		short := base
		if ext != "" {
			short = base + "." + ext
		}
		if strings.ToLower(longName) == lowerName || strings.ToLower(short) == lowerName {
			return slot
		}
	}
	return -1
}

// decodeLFNChars pulls the 13 UTF-16-LE code units out of an LFN slot
// and returns the string up to its first NUL (the Python's
// `chars.split("\0")[0]`).
func decodeLFNChars(entry []byte) string {
	units := make([]uint16, 13)
	for i := 0; i < 5; i++ {
		units[i] = binary.LittleEndian.Uint16(entry[1+2*i:])
	}
	for i := 0; i < 6; i++ {
		units[5+i] = binary.LittleEndian.Uint16(entry[14+2*i:])
	}
	for i := 0; i < 2; i++ {
		units[11+i] = binary.LittleEndian.Uint16(entry[28+2*i:])
	}
	for i, u := range units {
		if u == 0 {
			units = units[:i]
			break
		}
	}
	runes := make([]rune, 0, len(units))
	for _, u := range units {
		runes = append(runes, rune(u))
	}
	return string(runes)
}

// assembleLongName joins the parts dict in ascending sequence order
// — the "".join(parts[k] for k in sorted(parts)) in Python.
func assembleLongName(parts map[int]string) string {
	if len(parts) == 0 {
		return ""
	}
	// sequence numbers run 1..N; N is at most ceil(255/13), well below
	// any practical loop bound.
	keys := make([]int, 0, len(parts))
	for k := range parts {
		keys = append(keys, k)
	}
	// insertion sort — N is tiny here.
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j-1] > keys[j]; j-- {
			keys[j-1], keys[j] = keys[j], keys[j-1]
		}
	}
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(parts[k])
	}
	return b.String()
}

// shortName returns the 11-byte 8.3 alias (base.ext, each space-padded)
// Windows would pick for `name` (names here are plain ASCII), ~1. Direct
// port of `_short_name()`.
func shortName(name string) [11]byte { return shortNameN(name, 1) }

// shortNameN is shortName with ~`number` (bluewheel's
// `_short_name(name, number)`), for the next names of a directory that
// share a head. A name without a dot (a directory) is all base.
func shortNameN(name string, number int) [11]byte {
	upper := strings.ToUpper(name)
	i := strings.LastIndexByte(upper, '.')
	var base, ext string
	if i < 0 {
		base = upper
	} else {
		base = upper[:i]
		ext = upper[i+1:]
	}
	// Python's `name.replace(" ", "")` happens before the alnum filter.
	base = strings.ReplaceAll(base, " ", "")
	var sb strings.Builder
	for _, r := range base {
		if (r >= '0' && r <= '9') || (r >= 'A' && r <= 'Z') ||
			(r >= 'a' && r <= 'z') || r == '_' || r == '-' {
			sb.WriteRune(r)
		} else {
			sb.WriteByte('_')
		}
	}
	base = sb.String()
	tail := fmt.Sprintf("~%d", number)
	if len(base) > 8-len(tail) {
		base = base[:8-len(tail)]
	}
	base += tail
	// 8 bytes base (space-padded) + 3 bytes extension (space-padded).
	var out [11]byte
	for i := 0; i < 11; i++ {
		out[i] = ' '
	}
	copy(out[:8], base)
	if len(ext) > 3 {
		ext = ext[:3]
	}
	copy(out[8:11], ext)
	return out
}

// lfnChecksum is the standard DOS LFN checksum over the 11-byte short
// name: ROR + add.
func lfnChecksum(short [11]byte) byte {
	var c byte
	for _, b := range short {
		c = (((c & 1) << 7) + (c >> 1) + b) & 0xFF
	}
	return c
}

// longNameEntries returns the VFAT long-name slots (highest sequence
// first, matching on-disk order) for `name`, paired to `short`'s
// checksum. Direct port of `_long_name()`.
func longNameEntries(name string, short [11]byte) [][]byte {
	// Python runs the string through `ord(c)` so it treats each Python
	// char as a UTF-16 unit. For ASCII filenames (all we need) this is
	// the same as decoding to a `rune` and truncating back to 16 bits.
	runes := []rune(name)
	units := make([]uint16, 0, len(runes)+1)
	for _, r := range runes {
		units = append(units, uint16(r))
	}
	units = append(units, 0) // NUL terminator
	count := (len(units) + 12) / 13
	for len(units) < count*13 {
		units = append(units, 0xFFFF)
	}
	checksum := lfnChecksum(short)
	entries := make([][]byte, count)
	for i := 0; i < count; i++ {
		entry := make([]byte, 32)
		seq := byte(i + 1)
		if i == count-1 {
			seq |= 0x40
		}
		entry[0] = seq
		for j := 0; j < 5; j++ {
			binary.LittleEndian.PutUint16(entry[1+2*j:], units[i*13+j])
		}
		entry[11] = 0x0F
		entry[13] = checksum
		for j := 0; j < 6; j++ {
			binary.LittleEndian.PutUint16(entry[14+2*j:], units[i*13+5+j])
		}
		for j := 0; j < 2; j++ {
			binary.LittleEndian.PutUint16(entry[28+2*j:], units[i*13+11+j])
		}
		// Highest-sequence entry first on disk; reverse the list.
		entries[count-1-i] = entry
	}
	return entries
}

// shortEntry returns the 32-byte 8.3 directory entry for `short` at
// `firstCluster` with `size`. Timestamps are left zero, matching the
// Python reference.
func shortEntry(short [11]byte, firstCluster uint16, size uint32) []byte {
	return shortEntryAttr(short, firstCluster, size, 0x20) // archive
}

// shortEntryAttr is shortEntry with its attribute byte (0x10: a
// directory).
func shortEntryAttr(short [11]byte, firstCluster uint16, size uint32, attributes byte) []byte {
	e := make([]byte, 32)
	copy(e[:11], short[:])
	e[11] = attributes
	binary.LittleEndian.PutUint16(e[26:28], firstCluster)
	binary.LittleEndian.PutUint32(e[28:32], size)
	return e
}

// freeRootSlots returns the starting slot index of the first run of
// `needed` consecutive free (0x00 or 0xE5) 32-byte entries in the
// root directory. Matches `_free_slots()`.
func (v *fatVolume) freeRootSlots(needed int) (int, error) {
	run := 0
	for i := 0; i < v.rootEntries; i++ {
		b := v.mse[v.root+i*32]
		if b == 0x00 || b == 0xE5 {
			run++
			if run == needed {
				return i - needed + 1, nil
			}
		} else {
			run = 0
		}
	}
	return 0, fmt.Errorf("fat: rsrc root directory is full")
}

// removeExistingShort removes a root-directory entry with the given
// short name, freeing its cluster chain and any preceding LFN slots.
// No-op if no match. Matches `_remove()`.
func (v *fatVolume) removeExistingShort(short [11]byte) {
	for i := 0; i < v.rootEntries; i++ {
		slot := v.root + i*32
		entry := v.mse[slot : slot+32]
		if entry[0] == 0 {
			return
		}
		if entry[0] == 0xE5 || entry[11] == 0x0F || !bytes.Equal(entry[:11], short[:]) {
			continue
		}
		n := int(binary.LittleEndian.Uint16(entry[26:28]))
		for 2 <= n && uint16(n) < v.end {
			next := int(v.fatGet(n))
			v.fatSet(n, 0)
			n = next
		}
		j := i
		for {
			v.mse[v.root+j*32] = 0xE5
			j--
			if j < 0 {
				break
			}
			prev := v.mse[v.root+j*32 : v.root+j*32+32]
			if prev[11] != 0x0F || prev[0] == 0xE5 {
				break
			}
		}
		return
	}
}

// AddRsrcFile writes `data` into the MSE's rsrc FAT volume as the file
// `name`, with a VFAT long-name entry, replacing any existing file of
// the same short alias. Mutates `mse` in place.
//
// Mirrors bluewheel/toolkit/bundle.py:add_rsrc_file(). The caller must
// pass the MSE in a mutable slice (not stock bytes).
func AddRsrcFile(mse []byte, name string, data []byte) error {
	return addRsrcFileImpl(mse, name, data, 0, 0)
}

// AddRsrcFileInSpan is `AddRsrcFile` on a bare rsrc image (its own
// span, no MSE directory). `span` is [start, end).
func AddRsrcFileInSpan(buf []byte, name string, data []byte, start, end int) error {
	if start == 0 && end == 0 {
		return fmt.Errorf("fat: AddRsrcFileInSpan needs a non-empty span")
	}
	return addRsrcFileImpl(buf, name, data, start, end)
}

func addRsrcFileImpl(mse []byte, name string, data []byte, spanStart, spanEnd int) error {
	v, err := openFatVolume(mse, spanStart, spanEnd)
	if err != nil {
		return err
	}
	short := shortName(name)
	v.removeExistingShort(short)

	// Pick the first `ceil(len/cluster)` free clusters in order —
	// matches the Python list comprehension exactly.
	need := (len(data) + v.cluster - 1) / v.cluster
	chain := make([]int, 0, need)
	for n := 2; n < v.clusters+2 && len(chain) < need; n++ {
		if v.fatGet(n) == 0 {
			chain = append(chain, n)
		}
	}
	if len(chain)*v.cluster < len(data) {
		return fmt.Errorf("fat: rsrc volume is full "+
			"(need %d clusters, free %d)", need, len(chain))
	}
	for i, n := range chain {
		if i+1 < len(chain) {
			v.fatSet(n, uint16(chain[i+1]))
		} else {
			v.fatSet(n, v.last)
		}
		base := v.dataStart + (n-2)*v.cluster
		// Zero the whole cluster then copy the data chunk; `slice =
		// chunk + bytes(pad)` in Python keeps the trailing bytes zero
		// even in the last cluster.
		for j := 0; j < v.cluster; j++ {
			mse[base+j] = 0
		}
		lo := i * v.cluster
		hi := lo + v.cluster
		if hi > len(data) {
			hi = len(data)
		}
		copy(mse[base:], data[lo:hi])
	}

	entries := longNameEntries(name, short)
	var firstCluster uint16
	if len(chain) > 0 {
		firstCluster = uint16(chain[0])
	}
	entries = append(entries, shortEntry(short, firstCluster, uint32(len(data))))
	start, err := v.freeRootSlots(len(entries))
	if err != nil {
		return err
	}
	for i, entry := range entries {
		copy(mse[v.root+(start+i)*32:v.root+(start+i+1)*32], entry)
	}
	return nil
}

// PatchRsrcFile rewrites the rsrc file at `path` (e.g.
// "Resources/Fonts/CJK16.ttf") in place: `transform` gets its bytes
// and must return the same number of bytes. Mutates `mse` in place.
// Mirrors bluewheel's `patch_rsrc_file()`.
func PatchRsrcFile(mse []byte, path string, transform func([]byte) ([]byte, error)) error {
	return patchRsrcFileImpl(mse, path, transform, 0, 0)
}

func patchRsrcFileImpl(mse []byte, path string, transform func([]byte) ([]byte, error),
	spanStart, spanEnd int) error {
	v, err := openFatVolume(mse, spanStart, spanEnd)
	if err != nil {
		return err
	}
	dir := -1
	var first uint16
	var size uint32
	for _, name := range strings.Split(path, "/") {
		slot := v.find(dir, name)
		if slot < 0 {
			return fmt.Errorf("fat: no %s (component %q missing)", path, name)
		}
		first = binary.LittleEndian.Uint16(mse[slot+26 : slot+28])
		size = binary.LittleEndian.Uint32(mse[slot+28 : slot+32])
		dir = int(first)
	}
	clusters := v.chain(int(first))
	if len(clusters)*v.cluster < int(size) {
		return fmt.Errorf("fat: %s is cut short (%d clusters * %d < %d)",
			path, len(clusters), v.cluster, size)
	}
	data := make([]byte, 0, len(clusters)*v.cluster)
	for _, n := range clusters {
		base := v.at(n)
		data = append(data, mse[base:base+v.cluster]...)
	}
	data = data[:size]
	patched, err := transform(data)
	if err != nil {
		return err
	}
	if len(patched) != int(size) {
		return fmt.Errorf("fat: %s must keep its size (got %d, want %d)",
			path, len(patched), size)
	}
	for i, n := range clusters {
		base := v.at(n)
		lo := i * v.cluster
		hi := lo + v.cluster
		if hi > len(patched) {
			hi = len(patched)
		}
		copy(mse[base:base+(hi-lo)], patched[lo:hi])
	}
	return nil
}
