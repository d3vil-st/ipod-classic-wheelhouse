// SPDX-License-Identifier: GPL-3.0-or-later

package diskfmt

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"io"
	"unicode/utf16"
)

const (
	hfsBlockBytes = 16 << 10 // the allocation block
	// The Apple Partition Map: the map in blocks 1-62, the volume from 64.
	apmMapBlocks  = 62
	apmFirstBlock = 64
	// apmTailBlocks are left after the volume, as on the reference iPod.
	apmTailBlocks = 8
	// hfsEpoch: HFS+ counts seconds from 1904-01-01.
	hfsEpoch = 2082844800
)

// hfsClumps are newfs_hfs's B-tree file sizes in MiB (attributes, catalog,
// extents) by volume size: the row is the highest power of two of GiB that
// the volume reaches, from 1 GiB.
var hfsClumps = [][3]uint64{
	{4, 4, 4}, {6, 6, 4}, {8, 8, 4}, {11, 11, 5}, // 1, 2, 4, 8 GiB
	{64, 32, 5}, {84, 49, 6}, {111, 74, 7}, {147, 111, 8}, // 16 … 128 GiB
	{194, 169, 9}, {256, 256, 11}, {294, 294, 14}, {338, 338, 17}, // 256 GiB … 2 TiB
	{388, 388, 21}, {446, 446, 25}, // 4, 8 TiB
}

// hfsLayout is the volume's arithmetic. Positions and lengths of files are
// in allocation blocks; the partition's, in the disk's blocks.
type hfsLayout struct {
	partStart, partBlocks uint64
	total                 uint64 // allocation blocks
	bitmap, extents       [2]uint64
	attributes, catalog   [2]uint64 // start, blocks
}

func hfsPlan(g Geometry) (hfsLayout, error) {
	bs := uint64(g.BlockSize)
	per := hfsBlockBytes / bs
	var l hfsLayout
	if g.Blocks < apmFirstBlock+apmTailBlocks+per {
		return l, fmt.Errorf("the disk is too small for an HFS+ volume")
	}
	if g.Blocks > 0xFFFFFFFF {
		return l, fmt.Errorf("the disk has %d blocks, more than an Apple partition map can describe", g.Blocks)
	}
	l.partStart = apmFirstBlock
	l.total = (g.Blocks - apmFirstBlock - apmTailBlocks) / per
	l.partBlocks = l.total * per
	row := 0
	for gib := l.total * hfsBlockBytes >> 30; gib > 1 && row < len(hfsClumps)-1; gib >>= 1 {
		row++
	}
	c := hfsClumps[row]
	blocks := func(mib uint64) uint64 { return mib << 20 / hfsBlockBytes }
	l.bitmap = [2]uint64{1, ((l.total+7)/8 + hfsBlockBytes - 1) / hfsBlockBytes}
	l.extents = [2]uint64{l.bitmap[0] + l.bitmap[1], blocks(c[2])}
	l.attributes = [2]uint64{l.extents[0] + l.extents[1], blocks(c[0])}
	// newfs_hfs leaves the attributes file ten times its size to grow into.
	l.catalog = [2]uint64{l.attributes[0] + 11*l.attributes[1], blocks(c[1])}
	if l.catalog[0]+l.catalog[1] >= l.total-1 {
		l.catalog[0] = l.attributes[0] + l.attributes[1]
	}
	if l.catalog[0]+l.catalog[1] >= l.total-1 {
		return l, fmt.Errorf("the disk is too small for an HFS+ volume")
	}
	return l, nil
}

// btree describes an HFS+ B-tree file with only its first nodes in use.
type btree struct {
	nodeSize   int
	maxKey     uint16
	bytes      uint64 // the file's size, which is its clump size
	compare    uint8  // key comparison (the catalog's: 0xCF, case folding)
	attributes uint32
	leaf       []byte // the one leaf node, or nil for an empty tree
	leafCount  uint32 // records in it
}

