// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"debug/pe"
	"encoding/binary"
	"os"
	"strings"
	"testing"
)

// TestObject reads the object back: one .rsrc section whose resource tree
// leads to every resource, with a relocation for each data entry.
func TestObject(t *testing.T) {
	ico, err := os.ReadFile("../../packaging/windows/wheelhouse.ico")
	if err != nil {
		t.Fatal(err)
	}
	obj, err := build(ico, "1.2.3-4-gabcdef", "wheelhouse.exe", true)
	if err != nil {
		t.Fatal(err)
	}
	f, err := pe.NewFile(bytes.NewReader(obj))
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Sections) != 1 || f.Sections[0].Name != ".rsrc" {
		t.Fatalf("sections: %+v", f.Sections)
	}
	s := f.Sections[0]
	d, err := s.Data()
	if err != nil {
		t.Fatal(err)
	}
	le := binary.LittleEndian
	found := map[uint32][]byte{} // type -> the last resource's data
	n := 0
	var walk func(off int, typ uint32, depth int)
	walk = func(off int, typ uint32, depth int) {
		entries := int(le.Uint16(d[off+12:])) + int(le.Uint16(d[off+14:]))
		for i := 0; i < entries; i++ {
			e := off + 16 + 8*i
			id, target := le.Uint32(d[e:]), le.Uint32(d[e+4:])
			if depth == 0 {
				typ = id
			}
			if target&0x80000000 != 0 {
				walk(int(target&0x7fffffff), typ, depth+1)
				continue
			}
			at, size := le.Uint32(d[target:]), le.Uint32(d[target+4:])
			found[typ] = d[at : at+size]
			n++
		}
	}
	walk(0, 0, 0)
	if len(s.Relocs) != n {
		t.Errorf("%d relocations for %d resources", len(s.Relocs), n)
	}
	if !strings.Contains(string(found[rtManifest]), `level="requireAdministrator"`) {
		t.Errorf("manifest: %s", found[rtManifest])
	}
	if vi := found[rtVersion]; len(vi) < 92 || le.Uint32(vi[40:]) != 0xFEEF04BD ||
		le.Uint32(vi[48:]) != 1<<16|2 || le.Uint32(vi[52:]) != 3<<16 {
		t.Errorf("version info: % x", vi[:min(len(vi), 64)])
	}
	if g := found[rtGroupIcon]; len(g) < 6 || int(le.Uint16(g[4:])) != 8 {
		t.Errorf("icon group: % x", g)
	}
	strs := string(bytes.ReplaceAll(found[rtVersion], []byte{0}, nil))
	if !strings.Contains(strs, "ProductVersion1.2.3-4-gabcdef") {
		t.Error("version info: no ProductVersion")
	}
	for _, want := range []string{"ProductNameWheelHouse", "FileDescriptionWheelHouse", "OriginalFilenamewheelhouse.exe"} {
		if !strings.Contains(strs, want) {
			t.Errorf("version info: no %s", want)
		}
	}
}
