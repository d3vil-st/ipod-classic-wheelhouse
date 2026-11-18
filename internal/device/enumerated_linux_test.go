// SPDX-License-Identifier: GPL-3.0-or-later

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
	// The port, where libusb can't tell it (the Flatpak); an interface
	// directory (1-9:1.0) is not a device.
	write("1-9:1.0", "busnum", "1")
	write("1-9:1.0", "devnum", "5")
	write("3-1.4", "busnum", "3")
	write("3-1.4", "devnum", "7")
	for _, c := range []struct {
		bus, addr int
		want      string
	}{{1, 112, "1-9"}, {1, 5, "1-1"}, {3, 7, "3-1.4"}, {2, 7, ""}} {
		if got := sysfsPort(c.bus, c.addr); got != c.want {
			t.Errorf("sysfsPort(%d, %d) = %q, want %q", c.bus, c.addr, got, c.want)
		}
	}
}
