// SPDX-License-Identifier: GPL-3.0-or-later
//
// Files in directories of the rsrc volume: a Go port of bluewheel's
// toolkit/bundle.py add_rsrc_path and the _Fat16 methods it uses (slots,
// store, enter, delete), byte for byte, for the plugins' files
// (plugins/<name>.bwp).

package bundle

import (
	"encoding/binary"
	"fmt"
	"strings"
)

// AddRsrcPath writes `data` at `path` ("plugins/sysinfo.bwp") of the MSE's
// rsrc volume, replacing a file of that name and making the directories it
// lacks. Every name gets a VFAT long name and a ~N alias of its own in its
// directory; a full subdirectory grows by a cluster. Mutates `mse` in place.
func AddRsrcPath(mse []byte, path string, data []byte) error {
	return addRsrcPathImpl(mse, path, data, 0, 0)
}

// AddRsrcPathInSpan is AddRsrcPath on a bare rsrc image (span [start, end)).
func AddRsrcPathInSpan(buf []byte, path string, data []byte, start, end int) error {
	if start == 0 && end == 0 {
		return fmt.Errorf("fat: AddRsrcPathInSpan needs a non-empty span")
	}
	return addRsrcPathImpl(buf, path, data, start, end)
}

func addRsrcPathImpl(mse []byte, path string, data []byte, spanStart, spanEnd int) error {
	v, err := openFatVolume(mse, spanStart, spanEnd)
	if err != nil {
		return err
	}
	parts := strings.Split(path, "/")
	for _, p := range parts {
		if p == "" || p == "." || p == ".." {
			return fmt.Errorf("fat: bad path %q", path)
		}
	}
	directories, name := parts[:len(parts)-1], parts[len(parts)-1]
	parent := -1 // the root
	for _, directory := range directories {
		slot := v.find(parent, directory)
		var first int
		switch {
		case slot < 0:
			first, err = v.store(make([]byte, v.cluster))
			if err != nil {
				return err
			}
			dot, dotdot := [11]byte{}, [11]byte{}
			for i := range dot {
				dot[i], dotdot[i] = ' ', ' '
			}
			dot[0], dotdot[0], dotdot[1] = '.', '.', '.'
			up := 0
			if parent >= 0 {
				up = parent
			}
			at := v.at(first)
			copy(mse[at:at+32], shortEntryAttr(dot, uint16(first), 0, 0x10))
			copy(mse[at+32:at+64], shortEntryAttr(dotdot, uint16(up), 0, 0x10))
			if err := v.enter(parent, directory, first, 0, 0x10); err != nil {
				return err
			}
		case mse[slot+11]&0x10 == 0:
			return fmt.Errorf("fat: rsrc: %s is a file", directory)
		default:
			first = int(binary.LittleEndian.Uint16(mse[slot+26 : slot+28]))
		}
		parent = first
	}
	v.delete(parent, name)
	first := 0
	if len(data) > 0 {
		if first, err = v.store(data); err != nil {
			return err
		}
	}
	return v.enter(parent, name, first, uint32(len(data)), 0x20)
}

// store writes `data` into free clusters (one, zeroed, for none) and
// returns the first: the lowest free ones, in order (bluewheel's store).
func (v *fatVolume) store(data []byte) (int, error) {
	count := (len(data) + v.cluster - 1) / v.cluster
	if count < 1 {
		count = 1
	}
	chain := make([]int, 0, count)
	for n := 2; n < v.clusters+2 && len(chain) < count; n++ {
		if v.fatGet(n) == 0 {
			chain = append(chain, n)
		}
	}
	if len(chain) < count {
		return 0, fmt.Errorf("fat: rsrc volume is full (need %d clusters, free %d)", count, len(chain))
	}
	for i, n := range chain {
		if i+1 < len(chain) {
			v.fatSet(n, uint16(chain[i+1]))
		} else {
			v.fatSet(n, v.last)
		}
		base := v.at(n)
		clear(v.mse[base : base+v.cluster])
		lo := min(i*v.cluster, len(data))
		hi := min(lo+v.cluster, len(data))
		copy(v.mse[base:], data[lo:hi])
	}
	return chain[0], nil
}

// enter writes a long-name entry for `name` into `dir` (directorySlots),
// with a ~N alias no entry there has; a full subdirectory grows by a
// cluster (bluewheel's enter).
func (v *fatVolume) enter(dir int, name string, first int, size uint32, attributes byte) error {
	slots := v.directorySlots(dir)
	taken := map[[11]byte]bool{}
	for _, s := range slots {
		if b := v.mse[s]; b != 0x00 && b != 0xE5 && v.mse[s+11] != 0x0F {
			taken[[11]byte(v.mse[s:s+11])] = true
		}
	}
	var short [11]byte
	found := false
	for n := 1; n < 1000; n++ {
		if short = shortNameN(name, n); !taken[short] {
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("fat: rsrc: no free short name for %s", name)
	}
	entries := append(longNameEntries(name, short), shortEntryAttr(short, uint16(first), size, attributes))
	var run []int
	for _, slot := range slots {
		if b := v.mse[slot]; b == 0x00 || b == 0xE5 {
			run = append(run, slot)
		} else {
			run = run[:0]
		}
		if len(run) == len(entries) {
			break
		}
	}
	if len(run) < len(entries) {
		if dir < 0 {
			return fmt.Errorf("fat: rsrc root directory is full")
		}
		more, err := v.store(make([]byte, v.cluster))
		if err != nil {
			return err
		}
		chain := v.chain(dir)
		v.fatSet(chain[len(chain)-1], uint16(more))
		for i := 0; i < v.cluster/32 && len(run) < len(entries); i++ {
			run = append(run, v.at(more)+i*32)
		}
	}
	for i, slot := range run[:len(entries)] {
		copy(v.mse[slot:slot+32], entries[i])
	}
	return nil
}

// delete removes the file `name` of `dir`, if there: its clusters and its
// entries, the long name's too (bluewheel's delete).
func (v *fatVolume) delete(dir int, name string) {
	slot := v.find(dir, name)
	if slot < 0 {
		return
	}
	n := int(binary.LittleEndian.Uint16(v.mse[slot+26 : slot+28]))
	for 2 <= n && uint16(n) < v.end {
		next := int(v.fatGet(n))
		v.fatSet(n, 0)
		n = next
	}
	slots := v.directorySlots(dir)
	at := 0
	for i, s := range slots {
		if s == slot {
			at = i
			break
		}
	}
	v.mse[slot] = 0xE5
	for at > 0 && v.mse[slots[at-1]+11] == 0x0F && v.mse[slots[at-1]] != 0xE5 {
		at--
		v.mse[slots[at]] = 0xE5
	}
}

// ReadRsrcPath returns the file at `path` of the MSE's rsrc volume (the
// check that a written file reads back).
func ReadRsrcPath(mse []byte, path string) ([]byte, error) {
	var out []byte
	err := PatchRsrcFile(mse, path, func(b []byte) ([]byte, error) {
		out = append([]byte(nil), b...)
		return b, nil
	})
	return out, err
}

// ReadRsrcPathInSpan is ReadRsrcPath on a bare rsrc image.
func ReadRsrcPathInSpan(buf []byte, path string, start, end int) ([]byte, error) {
	if start == 0 && end == 0 {
		return nil, fmt.Errorf("fat: ReadRsrcPathInSpan needs a non-empty span")
	}
	var out []byte
	err := patchRsrcFileImpl(buf, path, func(b []byte) ([]byte, error) {
		out = append([]byte(nil), b...)
		return b, nil
	}, start, end)
	return out, err
}
