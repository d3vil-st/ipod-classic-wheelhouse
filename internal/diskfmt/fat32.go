// SPDX-License-Identifier: GPL-3.0-or-later

package diskfmt

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"io"
	"strings"
)

const (
	fatPartitionStart = 1 << 20  // the partition starts 1 MiB into the disk
	fatClusterBytes   = 32 << 10 // what the iPod's firmware works with on any size of disk
	fatReserved       = 32       // sectors before the first FAT
	fatCopies         = 2
	fatBackupBoot     = 6
)

// fat32Layout is the volume's arithmetic, in the disk's blocks (a FAT
// sector is a disk block).
type fat32Layout struct {
	start, sectors uint64 // the partition
	perCluster     uint64
	fatSectors     uint64
	clusters       uint64
}

func fat32Plan(g Geometry) (fat32Layout, error) {
	bs := uint64(g.BlockSize)
	l := fat32Layout{start: fatPartitionStart / bs, perCluster: fatClusterBytes / bs}
	if g.Blocks <= l.start+fatReserved {
		return l, fmt.Errorf("the disk is too small for a FAT32 volume")
	}
	l.sectors = g.Blocks - l.start
	if l.sectors > 0xFFFFFFFF {
		return l, fmt.Errorf("the disk has %d blocks, more than a DOS partition table can describe", g.Blocks)
	}
	// Microsoft's formula, for any sector size: each FAT sector holds bs/4
	// entries, each entry maps perCluster sectors.
	perFAT := bs / 4
	den := perFAT*l.perCluster + fatCopies
	l.fatSectors = (l.sectors - fatReserved + den - 1) / den
	l.clusters = (l.sectors - fatReserved - fatCopies*l.fatSectors) / l.perCluster
	if l.clusters < 65525 || l.clusters > 0x0FFFFFF4 {
		return l, fmt.Errorf("%d clusters of 32 KiB don't make a FAT32 volume", l.clusters)
	}
	return l, nil
}

// fatLabel is a volume name as FAT stores it: 11 bytes, upper case.
func fatLabel(name string) [11]byte {
	var out [11]byte
	copy(out[:], "           ")
	i := 0
	for _, r := range strings.ToUpper(name) {
		if i == len(out) {
			break
		}
		if r < 0x20 || r > 0x7E || strings.ContainsRune(`"*+,./:;<=>?[\]|`, r) {
			r = '_'
		}
		out[i] = byte(r)
		i++
	}
	return out
}

// chs is a block address as a DOS partition entry writes it (255 heads, 63
// sectors); past cylinder 1023 it is the "use the LBA" marker.
func chs(lba uint64) [3]byte {
	c, h, s := lba/(255*63), lba/63%255, lba%63+1
	if c > 1023 {
		return [3]byte{0xFE, 0xFF, 0xFF}
	}
	return [3]byte{byte(h), byte(s) | byte(c>>8)<<6, byte(c)}
}

func fat32Image(g Geometry, o Options) (*image, error) {
	l, err := fat32Plan(g)
	if err != nil {
		return nil, err
	}
	rnd := o.Rand
	if rnd == nil {
		rnd = rand.Reader
	}
	var ids [8]byte // the volume's serial number, the disk's signature
	if _, err := io.ReadFull(rnd, ids[:]); err != nil {
		return nil, err
	}
	name := o.Name
	if name == "" {
		name = "IPOD"
	}
	label := fatLabel(name)
	bs := uint64(g.BlockSize)
	le := binary.LittleEndian

	boot := make([]byte, 512)
	copy(boot[0:], []byte{0xEB, 0x58, 0x90})
	copy(boot[3:], "MSWIN4.1")
	le.PutUint16(boot[11:], uint16(bs))
	boot[13] = byte(l.perCluster)
	le.PutUint16(boot[14:], fatReserved)
	boot[16] = fatCopies
	boot[21] = 0xF8
	le.PutUint16(boot[24:], 63)
	le.PutUint16(boot[26:], 255)
	le.PutUint32(boot[28:], uint32(l.start))
	le.PutUint32(boot[32:], uint32(l.sectors))
	le.PutUint32(boot[36:], uint32(l.fatSectors))
	le.PutUint32(boot[44:], 2) // the root directory's cluster
	le.PutUint16(boot[48:], 1) // FSInfo
	le.PutUint16(boot[50:], fatBackupBoot)
	boot[64] = 0x80
	boot[66] = 0x29
	copy(boot[67:71], ids[0:4])
	copy(boot[71:82], label[:])
	copy(boot[82:90], "FAT32   ")
	boot[510], boot[511] = 0x55, 0xAA

	info := make([]byte, 512)
	copy(info[0:], "RRaA")
	copy(info[484:], "rrAa")
	le.PutUint32(info[488:], uint32(l.clusters-1)) // free: all but the root directory's
	le.PutUint32(info[492:], 3)                    // where to look for a free one
	info[510], info[511] = 0x55, 0xAA

	fat := make([]byte, 12)
	le.PutUint32(fat[0:], 0x0FFFFFF8)
	le.PutUint32(fat[4:], 0x0FFFFFFF)
	le.PutUint32(fat[8:], 0x0FFFFFF8) // the root directory: one cluster

	root := make([]byte, 32) // the volume label's entry
	copy(root[0:11], label[:])
	root[11] = 0x08
	t := o.Now
	le.PutUint16(root[22:], uint16(t.Hour()<<11|t.Minute()<<5|t.Second()/2))
	le.PutUint16(root[24:], uint16((t.Year()-1980)<<9|int(t.Month())<<5|t.Day()))

	mbr := make([]byte, 512)
	copy(mbr[440:444], ids[4:8])
	e := mbr[446:462]
	first, last := chs(l.start), chs(l.start+l.sectors-1)
	copy(e[1:4], first[:])
	e[4] = 0x0C
	copy(e[5:8], last[:])
	le.PutUint32(e[8:], uint32(l.start))
	le.PutUint32(e[12:], uint32(l.sectors))
	mbr[510], mbr[511] = 0x55, 0xAA

	im := &image{}
	part := l.start * bs
	// The reserved sectors, both FATs and the root directory's cluster.
	im.zero(l.start, fatReserved+fatCopies*l.fatSectors+l.perCluster)
	im.put(part, boot)
	im.put(part+bs, info)
	im.put(part+fatBackupBoot*bs, boot)
	im.put(part+(fatBackupBoot+1)*bs, info)
	for i := uint64(0); i < fatCopies; i++ {
		im.put(part+(fatReserved+i*l.fatSectors)*bs, fat)
	}
	im.put(part+(fatReserved+fatCopies*l.fatSectors)*bs, root)
	// The blocks up to the partition, then, last of all, the partition table.
	im.zero(1, l.start-1)
	im.zero(0, 1)
	im.put(0, mbr)
	return im, nil
}