// headerNode is the B-tree's node 0: the header record, 128 reserved
// bytes, and the map of nodes in use.
func (t btree) headerNode() ([]byte, error) {
	be := binary.BigEndian
	n := make([]byte, t.nodeSize)
	nodes := t.bytes / uint64(t.nodeSize)
	if mapBits := uint64(t.nodeSize-256) * 8; nodes > mapBits {
		return nil, fmt.Errorf("diskfmt: a B-tree of %d nodes needs a map node", nodes)
	}
	used := uint32(1)
	n[8] = 1 // kind: header
	be.PutUint16(n[10:], 3)
	h := n[14:]
	if t.leaf != nil {
		used = 2
		be.PutUint16(h[0:], 1) // depth
		be.PutUint32(h[2:], 1) // root
		be.PutUint32(h[6:], t.leafCount)
		be.PutUint32(h[10:], 1) // first leaf
		be.PutUint32(h[14:], 1) // last leaf
	}
	be.PutUint16(h[18:], uint16(t.nodeSize))
	be.PutUint16(h[20:], t.maxKey)
	be.PutUint32(h[22:], uint32(nodes))
	be.PutUint32(h[26:], uint32(nodes)-used)
	be.PutUint32(h[32:], uint32(t.bytes)) // clump size
	h[37] = t.compare
	be.PutUint32(h[38:], t.attributes)
	n[0xF8] = 0x80
	if used == 2 {
		n[0xF8] = 0xC0
	}
	for i, off := range []int{14, 0x78, 0xF8, t.nodeSize - 8} {
		be.PutUint16(n[t.nodeSize-2*(i+1):], uint16(off))
	}
	return n, nil
}

// hfsName is a name as HFS+ stores it: a length and UTF-16.
func hfsName(name string) []byte {
	u := utf16.Encode([]rune(name))
	if len(u) > 255 {
		u = u[:255]
	}
	out := make([]byte, 2+2*len(u))
	binary.BigEndian.PutUint16(out, uint16(len(u)))
	for i, c := range u {
		binary.BigEndian.PutUint16(out[2+2*i:], c)
	}
	return out
}

// catalogLeaf is the catalog's leaf node of an empty volume: the root
// folder (ID 2, in parent 1 under the volume's name) and its thread.
func catalogLeaf(nodeSize int, name string, stamp uint32) []byte {
	be := binary.BigEndian
	n := make([]byte, nodeSize)
	n[8] = 0xFF // kind: leaf
	n[9] = 1    // height
	be.PutUint16(n[10:], 2)
	uni := hfsName(name)

	at := 14
	offsets := []int{at}
	be.PutUint16(n[at:], uint16(4+len(uni))) // key: parent 1, the name
	be.PutUint32(n[at+2:], 1)
	copy(n[at+6:], uni)
	at += 6 + len(uni)
	be.PutUint16(n[at:], 1) // a folder record, 88 bytes
	be.PutUint32(n[at+8:], 2)
	be.PutUint32(n[at+12:], stamp)
	be.PutUint32(n[at+16:], stamp)
	at += 88

	offsets = append(offsets, at)
	be.PutUint16(n[at:], 6) // key: parent 2, no name
	be.PutUint32(n[at+2:], 2)
	at += 8
	be.PutUint16(n[at:], 3) // a folder thread: parent 1, the name
	be.PutUint32(n[at+4:], 1)
	copy(n[at+8:], uni)
	at += 8 + len(uni)

	offsets = append(offsets, at)
	for i, off := range offsets {
		be.PutUint16(n[nodeSize-2*(i+1):], uint16(off))
	}
	return n
}

// apmEntry is one entry of the Apple Partition Map (the map has two).
func apmEntry(start, blocks uint64, name, kind string) []byte {
	be := binary.BigEndian
	e := make([]byte, 512)
	copy(e[0:], "PM")
	be.PutUint32(e[4:], 2)
	be.PutUint32(e[8:], uint32(start))
	be.PutUint32(e[12:], uint32(blocks))
	copy(e[16:48], name)
	copy(e[48:80], kind)
	be.PutUint32(e[84:], uint32(blocks))
	return e
}

