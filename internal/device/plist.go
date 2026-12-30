// SPDX-License-Identifier: GPL-3.0-or-later

package device

import (
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// diskutilPlistArgs are the arguments of a diskutil verb (args[0]) asked for
// a property list. -plist goes right after the verb: after the verb's own
// arguments, diskutil takes it for a disk's name ("Could not find disk for
// -plist").
func diskutilPlistArgs(args ...string) []string {
	return append([]string{args[0], "-plist"}, args[1:]...)
}

// isVideoDisk: diskutil info of an iPod with video's whole disk, an external
// USB disk named iPod. Those of UpdaterFamilyID 25 have 2048-byte blocks,
// which no iPod classic reports; those of 13 and 20 have 512-byte ones, as
// other iPods do, so videoOnly (onlyVideoAttached) must say that the one
// iPod connected is an iPod with video.
func isVideoDisk(info map[string]any, videoOnly func() bool) bool {
	name := plistString(info, "MediaName") + " " + plistString(info, "IORegistryEntryName")
	if !strings.Contains(name, "iPod") || plistString(info, "BusProtocol") != "USB" || plistBool(info, "Internal") {
		return false
	}
	switch plistInt(info, "DeviceBlockSize") {
	case int64(Video13.SectorSize):
		return true
	case int64(Video13Family13.SectorSize):
		return videoOnly()
	}
	return false
}

// onlyVideoAttached: the USB bus has one iPod, an iPod with video as a disk.
func onlyVideoAttached() bool {
	list, ok := attachedIPods()
	return ok && len(list) == 1 && list[0].Kind == KindVideo && list[0].Mode == ModeDisk
}

// parsePlist decodes an XML property list (what macOS's diskutil -plist
// prints) into Go values: dict as map[string]any, array as []any, string
// and date as string, integer as int64, real as float64, true/false as
// bool, data as []byte.
func parsePlist(data []byte) (any, error) {
	d := xml.NewDecoder(strings.NewReader(string(data)))
	d.Strict = false
	for {
		tok, err := d.Token()
		if err != nil {
			return nil, fmt.Errorf("plist: %w", err)
		}
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local == "plist" {
			for {
				tok, err := d.Token()
				if err != nil {
					return nil, fmt.Errorf("plist: %w", err)
				}
				if se, ok := tok.(xml.StartElement); ok {
					return plistValue(d, se)
				}
			}
		}
	}
}

func plistValue(d *xml.Decoder, se xml.StartElement) (any, error) {
	text := func() (string, error) {
		var s string
		err := d.DecodeElement(&s, &se)
		return strings.TrimSpace(s), err
	}
	switch se.Name.Local {
	case "dict":
		m := map[string]any{}
		key := ""
		for {
			tok, err := d.Token()
			if err != nil {
				return nil, err
			}
			switch t := tok.(type) {
			case xml.StartElement:
				if t.Name.Local == "key" {
					var k string
					if err := d.DecodeElement(&k, &t); err != nil {
						return nil, err
					}
					key = k
					continue
				}
				v, err := plistValue(d, t)
				if err != nil {
					return nil, err
				}
				m[key] = v
			case xml.EndElement:
				return m, nil
			}
		}
	case "array":
		var a []any
		for {
			tok, err := d.Token()
			if err != nil {
				return nil, err
			}
			switch t := tok.(type) {
			case xml.StartElement:
				v, err := plistValue(d, t)
				if err != nil {
					return nil, err
				}
				a = append(a, v)
			case xml.EndElement:
				return a, nil
			}
		}
	case "string", "date":
		return text()
	case "integer":
		s, err := text()
		if err != nil {
			return nil, err
		}
		return strconv.ParseInt(s, 10, 64)
	case "real":
		s, err := text()
		if err != nil {
			return nil, err
		}
		return strconv.ParseFloat(s, 64)
	case "true", "false":
		if err := d.Skip(); err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		return se.Name.Local == "true", nil
	case "data":
		s, err := text()
		if err != nil {
			return nil, err
		}
		return base64.StdEncoding.DecodeString(strings.Join(strings.Fields(s), ""))
	}
	return nil, fmt.Errorf("plist: unknown element <%s>", se.Name.Local)
}

// plistString, plistInt and plistList read a dict's entries.
func plistString(m map[string]any, key string) string { s, _ := m[key].(string); return s }
func plistInt(m map[string]any, key string) int64     { n, _ := m[key].(int64); return n }
func plistBool(m map[string]any, key string) bool     { b, _ := m[key].(bool); return b }
func plistList(m map[string]any, key string) []any    { a, _ := m[key].([]any); return a }
