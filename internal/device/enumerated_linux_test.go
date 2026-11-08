// SPDX-License-Identifier: GPL-3.0-only

//go:build linux && cgo

package device

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestConnectedDuration(t *testing.T) {
	dir := t.TempDir()
	prev := sysUSBDevices
	sysUSBDevices = dir
	defer func() { sysUSBDevices = prev }()
	write := func(dev, name, value string) {
		p := filepath.Join(dir, dev, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(value+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("1-1", "busnum", "1")
	write("1-1", "devnum", "5")
	write("1-1", "power/connected_duration", "1000")
	write("1-9", "busnum", "1")
	write("1-9", "devnum", "112")
	write("1-9", "power/connected_duration", "3646748")
	if got, ok := connectedDuration(1, 112); !ok || got != 3646748*time.Millisecond {
		t.Fatalf("connectedDuration(1, 112) = %v, %v", got, ok)
	}
	if _, ok := connectedDuration(2, 112); ok {
		t.Fatal("found a device on another bus")
	}
}
