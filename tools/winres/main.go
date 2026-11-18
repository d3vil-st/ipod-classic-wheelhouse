// SPDX-License-Identifier: GPL-3.0-or-later

// winres writes the Windows resources of wheelhouse.exe as a COFF object
// (.syso) the Go linker links in: the application manifest, the icon and
// the version information.
//
//	go run ./tools/winres -o cmd/wheelhouse/rsrc_windows_amd64.syso \
//	    -version 1.2.3 [-gui] [-name wheelhouse.exe]
//
// The manifest asks for version 6 of the common controls (the themed
// look), per-monitor DPI awareness and, with -gui, administrator rights:
// the GUI reads and flashes the iPod through SCSI pass-through, which
// only an administrator may use. The CLI build runs as the user who
// starts it.
//
// Nothing outside the standard library: the resource tree and the COFF
// object are written here.
package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
)

func main() {
	out := flag.String("o", "", "the .syso to write")
	icon := flag.String("icon", "packaging/windows/wheelhouse.ico", "the application icon (.ico)")
	version := flag.String("version", "0.0.0", "the version (scripts/version.sh)")
	gui := flag.Bool("gui", false, "the GUI build: ask for administrator rights")
	name := flag.String("name", "wheelhouse.exe", "the file name, for the version information")
	flag.Parse()
	if *out == "" {
		fmt.Fprintln(os.Stderr, "winres: -o is required")
		os.Exit(2)
	}
	ico, err := os.ReadFile(*icon)
	if err != nil {
		fmt.Fprintln(os.Stderr, "winres:", err)
		os.Exit(1)
	}
	obj, err := build(ico, *version, *name, *gui)
	if err != nil {
		fmt.Fprintln(os.Stderr, "winres:", err)
		os.Exit(1)
	}
	if err := os.WriteFile(*out, obj, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "winres:", err)
		os.Exit(1)
	}
}

// Resource types.
const (
	rtIcon      = 3
	rtGroupIcon = 14
	rtVersion   = 16
	rtManifest  = 24

	langEnUS = 0x0409

	// IconID is the icon group's ID (the GUI loads it as resource 1).
	IconID = 1
)

type resource struct {
	typ, id uint16
	data    []byte
}

// build returns the COFF object with every resource.
func build(ico []byte, version, name string, gui bool) ([]byte, error) {
	icons, group, err := iconResources(ico)
	if err != nil {
		return nil, err
	}
	vi, err := versionInfo(version, name, gui)
	if err != nil {
		return nil, err
	}
	res := append(icons,
		resource{rtGroupIcon, IconID, group},
		resource{rtVersion, 1, vi},
		resource{rtManifest, 1, []byte(manifest(gui))},
	)
	return coff(res), nil
}

func manifest(gui bool) string {
	level := "asInvoker"
	if gui {
		level = "requireAdministrator"
	}
	return `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<assembly xmlns="urn:schemas-microsoft-com:asm.v1" manifestVersion="1.0">
  <assemblyIdentity type="win32" name="io.github.d3vil_st.wheelhouse" version="1.0.0.0" processorArchitecture="amd64"/>
  <description>WheelHouse</description>
  <dependency>
    <dependentAssembly>
      <assemblyIdentity type="win32" name="Microsoft.Windows.Common-Controls" version="6.0.0.0"
        processorArchitecture="*" publicKeyToken="6595b64144ccf1df" language="*"/>
    </dependentAssembly>
  </dependency>
  <trustInfo xmlns="urn:schemas-microsoft-com:asm.v3">
    <security>
      <requestedPrivileges>
        <requestedExecutionLevel level="` + level + `" uiAccess="false"/>
      </requestedPrivileges>
    </security>
  </trustInfo>
  <compatibility xmlns="urn:schemas-microsoft-com:compatibility.v1">
    <application>
      <supportedOS Id="{8e0f7a12-bfb3-4fe8-b9a5-48fd50a15a9a}"/>
    </application>
  </compatibility>
  <application xmlns="urn:schemas-microsoft-com:asm.v3">
    <windowsSettings>
      <dpiAware xmlns="http://schemas.microsoft.com/SMI/2005/WindowsSettings">true/pm</dpiAware>
      <dpiAwareness xmlns="http://schemas.microsoft.com/SMI/2016/WindowsSettings">PerMonitorV2, PerMonitor</dpiAwareness>
    </windowsSettings>
  </application>
</assembly>
`
}

