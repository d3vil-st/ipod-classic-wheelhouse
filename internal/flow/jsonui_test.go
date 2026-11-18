// SPDX-License-Identifier: GPL-3.0-or-later

package flow

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/d3vil-st/ipod-classic-wheelhouse/internal/device"
)

func TestJSONUIEvents(t *testing.T) {
	var buf bytes.Buffer
	ui := NewJSONUI(&buf)
	ui.Step(1, 7, "Identify the iPod")
	ui.Info("line")
	ui.Instruct("hold Menu+Select")
	ui.Progress("Flashing", 0.5)
	ui.Detected(device.ParseSysInfo([]byte("<key>UpdaterFamilyID</key><integer>35</integer>" +
		"<key>SerialNumber</key><string>X1</string>")))
	ui.Finish(errors.New("boom"))
	ui.Finish(nil)

	var events []map[string]any
	sc := bufio.NewScanner(&buf)
	for sc.Scan() {
		var e map[string]any
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			t.Fatalf("not one JSON object per line: %q: %v", sc.Text(), err)
		}
		events = append(events, e)
	}
	want := []string{"step", "info", "instruct", "progress", "detected", "error", "done"}
	if len(events) != len(want) {
		t.Fatalf("%d events, want %d", len(events), len(want))
	}
	for i, w := range want {
		if events[i]["event"] != w {
			t.Fatalf("event %d = %v, want %s", i, events[i]["event"], w)
		}
	}
	if events[0]["n"].(float64) != 1 || events[3]["fraction"].(float64) != 0.5 ||
		events[5]["message"] != "boom" {
		t.Fatalf("fields: %v", events)
	}
	ipod := events[4]["ipod"].(map[string]any)
	if ipod["serial"] != "X1" || ipod["firmware"] != "2.0.4" || ipod["updater_family_id"].(float64) != 35 {
		t.Fatalf("detected ipod: %v", ipod)
	}
}

// TestDeviceJSONBootloader: the iPod's own word on its bootloader patch
// (the custom firmware it runs) survives the helper's round trip, and a
// front end can tell it from a record.
func TestDeviceJSONBootloader(t *testing.T) {
	withRecords(t)
	running := anIPod
	running.UpdaterFamilyID = 35
	running.BluewheelProfile, running.BluewheelVersion = "bt+sysinfo", "v0.2.0"
	d := DeviceToJSON(running)
	if !d.BootloaderPatched || d.BootloaderHow != "running" || d.Summary == nil ||
		!strings.HasPrefix(d.Summary.Subtitle, "Custom firmware, bluewheel 0.2.0") ||
		len(d.Summary.Details) != len(DetailLabels) || d.Summary.Details[0].Label != "Serial number" {
		t.Fatalf("%+v %+v", d, d.Summary)
	}
	if b, ok := KnownBootloader(DeviceFromJSON(d)); !ok || b.How != "running" {
		t.Fatalf("after the round trip: %+v, %v", b, ok)
	}
	recordPatched(NewTextUI(&bytes.Buffer{}), anIPod, "install", "2.0.4", "")
	if d := DeviceToJSON(anIPod); !d.BootloaderPatched || d.BootloaderHow != "install" || d.BootloaderSince == "" {
		t.Fatalf("a record: %+v", d)
	}
}
