// SPDX-License-Identifier: GPL-3.0-or-later

package device

import (
	"bytes"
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