// iconResources splits an .ico into its images (RT_ICON, IDs from 1) and
// the group that lists them (RT_GROUP_ICON).
func iconResources(ico []byte) ([]resource, []byte, error) {
	if len(ico) < 6 || binary.LittleEndian.Uint16(ico[0:]) != 0 || binary.LittleEndian.Uint16(ico[2:]) != 1 {
		return nil, nil, errors.New("not an .ico file")
	}
	n := int(binary.LittleEndian.Uint16(ico[4:]))
	if n == 0 || len(ico) < 6+16*n {
		return nil, nil, errors.New(".ico: no images")
	}
	var icons []resource
	var group bytes.Buffer
	binary.Write(&group, binary.LittleEndian, [3]uint16{0, 1, uint16(n)})
	for i := 0; i < n; i++ {
		e := ico[6+16*i : 6+16*i+16]
		size := binary.LittleEndian.Uint32(e[8:])
		off := binary.LittleEndian.Uint32(e[12:])
		if uint64(off)+uint64(size) > uint64(len(ico)) {
			return nil, nil, fmt.Errorf(".ico: image %d is cut short", i)
		}
		id := uint16(i + 1)
		icons = append(icons, resource{rtIcon, id, ico[off : off+size]})
		group.Write(e[:12]) // width, height, colours, reserved, planes, bit count, size
		binary.Write(&group, binary.LittleEndian, id)
	}
	return icons, group.Bytes(), nil
}

// versionInfo is the VS_VERSIONINFO resource (the file's Properties >
// Details).
func versionInfo(version, name string, gui bool) ([]byte, error) {
	numeric := regexp.MustCompile(`^[0-9]+(\.[0-9]+){0,3}`).FindString(version)
	if numeric == "" {
		return nil, fmt.Errorf("version %q doesn't start with a number", version)
	}
	var v [4]uint16
	for i, part := range strings.Split(numeric, ".") {
		n, err := strconv.ParseUint(part, 10, 16)
		if err != nil {
			return nil, fmt.Errorf("version %q: %w", version, err)
		}
		v[i] = uint16(n)
	}
	ms := uint32(v[0])<<16 | uint32(v[1])
	ls := uint32(v[2])<<16 | uint32(v[3])
	var fixed bytes.Buffer
	binary.Write(&fixed, binary.LittleEndian, [13]uint32{
		0xFEEF04BD, 0x00010000, // signature, structure version
		ms, ls, ms, ls, // file version, product version
		0x3F, 0, // flags mask, flags
		0x00040004, 1, 0, // VOS_NT_WINDOWS32, VFT_APP, subtype
		0, 0, // date
	})
	// The product's name as people read it (Task Manager shows the
	// FileDescription); the file names stay as they are.
	desc := "WheelHouse"
	if !gui {
		desc = "WheelHouse command line"
	}
	strs := [][2]string{
		{"FileDescription", desc},
		{"FileVersion", numeric},
		{"InternalName", strings.TrimSuffix(name, ".exe")},
		{"LegalCopyright", "GPL-3.0-or-later"},
		{"OriginalFilename", name},
		{"ProductName", "WheelHouse"},
		{"ProductVersion", version},
	}
	var table []vnode
	for _, s := range strs {
		val := utf16z(s[1])
		table = append(table, vnode{key: s[0], typ: 1, value: val, valueLen: uint16(len(val) / 2)})
	}
	root := vnode{
		key: "VS_VERSION_INFO", value: fixed.Bytes(), valueLen: uint16(fixed.Len()),
		children: []vnode{
			{key: "StringFileInfo", typ: 1, children: []vnode{{key: "040904b0", typ: 1, children: table}}},
			{key: "VarFileInfo", typ: 1, children: []vnode{{
				key: "Translation", value: []byte{0x09, 0x04, 0xb0, 0x04}, valueLen: 4, // en-US, Unicode
			}}},
		},
	}
	return root.bytes(), nil
}

// vnode is one structure of a VS_VERSIONINFO tree: wLength, wValueLength,
// wType, the key, its value and children, each 32-bit aligned.
type vnode struct {
	key      string
	typ      uint16
	value    []byte
	valueLen uint16 // bytes, or characters for a string (typ 1)
	children []vnode
}

func (n vnode) bytes() []byte {
	b := make([]byte, 6)
	b = append(b, utf16z(n.key)...)
	b = pad4(b)
	b = append(b, n.value...)
	for _, c := range n.children {
		b = pad4(b)
		b = append(b, c.bytes()...)
	}
	binary.LittleEndian.PutUint16(b[0:], uint16(len(b)))
	binary.LittleEndian.PutUint16(b[2:], n.valueLen)
	binary.LittleEndian.PutUint16(b[4:], n.typ)
	return b
}

func utf16z(s string) []byte {
	var b []byte
	for _, u := range utf16.Encode([]rune(s)) {
		b = binary.LittleEndian.AppendUint16(b, u)
	}
	return append(b, 0, 0)
}

