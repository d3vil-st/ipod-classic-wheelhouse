// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows && (amd64 || arm64)

package device

import (
	"testing"
	"unsafe"
)

// TestSPTDLayout pins sptdWithSense to SCSI_PASS_THROUGH_DIRECT's 64-bit
// layout: Windows rejects a request whose Length isn't sizeof (56).
func TestSPTDLayout(t *testing.T) {
	var r sptdWithSense
	for name, got := range map[string]uintptr{
		"dataTransferLength": unsafe.Offsetof(r.dataTransferLength),
		"timeOutValue":       unsafe.Offsetof(r.timeOutValue),
		"dataBuffer":         unsafe.Offsetof(r.dataBuffer),
		"senseInfoOffset":    unsafe.Offsetof(r.senseInfoOffset),
		"cdb":                unsafe.Offsetof(r.cdb),
		"sense":              unsafe.Offsetof(r.sense),
	} {
		want := map[string]uintptr{"dataTransferLength": 12, "timeOutValue": 16, "dataBuffer": 24,
			"senseInfoOffset": 32, "cdb": 36, "sense": 56}[name]
		if got != want {
			t.Errorf("offset of %s = %d, want %d", name, got, want)
		}
	}
}
