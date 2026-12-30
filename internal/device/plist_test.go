// SPDX-License-Identifier: GPL-3.0-or-later

package device

import (
	"bytes"
	"slices"
	"testing"
)

// diskutil info -plist's shape (abridged, an iPod with video).
const diskutilInfo = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>BusProtocol</key>
	<string>USB</string>
	<key>DeviceBlockSize</key>
	<integer>2048</integer>
	<key>DeviceNode</key>
	<string>/dev/disk4</string>
	<key>Internal</key>
	<false/>
	<key>MediaName</key>
	<string>Apple iPod</string>
	<key>Size</key>
	<integer>512110190592</integer>
	<key>Partitions</key>
	<array>
		<dict>
			<key>DeviceIdentifier</key>
			<string>disk4s3</string>
			<key>MountPoint</key>
			<string>/Volumes/iPod</string>
		</dict>
	</array>
	<key>Blob</key>
	<data>
	aVBv
	ZA==
	</data>
	<key>Ratio</key>
	<real>0.5</real>
</dict>
</plist>`

func TestParsePlist(t *testing.T) {
	v, err := parsePlist([]byte(diskutilInfo))
	if err != nil {
		t.Fatal(err)
	}
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("%T", v)
	}
	if plistString(m, "BusProtocol") != "USB" || plistInt(m, "DeviceBlockSize") != 2048 ||
		plistInt(m, "Size") != 512110190592 || plistBool(m, "Internal") ||
		plistString(m, "MediaName") != "Apple iPod" {
		t.Fatalf("%v", m)
	}
	parts := plistList(m, "Partitions")
	if len(parts) != 1 || plistString(parts[0].(map[string]any), "MountPoint") != "/Volumes/iPod" {
		t.Fatalf("partitions %v", parts)
	}
	if b, _ := m["Blob"].([]byte); !bytes.Equal(b, []byte("iPod")) || m["Ratio"] != 0.5 {
		t.Fatalf("data %q real %v", m["Blob"], m["Ratio"])
	}
	if _, err := parsePlist([]byte("<plist><bogus/></plist>")); err == nil {
		t.Fatal("an unknown element was taken")
	}
}

// 2048-byte blocks are an iPod with video's alone; a 512-byte disk is one
// only when the USB bus has no other iPod.
func TestIsVideoDisk(t *testing.T) {
	video := AttachedIPod{Kind: KindVideo, Mode: ModeDisk}
	classic := AttachedIPod{Kind: KindClassic, Mode: ModeDisk}
	saved := attachedIPods
	t.Cleanup(func() { attachedIPods = saved })
	for _, c := range []struct {
		name  string
		block int64
		media string
		on    []AttachedIPod
		known bool
		want  bool
	}{
		{"2048", 2048, "iPod", nil, false, true},
		{"512, a Video", 512, "iPod", []AttachedIPod{video}, true, true},
		{"512, a Classic", 512, "iPod", []AttachedIPod{classic}, true, false},
		{"512, both", 512, "iPod", []AttachedIPod{classic, video}, true, false},
		{"512, the bus unknown", 512, "iPod", nil, false, false},
		{"4096", 4096, "iPod", []AttachedIPod{video}, true, false},
		{"another disk", 512, "USB Flash", []AttachedIPod{video}, true, false},
	} {
		attachedIPods = func() ([]AttachedIPod, bool) { return c.on, c.known }
		info := map[string]any{"MediaName": c.media, "BusProtocol": "USB", "Internal": false, "DeviceBlockSize": c.block}
		if got := isVideoDisk(info, onlyVideoAttached); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestDiskutilPlistArgs(t *testing.T) {
	for _, c := range []struct{ args, want []string }{
		{[]string{"list", "external", "physical"}, []string{"list", "-plist", "external", "physical"}},
		{[]string{"info", "disk4"}, []string{"info", "-plist", "disk4"}},
		{[]string{"list"}, []string{"list", "-plist"}},
	} {
		if got := diskutilPlistArgs(c.args...); !slices.Equal(got, c.want) {
			t.Errorf("%q: %q, want %q", c.args, got, c.want)
		}
	}
}