func pad4(b []byte) []byte {
	for len(b)%4 != 0 {
		b = append(b, 0)
	}
	return b
}

// coff lays the resources out as a resource directory tree (type, ID,
// language) in a .rsrc section, and wraps it in a COFF object for amd64.
// Each data entry's address is relative to the image: a relocation
// (IMAGE_REL_AMD64_ADDR32NB against the section) lets the linker fix it.
func coff(res []resource) []byte {
	sort.Slice(res, func(i, j int) bool {
		if res[i].typ != res[j].typ {
			return res[i].typ < res[j].typ
		}
		return res[i].id < res[j].id
	})
	var types []uint16
	byType := map[uint16][]resource{}
	for _, r := range res {
		if len(byType[r.typ]) == 0 {
			types = append(types, r.typ)
		}
		byType[r.typ] = append(byType[r.typ], r)
	}

	const dirSize, entrySize, dataEntrySize = 16, 8, 16
	// Offsets: the root, each type's directory, each resource's language
	// directory, then the data entries, then the data.
	off := dirSize + entrySize*len(types)
	typeDir := map[uint16]int{}
	for _, t := range types {
		typeDir[t] = off
		off += dirSize + entrySize*len(byType[t])
	}
	langDir := make([]int, len(res))
	for i := range res {
		langDir[i] = off
		off += dirSize + entrySize
	}
	dataEntry := make([]int, len(res))
	for i := range res {
		dataEntry[i] = off
		off += dataEntrySize
	}
	dataAt := make([]int, len(res))
	for i, r := range res {
		off = (off + 7) &^ 7
		dataAt[i] = off
		off += len(r.data)
	}
	sect := make([]byte, (off+3)&^3)
	le := binary.LittleEndian

	dir := func(at, entries int) { le.PutUint16(sect[at+14:], uint16(entries)) } // ID entries only
	entry := func(at int, id uint32, target uint32) {
		le.PutUint32(sect[at:], id)
		le.PutUint32(sect[at+4:], target)
	}
	const subdir = 0x80000000
	dir(0, len(types))
	i := 0
	for ti, t := range types {
		entry(dirSize+entrySize*ti, uint32(t), subdir|uint32(typeDir[t]))
		dir(typeDir[t], len(byType[t]))
		for ni, r := range byType[t] {
			entry(typeDir[t]+dirSize+entrySize*ni, uint32(r.id), subdir|uint32(langDir[i]))
			dir(langDir[i], 1)
			entry(langDir[i]+dirSize, langEnUS, uint32(dataEntry[i]))
			le.PutUint32(sect[dataEntry[i]:], uint32(dataAt[i])) // relocated: + the section's RVA
			le.PutUint32(sect[dataEntry[i]+4:], uint32(len(r.data)))
			copy(sect[dataAt[i]:], r.data)
			i++
		}
	}

	// The object: file header, one section header, the section, its
	// relocations, the symbol table (the section's symbol) and an empty
	// string table.
	const fileHeader, sectionHeader, relocSize, symbolSize = 20, 40, 10, 18
	relocAt := fileHeader + sectionHeader + len(sect)
	symAt := relocAt + relocSize*len(res)
	var b bytes.Buffer
	binary.Write(&b, le, struct {
		Machine, Sections               uint16
		Time, SymbolTable, Symbols      uint32
		OptionalHeader, Characteristics uint16
	}{0x8664, 1, 0, uint32(symAt), 1, 0, 0})
	var name [8]byte
	copy(name[:], ".rsrc")
	binary.Write(&b, le, struct {
		Name                                   [8]byte
		VirtualSize, VirtualAddress, Size, Raw uint32
		Relocs, Lines                          uint32
		NRelocs, NLines                        uint16
		Characteristics                        uint32
	}{name, 0, 0, uint32(len(sect)), fileHeader + sectionHeader, uint32(relocAt), 0,
		uint16(len(res)), 0, 0x40000040}) // initialized data, readable
	b.Write(sect)
	for i := range res {
		binary.Write(&b, le, struct {
			Address, Symbol uint32
			Type            uint16
		}{uint32(dataEntry[i]), 0, 3}) // IMAGE_REL_AMD64_ADDR32NB
	}
	binary.Write(&b, le, struct {
		Name        [8]byte
		Value       uint32
		Section     int16
		Type        uint16
		Class, NAux uint8
	}{name, 0, 1, 0, 3, 0}) // IMAGE_SYM_CLASS_STATIC
	binary.Write(&b, le, uint32(4)) // the string table: just its size
	return b.Bytes()
}