func hfsPlusImage(g Geometry, o Options) (*image, error) {
	l, err := hfsPlan(g)
	if err != nil {
		return nil, err
	}
	rnd := o.Rand
	if rnd == nil {
		rnd = rand.Reader
	}
	var id [8]byte // the volume's identifier (Finder info 6 and 7)
	if _, err := io.ReadFull(rnd, id[:]); err != nil {
		return nil, err
	}
	name := o.Name
	if name == "" {
		name = "iPod"
	}
	be := binary.BigEndian
	bs := uint64(g.BlockSize)
	// HFS+ dates are UTC, but the volume's creation date is local time.
	utc := uint32(o.Now.Unix() + hfsEpoch)
	_, zone := o.Now.Zone()
	local := uint32(o.Now.Unix() + int64(zone) + hfsEpoch)

	extents := btree{nodeSize: 4096, maxKey: 10, bytes: l.extents[1] * hfsBlockBytes, attributes: 2}
	attrs := btree{nodeSize: 8192, maxKey: 266, bytes: l.attributes[1] * hfsBlockBytes, attributes: 6}
	catalog := btree{nodeSize: 8192, maxKey: 516, bytes: l.catalog[1] * hfsBlockBytes, compare: 0xCF,
		attributes: 6, leaf: catalogLeaf(8192, name, utc), leafCount: 2}

	used := l.attributes[0] + l.attributes[1] // block 0, the bitmap, extents, attributes
	bitmap := make([]byte, (l.total+7)/8)
	set := func(from, n uint64) {
		for b := from; b < from+n; b++ {
			bitmap[b/8] |= 0x80 >> (b % 8)
		}
	}
	set(0, used)
	set(l.catalog[0], l.catalog[1])
	set(l.total-1, 1) // the alternate volume header's

	vh := make([]byte, 512)
	copy(vh[0:], "H+")
	be.PutUint16(vh[2:], 4)
	be.PutUint32(vh[4:], 0x80000100) // unmounted cleanly
	copy(vh[8:], "10.0")
	be.PutUint32(vh[16:], local)
	be.PutUint32(vh[20:], utc)
	be.PutUint32(vh[28:], utc) // checked
	be.PutUint32(vh[40:], hfsBlockBytes)
	be.PutUint32(vh[44:], uint32(l.total))
	be.PutUint32(vh[48:], uint32(l.total-used-l.catalog[1]-1))
	be.PutUint32(vh[52:], uint32(min(l.catalog[0]+11*l.catalog[1], l.total-1))) // next allocation: a hint
	be.PutUint32(vh[56:], 0x10000)                                              // resource clump
	be.PutUint32(vh[60:], 0x10000)                                              // data clump
	be.PutUint32(vh[64:], 16)                                                   // next catalog ID
	be.PutUint64(vh[72:], 1)                                                    // encodings: MacRoman
	copy(vh[104:112], id[:])
	fork := func(i int, f [2]uint64) {
		p := vh[112+80*i:]
		be.PutUint64(p[0:], f[1]*hfsBlockBytes)
		be.PutUint32(p[8:], uint32(f[1]*hfsBlockBytes))
		be.PutUint32(p[12:], uint32(f[1]))
		be.PutUint32(p[16:], uint32(f[0]))
		be.PutUint32(p[20:], uint32(f[1]))
	}
	fork(0, l.bitmap)
	fork(1, l.extents)
	fork(2, l.catalog)
	fork(3, l.attributes)

	ddm := make([]byte, 512) // block 0: the driver descriptor map
	copy(ddm[0:], "ER")
	be.PutUint16(ddm[2:], uint16(bs))
	be.PutUint32(ddm[4:], uint32(g.Blocks))

	im := &image{}
	per := hfsBlockBytes / bs
	lba := func(block uint64) uint64 { return l.partStart + block*per }
	off := func(block uint64) uint64 { return lba(block) * bs }
	im.zero(lba(0), used*per)
	im.put(off(0)+1024, vh)
	im.put(off(l.bitmap[0]), bitmap)
	for _, f := range []struct {
		t  btree
		at uint64
	}{{extents, l.extents[0]}, {attrs, l.attributes[0]}, {catalog, l.catalog[0]}} {
		head, err := f.t.headerNode()
		if err != nil {
			return nil, err
		}
		im.put(off(f.at), head)
		if f.t.leaf != nil {
			im.put(off(f.at)+uint64(f.t.nodeSize), f.t.leaf)
		}
	}
	im.zero(lba(l.catalog[0]), l.catalog[1]*per)
	// The last allocation block with the alternate volume header, and what
	// is left of the disk after the volume.
	im.zero(lba(l.total-1), g.Blocks-lba(l.total-1))
	im.put(off(l.total)-1024, vh)
	// The rest of the map's blocks, then, last of all, the partition map.
	im.zero(3, apmFirstBlock-3)
	im.zero(0, 3)
	im.put(0, ddm)
	im.put(bs, apmEntry(1, apmMapBlocks, "partition map", "Apple_partition_map"))
	im.put(2*bs, apmEntry(l.partStart, l.partBlocks, "disk", "Apple_HFS"))
	return im, nil
}
